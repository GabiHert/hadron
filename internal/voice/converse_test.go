package voice

import (
	"context"
	"encoding/binary"
	"io"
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
	text := "what needs me right now"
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
		_, _ = pw.Write(frames(0.002, 40))
	}
	go speak()
	waitFor(t, "state", func() bool { mu.Lock(); defer mu.Unlock(); return len(sent) == 1 })
	if sent[0] != "|what needs me right now" {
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
	text = "stop"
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

func TestWithoutEchoCancellationHadronIsNotInterrupted(t *testing.T) {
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
		Transcribers: func() []Transcriber { return []Transcriber{fixedText{"and the tests"}} },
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
		_, _ = pw.Write(frames(0.002, 40))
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
