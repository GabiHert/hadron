package voice

import (
	"sync"
	"testing"
	"time"
)

func at(h, m int) time.Time { return time.Date(2026, 11, 28, h, m, 0, 0, time.Local) }

func TestDefaultsAreOffAndValid(t *testing.T) {
	d := Defaults()
	if d.Enabled {
		t.Fatal("voice must start off")
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	if ok, why := d.Decide(Event{Kind: EventDone}, at(12, 0)); ok || why != "voice is off" {
		t.Fatalf("Decide = %v %q", ok, why)
	}
}

func TestNormalize(t *testing.T) {
	s := Settings{Enabled: true, Speed: 9, Volume: -1, Events: map[string]bool{"done": false, "bogus": true}, ReplyMode: "loud",
		Workspaces: map[string]WorkspaceSettings{"w1": {}}}.Normalize()
	if s.Speed != 2 || s.Volume != 0 || s.ReplyMode != ReplyAlways || s.KokoroURL != "" || s.Voice != DefaultVoice {
		t.Fatalf("normalize = %+v", s)
	}
	if s.Events["done"] || !s.Events["question"] {
		t.Fatal("events should keep set values and default the rest to on")
	}
	if _, ok := s.Events["bogus"]; ok {
		t.Fatal("unknown events are dropped")
	}
	if s.Workspaces["w1"].Voice != WorkspaceInherit {
		t.Fatal("a workspace defaults to inherit")
	}
}

func TestValidate(t *testing.T) {
	bad := []Settings{
		{Engines: []string{"siri"}},
		{Engines: []string{"say", "say"}},
		{KokoroURL: "http://203.0.113.7:8880"},
		{KokoroURL: DefaultKokoroURL, ReplyMode: "sometimes"},
		{KokoroURL: DefaultKokoroURL, Quiet: QuietHours{From: "25:00"}},
		{KokoroURL: DefaultKokoroURL, Events: map[string]bool{"progress": true}},
		{KokoroURL: DefaultKokoroURL, Workspaces: map[string]WorkspaceSettings{"w": {Voice: "loud"}}},
	}
	for i, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("case %d should be refused", i)
		}
	}
}

func TestQuietHours(t *testing.T) {
	q := QuietHours{Enabled: true, From: "22:00", To: "08:00"}
	for _, c := range []struct {
		t    time.Time
		want bool
	}{{at(23, 0), true}, {at(2, 0), true}, {at(7, 59), true}, {at(8, 0), false}, {at(12, 0), false}, {at(22, 0), true}} {
		if got := q.InQuietHours(c.t); got != c.want {
			t.Errorf("%s: %v", c.t.Format("15:04"), got)
		}
	}
	day := QuietHours{Enabled: true, From: "12:00", To: "13:00"}
	if !day.InQuietHours(at(12, 30)) || day.InQuietHours(at(13, 0)) {
		t.Fatal("same-day window")
	}
	if (QuietHours{From: "22:00", To: "08:00"}).InQuietHours(at(23, 0)) {
		t.Fatal("disabled quiet hours never apply")
	}
}

func TestDecide(t *testing.T) {
	s := Defaults()
	s.Enabled = true
	now := at(12, 0)
	if ok, _ := s.Decide(Event{Kind: EventPlannerReply, Focused: true}, now); !ok {
		t.Fatal("always mode speaks while focused")
	}
	s.ReplyMode = ReplyUnfocused
	if ok, why := s.Decide(Event{Kind: EventPlannerReply, Focused: true}, now); ok || why != "Hadron is focused" {
		t.Fatalf("unfocused mode: %v %q", ok, why)
	}
	if ok, _ := s.Decide(Event{Kind: EventPlannerReply}, now); !ok {
		t.Fatal("unfocused mode speaks when not focused")
	}
	if ok, _ := s.Decide(Event{Kind: EventQuestion, Focused: true}, now); !ok {
		t.Fatal("reply mode does not affect questions")
	}
	s.Workspaces["w1"] = WorkspaceSettings{Voice: WorkspaceOn, ReplyMode: ReplyOnPress}
	if ok, _ := s.Decide(Event{Kind: EventPlannerReply, WorkspaceID: "w1"}, now); ok {
		t.Fatal("a workspace reply mode overrides the global one")
	}
	if ok, _ := s.Decide(Event{Kind: EventPlannerReply, WorkspaceID: "w1", Force: true}, now); !ok {
		t.Fatal("the speak button always speaks")
	}
	s.Workspaces["w2"] = WorkspaceSettings{Voice: WorkspaceOff}
	if ok, _ := s.Decide(Event{Kind: EventQuestion, WorkspaceID: "w2"}, now); ok {
		t.Fatal("a workspace set off is silent")
	}
	s.Events[EventDone] = false
	if ok, _ := s.Decide(Event{Kind: EventDone}, now); ok {
		t.Fatal("an event switched off is silent")
	}
	s.MutedUntil = now.Add(time.Hour)
	if ok, _ := s.Decide(Event{Kind: EventQuestion}, now); ok {
		t.Fatal("muted is silent")
	}
	if ok, _ := s.Decide(Event{Kind: EventQuestion}, now.Add(2*time.Hour)); !ok {
		t.Fatal("mute ends")
	}
	s.MutedUntil = time.Time{}
	s.Quiet = QuietHours{Enabled: true, From: "11:00", To: "13:00"}
	if ok, why := s.Decide(Event{Kind: EventQuestion}, now); ok || why != "quiet hours" {
		t.Fatal("quiet hours are silent")
	}
}

func TestVoicesFor(t *testing.T) {
	s := Defaults()
	s.Voice = "theo"
	s.Voices = map[string]string{"say": "Samantha"}
	s.Workspaces["w"] = WorkspaceSettings{Speaker: "bella"}
	if v := s.VoicesFor("w"); v["kokoro"] != "bella" || v["say"] != "Samantha" {
		t.Fatalf("voices = %v", v)
	}
	if s.VoicesFor("other")["kokoro"] != "theo" {
		t.Fatal("other workspaces keep the global voice")
	}
	if VoiceByID("nope").ID != DefaultVoice || VoiceByID("mac").Engine != "say" {
		t.Fatal("voice lookup")
	}
	if len(Voices) < 3 || Voices[len(Voices)-1].ID != "mac" {
		t.Fatalf("voices = %+v", Voices)
	}
	if err := (Settings{Voice: "siri"}).Validate(); err == nil {
		t.Fatal("an unknown voice is refused")
	}
}

func TestBatchAndDoneLine(t *testing.T) {
	var mu sync.Mutex
	got := map[string][]string{}
	b := &Batch{Wait: 30 * time.Millisecond, Flush: func(k string, l []string) { mu.Lock(); got[k] = l; mu.Unlock() }}
	b.Add("w1", "a")
	b.Add("w1", "b")
	b.Add("w1", "a")
	b.Add("w2", "c")
	waitFor(t, "flush", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 2 })
	if DoneLine(got["w1"]) != "Two cards are done: a and b." || DoneLine(got["w2"]) != "c is done." {
		t.Fatalf("lines = %q / %q", DoneLine(got["w1"]), DoneLine(got["w2"]))
	}
	if DoneLine([]string{"a", "b", "c"}) != "Three cards are done: a, b and c." {
		t.Fatal(DoneLine([]string{"a", "b", "c"}))
	}
}
