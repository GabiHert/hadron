package voice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Conversation is hands-free talk with the planner or about one card. The loop is Hadron's own,
// not an agent's: it listens, sends what the user said as a chat message, waits for the reply,
// speaks it, and listens again, until the user ends it, says "stop", or nobody speaks for Idle.
// Nothing here is an MCP tool: only the window starts or ends a conversation, so no agent can
// open the microphone.
type Conversation struct {
	// Open starts the microphone and speaker together (echo-cancelled).
	Open func(ctx context.Context) (Duplex, error)
	// Speech speaks the replies; while a conversation runs its player is routed through the
	// Duplex (Router), so barge-in works without Hadron hearing itself.
	Speech *Service
	Router *RoutedPlayer
	// OnLevel gets the loudness of Hadron's speech while it plays through the Duplex.
	OnLevel func(float64)
	// Transcribers turn one utterance into text; the first that works wins.
	Transcribers func() []Transcriber
	// Prepare runs before the microphone opens: it warms the speech model.
	Prepare func()
	// Send posts what the user said on the bound chat, as if typed.
	Send func(b Binding, text string) error
	// Say speaks a line of Hadron's own (an end, "I didn't catch that"), through the same path.
	Say func(text string)
	// Interrupt says whether the user may talk over Hadron (barge-in); nil means yes.
	Interrupt func() bool
	OnState   func(ConversationState)
	// Idle ends a conversation with no speech and no reply for this long (default 5 minutes).
	Idle     time.Duration
	Language string
	Now      func() time.Time

	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	st      ConversationState
	held    []Item
	waiting bool
	last    time.Time
	sentAt  time.Time
}

// Binding is the chat a conversation talks to.
type Binding struct {
	WorkspaceID string `json:"workspace_id"`
	// CardID is empty for the planner chat.
	CardID string `json:"card_id,omitempty"`
	// Label names it on the orb: "the planner", "billing-fix".
	Label string `json:"label"`
}

// ConversationState is what the orb shows.
type ConversationState struct {
	// State is off, starting, listening, hearing, transcribing, thinking or speaking.
	State   string   `json:"state"`
	Binding *Binding `json:"binding,omitempty"`
	Level   float64  `json:"level"`
	// Heard is the last thing the user said; Note a plain line such as "Still waiting".
	Heard string `json:"heard,omitempty"`
	Note  string `json:"note,omitempty"`
	Error string `json:"error,omitempty"`
}

// Turn-taking, in 30 ms frames of 16 kHz audio.
const (
	frameSamples  = 480
	frameBytes    = frameSamples * 2
	frameDur      = 30 * time.Millisecond
	speechStart   = 8  // 240 ms of speech starts an utterance
	speechEnd     = 27 // 810 ms of silence ends it
	prerollFrames = 10 // 300 ms kept from before the start
	maxUtterance  = 60 * time.Second
	bargeGuard    = 600 * time.Millisecond
	// halfDuplexTail keeps the microphone muted after Hadron stops speaking, without echo
	// cancellation, for the speaker's last buffer and the room's echo.
	halfDuplexTail  = 400 * time.Millisecond
	stillWaiting    = 60 * time.Second
	defaultConvIdle = 5 * time.Minute
)

// endPhrases end the conversation when they are the whole utterance; they are not sent.
var endPhrases = []string{"stop", "stop listening", "that's all", "thats all", "that is all", "goodbye", "good bye", "end conversation", "end the conversation", "we're done", "were done", "never mind"}

// IsEndPhrase says whether text is only a request to stop.
func IsEndPhrase(text string) bool {
	low := strings.ToLower(strings.Join(strings.Fields(strings.NewReplacer(".", " ", ",", " ", "!", " ", "?", " ").Replace(text)), " "))
	if len(strings.Fields(low)) > 4 {
		return false
	}
	low = strings.TrimPrefix(strings.TrimPrefix(low, "okay "), "ok ")
	low = strings.TrimSuffix(strings.TrimSuffix(low, " please"), " thanks")
	for _, p := range endPhrases {
		if low == p {
			return true
		}
	}
	return false
}

