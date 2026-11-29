// Package voice is Hadron's speech: a queue of things to say, engines that turn text into WAV
// files, and a player. Everything runs in the Go process and its child processes; the WebView
// plays and records nothing. Nothing here blocks a caller on playback: Enqueue returns at once.
package voice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Priority orders the queue: high before normal before low, oldest first within one.
type Priority int

const (
	Low Priority = iota
	Normal
	High
)

// String is the priority's settings name.
func (p Priority) String() string {
	switch p {
	case High:
		return "high"
	case Normal:
		return "normal"
	default:
		return "low"
	}
}

// ParsePriority reads low, normal or high; empty is normal.
func ParsePriority(s string) (Priority, error) {
	switch s {
	case "", "normal":
		return Normal, nil
	case "low":
		return Low, nil
	case "high":
		return High, nil
	}
	return Normal, fmt.Errorf("priority %q must be low, normal or high", s)
}

// Item is one thing to say.
type Item struct {
	ID       string
	Text     string
	Priority Priority
	// Source says what asked: question, gate, planner_reply, done, blocked, speak.
	Source      string
	WorkspaceID string
	CardID      string
	MessageID   string
	Options     SpeakOptions
	// Engine, when set, is the only engine tried (the test line for one engine).
	Engine string
	// Stale, when set, is asked just before the item plays; true drops it (a question that was
	// answered, a gate that was cleared).
	Stale    func() bool
	Enqueued time.Time
}

