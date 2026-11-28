package actions

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/chat"
	"github.com/GabiHert/hadron/internal/notifications"
	"github.com/GabiHert/hadron/internal/voice"
)

// sayLog is a voice engine that writes a silent WAV and records what it was asked to say.
type sayLog struct {
	mu   sync.Mutex
	said []string
}

func (l *sayLog) Name() string { return "say" }
func (l *sayLog) Synthesize(_ context.Context, text string, _ voice.SpeakOptions, out string) error {
	l.mu.Lock()
	l.said = append(l.said, text)
	l.mu.Unlock()
	// 44-byte header, 16 kHz mono 16-bit, two samples.
	b := []byte("RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00\x00\x00\x00\x00")
	return os.WriteFile(out, b, 0o600)
}

func (l *sayLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.said)
}

type quietPlayer struct{}

func (quietPlayer) Play(context.Context, string, float64) error { return nil }

// voiceHarness is a chat harness with voice: the engine records, the player is silent.
func voiceHarness(t *testing.T) (*chatHarness, *sayLog) {
	t.Helper()
	deps, rec := testDeps(t)
	fp := &fakePlanner{running: true}
	deps.Chat = chat.New(fp, deps.Store)
	deps.Notifications = &notifications.Service{Post: func(notifications.Note) error { return nil },
		Settings: func() notifications.Settings { return NotificationSettings(deps.Store) },
		Status:   func() notifications.Status { return notifications.Status{Permission: notifications.PermDenied} }}
	log := &sayLog{}
	svc := voice.New(voice.Config{Engines: []voice.Engine{log}, Player: quietPlayer{}, Dir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	go svc.Run(ctx)
	t.Cleanup(func() { svc.Close(); cancel() })
	deps.Voice = svc
	var r *Registry
	deps.VoiceDone = NewDoneBatch(func() Deps { return r.Deps() })
	deps.VoiceDone.Wait = 20 * time.Millisecond
	r = NewRegistry(deps)
	RegisterAll(r)
	h := &chatHarness{harness: &harness{t: t, reg: r, rec: rec}, planner: fp, chat: deps.Chat}
	h.ws = h.workspace("Acme")
	h.do("card_create", m{"workspace_id": h.ws.ID, "nick": "billing-fix", "key": "ACME-508", "start": false}, &h.card)
	return h, log
}

func setVoice(t *testing.T, h *chatHarness, change func(*voice.Settings)) {
	t.Helper()
	s := VoiceSettings(h.reg.Deps().Store)
	change(&s)
	b, _ := json.Marshal(s)
	if err := h.reg.Deps().Store.Settings.Set(SettingVoice, b); err != nil {
		t.Fatal(err)
	}
}

func saidEventually(t *testing.T, l *sayLog, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, s := range l.all() {
			if strings.Contains(s, want) {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never said %q; said %q", want, l.all())
}

func TestVoiceIsSilentUntilEnabled(t *testing.T) {
	h, l := voiceHarness(t)
	if err := h.as(h.session(h.card), "question_ask", m{"kind": "decision", "text": "Merge now?"}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if got := l.all(); len(got) != 0 {
		t.Fatalf("voice is off by default, yet said %q", got)
	}
}

func TestVoiceSpeaksQuestionsGatesRepliesAndReports(t *testing.T) {
	h, l := voiceHarness(t)
	setVoice(t, h, func(s *voice.Settings) { s.Enabled = true })
	if err := h.as(h.session(h.card), "question_ask", m{"kind": "decision", "text": "Merge now or wait?"}, nil); err != nil {
		t.Fatal(err)
	}
	saidEventually(t, l, "billing-fix asks: Merge now or wait?")
	if err := h.as(h.session(h.card), "gate_set", m{"kind": "merge", "summary": "PR 12 is green"}, nil); err != nil {
		t.Fatal(err)
	}
	saidEventually(t, l, "billing-fix waits for your go to merge: PR 12 is green")
	if err := h.as(h.plannerActor(), "chat_post", m{"channel": "planner", "text": "## Done\n\nThe **build** passed."}, nil); err != nil {
		t.Fatal(err)
	}
	saidEventually(t, l, "The build passed.")
	if err := h.as(h.session(h.card), "card_report", m{"kind": "blocked", "text": "needs the API key"}, nil); err != nil {
		t.Fatal(err)
	}
	saidEventually(t, l, "billing-fix is blocked: needs the API key")
	if err := h.as(h.session(h.card), "card_report", m{"kind": "progress", "text": "halfway"}, nil); err != nil {
		t.Fatal(err)
	}
	var other struct{ ID string }
	h.do("card_create", m{"workspace_id": h.ws.ID, "nick": "docs-pass", "start": false}, &other)
	h.as(h.session(h.card), "card_report", m{"kind": "done", "text": "PR is up"}, nil)
	otherCard, _ := h.reg.Deps().Store.Cards.Get(other.ID)
	h.as(h.session(otherCard), "card_report", m{"kind": "done", "text": "ok"}, nil)
	saidEventually(t, l, "Two cards are done: billing-fix and docs-pass.")
	for _, s := range l.all() {
		if strings.Contains(s, "halfway") {
			t.Fatal("progress reports are not spoken")
		}
	}
}

func TestVoiceRepliesFollowTheMode(t *testing.T) {
	h, l := voiceHarness(t)
	setVoice(t, h, func(s *voice.Settings) { s.Enabled = true; s.ReplyMode = voice.ReplyUnfocused })
	h.do("ui_presence", m{"focused": true, "workspace_id": h.ws.ID}, nil)
	h.as(h.plannerActor(), "chat_post", m{"channel": "planner", "text": "First reply."}, nil)
	h.do("ui_presence", m{"focused": false, "workspace_id": h.ws.ID}, nil)
	h.as(h.plannerActor(), "chat_post", m{"channel": "planner", "text": "Second reply."}, nil)
	saidEventually(t, l, "Second reply.")
	if slices.Contains(l.all(), "First reply.") {
		t.Fatal("a reply while focused is silent in unfocused mode")
	}
	setVoice(t, h, func(s *voice.Settings) {
		s.ReplyMode = voice.ReplyAlways
		s.Workspaces[h.ws.ID] = voice.WorkspaceSettings{Voice: voice.WorkspaceOff}
	})
	h.as(h.plannerActor(), "chat_post", m{"channel": "planner", "text": "Third reply."}, nil)
	time.Sleep(50 * time.Millisecond)
	if slices.Contains(l.all(), "Third reply.") {
		t.Fatal("a workspace set off is silent")
	}
}

func TestVoicePrefixesOtherWorkspaces(t *testing.T) {
	h, l := voiceHarness(t)
	setVoice(t, h, func(s *voice.Settings) { s.Enabled = true })
	beta := h.workspace("Beta")
	h.do("workspace_switch", m{"workspace_id": beta.ID}, nil)
	h.as(h.session(h.card), "card_report", m{"kind": "blocked", "text": "stuck"}, nil)
	saidEventually(t, l, "Acme: billing-fix is blocked: stuck")
}

func TestAnsweredQuestionIsNotSpokenLate(t *testing.T) {
	deps, _ := testDeps(t)
	q := voice.Item{Text: "x asks: y", Stale: func() bool { return true }}
	svc := voice.New(voice.Config{Engines: []voice.Engine{&sayLog{}}, Player: quietPlayer{}, Dir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx)
	defer svc.Close()
	deps.Voice = svc
	svc.Enqueue(q)
	deadline := time.Now().Add(2 * time.Second)
	for len(svc.History(0)) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if h := svc.History(0); len(h) != 1 || h[0].Outcome != "dropped" {
		t.Fatalf("history = %+v", h)
	}
}