// Endpointer finds utterances in a stream of frames by loudness against a moving noise floor.
// The microphone is echo-cancelled, so Hadron's own speech is mostly gone before it gets here.
type Endpointer struct {
	floor   float64
	loud    int
	quiet   int
	in      bool
	pre     [][]byte
	buf     []byte
	started bool
}

// Push takes one frame and its loudness; it returns the utterance when one ends, and whether
// speech is going on. strict raises the bar (while Hadron speaks).
func (e *Endpointer) Push(frame []byte, rms float64, strict bool) (utterance []byte, speaking bool) {
	if !e.started {
		e.floor, e.started = rms, true
	}
	threshold := max(0.012, e.floor*3)
	if strict {
		threshold = max(0.03, e.floor*5)
	}
	voiced := rms > threshold
	if !e.in {
		// The floor follows the room only while nobody speaks.
		if rms < threshold {
			e.floor = e.floor*0.97 + rms*0.03
		}
		e.pre = append(e.pre, frame)
		if len(e.pre) > prerollFrames {
			e.pre = e.pre[1:]
		}
		if voiced {
			e.loud++
		} else {
			e.loud = 0
		}
		if e.loud >= speechStart {
			e.in, e.quiet = true, 0
			e.buf = e.buf[:0]
			for _, f := range e.pre {
				e.buf = append(e.buf, f...)
			}
			e.pre = nil
		}
		return nil, e.in
	}
	e.buf = append(e.buf, frame...)
	if voiced {
		e.quiet = 0
	} else {
		e.quiet++
	}
	if e.quiet >= speechEnd || time.Duration(len(e.buf)/frameBytes)*frameDur >= maxUtterance {
		out := append([]byte(nil), e.buf...)
		e.Reset()
		return out, false
	}
	return nil, true
}

// Reset drops what was heard.
func (e *Endpointer) Reset() {
	e.in, e.loud, e.quiet = false, 0, 0
	e.buf, e.pre = e.buf[:0], nil
}

// ErrNoConversation is returned when ending a conversation that is not on.
var ErrNoConversation = errors.New("no conversation is on")

func (c *Conversation) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// State is the conversation's state now.
func (c *Conversation) State() ConversationState {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.st.State == "" {
		return ConversationState{State: "off"}
	}
	return c.st
}

// Active is the bound chat while a conversation is on.
func (c *Conversation) Active() (Binding, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel == nil || c.st.Binding == nil {
		return Binding{}, false
	}
	return *c.st.Binding, true
}

func (c *Conversation) set(f func(*ConversationState)) {
	c.mu.Lock()
	f(&c.st)
	st := c.st
	c.mu.Unlock()
	if c.OnState != nil {
		c.OnState(st)
	}
}

// Start opens a conversation on b. One already on is ended first.
func (c *Conversation) Start(b Binding) error {
	c.Stop("")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.mu.Lock()
	c.cancel, c.done = cancel, done
	c.held, c.waiting, c.last = nil, false, c.now()
	c.st = ConversationState{State: "starting", Binding: &b}
	c.mu.Unlock()
	c.set(func(*ConversationState) {})
	if c.Speech != nil {
		c.Speech.Stop(true)
	}
	if c.Prepare != nil {
		c.Prepare()
	}
	d, err := c.Open(ctx)
	if err != nil {
		cancel()
		close(done)
		c.mu.Lock()
		c.cancel, c.done = nil, nil
		c.mu.Unlock()
		c.set(func(s *ConversationState) { *s = ConversationState{State: "off", Error: err.Error()} })
		return err
	}
	if c.Router != nil {
		c.Router.Route(DuplexPlayer{D: d, OnLevel: c.OnLevel})
	}
	c.set(func(s *ConversationState) { s.State = "listening" })
	go c.loop(ctx, d, done)
	return nil
}

