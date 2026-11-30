package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"slices"
	"sync"
	"testing"
	"time"
)

func frames(amp float64, n int) []byte {
	b := make([]byte, n*frameBytes)
	for i := 0; i < len(b)/2; i++ {
		v := int16(amp * 32767)
		if i%2 == 1 {
			v = -v
		}
		binary.LittleEndian.PutUint16(b[2*i:], uint16(v))
	}
	return b
}

func TestEndpointerFindsOneUtterance(t *testing.T) {
	var e Endpointer
	push := func(pcm []byte) (got []byte) {
		for i := 0; i+frameBytes <= len(pcm); i += frameBytes {
			f := pcm[i : i+frameBytes]
			if u, _ := e.Push(f, RMS(f), false); u != nil {
				got = u
			}
		}
		return got
	}
	if u := push(frames(0.002, 40)); u != nil {
		t.Fatal("room noise made an utterance")
	}
	if u := push(frames(0.2, 5)); u != nil {
		t.Fatal("a click made an utterance")
	}
	push(frames(0.002, 5))
	if u := push(frames(0.2, 30)); u != nil {
		t.Fatal("ended while still speaking")
	}
	u := push(frames(0.002, 40))
	if u == nil {
		t.Fatal("no utterance after the pause")
	}
	if n := len(u) / frameBytes; n < 30 || n > 30+prerollFrames+speechEnd+1 {
		t.Fatalf("utterance is %d frames", n)
	}
}

func TestEndPhrases(t *testing.T) {
	for _, s := range []string{"Stop.", "stop listening", "OK, goodbye!", "That's all, thanks", "never mind"} {
		if !IsEndPhrase(s) {
			t.Errorf("%q should end the conversation", s)
		}
	}
	for _, s := range []string{"stop the billing fix session", "don't stop", "goodbye to the old parser and hello"} {
		if IsEndPhrase(s) {
			t.Errorf("%q should be sent", s)
		}
	}
}

func TestHeldSummary(t *testing.T) {
	got := HeldSummary([]Item{{Source: EventQuestion}, {Source: EventDone}, {Source: EventDone}})
	if got != "While we talked, a card has a question and 2 finished-cards updates." {
		t.Fatal(got)
	}
	if HeldSummary(nil) != "" {
		t.Fatal("nothing held says nothing")
	}
}

type fakeDuplex struct {
	r      *io.PipeReader
	closed chan struct{}
	once   sync.Once
}

func (d *fakeDuplex) Audio() io.Reader                           { return d.r }
func (d *fakeDuplex) Play(ctx context.Context, pcm []byte) error { return nil }
func (d *fakeDuplex) Close() error {
	d.once.Do(func() { close(d.closed); _ = d.r.Close() })
	return nil
}

type fixedText struct{ text string }

func (f fixedText) Name() string { return "fake" }
func (f fixedText) Transcribe(ctx context.Context, pcm []byte, lang string) (string, error) {
	return f.text, nil
}

