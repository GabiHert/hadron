package voice

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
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
	// Helper makes the voice helper for a conversation: it answers status questions and small
	// talk itself, and hands everything else to the planner. Nil sends every turn to the
	// planner. Whatever it decides, the planner gets the user's own words (Send), never its text.
	Helper func(b Binding) Assistant
	// HelperTimeout is how long a turn waits for the helper before it goes to the planner
	// (default 4 s).
	HelperTimeout time.Duration
	// Interrupt says whether the user may talk over Hadron (barge-in); nil means yes.
	Interrupt func() bool
	// Render makes a short line into 24 kHz mono PCM ahead of time (DuplexPCM): the waiting
	// lines are rendered when the conversation starts, so they play at once. Nil plays none.
	Render func(ctx context.Context, text string) ([]byte, error)
	// Wake gets the voice ready when a turn is sent, so the reply does not wait for it to load.
	Wake func()
	// HoldAfter is how long a turn waits for a reply before Hadron says a short line such as
	// "One moment." (default 3.5 s); once per turn.
	HoldAfter time.Duration
	OnState   func(ConversationState)
	// Idle ends a conversation with no speech and no reply for this long (default 5 minutes).
	Idle time.Duration
	// SilentAfter is how long the microphone may give pure silence (or nothing) while Hadron
	// listens before the orb says so (default 5 s).
	SilentAfter time.Duration
	// Log gets one line when a conversation ends: how loud the microphone ever was, so "it
	// never hears me" can be told from the log (a peak of 0 is a microphone giving silence).
	Log      func(msg string, kv ...any)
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
	// d is the open Duplex; own counts Hadron's own sounds playing on it (tick, waiting line);
	// holds are the rendered waiting lines; heldOn is true once this turn had one.
	d      Duplex
	own    int
	playLv float64
	holds  [][]byte
	heldOn bool
	turns  int
	helper Assistant
	// spoken is the voice session's log: it outlives one conversation, so a switch from the
	// planner to a card (or back) keeps what was said.
	spoken []SpokenTurn
}

// SpokenTurn is one turn of the voice session: what the user said, the chat it was for, and
// the helper's answer when it gave one.
type SpokenTurn struct {
	At     time.Time
	To     Binding
	Said   string
	Answer string
}

// The spoken log keeps this many turns, for this long after the last one, in one workspace.
const (
	spokenMax  = 12
	spokenKeep = 15 * time.Minute
)

// switchNoteFor is how long "Now talking to …" shows after a switch.
const switchNoteFor = 4 * time.Second

// Spoken is the voice session's recent turns, oldest first: empty once it has been quiet for
// spokenKeep.
func (c *Conversation) Spoken() []SpokenTurn {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n := len(c.spoken); n == 0 || c.now().Sub(c.spoken[n-1].At) > spokenKeep {
		return nil
	}
	return append([]SpokenTurn(nil), c.spoken...)
}

// noteTurnLocked adds a turn to the spoken log.
func (c *Conversation) noteTurnLocked(b Binding, said string) {
	c.spoken = append(c.spoken, SpokenTurn{At: c.now(), To: b, Said: said})
	if len(c.spoken) > spokenMax {
		c.spoken = append([]SpokenTurn(nil), c.spoken[len(c.spoken)-spokenMax:]...)
	}
}

// noteAnswer records the helper's answer on the newest turn with those words.
func (c *Conversation) noteAnswer(said, answer string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.spoken) - 1; i >= 0; i-- {
		if c.spoken[i].Said == said {
			c.spoken[i].Answer = answer
			return
		}
	}
}

// NoSoundNote is what the orb says when the microphone gives pure silence while Hadron listens:
// a muted or wrong input, or a microphone macOS gives Hadron no sound from.
const NoSoundNote = "No sound from the microphone. Pick another in the speaker menu, or check System Settings → Privacy & Security → Microphone."

// micSilentRMS is below any real microphone's noise floor: only digital silence is quieter.
const micSilentRMS = 0.00005

const defaultSilentAfter = 5 * time.Second

// defaultHelperTimeout is how long a turn waits for the helper's decision.
const defaultHelperTimeout = 4 * time.Second

// holdLines are said while a reply takes a while, one per turn, in turn.
var holdLines = []string{"One moment.", "Let me check.", "Just a second."}

// defaultHoldAfter is how long a turn waits before a holding line.
const defaultHoldAfter = 3500 * time.Millisecond