// Stop ends the conversation. say, when set, is spoken after (through the normal speaker).
// Held events are summarized then.
func (c *Conversation) Stop(say string) { c.stop(say, "") }

// stop ends the conversation and leaves errMsg on the orb's last state.
func (c *Conversation) stop(say, errMsg string) {
	c.mu.Lock()
	cancel, done, held := c.cancel, c.done, c.held
	c.cancel, c.done, c.held = nil, nil, nil
	c.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	if c.Router != nil {
		c.Router.Route(nil)
	}
	c.set(func(s *ConversationState) { *s = ConversationState{State: "off", Error: errMsg} })
	line := strings.TrimSpace(strings.TrimSpace(say) + " " + HeldSummary(held))
	if line != "" && c.Say != nil {
		c.Say(line)
	}
}

// Claims says whether an item belongs to the bound chat: a reply to speak now. Anything else that
// would be spoken during a conversation is held and summarized when it ends (Hold).
func (c *Conversation) Claims(it Item) bool {
	b, ok := c.Active()
	if !ok || it.WorkspaceID != b.WorkspaceID || it.CardID != b.CardID {
		return false
	}
	switch it.Source {
	case EventPlannerReply, EventBlocked, EventDone, "report":
	default:
		return false
	}
	c.mu.Lock()
	c.waiting, c.last = false, c.now()
	c.st.Note = ""
	c.mu.Unlock()
	return true
}

// Hold keeps an item for the summary at the end; false when no conversation is on.
func (c *Conversation) Hold(it Item) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel == nil {
		return false
	}
	c.held = append(c.held, it)
	return true
}

// HeldSummary is one line about what happened elsewhere during a conversation.
func HeldSummary(items []Item) string {
	if len(items) == 0 {
		return ""
	}
	var q, g, d, other int
	for _, it := range items {
		switch it.Source {
		case EventQuestion:
			q++
		case EventGate:
			g++
		case EventDone:
			d++
		default:
			other++
		}
	}
	var parts []string
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, one)
		case n > 1:
			parts = append(parts, fmt.Sprintf(many, n))
		}
	}
	add(q, "a card has a question", "%d cards have questions")
	add(g, "a card waits for your go", "%d cards wait for your go")
	add(d, "a finished-cards update", "%d finished-cards updates")
	add(other, "one more update", "%d more updates")
	return "While we talked, " + joinAnd(parts) + "."
}

func (c *Conversation) speaking() bool {
	if c.Speech == nil {
		return false
	}
	st := c.Speech.State()
	return st.Speaking || st.Queue > 0
}