func TestConversationSendsWhatWasSaidAndEndsOnStop(t *testing.T) {
	pr, pw := io.Pipe()
	d := &fakeDuplex{r: pr, closed: make(chan struct{})}
	text := "What needs me right now?"
	var mu sync.Mutex
	var sent []string
	var said []string
	var states []string
	c := &Conversation{
		Open:         func(ctx context.Context) (Duplex, error) { return d, nil },
		Transcribers: func() []Transcriber { mu.Lock(); defer mu.Unlock(); return []Transcriber{fixedText{text}} },
		Send: func(b Binding, s string) error {
			mu.Lock()
			sent = append(sent, b.CardID+"|"+s)
			mu.Unlock()
			return nil
		},
		Say: func(s string) { mu.Lock(); said = append(said, s); mu.Unlock() },
		OnState: func(s ConversationState) {
			mu.Lock()
			if len(states) == 0 || states[len(states)-1] != s.State {
				states = append(states, s.State)
			}
			mu.Unlock()
		},
	}
	if err := c.Start(Binding{WorkspaceID: "w1", Label: "the planner"}); err != nil {
		t.Fatal(err)
	}
	speak := func() {
		_, _ = pw.Write(frames(0.002, 20))
		_, _ = pw.Write(frames(0.2, 20))
		_, _ = pw.Write(frames(0.002, 60))
	}
	go speak()
	waitFor(t, "state", func() bool { mu.Lock(); defer mu.Unlock(); return len(sent) == 1 })
	if sent[0] != "|What needs me right now?" {
		t.Fatalf("sent %q", sent)
	}
	if c.State().State == "off" {
		t.Fatal("the conversation ended after one turn")
	}
	// A reply on the planner chat is claimed; a question elsewhere is held.
	if !c.Claims(Item{WorkspaceID: "w1", Source: EventPlannerReply}) {
		t.Fatal("the planner's reply is the conversation's")
	}
	if c.Claims(Item{WorkspaceID: "w1", CardID: "c9", Source: EventQuestion}) || !c.Hold(Item{Source: EventQuestion}) {
		t.Fatal("a question elsewhere is held")
	}
	mu.Lock()
	text = "Stop."
	mu.Unlock()
	go speak()
	waitFor(t, "state", func() bool { return c.State().State == "off" })
	<-d.closed
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 {
		t.Fatalf("\"stop\" was sent: %q", sent)
	}
	if len(said) != 1 || said[0] != "While we talked, a card has a question." {
		t.Fatalf("said %q", said)
	}
	if c.Hold(Item{}) {
		t.Fatal("nothing is held after the end")
	}
	_ = pw.Close()
}

