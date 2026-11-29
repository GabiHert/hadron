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

func TestVoiceSettingsActions(t *testing.T) {
	h, _ := voiceHarness(t)
	var got VoiceSettingsOut
	h.do("voice_settings_get", nil, &got)
	if got.Settings.Enabled || got.Settings.ReplyMode != voice.ReplyAlways || len(got.Events) != len(voice.Events) {
		t.Fatalf("defaults = %+v", got)
	}
	h.do("voice_settings_set", m{"enabled": true, "events": m{"done": false}, "voices": m{"kokoro": "am_michael"}, "reply_mode": "unfocused",
		"workspaces": m{h.ws.ID: m{"voice": "on", "voices": m{"kokoro": "af_heart"}}}, "speed": 1.25}, &got)
	s := got.Settings
	if !s.Enabled || s.Events["done"] || !s.Events["question"] || s.Voices["kokoro"] != "am_michael" || s.ReplyMode != "unfocused" || s.Speed != 1.25 {
		t.Fatalf("set = %+v", s)
	}
	if s.Workspaces[h.ws.ID].Voices["kokoro"] != "af_heart" {
		t.Fatal("workspace override not stored")
	}
	h.do("voice_settings_set", m{"mute": "1h"}, &got)
	if !got.Settings.MutedUntil.After(time.Now().Add(50 * time.Minute)) {
		t.Fatal("mute 1h")
	}
	var after VoiceSettingsOut
	h.do("voice_settings_set", m{"mute": "off", "workspaces": m{h.ws.ID: nil}}, &after)
	if !after.Settings.MutedUntil.IsZero() || len(after.Settings.Workspaces) != 0 {
		t.Fatalf("unmute and remove override: %+v", after.Settings)
	}
	h.fails("voice_settings_set", m{"kokoro_url": "http://198.51.100.4:8880"}, "not on this Mac")
	h.fails("voice_settings_set", m{"engines": []string{"siri"}}, "must be one of")
	h.fails("voice_settings_set", m{"reply_mode": "loud"}, "must be one of")
	h.fails("voice_settings_set", m{"mute": "forever"}, "must be off, 1h or tomorrow")
	h.fails("voice_settings_set", m{"speed": 5}, "between 0.5 and 2")
	h.fails("voice_settings_set", m{"workspaces": m{"nope": m{"voice": "on"}}}, "no workspace")
	if err := h.as(h.session(h.card), "voice_settings_set", m{"enabled": false}, nil); err == nil || !strings.Contains(err.Error(), "card session cannot") {
		t.Fatalf("a session must not change voice settings: %v", err)
	}
}

func TestVoiceSpeakAction(t *testing.T) {
	h, l := voiceHarness(t)
	var out VoiceSpeakOut
	h.do("voice_speak", m{"text": "Hello there."}, &out)
	if out.Queued || out.Reason != "voice is off" {
		t.Fatalf("voice off: %+v", out)
	}
	h.do("voice_settings_set", m{"enabled": true}, nil)
	if err := h.as(h.session(h.card), "voice_speak", m{"text": "Tests pass."}, &out); err != nil || !out.Queued {
		t.Fatalf("session speak: %+v %v", out, err)
	}
	saidEventually(t, l, "Tests pass.")
	h.fails("voice_speak", m{"text": "x", "priority": "high"}, "low or normal")
	h.fails("voice_speak", m{}, "give text")
	h.do("voice_settings_set", m{"events": m{"speak": false}}, nil)
	h.do("voice_speak", m{"text": "Silent."}, &out)
	if out.Queued || !strings.Contains(out.Reason, "speak is off") {
		t.Fatalf("speak switched off: %+v", out)
	}
	// A press on a bubble reads that message even in on-press mode with speak off.
	h.do("voice_settings_set", m{"reply_mode": "on_press"}, nil)
	var msg struct{ ID string }
	if err := h.as(h.plannerActor(), "chat_post", m{"channel": "planner", "text": "Reply to read later."}, &msg); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if slices.Contains(l.all(), "Reply to read later.") {
		t.Fatal("on-press mode must not read the reply by itself")
	}
	h.do("voice_speak", m{"message_id": msg.ID}, &out)
	if !out.Queued {
		t.Fatalf("bubble press: %+v", out)
	}
	saidEventually(t, l, "Reply to read later.")
	h.fails("voice_speak", m{"message_id": "nope"}, "no message")
}