func (c *Conversation) loop(ctx context.Context, d Duplex, done chan struct{}) {
	defer close(done)
	defer d.Close()
	idle := c.Idle
	if idle <= 0 {
		idle = defaultConvIdle
	}
	frames := make(chan []byte, 64)
	readErr := make(chan error, 1)
	go func() {
		r := d.Audio()
		for {
			f := make([]byte, frameBytes)
			if _, err := io.ReadFull(r, f); err != nil {
				readErr <- err
				close(frames)
				return
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	type result struct {
		text string
		err  error
	}
	results := make(chan result, 4)
	var ep Endpointer
	var misses, pending int
	var speakStart, speakEnd time.Time
	wasSpeaking := false
	// Without echo cancellation the microphone hears Hadron, so it is muted while Hadron speaks
	// and a moment after (half-duplex): no barge-in, but the conversation still works.
	echo := echoCancelled(d)
	lastEmit := time.Time{}
	for {
		var f []byte
		select {
		case <-ctx.Done():
			return
		case r := <-results:
			pending--
			c.handle(ctx, r.text, r.err, &misses)
			continue
		case f = <-frames:
			if f == nil {
				err := <-readErr
				go c.stop("", "The microphone stopped: "+err.Error())
				return
			}
		}
		now := c.now()
		talking := c.speaking()
		if talking && !wasSpeaking {
			speakStart = now
		}
		if !talking && wasSpeaking {
			speakEnd = now
		}
		wasSpeaking = talking
		rms := RMS(f)
		interrupt := echo && (c.Interrupt == nil || c.Interrupt())
		if talking && (!interrupt || now.Sub(speakStart) < bargeGuard) || !echo && now.Sub(speakEnd) < halfDuplexTail {
			ep.Reset()
		} else {
			utt, inSpeech := ep.Push(f, rms, talking)
			if inSpeech && talking {
				// Barge-in: the user talks over Hadron; the rest of the reply stays in the chat.
				c.Speech.Stop(true)
				talking = false
			}
			if inSpeech {
				c.mu.Lock()
				c.last = now
				c.mu.Unlock()
			}
			if utt != nil && len(utt) >= int(minSpeech/frameDur)*frameBytes {
				pending++
				c.set(func(s *ConversationState) { s.State = "transcribing" })
				go func(pcm []byte) {
					text, err := c.transcribe(ctx, pcm)
					select {
					case results <- result{text, err}:
					case <-ctx.Done():
					}
				}(utt)
			}
		}
		// What the orb shows.
		c.mu.Lock()
		waiting, last, sentAt := c.waiting, c.last, c.sentAt
		c.mu.Unlock()
		state := "listening"
		switch {
		case ep.in:
			state = "hearing"
		case pending > 0:
			state = "transcribing"
		case talking:
			state = "speaking"
		case waiting:
			state = "thinking"
		}
		note := ""
		if state == "thinking" && now.Sub(sentAt) > stillWaiting {
			note = "Still waiting for a reply…"
		}
		if now.Sub(lastEmit) >= 66*time.Millisecond {
			lastEmit = now
			level := rms * 6
			c.set(func(s *ConversationState) {
				s.State, s.Level = state, min(1, level)
				if note != "" || state != "thinking" {
					s.Note = note
				}
			})
		}
		if !talking && pending == 0 && !ep.in && now.Sub(last) > idle {
			go func() {
				if waiting {
					c.Stop("Ending the conversation. I'll read the reply when it comes.")
				} else {
					c.Stop("Conversation ended.")
				}
			}()
			<-ctx.Done()
			return
		}
	}
}

func (c *Conversation) transcribe(ctx context.Context, pcm []byte) (string, error) {
	var errs []error
	for _, t := range c.Transcribers() {
		tctx, cancel := context.WithTimeout(ctx, dictationTimeout)
		text, err := t.Transcribe(tctx, pcm, c.Language)
		cancel()
		if err == nil {
			return CleanTranscript(text), nil
		}
		errs = append(errs, err)
	}
	return "", errors.Join(errs...)
}

// dictationTimeout bounds one transcription.
const dictationTimeout = 60 * time.Second

func (c *Conversation) handle(ctx context.Context, text string, err error, misses *int) {
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		go c.stop("", "Hadron couldn't understand speech just now.")
		return
	}
	if text == "" {
		*misses++
		if *misses == 3 && c.Say != nil {
			*misses = 0
			c.Say("I didn't catch that.")
		}
		return
	}
	*misses = 0
	if IsEndPhrase(text) {
		go c.Stop("")
		return
	}
	b, ok := c.Active()
	if !ok {
		return
	}
	c.set(func(s *ConversationState) { s.Heard, s.Note = text, "" })
	if err := c.Send(b, text); err != nil {
		// Said once and shown on the orb; nothing retries or types anywhere.
		go c.stop(err.Error(), err.Error())
		return
	}
	c.mu.Lock()
	c.waiting, c.last, c.sentAt = true, c.now(), c.now()
	c.mu.Unlock()
}