func TestConversationEndsWhenIdle(t *testing.T) {
	pr, pw := io.Pipe()
	d := &fakeDuplex{r: pr, closed: make(chan struct{})}
	var said []string
	var mu sync.Mutex
	c := &Conversation{
		Open:         func(ctx context.Context) (Duplex, error) { return d, nil },
		Transcribers: func() []Transcriber { return nil },
		Send:         func(Binding, string) error { return nil },
		Say:          func(s string) { mu.Lock(); said = append(said, s); mu.Unlock() },
		Idle:         200 * time.Millisecond,
	}
	if err := c.Start(Binding{WorkspaceID: "w1"}); err != nil {
		t.Fatal(err)
	}
	go func() {
		for i := 0; i < 50; i++ {
			if _, err := pw.Write(frames(0.002, 3)); err != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	waitFor(t, "state", func() bool { return c.State().State == "off" })
	mu.Lock()
	defer mu.Unlock()
	if len(said) != 1 || said[0] != "Conversation ended." {
		t.Fatalf("said %q", said)
	}
}

// plainDuplex is a microphone without echo cancellation.
type plainDuplex struct{ fakeDuplex }

func (d *plainDuplex) EchoCancelled() bool { return false }

func TestWithoutEchoCancellationHadronsOwnVoiceDoesNotInterruptIt(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	d := &plainDuplex{fakeDuplex{r: pr, closed: make(chan struct{})}}
	p := newPlayer(true)
	s, stopSvc := start(t, Config{Engines: []Engine{&fakeEngine{name: "say"}}, Player: p})
	defer stopSvc()
	var mu sync.Mutex
	var sent []string
	c := &Conversation{
		Open:         func(ctx context.Context) (Duplex, error) { return d, nil },
		Speech:       s,
		Transcribers: func() []Transcriber { return []Transcriber{fixedText{"And the tests too."}} },
		Send:         func(b Binding, text string) error { mu.Lock(); sent = append(sent, text); mu.Unlock(); return nil },
		Say:          func(string) {},
	}
	if err := c.Start(Binding{WorkspaceID: "w1"}); err != nil {
		t.Fatal(err)
	}
	defer c.Stop("")
	if _, _, err := s.Enqueue(Item{Text: "Here is the reply.", Source: EventPlannerReply}); err != nil {
		t.Fatal(err)
	}
	<-p.started
	// Hadron's own voice, heard by the microphone, neither stops it nor is sent.
	speak := func() {
		_, _ = pw.Write(frames(0.002, 20))
		_, _ = pw.Write(frames(0.2, 30))
		_, _ = pw.Write(frames(0.002, 60))
	}
	// Past the barge-in guard, where an echo-cancelled microphone would stop Hadron.
	for range 30 {
		_, _ = pw.Write(frames(0.002, 1))
		time.Sleep(frameDur)
	}
	speak()
	time.Sleep(50 * time.Millisecond)
	if !s.State().Speaking {
		t.Fatal("the microphone interrupted Hadron without echo cancellation")
	}
	p.release <- struct{}{}
	waitFor(t, "the reply to end", func() bool { return !s.State().Speaking })
	// The microphone runs on through the half-duplex tail, as a real one does.
	for range int((halfDuplexTail + 150*time.Millisecond) / frameDur) {
		_, _ = pw.Write(frames(0.002, 1))
		time.Sleep(frameDur)
	}
	go speak()
	waitFor(t, "the user to be heard", func() bool { mu.Lock(); defer mu.Unlock(); return len(sent) == 1 })
}

func TestUnfinished(t *testing.T) {
	for _, s := range []string{"Check the billing fix and", "So, uh", "I want to...", "Open the pull request for the", "Can you check", "Billing.", "I mean", "Look at the tests, and then."} {
		if !Unfinished(s) {
			t.Errorf("%q sounds unfinished", s)
		}
	}
	for _, s := range []string{"Check the billing fix.", "What needs me right now?", "Yes.", "no", "Stop", "Open the pull request for review.", ""} {
		if Unfinished(s) {
			t.Errorf("%q sounds finished", s)
		}
	}
}

// scripted returns its texts in turn, then the last one again.
type scripted struct {
	mu    sync.Mutex
	texts []string
	calls int
}

func (s *scripted) Name() string { return "scripted" }
func (s *scripted) Transcribe(ctx context.Context, pcm []byte, lang string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := min(s.calls, len(s.texts)-1)
	s.calls++
	return s.texts[i], nil
}

func TestAPauseMidThoughtDoesNotEndTheTurn(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	d := &fakeDuplex{r: pr, closed: make(chan struct{})}
	stt := &scripted{texts: []string{"Check the billing fix and", "Check the billing fix and open the pull request."}}
	var mu sync.Mutex
	var sent, states []string
	c := &Conversation{
		Open:         func(ctx context.Context) (Duplex, error) { return d, nil },
		Transcribers: func() []Transcriber { return []Transcriber{stt} },
		Send:         func(b Binding, text string) error { mu.Lock(); sent = append(sent, text); mu.Unlock(); return nil },
		Say:          func(string) {},
		OnState: func(s ConversationState) {
			mu.Lock()
			if len(states) == 0 || states[len(states)-1] != s.State {
				states = append(states, s.State)
			}
			mu.Unlock()
		},
	}
	if err := c.Start(Binding{WorkspaceID: "w1"}); err != nil {
		t.Fatal(err)
	}
	defer c.Stop("")
	_, _ = pw.Write(frames(0.002, 20))
	_, _ = pw.Write(frames(0.2, 30))
	// A 1.5 s thinking pause after "and": longer than a finished turn waits, shorter than an
	// unfinished one. Written one frame at a time, so the probe's answer lands inside it.
	for range 50 {
		_, _ = pw.Write(frames(0.002, 1))
		time.Sleep(2 * time.Millisecond)
	}
	mu.Lock()
	early := len(sent)
	mu.Unlock()
	if early != 0 {
		t.Fatalf("half a sentence was sent: %q", sent)
	}
	_, _ = pw.Write(frames(0.2, 30))
	_, _ = pw.Write(frames(0.002, 60))
	waitFor(t, "the whole turn", func() bool { mu.Lock(); defer mu.Unlock(); return len(sent) == 1 })
	mu.Lock()
	defer mu.Unlock()
	if sent[0] != "Check the billing fix and open the pull request." {
		t.Fatalf("sent %q", sent)
	}
	if !slices.Contains(states, "ending") {
		t.Fatalf("the orb never showed the grace window: %q", states)
	}
}

func TestAFinishedTurnIsSentAfterOnePointTwoSeconds(t *testing.T) {
	var e Endpointer
	e.Push(frames(0.002, 1), 0.002, false)
	for i := 0; i < speechStart+5; i++ {
		e.Push(frames(0.2, 1), 0.2, false)
	}
	var got []byte
	n := 0
	for got == nil && n < 200 {
		got, _ = e.Push(frames(0.002, 1), 0.002, false)
		n++
	}
	if time.Duration(n)*frameDur != 1200*time.Millisecond {
		t.Fatalf("ended after %v of quiet", time.Duration(n)*frameDur)
	}
}

// playDuplex records what is played on it.
type playDuplex struct {
	fakeDuplex
	mu     sync.Mutex
	played [][]byte
}

func (d *playDuplex) Play(ctx context.Context, pcm []byte) error {
	d.mu.Lock()
	d.played = append(d.played, pcm)
	d.mu.Unlock()
	return nil
}

func (d *playDuplex) plays() [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([][]byte(nil), d.played...)
}

func TestASentTurnTicksAndASlowReplyGetsOneHoldingLine(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	d := &playDuplex{fakeDuplex: fakeDuplex{r: pr, closed: make(chan struct{})}}
	hold := []byte("one-moment-pcm")
	var mu sync.Mutex
	var rendered []string
	woke := 0
	c := &Conversation{
		Open:         func(ctx context.Context) (Duplex, error) { return d, nil },
		Transcribers: func() []Transcriber { return []Transcriber{fixedText{"What needs me right now?"}} },
		Send:         func(Binding, string) error { return nil },
		Say:          func(string) {},
		Render: func(ctx context.Context, text string) ([]byte, error) {
			mu.Lock()
			rendered = append(rendered, text)
			mu.Unlock()
			return hold, nil
		},
		Wake:      func() { mu.Lock(); woke++; mu.Unlock() },
		HoldAfter: 300 * time.Millisecond,
	}
	if err := c.Start(Binding{WorkspaceID: "w1"}); err != nil {
		t.Fatal(err)
	}
	defer c.Stop("")
	waitFor(t, "the waiting lines to be rendered", func() bool { mu.Lock(); defer mu.Unlock(); return len(rendered) == len(holdLines) })
	_, _ = pw.Write(frames(0.002, 20))
	_, _ = pw.Write(frames(0.2, 20))
	_, _ = pw.Write(frames(0.002, 60))
	waitFor(t, "the tick", func() bool { p := d.plays(); return len(p) == 1 && len(p[0]) == len(tickPCM) })
	mu.Lock()
	if woke != 1 {
		t.Fatal("the voice is woken when a turn is sent")
	}
	mu.Unlock()
	// No reply yet: the microphone keeps running, and after HoldAfter one line is said, once.
	for range 40 {
		_, _ = pw.Write(frames(0.002, 1))
		time.Sleep(frameDur)
	}
	p := d.plays()
	if len(p) != 2 || string(p[1]) != string(hold) {
		t.Fatalf("played %d sounds", len(p))
	}
}

func TestAQuickReplyGetsNoHoldingLine(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	d := &playDuplex{fakeDuplex: fakeDuplex{r: pr, closed: make(chan struct{})}}
	c := &Conversation{
		Open:         func(ctx context.Context) (Duplex, error) { return d, nil },
		Transcribers: func() []Transcriber { return []Transcriber{fixedText{"Is it done?"}} },
		Send:         func(Binding, string) error { return nil },
		Say:          func(string) {},
		Render:       func(ctx context.Context, text string) ([]byte, error) { return []byte("hold"), nil },
		HoldAfter:    300 * time.Millisecond,
	}
	if err := c.Start(Binding{WorkspaceID: "w1"}); err != nil {
		t.Fatal(err)
	}
	defer c.Stop("")
	_, _ = pw.Write(frames(0.002, 20))
	_, _ = pw.Write(frames(0.2, 20))
	_, _ = pw.Write(frames(0.002, 60))
	waitFor(t, "the tick", func() bool { return len(d.plays()) == 1 })
	// The planner answers at once.
	if !c.Claims(Item{WorkspaceID: "w1", Source: EventPlannerReply}) {
		t.Fatal("the reply is the conversation's")
	}
	for range 30 {
		_, _ = pw.Write(frames(0.002, 1))
		time.Sleep(frameDur)
	}
	if n := len(d.plays()); n != 1 {
		t.Fatalf("a quick reply got a holding line: %d sounds", n)
	}
}

func TestHeadphonesLetTheUserTalkOverHadronWithoutEchoCancellation(t *testing.T) {
	if !echoCancelled(Worn(&plainDuplex{})) {
		t.Fatal("a worn speaker cannot be heard by the microphone")
	}
	if echoCancelled(&plainDuplex{}) {
		t.Fatal("speakers without echo cancellation take turns")
	}
}

func TestOnSpeakersTheUserCanStillTalkOverHadron(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	d := &plainDuplex{fakeDuplex{r: pr, closed: make(chan struct{})}}
	p := newPlayer(true)
	s, stopSvc := start(t, Config{Engines: []Engine{&fakeEngine{name: "say"}}, Player: p})
	defer stopSvc()
	var mu sync.Mutex
	var sent []string
	c := &Conversation{
		Open:         func(ctx context.Context) (Duplex, error) { return d, nil },
		Speech:       s,
		Transcribers: func() []Transcriber { return []Transcriber{fixedText{"Wait, stop there."}} },
		Send:         func(b Binding, text string) error { mu.Lock(); sent = append(sent, text); mu.Unlock(); return nil },
		Say:          func(string) {},
	}
	if err := c.Start(Binding{WorkspaceID: "w1"}); err != nil {
		t.Fatal(err)
	}
	defer c.Stop("")
	if _, _, err := s.Enqueue(Item{Text: "Here is a long reply.", Source: EventPlannerReply}); err != nil {
		t.Fatal(err)
	}
	<-p.started
	feed := func(amp float64, n int) {
		for range n {
			_, _ = pw.Write(frames(amp, 1))
			time.Sleep(frameDur)
		}
	}
	// Hadron plays at level 0.5 and is heard at 0.05 in the microphone: the guard, then learning.
	c.notePlayLevel(0.5)
	feed(0.05, 60)
	// Its own echo, a little louder for a while, does not interrupt it.
	feed(0.07, 15)
	if !s.State().Speaking {
		t.Fatal("Hadron's own echo interrupted it")
	}
	// The user talks clearly louder: Hadron stops, and what the user said is heard and sent.
	feed(0.3, 25)
	waitFor(t, "barge-in", func() bool { return !s.State().Speaking })
	c.notePlayLevel(0)
	feed(0.002, 60)
	waitFor(t, "the user's words", func() bool { mu.Lock(); defer mu.Unlock(); return len(sent) == 1 })
}

// A microphone that gives pure silence while Hadron listens is told on the orb, and the note
// goes away once sound arrives.
func TestPureSilenceSaysNoSoundFromTheMicrophone(t *testing.T) {
	pr, pw := io.Pipe()
	d := &fakeDuplex{r: pr, closed: make(chan struct{})}
	c := &Conversation{
		Open:         func(ctx context.Context) (Duplex, error) { return d, nil },
		Transcribers: func() []Transcriber { return nil },
		Send:         func(Binding, string) error { return nil },
		SilentAfter:  150 * time.Millisecond,
	}
	if err := c.Start(Binding{WorkspaceID: "w1", Label: "the planner"}); err != nil {
		t.Fatal(err)
	}
	defer c.Stop("")
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = pw.Write(frames(0, 5))
				time.Sleep(10 * time.Millisecond)
			}
		}
	}()
	waitFor(t, "the no-sound note", func() bool { return c.State().Note == NoSoundNote })
	close(stop)
	_, _ = pw.Write(frames(0.001, 5))
	waitFor(t, "the note to clear", func() bool { return c.State().Note == "" })
}

// The microphone check tells a working microphone from one that gives pure silence.
func TestMeterMicTellsSoundFromSilence(t *testing.T) {
	run := func(amp float64) MicLevel {
		var last MicLevel
		r := bytes.NewReader(frames(amp, 20))
		MeterMic(context.Background(), r, func(l MicLevel) { last = l })
		return last
	}
	if l := run(0); !l.Done || l.Sound || l.Peak != 0 {
		t.Fatalf("silence = %+v; want done, no sound", l)
	}
	if l := run(0.05); !l.Done || !l.Sound || l.Peak < 0.3 {
		t.Fatalf("a voice = %+v; want sound with a peak", l)
	}
}