// Spoken is one history entry.
type Spoken struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Source    string    `json:"source"`
	CardID    string    `json:"card_id,omitempty"`
	MessageID string    `json:"message_id,omitempty"`
	Engine    string    `json:"engine,omitempty"`
	Outcome   string    `json:"outcome"`
	Error     string    `json:"error,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

// State is what the UI shows.
type State struct {
	Speaking  bool      `json:"speaking"`
	Current   *Spoken   `json:"current,omitempty"`
	Queue     int       `json:"queue"`
	LastError string    `json:"last_error,omitempty"`
	ErrorAt   time.Time `json:"error_at,omitzero"`
}

// Config is the service's wiring. Engines are tried in order for each piece of text.
type Config struct {
	Engines []Engine
	// EngineList, when set, is asked for the engines before each piece, so a settings change
	// applies to the next sentence. It wins over Engines.
	EngineList func() []Engine
	Player     Player
	// Dir holds the WAV files while they play; each is removed after it plays.
	Dir string
	// Volume is read for each piece, 0 to 1.
	Volume func() float64
	// OnState is called on every change, outside the lock.
	OnState func(State)
	// MaxQueue is the most waiting items (default 20); TTL drops items that waited longer
	// (default 2 minutes); SynthTimeout bounds one synthesis (default 20 s); EngineBackoff skips
	// an engine that just failed for a while (default 30 s).
	MaxQueue      int
	TTL           time.Duration
	SynthTimeout  time.Duration
	EngineBackoff time.Duration
	Now           func() time.Time
}

// Service owns the queue and the one goroutine that speaks.
type Service struct {
	cfg Config

	mu        sync.Mutex
	queue     []*Item
	current   *Spoken
	cancelCur context.CancelFunc
	history   []Spoken
	lastErr   string
	errAt     time.Time
	downUntil map[string]time.Time
	wake      chan struct{}
	closed    bool
	// curMessage is the chat message playing now, if any; jumpID is the item SpeakNow put
	// first.
	curMessage string
	jumpID     string
}

// historyMax is how many spoken items voice_history keeps.
const historyMax = 50

// ErrClosed is returned by Enqueue after Close.
var ErrClosed = errors.New("voice is shut down")

// New makes a service; call Run to start speaking.
func New(cfg Config) *Service {
	if cfg.MaxQueue <= 0 {
		cfg.MaxQueue = 20
	}
	if cfg.TTL <= 0 {
		cfg.TTL = 2 * time.Minute
	}
	if cfg.SynthTimeout <= 0 {
		cfg.SynthTimeout = 20 * time.Second
	}
	if cfg.EngineBackoff <= 0 {
		cfg.EngineBackoff = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Volume == nil {
		cfg.Volume = func() float64 { return 1 }
	}
	return &Service{cfg: cfg, wake: make(chan struct{}, 1), downUntil: map[string]time.Time{}}
}

// Enqueue adds an item and returns its id and its place in the queue (1 is next). It never waits
// for speech. A full queue drops its oldest lowest-priority item to make room, or refuses the
// new item when that one would be the lowest.
func (s *Service) Enqueue(it Item) (string, int, error) {
	return s.enqueue(it, false)
}

// enqueue adds an item. With now, what plays is stopped and the new item goes first, in the same
// locked step, so the stop can only ever hit an older item, never the one being added.
func (s *Service) enqueue(it Item, now bool) (string, int, error) {
	text := Clean(it.Text)
	if text == "" {
		return "", 0, errors.New("nothing to say: the text is empty once Markdown and code are left out")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", 0, ErrClosed
	}
	it.Text = text
	if it.ID == "" {
		it.ID = uuid.NewString()
	}
	it.Enqueued = s.cfg.Now()
	if len(s.queue) >= s.cfg.MaxQueue {
		victim := s.lowestOldest()
		if s.queue[victim].Priority > it.Priority {
			s.mu.Unlock()
			return "", 0, fmt.Errorf("the voice queue is full (%d waiting)", len(s.queue))
		}
		s.record(*s.queue[victim], "", "dropped", "the queue was full")
		s.queue = slices.Delete(s.queue, victim, victim+1)
	}
	if now {
		if s.cancelCur != nil {
			s.cancelCur()
		}
		s.jumpID = it.ID
	}
	s.queue = append(s.queue, &it)
	pos := s.position(it.ID)
	if now {
		pos = 1
	}
	st := s.stateLocked()
	s.mu.Unlock()
	s.poke()
	s.emit(st)
	return it.ID, pos, nil
}

// lowestOldest is the queue index to drop first. Caller holds mu.
func (s *Service) lowestOldest() int {
	best := 0
	for i, q := range s.queue {
		if q.Priority < s.queue[best].Priority {
			best = i
		}
	}
	return best
}

// position is where id plays, 1 being next. Caller holds mu.
func (s *Service) position(id string) int {
	order := s.ordered()
	for i, q := range order {
		if q.ID == id {
			return i + 1
		}
	}
	return 0
}

// ordered is the queue in play order. Caller holds mu.
func (s *Service) ordered() []*Item {
	o := slices.Clone(s.queue)
	slices.SortStableFunc(o, func(a, b *Item) int { return int(b.Priority) - int(a.Priority) })
	return o
}

// Stop ends the item playing now and, when clear is true, empties the queue. It reports
// whether anything was playing or waiting.
func (s *Service) Stop(clear bool) bool {
	s.mu.Lock()
	had := s.cancelCur != nil || (clear && len(s.queue) > 0)
	if s.cancelCur != nil {
		s.cancelCur()
	}
	if clear {
		for _, q := range s.queue {
			s.record(*q, "", "dropped", "stopped")
		}
		s.queue = nil
	}
	st := s.stateLocked()
	s.mu.Unlock()
	s.emit(st)
	return had
}

// StopMessage stops the item speaking messageID, if one is playing, and reports whether it did.
func (s *Service) StopMessage(messageID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if messageID == "" || s.current == nil || s.cancelCur == nil || s.curMessage != messageID {
		return false
	}
	s.cancelCur()
	return true
}

// SpeakNow stops what plays and puts the item first, for a press on a message's speak button.
func (s *Service) SpeakNow(it Item) (string, error) {
	it.Priority = High
	id, _, err := s.enqueue(it, true)
	return id, err
}

// State is the current state.
func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateLocked()
}

// History is the spoken items, newest first, at most limit (0 is all kept).
func (s *Service) History(limit int) []Spoken {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Spoken, 0, len(s.history))
	for i := len(s.history) - 1; i >= 0; i-- {
		out = append(out, s.history[i])
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out
}

// Waiting lists the queue in play order.
func (s *Service) Waiting() []Spoken {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Spoken
	for _, q := range s.ordered() {
		out = append(out, Spoken{ID: q.ID, Text: q.Text, Source: q.Source, CardID: q.CardID, MessageID: q.MessageID, Outcome: "waiting", StartedAt: q.Enqueued})
	}
	return out
}

func (s *Service) stateLocked() State {
	st := State{Speaking: s.current != nil, Queue: len(s.queue), LastError: s.lastErr, ErrorAt: s.errAt}
	if s.current != nil {
		c := *s.current
		st.Current = &c
	}
	return st
}

// record appends to history. Caller holds mu.
func (s *Service) record(it Item, engine, outcome, msg string) {
	s.history = append(s.history, Spoken{ID: it.ID, Text: it.Text, Source: it.Source, CardID: it.CardID, MessageID: it.MessageID, Engine: engine, Outcome: outcome, Error: msg, StartedAt: s.cfg.Now()})
	if len(s.history) > historyMax {
		s.history = slices.Delete(s.history, 0, len(s.history)-historyMax)
	}
}

func (s *Service) emit(st State) {
	if s.cfg.OnState != nil {
		s.cfg.OnState(st)
	}
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Close stops speech, empties the queue and makes Run return.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.Stop(true)
	s.poke()
}

// Run speaks queued items one at a time until ctx ends or Close is called.
func (s *Service) Run(ctx context.Context) {
	for {
		it := s.next()
		if it == nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
			}
			continue
		}
		s.speak(ctx, it)
		if ctx.Err() != nil {
			return
		}
	}
}

// next pops the item to play, dropping stale and expired ones on the way.
func (s *Service) next() *Item {
	for {
		s.mu.Lock()
		if s.closed || len(s.queue) == 0 {
			s.mu.Unlock()
			return nil
		}
		order := s.ordered()
		it := order[0]
		if s.jumpID != "" {
			for _, q := range order {
				if q.ID == s.jumpID {
					it = q
				}
			}
			s.jumpID = ""
		}
		idx := slices.Index(s.queue, it)
		s.queue = slices.Delete(s.queue, idx, idx+1)
		expired := s.cfg.Now().Sub(it.Enqueued) > s.cfg.TTL
		if expired {
			s.record(*it, "", "dropped", "waited too long")
		}
		s.mu.Unlock()
		if expired {
			continue
		}
		if it.Stale != nil && it.Stale() {
			s.mu.Lock()
			s.record(*it, "", "dropped", "no longer current")
			s.mu.Unlock()
			continue
		}
		return it
	}
}

// synthResult is one piece made ready to play.
type synthResult struct {
	path   string
	engine string
	err    error
}

// speak plays one item: its pieces are synthesized one ahead of playback, so the first sound
// comes after one sentence and the next piece is ready when the current one ends.
func (s *Service) speak(parent context.Context, it *Item) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cur := &Spoken{ID: it.ID, Text: it.Text, Source: it.Source, CardID: it.CardID, MessageID: it.MessageID, StartedAt: s.cfg.Now()}
	s.mu.Lock()
	s.current, s.cancelCur, s.curMessage = cur, cancel, it.MessageID
	st := s.stateLocked()
	s.mu.Unlock()
	s.emit(st)

	pieces := Split(it.Text)
	outcome, msg, used := "spoken", "", ""
	start := func(i int) <-chan synthResult {
		ch := make(chan synthResult, 1)
		go func() { ch <- s.synthesize(ctx, it, pieces[i], i) }()
		return ch
	}
	var pending <-chan synthResult
	if len(pieces) > 0 {
		pending = start(0)
	}
	for i := range pieces {
		r := <-pending
		pending = nil
		if i+1 < len(pieces) && r.err == nil {
			pending = start(i + 1)
		}
		if r.err != nil {
			outcome, msg = "failed", r.err.Error()
			if ctx.Err() != nil {
				outcome, msg = "stopped", ""
			}
			break
		}
		used = r.engine
		err := s.cfg.Player.Play(ctx, r.path, s.cfg.Volume())
		_ = os.Remove(r.path)
		if err != nil {
			if ctx.Err() != nil {
				outcome, msg = "stopped", ""
			} else {
				outcome, msg = "failed", err.Error()
			}
			break
		}
	}
	if pending != nil { // stopped while the next piece was being made
		if r := <-pending; r.path != "" {
			_ = os.Remove(r.path)
		}
	}
	s.mu.Lock()
	s.record(*it, used, outcome, msg)
	if outcome == "failed" {
		s.lastErr, s.errAt = msg, s.cfg.Now()
	}
	s.current, s.cancelCur, s.curMessage = nil, nil, ""
	st = s.stateLocked()
	s.mu.Unlock()
	s.emit(st)
}

// Render makes text into a WAV file with the engines and options speech would use, without
// playing it or queueing anything; the caller removes the file. Conversation mode renders its
// short waiting lines ahead, so they play the moment they are needed.
func (s *Service) Render(ctx context.Context, text string, opts SpeakOptions) (string, error) {
	r := s.synthesize(ctx, &Item{ID: "render-" + uuid.NewString(), Text: text, Options: opts}, text, 0)
	return r.path, r.err
}

// synthesize makes one piece with the first engine that works, skipping engines that failed
// in the last EngineBackoff.
func (s *Service) synthesize(ctx context.Context, it *Item, text string, n int) synthResult {
	if err := os.MkdirAll(s.cfg.Dir, 0o700); err != nil {
		return synthResult{err: err}
	}
	out := filepath.Join(s.cfg.Dir, fmt.Sprintf("%s-%d.wav", it.ID, n))
	var errs []error
	engines := s.cfg.Engines
	if s.cfg.EngineList != nil {
		engines = s.cfg.EngineList()
	}
	for _, e := range engines {
		if it.Engine != "" && e.Name() != it.Engine {
			continue
		}
		if it.Engine == "" && e.Name() == "kokoro" && VoiceByID(it.Options.VoiceFor("kokoro")).Engine == "say" {
			continue // the Mac voice was chosen
		}
		s.mu.Lock()
		down := it.Engine == "" && s.cfg.Now().Before(s.downUntil[e.Name()])
		s.mu.Unlock()
		if down {
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, s.cfg.SynthTimeout)
		err := e.Synthesize(sctx, text, it.Options, out)
		cancel()
		if err == nil {
			return synthResult{path: out, engine: e.Name()}
		}
		_ = os.Remove(out)
		if ctx.Err() != nil {
			return synthResult{err: ctx.Err()}
		}
		if errors.Is(err, ErrVoiceNotReady) {
			// Not a failure: the voice is downloading, and the next engine speaks meanwhile.
			continue
		}
		errs = append(errs, err)
		s.mu.Lock()
		s.downUntil[e.Name()] = s.cfg.Now().Add(s.cfg.EngineBackoff)
		s.lastErr, s.errAt = err.Error(), s.cfg.Now()
		s.mu.Unlock()
	}
	if len(errs) == 0 {
		return synthResult{err: errors.New("no voice engine is available")}
	}
	return synthResult{err: errors.Join(errs...)}
}

// Outcome waits until the item id has played, failed or been dropped, and returns its history
// entry. It reports false when ctx ends first.
func (s *Service) Outcome(ctx context.Context, id string) (Spoken, bool) {
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		s.mu.Lock()
		for i := len(s.history) - 1; i >= 0; i-- {
			if s.history[i].ID == id {
				h := s.history[i]
				s.mu.Unlock()
				return h, true
			}
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return Spoken{}, false
		case <-t.C:
		}
	}
}
