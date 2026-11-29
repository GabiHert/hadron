package voice

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// stubAssistant answers status turns, forwards "forward" turns and never answers "slow" turns.
type stubAssistant struct {
	mu     sync.Mutex
	asked  []string
	closed bool
}

func (h *stubAssistant) Ask(ctx context.Context, said string) (AssistantReply, error) {
	h.mu.Lock()
	h.asked = append(h.asked, said)
	h.mu.Unlock()
	switch {
	case strings.Contains(strings.ToLower(said), "blocked"):
		return AssistantReply{Text: "Nothing is blocked."}, nil
	case strings.Contains(strings.ToLower(said), "slow"):
		<-ctx.Done()
		return AssistantReply{}, ctx.Err()
	}
	return AssistantReply{Forward: true}, nil
}

func (h *stubAssistant) Close() { h.mu.Lock(); h.closed = true; h.mu.Unlock() }

func TestNeedsPlanner(t *testing.T) {
	for text, want := range map[string]bool{
		"Yes, merge it.":                  true,
		"the first one":                   true,
		"Approve Q-12":                    true,
		"Build the voice helper":          true,
		"what's blocked":                  false,
		"how is the orb card going?":      false,
		"thanks":                          false,
		"Do you know what's running now?": false,
	} {
		if got := NeedsPlanner(text); got != want {
			t.Errorf("NeedsPlanner(%q) = %v, want %v", text, got, want)
		}
	}
}

// Each turn goes one of three ways: the helper answers it aloud; the helper hands it on, or
// takes too long, and the planner gets the user's exact words; or it asks for action and goes
// straight to the planner without the helper.
func TestTheHelperAnswersOrThePlannerGetsTheUsersOwnWords(t *testing.T) {
	pr, pw := io.Pipe()
	d := &fakeDuplex{r: pr, closed: make(chan struct{})}
	h := &stubAssistant{}
	var mu sync.Mutex
	text := ""
	var sent, said []string
	c := &Conversation{
		Open:          func(ctx context.Context) (Duplex, error) { return d, nil },
		Transcribers:  func() []Transcriber { mu.Lock(); defer mu.Unlock(); return []Transcriber{fixedText{text}} },
		Send:          func(b Binding, s string) error { mu.Lock(); sent = append(sent, s); mu.Unlock(); return nil },
		Say:           func(s string) { mu.Lock(); said = append(said, s); mu.Unlock() },
		Helper:        func(Binding) Assistant { return h },
		HelperTimeout: 150 * time.Millisecond,
	}
	if err := c.Start(Binding{WorkspaceID: "w1"}); err != nil {
		t.Fatal(err)
	}
	turn := func(s string) {
		mu.Lock()
		text = s
		mu.Unlock()
		_, _ = pw.Write(frames(0.002, 20))
		_, _ = pw.Write(frames(0.2, 20))
		// Enough quiet for a turn that sounds unfinished (no full stop) to end too.
		_, _ = pw.Write(frames(0.002, 100))
	}
	count := func(xs *[]string) func() int {
		return func() int { mu.Lock(); defer mu.Unlock(); return len(*xs) }
	}
	sentN, saidN := count(&sent), count(&said)

	turn("What's blocked?")
	waitFor(t, "the helper's answer", func() bool { return saidN() == 1 })
	if said[0] != "Nothing is blocked." || sentN() != 0 {
		t.Fatalf("said %q, sent %q; want the helper's answer and nothing to the planner", said, sent)
	}

	turn("Tell me about the weather on the board.")
	waitFor(t, "a forward", func() bool { return sentN() == 1 })
	if sent[0] != "Tell me about the weather on the board." {
		t.Fatalf("forwarded %q, want the user's exact words", sent[0])
	}

	turn("A slow one.")
	waitFor(t, "the timeout", func() bool { return sentN() == 2 })
	if sent[1] != "A slow one." {
		t.Fatalf("after the timeout the planner got %q", sent[1])
	}

	h.mu.Lock()
	before := len(h.asked)
	h.mu.Unlock()
	turn("Yes, approve it.")
	waitFor(t, "the decision", func() bool { return sentN() == 3 })
	h.mu.Lock()
	after := len(h.asked)
	h.mu.Unlock()
	if sent[2] != "Yes, approve it." || after != before {
		t.Fatalf("decision sent %q; helper asked %d more times, want 0", sent[2], after-before)
	}

	c.Stop("")
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closed {
		t.Fatal("the helper outlived the conversation")
	}
	_ = pw.Close()
}

// Switching from the planner to a card keeps what was said (the helper of the new conversation
// can read it), and the orb says who it now talks to; another workspace starts afresh.
func TestASwitchKeepsTheSpokenLogAndSaysWhoItTalksTo(t *testing.T) {
	var mu sync.Mutex
	var pw *io.PipeWriter
	c := &Conversation{
		Open: func(ctx context.Context) (Duplex, error) {
			pr, w := io.Pipe()
			mu.Lock()
			pw = w
			mu.Unlock()
			return &fakeDuplex{r: pr, closed: make(chan struct{})}, nil
		},
		Transcribers:  func() []Transcriber { return []Transcriber{fixedText{"What's blocked?"}} },
		Send:          func(Binding, string) error { return nil },
		Say:           func(string) {},
		Helper:        func(Binding) Assistant { return &stubAssistant{} },
		HelperTimeout: 150 * time.Millisecond,
	}
	planner := Binding{WorkspaceID: "w1", Label: "the planner"}
	card := Binding{WorkspaceID: "w1", CardID: "c1", Label: "billing-fix"}
	if err := c.Start(planner); err != nil {
		t.Fatal(err)
	}
	if n := c.State().Note; n != "" {
		t.Fatalf("a first start notes %q, want nothing", n)
	}
	mu.Lock()
	w := pw
	mu.Unlock()
	_, _ = w.Write(frames(0.002, 20))
	_, _ = w.Write(frames(0.2, 20))
	_, _ = w.Write(frames(0.002, 100))
	waitFor(t, "the helper's answer in the log", func() bool {
		s := c.Spoken()
		return len(s) == 1 && s[0].Answer == "Nothing is blocked."
	})

	if err := c.Start(card); err != nil {
		t.Fatal(err)
	}
	if n := c.State().Note; n != "Now talking to billing-fix" {
		t.Fatalf("after the switch the orb notes %q", n)
	}
	if s := c.Spoken(); len(s) != 1 || s[0].To != planner || s[0].Said != "What's blocked?" {
		t.Fatalf("the log after the switch = %+v, want the planner turn kept", s)
	}

	if err := c.Start(Binding{WorkspaceID: "w2", Label: "the planner"}); err != nil {
		t.Fatal(err)
	}
	if s := c.Spoken(); len(s) != 0 {
		t.Fatalf("another workspace kept %+v", s)
	}
	c.Stop("")
}