func TestVoiceStatusStopHistoryTest(t *testing.T) {
	h, l := voiceHarness(t)
	h.do("voice_settings_set", m{"kokoro_url": "http://127.0.0.1:9"}, nil)
	var st VoiceStatusOut
	h.do("voice_status", nil, &st)
	if st.Speaking || len(st.Engines) != 2 || st.Waiting == nil {
		t.Fatalf("status = %+v", st)
	}
	for _, e := range st.Engines {
		if e.Name == "kokoro" && e.Available {
			t.Fatal("nothing listens on port 9")
		}
		if e.Name == "say" && !e.Available {
			t.Fatal("say is always there")
		}
	}
	var out VoiceSpeakOut
	h.do("voice_test", m{"engine": "say"}, &out)
	if !out.Queued {
		t.Fatalf("test: %+v", out)
	}
	saidEventually(t, l, "Hi, I'm Aria.")
	var hist []voice.Spoken
	deadline := time.Now().Add(2 * time.Second)
	for len(hist) == 0 && time.Now().Before(deadline) {
		h.do("voice_history", m{"limit": 5}, &hist)
	}
	if len(hist) == 0 || hist[0].Source != "test" {
		t.Fatalf("history = %+v", hist)
	}
	var stop struct{ Stopped bool }
	h.do("voice_stop", nil, &stop)
	h.fails("voice_test", m{"engine": "siri"}, "must be one of")
}

func TestVoiceModelActions(t *testing.T) {
	h, _ := voiceHarness(t)
	var st DictationStatus
	h.fails("voice_model_install", nil, "not available here")
	h.do("voice_model_status", nil, &st)
	if st.Model.Installed {
		t.Fatal("no models in a test")
	}
	h.do("voice_settings_set", m{"stt_url": "http://127.0.0.1:2022/v1/audio/transcriptions", "stt_model": "/models/ggml-small.en.bin"}, nil)
	h.do("voice_model_status", nil, &st)
	if st.SttURL == "" || st.Model.Custom != "/models/ggml-small.en.bin" {
		t.Fatalf("status = %+v", st)
	}
	h.fails("voice_settings_set", m{"stt_url": "http://203.0.113.9:2022/x"}, "not on this Mac")
	h.fails("voice_settings_set", m{"stt_model": "models/x.bin"}, "absolute path")
	if err := h.as(h.session(h.card), "voice_model_install", nil, nil); err == nil || !strings.Contains(err.Error(), "card session cannot") {
		t.Fatalf("a session must not install models: %v", err)
	}
}

func TestVoiceTestWaitsForTheOutcome(t *testing.T) {
	h, _ := voiceHarness(t)
	var out VoiceSpeakOut
	h.do("voice_test", m{"wait": true}, &out)
	if out.Outcome != "spoken" || out.Engine != "say" {
		t.Fatalf("an idle test must play, not stop itself: %+v", out)
	}
}

func TestVoiceVoicesAreFriendly(t *testing.T) {
	h, l := voiceHarness(t)
	var out VoiceVoicesOut
	h.do("voice_voices", nil, &out)
	if out.Chosen != "aria" || len(out.Voices) < 3 || out.Voices[len(out.Voices)-1].ID != "mac" || !out.Voices[len(out.Voices)-1].Ready {
		t.Fatalf("voices = %+v", out)
	}
	h.do("voice_settings_set", m{"voice": "theo"}, nil)
	h.fails("voice_settings_set", m{"voice": "siri"}, "must be one of")
	var sp VoiceSpeakOut
	h.do("voice_test", m{"voice": "mac", "wait": true}, &sp)
	if sp.Outcome != "spoken" {
		t.Fatalf("mac sample: %+v", sp)
	}
	saidEventually(t, l, "Hi, this is your Mac's voice.")
}

func TestVoiceDevicesAndTheirSettings(t *testing.T) {
	deps, rec := testDeps(t)
	deps.VoiceDevices = func(context.Context) (voice.DeviceList, error) {
		return voice.DeviceList{
			Inputs:  []voice.AudioDevice{{UID: "BuiltInMic", Name: "Built-in Microphone", Transport: "builtin", Default: true}},
			Outputs: []voice.AudioDevice{{UID: "BuiltInSpeaker", Name: "Built-in Speakers", Default: true}, {UID: "bt-1", Name: "Beta Buds", Transport: "bluetooth", Headphones: true}},
		}, nil
	}
	r := NewRegistry(deps)
	RegisterAll(r)
	h := &harness{t: t, reg: r, rec: rec}
	var got VoiceDevicesOut
	h.do("voice_devices", nil, &got)
	if len(got.Inputs) != 1 || len(got.Outputs) != 2 || got.Input != "" || got.Output != "" {
		t.Fatalf("devices = %+v", got)
	}
	var s VoiceSettingsOut
	h.do("voice_settings_set", m{"input_device": "usb-gone", "output_device": "bt-1"}, &s)
	if s.Settings.InputDevice != "usb-gone" || s.Settings.OutputDevice != "bt-1" {
		t.Fatalf("settings = %+v", s.Settings)
	}
	h.do("voice_devices", nil, &got)
	if got.Output != "bt-1" || got.OutputMissing || !got.InputMissing {
		t.Fatalf("a chosen device that is not connected is marked missing: %+v", got)
	}
	var cleared VoiceSettingsOut
	h.do("voice_settings_set", m{"input_device": "", "output_device": ""}, &cleared)
	if cleared.Settings.InputDevice != "" || cleared.Settings.OutputDevice != "" {
		t.Fatalf("empty goes back to the system default: %+v", cleared.Settings)
	}
}
