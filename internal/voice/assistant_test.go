package voice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeClaudeStream stands in for claude -p in stream-json mode: it reads user messages and
// answers each with a result line. "status" gets an answer, "slow" answers after a while, and
// anything else is FORWARD.
func fakeClaudeStream() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var m struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		_ = json.Unmarshal(sc.Bytes(), &m)
		said := m.Message.Content
		reply := ForwardWord
		switch {
		case strings.Contains(said, "slow"):
			time.Sleep(400 * time.Millisecond)
			reply = "late answer to " + said
		case strings.Contains(said, "status"):
			reply = "Two cards are working."
		}
		fmt.Println(`{"type":"assistant","message":{"content":[]}}`)
		b, _ := json.Marshal(map[string]any{"type": "result", "result": reply, "is_error": false})
		fmt.Println(string(b))
	}
}

func TestMain(m *testing.M) {
	if os.Getenv("HADRON_FAKE_CLAUDE_STREAM") == "1" {
		fakeClaudeStream()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeAssistant(t *testing.T) *ClaudeAssistant {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := &ClaudeAssistant{Command: exe, Env: append(os.Environ(), "HADRON_FAKE_CLAUDE_STREAM=1")}
	t.Cleanup(a.Close)
	return a
}

func TestParseAssistantReply(t *testing.T) {
	for in, want := range map[string]AssistantReply{
		"FORWARD":                   {Forward: true},
		" forward. ":                {Forward: true},
		"**FORWARD**":               {Forward: true},
		"":                          {Forward: true},
		"Two cards are working.":    {Text: "Two cards are working."},
		"Forwarding is not my job.": {Text: "Forwarding is not my job."},
	} {
		if got := ParseAssistantReply(in); got != want {
			t.Errorf("ParseAssistantReply(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestTheAssistantAnswersOrForwardsTurnByTurn(t *testing.T) {
	a := fakeAssistant(t)
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	r, err := a.Ask(ctx, "what's the status?")
	if err != nil || r.Forward || r.Text != "Two cards are working." {
		t.Fatalf("status turn = %+v, %v", r, err)
	}
	r, err = a.Ask(ctx, "approve the merge")
	if err != nil || !r.Forward {
		t.Fatalf("decision turn = %+v, %v; want forward", r, err)
	}
}

// A turn that gives up waiting does not get its late reply delivered to the next turn.
func TestALateReplyIsNotGivenToTheNextTurn(t *testing.T) {
	a := fakeAssistant(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err := a.Ask(ctx, "slow one")
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow turn err = %v, want a timeout", err)
	}
	r, err := a.Ask(context.Background(), "status now")
	if err != nil || r.Text != "Two cards are working." {
		t.Fatalf("next turn = %+v, %v; want its own answer, not the late one", r, err)
	}
}

func TestCloseStopsTheProcessAndAskStartsAgain(t *testing.T) {
	a := fakeAssistant(t)
	if _, err := a.Ask(context.Background(), "status"); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	pid := a.cmd.Process.Pid
	a.mu.Unlock()
	a.Close()
	if p, _ := os.FindProcess(pid); p != nil {
		if err := p.Signal(syscall.Signal(0)); err == nil {
			t.Fatalf("pid %d still runs after Close", pid)
		}
	}
	if r, err := a.Ask(context.Background(), "status"); err != nil || r.Text == "" {
		t.Fatalf("Ask after Close = %+v, %v", r, err)
	}
}