// tickPCM is the soft tick played when a turn is sent: 70 ms of a 1.1 kHz tone with a quick
// fade, quiet, at DuplexRate. It is shorter than speechStart, so it never starts an utterance.
var tickPCM = func() []byte {
	n := DuplexRate * 70 / 1000
	b := make([]byte, 2*n)
	for i := range n {
		t := float64(i) / DuplexRate
		env := math.Exp(-t*60) * math.Min(1, float64(i)/48)
		v := 0.12 * env * math.Sin(2*math.Pi*1100*t)
		binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(v*32767)))
	}
	return b
}()

// playOwn plays one of Hadron's own sounds on the open Duplex; while it plays it counts as
// Hadron speaking, so a microphone without echo cancellation does not take it for the user.
func (c *Conversation) playOwn(ctx context.Context, pcm []byte) {
	c.mu.Lock()
	d := c.d
	if d == nil || len(pcm) == 0 {
		c.mu.Unlock()
		return
	}
	c.own++
	c.mu.Unlock()
	go func() {
		_ = d.Play(ctx, pcm)
		c.mu.Lock()
		c.own--
		c.mu.Unlock()
	}()
}

// notePlayLevel takes the loudness of what Hadron is playing now (0 to 1).
func (c *Conversation) notePlayLevel(l float64) {
	c.mu.Lock()
	c.playLv = l
	c.mu.Unlock()
}

func (c *Conversation) playLevel() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.playLv
}

func (c *Conversation) ownPlaying() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.own > 0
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
	// State is off, starting, listening, hearing, ending, transcribing, thinking or speaking.
	// ending is the grace window before a turn is sent: speaking again carries it on.
	State   string   `json:"state"`
	Binding *Binding `json:"binding,omitempty"`
	Level   float64  `json:"level"`
	// Grace is how far the grace window has run, 0 to 1, while State is ending.
	Grace float64 `json:"grace,omitempty"`
	// Heard is the last thing the user said; Note a plain line such as "Still waiting".
	Heard string `json:"heard,omitempty"`
	Note  string `json:"note,omitempty"`
	Error string `json:"error,omitempty"`
}

// Turn-taking, in 30 ms frames of 16 kHz audio.
const (
	frameSamples = 480
	frameBytes   = frameSamples * 2
	frameDur     = 30 * time.Millisecond
	speechStart  = 8  // 240 ms of speech starts an utterance
	speechEnd    = 40 // 1.2 s of quiet ends a turn that sounds finished
	// A turn that sounds unfinished ("…and", "so uh") waits this long instead.
	speechEndLong = 83 // 2.5 s
	// At probeFrames of quiet the turn so far is transcribed to judge whether it sounds finished.
	probeFrames = 20 // 600 ms
	// The last graceFrames before a turn ends show on the orb ("Sending…"); speaking again
	// carries on the same turn.
	graceFrames   = 20 // 600 ms
	prerollFrames = 10 // 300 ms kept from before the start
	maxUtterance  = 60 * time.Second
	bargeGuard    = 600 * time.Millisecond
	// halfDuplexTail keeps the microphone muted after Hadron stops speaking, without echo
	// cancellation, for the speaker's last buffer and the room's echo.
	halfDuplexTail = 400 * time.Millisecond
	// Without echo cancellation on speakers, the first echoLearn of each reply (after the guard)
	// measures how loud Hadron's own voice is in the microphone; after that, the user interrupts
	// by being echoMargin times louder than that echo, and at least echoFloor.
	echoLearn       = time.Second
	echoMargin      = 2.5
	echoFloor       = 0.03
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
	// EndAfter is how many quiet frames end the utterance; 0 means speechEnd. Reset clears it.
	EndAfter int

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
	if e.quiet >= e.endAfter() || time.Duration(len(e.buf)/frameBytes)*frameDur >= maxUtterance {
		out := append([]byte(nil), e.buf...)
		e.Reset()
		return out, false
	}
	return nil, true
}

func (e *Endpointer) endAfter() int {
	if e.EndAfter > 0 {
		return e.EndAfter
	}
	return speechEnd
}

// Quiet is how many quiet frames have passed in the current utterance.
func (e *Endpointer) Quiet() int { return e.quiet }

// Heard is a copy of the current utterance so far.
func (e *Endpointer) Heard() []byte { return append([]byte(nil), e.buf...) }

// Reset drops what was heard.
func (e *Endpointer) Reset() {
	e.in, e.loud, e.quiet, e.EndAfter = false, 0, 0, 0
	e.buf, e.pre = e.buf[:0], nil
}

// holdOn keeps an utterance open while its pause is being judged.
const holdOn = 1 << 30

// unfinishedEnds are last words that say the speaker is still mid-thought.
var unfinishedEnds = map[string]bool{
	"and": true, "but": true, "so": true, "or": true, "because": true, "cause": true, "then": true,
	"uh": true, "um": true, "umm": true, "uhm": true, "er": true, "erm": true, "ah": true, "hmm": true,
	"like": true, "the": true, "a": true, "an": true, "to": true, "of": true, "with": true, "for": true,
	"if": true, "my": true, "your": true, "our": true, "also": true, "plus": true, "whether": true,
	"and then": true, "i mean": true, "kind of": true, "sort of": true,
}

// shortAnswers are one-word turns that are complete on their own.
var shortAnswers = map[string]bool{
	"yes": true, "yeah": true, "yep": true, "no": true, "nope": true, "okay": true, "ok": true,
	"sure": true, "thanks": true, "right": true, "correct": true, "exactly": true, "great": true,
	"perfect": true, "done": true, "stop": true, "continue": true, "go": true, "please": true,
}

// Unfinished says whether a transcript sounds like the speaker paused mid-thought: it trails
// off ("…", ",", "-"), has no closing punctuation, ends on a word such as "and", "so" or "uh",
// or is a single word that is not an answer on its own.
func Unfinished(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	for _, suf := range []string{"...", "…", ",", "-", "—", ":", ";"} {
		if strings.HasSuffix(t, suf) {
			return true
		}
	}
	words := strings.Fields(strings.ToLower(strings.Map(func(r rune) rune {
		if strings.ContainsRune(".,!?;:\"“”…", r) {
			return ' '
		}
		return r
	}, t)))
	if len(words) == 0 {
		return false
	}
	last := words[len(words)-1]
	if len(words) == 1 && shortAnswers[last] {
		return false
	}
	if !strings.ContainsAny(t[len(t)-1:], ".?!") {
		return true
	}
	if unfinishedEnds[last] {
		return true
	}
	if len(words) >= 2 && unfinishedEnds[words[len(words)-2]+" "+last] {
		return true
	}
	return len(words) == 1 && !shortAnswers[last]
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

// Start opens a conversation on b. One already on is ended first; the orb then says
// "Now talking to …" for a moment, and the spoken log carries over within the workspace.
func (c *Conversation) Start(b Binding) error {
	prev, wasOn := c.Active()
	c.Stop("")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	note := ""
	if wasOn && prev != b {
		note = "Now talking to " + b.Label
	}
	c.mu.Lock()
	c.cancel, c.done = cancel, done
	c.held, c.waiting, c.last = nil, false, c.now()
	c.st = ConversationState{State: "starting", Binding: &b, Note: note}
	if n := len(c.spoken); n > 0 && (c.spoken[n-1].To.WorkspaceID != b.WorkspaceID || c.now().Sub(c.spoken[n-1].At) > spokenKeep) {
		c.spoken = nil
	}
	c.mu.Unlock()
	c.set(func(*ConversationState) {})
	if note != "" {
		time.AfterFunc(switchNoteFor, func() {
			c.mu.Lock()
			still := c.st.Note == note
			c.mu.Unlock()
			if still {
				c.set(func(s *ConversationState) {
					if s.Note == note {
						s.Note = ""
					}
				})
			}
		})
	}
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
		c.Router.Route(DuplexPlayer{D: d, OnLevel: func(l float64) {
			c.notePlayLevel(l)
			if c.OnLevel != nil {
				c.OnLevel(l)
			}
		}})
	}
	var helper Assistant
	if c.Helper != nil {
		helper = c.Helper(b)
		// It starts while the user begins to talk, so the first turn does not wait for it.
		if s, ok := helper.(interface{ Start() error }); ok {
			go func() { _ = s.Start() }()
		}
	}
	c.mu.Lock()
	c.d, c.own, c.holds, c.heldOn, c.helper = d, 0, nil, false, helper
	c.mu.Unlock()
	if c.Render != nil {
		go func() {
			var holds [][]byte
			for _, line := range holdLines {
				if pcm, err := c.Render(ctx, line); err == nil && len(pcm) > 0 {
					holds = append(holds, pcm)
				}
			}
			c.mu.Lock()
			c.holds = holds
			c.mu.Unlock()
		}()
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
	c.mu.Lock()
	helper := c.helper
	c.d, c.holds, c.helper = nil, nil, nil
	c.mu.Unlock()
	if helper != nil {
		helper.Close()
	}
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
	// A pause is judged by transcribing the turn so far (probe): a turn that sounds unfinished
	// waits longer. The probe's text is sent as is when nothing more was said after it.
	type probe struct {
		seq  int
		text string
		err  error
	}
	probes := make(chan probe, 4)
	var probeSeq int
	var probing, probeDone bool
	var probeText string
	dropProbe := func() {
		probeSeq++
		probing, probeDone, probeText = false, false, ""
	}
	var ep Endpointer
	var misses, pending int
	var speakStart, speakEnd time.Time
	wasSpeaking := false
	// Without echo cancellation the microphone hears Hadron, so it is muted while Hadron speaks
	// and a moment after (half-duplex): no barge-in, but the conversation still works.
	echo := echoCancelled(d)
	// Talking over Hadron on speakers without echo cancellation (double-talk): coupling is how
	// loud Hadron's voice is in the microphone for its playback level; peak follows that level.
	var coupling, peak float64
	var dtLoud, learnN int
	var recent [][]byte
	lastEmit, lastState := time.Time{}, ""
	// The microphone's last real sound: pure silence for SilentAfter while listening is told.
	silentAfter := c.SilentAfter
	if silentAfter <= 0 {
		silentAfter = defaultSilentAfter
	}
	lastSound, noSound := c.now(), false
	var peakRMS float64
	var nFrames, soundFrames int
	began := c.now()
	defer func() {
		if c.Log != nil {
			c.Log("conversation microphone", "echo_cancelled", echo, "frames", nFrames, "sound_seconds",
				float64(soundFrames)*frameDur.Seconds(), "peak_rms", math.Round(peakRMS*1e5)/1e5,
				"seconds", math.Round(c.now().Sub(began).Seconds()))
		}
	}()
	tick := time.NewTicker(min(time.Second, silentAfter/4))
	defer tick.Stop()
	for {
		var f []byte
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !noSound && c.now().Sub(lastSound) >= silentAfter && c.State().State == "listening" {
				noSound = true
				c.set(func(s *ConversationState) {
					if s.Note == "" {
						s.Note = NoSoundNote
					}
				})
			}
			continue
		case r := <-results:
			pending--
			c.handle(ctx, r.text, r.err, &misses)
			continue
		case p := <-probes:
			if p.seq != probeSeq || !ep.in {
				continue
			}
			probing = false
			switch {
			case p.err != nil:
				ep.EndAfter = speechEnd
			case Unfinished(p.text):
				ep.EndAfter, probeDone, probeText = speechEndLong, true, p.text
			default:
				ep.EndAfter, probeDone, probeText = speechEnd, true, p.text
			}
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
		own := c.ownPlaying()
		if talking && !wasSpeaking {
			speakStart = now
			coupling, peak, dtLoud, learnN, recent = 0, 0, 0, 0, nil
		}
		if !(talking || own) && wasSpeaking {
			speakEnd = now
		}
		wasSpeaking = talking || own
		rms := RMS(f)
		nFrames++
		peakRMS = max(peakRMS, rms)
		if rms > micSilentRMS {
			soundFrames++
			lastSound = now
			if noSound {
				noSound = false
				c.set(func(s *ConversationState) {
					if s.Note == NoSoundNote {
						s.Note = ""
					}
				})
			}
		}
		userMay := c.Interrupt == nil || c.Interrupt()
		interrupt := echo && userMay
		barged := false
		if !echo && talking && userMay && !own {
			// Hadron is heard in the microphone: learn how loud, then only a clearly louder
			// voice is the user talking over it.
			peak = max(c.playLevel(), peak*0.85)
			recent = append(recent, f)
			if len(recent) > prerollFrames {
				recent = recent[1:]
			}
			since := now.Sub(speakStart)
			switch {
			case since < bargeGuard:
			case since < bargeGuard+echoLearn || learnN < 10:
				// Learn until there are enough frames with Hadron audibly speaking: a reply that
				// starts quietly must not leave the echo unknown.
				if peak > 0.05 {
					coupling = max(coupling, rms/peak)
					learnN++
				}
			default:
				if rms > max(echoFloor, echoMargin*coupling*peak+0.01) {
					dtLoud++
				} else {
					dtLoud = 0
				}
				if dtLoud >= speechStart {
					// Barge-in: stop Hadron, and hear the user from the frames that broke in.
					c.Speech.Stop(true)
					talking, wasSpeaking, barged = false, false, true
					if ep.in {
						dropProbe()
					}
					ep.Reset()
					for _, rf := range recent {
						ep.Push(rf, RMS(rf), false)
					}
					recent, dtLoud = nil, 0
					c.mu.Lock()
					c.last = now
					c.mu.Unlock()
				}
			}
		}
		if barged {
			// The frames that broke in are in the endpointer already.
		} else if talking && (!interrupt || now.Sub(speakStart) < bargeGuard) || !echo && (own || now.Sub(speakEnd) < halfDuplexTail) {
			if ep.in {
				dropProbe()
			}
			ep.Reset()
		} else {
			wasQuiet := ep.quiet
			utt, inSpeech := ep.Push(f, rms, talking)
			if ep.in && ep.quiet < wasQuiet && (probing || probeDone) {
				// Speaking again in the grace window carries the same turn on.
				dropProbe()
				ep.EndAfter = 0
			}
			if ep.in && ep.quiet == probeFrames && !probing && !probeDone {
				probing, ep.EndAfter = true, holdOn
				seq, clip := probeSeq, ep.Heard()
				go func() {
					text, err := c.transcribe(ctx, clip)
					select {
					case probes <- probe{seq, text, err}:
					case <-ctx.Done():
					}
				}()
			}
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
				c.set(func(s *ConversationState) { s.State, s.Grace = "transcribing", 0 })
				known, text := probeDone, probeText
				go func(pcm []byte) {
					var err error
					if !known {
						text, err = c.transcribe(ctx, pcm)
					}
					select {
					case results <- result{text, err}:
					case <-ctx.Done():
					}
				}(utt)
			}
			if utt != nil {
				dropProbe()
			}
		}
		// What the orb shows.
		c.mu.Lock()
		waiting, last, sentAt := c.waiting, c.last, c.sentAt
		c.mu.Unlock()
		state, grace := "listening", 0.0
		switch {
		case ep.in:
			state = "hearing"
			if end := ep.endAfter(); end != holdOn && ep.quiet > 0 && ep.quiet >= end-graceFrames {
				state, grace = "ending", min(1, float64(ep.quiet-(end-graceFrames))/graceFrames)
			}
		case pending > 0:
			state = "transcribing"
		case talking:
			state = "speaking"
		case waiting:
			state = "thinking"
		}
		// A reply that takes a while gets one short line, so the silence is not a mystery.
		holdAfter := c.HoldAfter
		if holdAfter <= 0 {
			holdAfter = defaultHoldAfter
		}
		if state == "thinking" && now.Sub(sentAt) > holdAfter {
			c.mu.Lock()
			var hold []byte
			if !c.heldOn && len(c.holds) > 0 {
				c.heldOn = true
				hold = c.holds[(c.turns-1+len(c.holds))%len(c.holds)]
			}
			c.mu.Unlock()
			if hold != nil {
				c.playOwn(ctx, hold)
			}
		}
		note := ""
		if state == "thinking" && now.Sub(sentAt) > stillWaiting {
			note = "Still waiting for a reply…"
		}
		// A new state shows at once; the level is throttled to about 15 updates a second.
		if state != lastState || now.Sub(lastEmit) >= 66*time.Millisecond {
			lastEmit, lastState = now, state
			level := rms * 6
			c.set(func(s *ConversationState) {
				s.State, s.Level, s.Grace = state, min(1, level), grace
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
	c.mu.Lock()
	helper := c.helper
	c.waiting, c.last, c.sentAt, c.heldOn = true, c.now(), c.now(), false
	c.turns++
	c.noteTurnLocked(b, text)
	c.mu.Unlock()
	if helper == nil || NeedsPlanner(text) {
		if !c.forward(b, text) {
			return
		}
	} else {
		go c.ask(ctx, helper, b, text)
	}
	// Heard: a soft tick at once, and the voice gets ready for the reply.
	c.playOwn(ctx, tickPCM)
	if c.Wake != nil {
		go c.Wake()
	}
}

// forward sends the user's own words to the bound chat; false when that failed and the
// conversation is ending.
func (c *Conversation) forward(b Binding, text string) bool {
	if err := c.Send(b, text); err != nil {
		// Said once and shown on the orb; nothing retries or types anywhere.
		go c.stop(err.Error(), err.Error())
		return false
	}
	return true
}

// ask lets the helper answer a turn; anything it does not answer in time, or hands on, goes to
// the planner as the user said it.
func (c *Conversation) ask(ctx context.Context, helper Assistant, b Binding, text string) {
	timeout := c.HelperTimeout
	if timeout <= 0 {
		timeout = defaultHelperTimeout
	}
	actx, cancel := context.WithTimeout(ctx, timeout)
	r, err := helper.Ask(actx, text)
	cancel()
	if ctx.Err() != nil {
		return
	}
	if err == nil && !r.Forward && strings.TrimSpace(r.Text) != "" {
		c.mu.Lock()
		c.waiting, c.last = false, c.now()
		c.mu.Unlock()
		c.noteAnswer(text, r.Text)
		if c.Say != nil {
			c.Say(r.Text)
		}
		return
	}
	c.forward(b, text)
}
