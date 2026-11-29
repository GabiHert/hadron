package voice

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Event names: what made Hadron speak. They are the keys of Settings.Events.
const (
	EventQuestion     = "question"
	EventGate         = "gate"
	EventPlannerReply = "planner_reply"
	EventDone         = "done"
	EventBlocked      = "blocked"
	// EventSpeak is voice_speak from a session or the planner.
	EventSpeak = "speak"
)

// Events lists every event, in the order Settings shows them.
var Events = []string{EventQuestion, EventGate, EventPlannerReply, EventDone, EventBlocked, EventSpeak}

// Reply modes: when a planner reply is read aloud.
const (
	ReplyAlways    = "always"
	ReplyUnfocused = "unfocused"
	ReplyOnPress   = "on_press"
)

// ReplyModes lists the reply modes.
var ReplyModes = []string{ReplyAlways, ReplyUnfocused, ReplyOnPress}

// Workspace voice modes.
const (
	WorkspaceInherit = "inherit"
	WorkspaceOn      = "on"
	WorkspaceOff     = "off"
)

// EngineNames lists the speech engines in their default order.
var EngineNames = []string{"kokoro", "say"}

// DefaultKokoroURL is where Kokoro-FastAPI listens by default.
const DefaultKokoroURL = "http://127.0.0.1:8880"

// Settings are the voice settings, stored as one JSON object.
type Settings struct {
	Enabled bool `json:"enabled" jsonschema:"voice at all; off by default"`
	// Voice is the chosen voice by its friendly id: aria, bella, nova, theo, adam, george or mac.
	Voice string `json:"voice" jsonschema:"the voice: aria, bella, nova, theo, adam, george, or mac (the Mac's own voice)"`
	// Seen is true once the first-use popover was answered.
	Seen bool `json:"seen,omitempty"`
	// Engines is the order engines are tried in; one left out is not used. say is the fallback
	// that always works.
	Engines []string `json:"engines" jsonschema:"engines in the order they are tried: kokoro, say"`
	// KokoroURL is an advanced override: a Kokoro server on this Mac to use instead of Hadron's own
	// voice. Empty (the default) means Hadron's own.
	KokoroURL string            `json:"kokoro_url,omitempty" jsonschema:"advanced: a Kokoro server on this Mac to use instead of Hadron's own voice; empty uses Hadron's own"`
	Voices    map[string]string `json:"voices" jsonschema:"the voice for each engine, such as {\"kokoro\": \"af_heart\", \"say\": \"Samantha\"}; missing means the engine's default"`
	Speed     float64           `json:"speed" jsonschema:"speaking rate, 0.5 to 2; 1 is normal"`
	Volume    float64           `json:"volume" jsonschema:"0 to 1"`
	Events    map[string]bool   `json:"events" jsonschema:"each event on or off: question, gate, planner_reply, done, blocked, speak"`
	ReplyMode string            `json:"reply_mode" jsonschema:"when planner replies are read: always, unfocused (only when Hadron is not focused) or on_press (only from a message's speak button)"`
	Quiet     QuietHours        `json:"quiet_hours" jsonschema:"hours when Hadron does not speak on its own"`
	// MutedUntil silences voice until then; the zero time is not muted.
	MutedUntil time.Time                    `json:"muted_until,omitzero" jsonschema:"silent until this time; empty is not muted"`
	Workspaces map[string]WorkspaceSettings `json:"workspaces" jsonschema:"per-workspace overrides, by workspace id"`
	// SttURL, when set, is a transcription server on this Mac tried before Hadron's own worker.
	SttURL string `json:"stt_url,omitempty" jsonschema:"an OpenAI-compatible transcription endpoint on this Mac, such as http://127.0.0.1:2022/v1/audio/transcriptions; tried before Hadron's own speech model"`
	// InputDevice and OutputDevice are the chosen microphone and speaker by UID; empty is the
	// system default. A chosen device that is not connected falls back to the default.
	InputDevice  string `json:"input_device,omitempty" jsonschema:"the microphone for dictation and conversation, by uid from voice_devices; empty is the system default"`
	OutputDevice string `json:"output_device,omitempty" jsonschema:"the speaker for read-aloud and conversation, by uid from voice_devices; empty is the system default"`
	// SttModel, when set, is a whisper.cpp ggml model file used instead of the downloaded one.
	SttModel string `json:"stt_model,omitempty" jsonschema:"a whisper.cpp ggml model file to use instead of downloading one, as an absolute path"`
	// HelperOff sends every spoken turn to the planner, without the voice helper.
	HelperOff bool `json:"helper_off,omitempty" jsonschema:"true sends every spoken turn to the planner; false (the default) lets the voice helper answer status questions and small talk"`
	// HelperModel is the voice helper's model: haiku (the default) or sonnet.
	HelperModel string `json:"helper_model,omitempty" jsonschema:"the voice helper's model: haiku (default) or sonnet"`
}

// QuietHours is a daily window, in local time, when Hadron speaks only when asked to.
type QuietHours struct {
	Enabled bool   `json:"enabled"`
	From    string `json:"from" jsonschema:"start, HH:MM in local time"`
	To      string `json:"to" jsonschema:"end, HH:MM in local time; earlier than from means the window crosses midnight"`
}

// WorkspaceSettings override the global settings for one workspace.
type WorkspaceSettings struct {
	Voice string `json:"voice" jsonschema:"inherit, on or off"`
	// Speaker is a voice id for this workspace, so it sounds different; empty is the global one.
	Speaker   string            `json:"speaker,omitempty" jsonschema:"a voice id for this workspace (aria, theo...); empty uses the global voice"`
	ReplyMode string            `json:"reply_mode,omitempty" jsonschema:"empty inherits; else always, unfocused or on_press"`
	Voices    map[string]string `json:"voices,omitempty" jsonschema:"per-engine voice for this workspace, so it sounds different"`
}

// Defaults are the settings before the user changes anything. Voice starts off: Hadron does not
// begin talking after an update until the user turns it on.
func Defaults() Settings {
	ev := map[string]bool{}
	for _, e := range Events {
		ev[e] = true
	}
	return Settings{Engines: slices.Clone(EngineNames), Voice: DefaultVoice, Voices: map[string]string{},
		Speed: 1, Volume: 0.8, Events: ev, ReplyMode: ReplyAlways,
		Quiet: QuietHours{From: "22:00", To: "08:00"}, Workspaces: map[string]WorkspaceSettings{}}
}

// Normalize fills what is unset with the defaults and keeps values in range.
func (s Settings) Normalize() Settings {
	d := Defaults()
	if s.Engines == nil {
		s.Engines = d.Engines
	}
	if s.Voice == "" {
		s.Voice = DefaultVoice
	}
	if s.Voices == nil {
		s.Voices = map[string]string{}
	}
	if s.Speed <= 0 {
		s.Speed = 1
	}
	s.Speed = min(max(s.Speed, 0.5), 2)
	s.Volume = min(max(s.Volume, 0), 1)
	ev := d.Events
	for k, v := range s.Events {
		if _, ok := ev[k]; ok {
			ev[k] = v
		}
	}
	s.Events = ev
	if !slices.Contains(ReplyModes, s.ReplyMode) {
		s.ReplyMode = ReplyAlways
	}
	if s.Quiet.From == "" {
		s.Quiet.From = d.Quiet.From
	}
	if s.Quiet.To == "" {
		s.Quiet.To = d.Quiet.To
	}
	if s.Workspaces == nil {
		s.Workspaces = map[string]WorkspaceSettings{}
	}
	for id, w := range s.Workspaces {
		if w.Voice == "" {
			w.Voice = WorkspaceInherit
		}
		s.Workspaces[id] = w
	}
	return s
}

// Validate reports the first setting that is not allowed.
func (s Settings) Validate() error {
	seen := map[string]bool{}
	for _, e := range s.Engines {
		if !slices.Contains(EngineNames, e) {
			return fmt.Errorf("engine %q must be one of %s", e, strings.Join(EngineNames, ", "))
		}
		if seen[e] {
			return fmt.Errorf("engine %q is listed twice", e)
		}
		seen[e] = true
	}
	if s.KokoroURL != "" {
		if _, err := LoopbackURL(s.KokoroURL); err != nil {
			return fmt.Errorf("kokoro_url: %w", err)
		}
	}
	if s.Voice != "" && VoiceByID(s.Voice).ID != s.Voice {
		return fmt.Errorf("voice %q must be one of %s", s.Voice, strings.Join(VoiceIDs(), ", "))
	}
	if s.SttURL != "" {
		if _, err := LoopbackURL(s.SttURL); err != nil {
			return fmt.Errorf("stt_url: %w", err)
		}
	}
	if s.SttModel != "" && !strings.HasPrefix(s.SttModel, "/") {
		return fmt.Errorf("stt_model %q must be an absolute path", s.SttModel)
	}
	for k := range s.Events {
		if !slices.Contains(Events, k) {
			return fmt.Errorf("event %q must be one of %s", k, strings.Join(Events, ", "))
		}
	}
	if s.ReplyMode != "" && !slices.Contains(ReplyModes, s.ReplyMode) {
		return fmt.Errorf("reply_mode %q must be one of %s", s.ReplyMode, strings.Join(ReplyModes, ", "))
	}
	if _, err := clock(s.Quiet.From); s.Quiet.From != "" && err != nil {
		return fmt.Errorf("quiet_hours.from: %w", err)
	}
	if _, err := clock(s.Quiet.To); s.Quiet.To != "" && err != nil {
		return fmt.Errorf("quiet_hours.to: %w", err)
	}
	for id, w := range s.Workspaces {
		if w.Voice != "" && !slices.Contains([]string{WorkspaceInherit, WorkspaceOn, WorkspaceOff}, w.Voice) {
			return fmt.Errorf("workspace %s: voice %q must be inherit, on or off", id, w.Voice)
		}
		if w.ReplyMode != "" && !slices.Contains(ReplyModes, w.ReplyMode) {
			return fmt.Errorf("workspace %s: reply_mode %q must be one of %s", id, w.ReplyMode, strings.Join(ReplyModes, ", "))
		}
	}
	return nil
}

// clock parses HH:MM into minutes after midnight.
func clock(s string) (int, error) {
	h, m, ok := strings.Cut(s, ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 || len(m) != 2 {
		return 0, fmt.Errorf("%q is not a time such as 22:00", s)
	}
	return hh*60 + mm, nil
}

// InQuietHours reports whether t falls in the window.
func (q QuietHours) InQuietHours(t time.Time) bool {
	if !q.Enabled {
		return false
	}
	from, err1 := clock(q.From)
	to, err2 := clock(q.To)
	if err1 != nil || err2 != nil || from == to {
		return false
	}
	now := t.Hour()*60 + t.Minute()
	if from < to {
		return now >= from && now < to
	}
	return now >= from || now < to
}

// Event is something that may be spoken.
type Event struct {
	Kind        string
	WorkspaceID string
	// Focused is whether Hadron's window has the focus.
	Focused bool
	// Force is an explicit request from the user (a speak button, the test line): it skips
	// mute, quiet hours, event switches and modes.
	Force bool
}

// Decide says whether ev is spoken now, and when not, why.
func (s Settings) Decide(ev Event, now time.Time) (bool, string) {
	if ev.Force {
		return true, ""
	}
	if !s.Enabled {
		return false, "voice is off"
	}
	w := s.Workspaces[ev.WorkspaceID]
	if w.Voice == WorkspaceOff {
		return false, "voice is off for this workspace"
	}
	if now.Before(s.MutedUntil) {
		return false, "voice is muted until " + s.MutedUntil.Local().Format("15:04")
	}
	if s.Quiet.InQuietHours(now) {
		return false, "quiet hours"
	}
	if on, known := s.Events[ev.Kind]; known && !on {
		return false, ev.Kind + " is off in the voice settings"
	}
	if ev.Kind == EventPlannerReply {
		mode := s.ReplyMode
		if w.ReplyMode != "" {
			mode = w.ReplyMode
		}
		switch mode {
		case ReplyOnPress:
			return false, "planner replies are read only from the speak button"
		case ReplyUnfocused:
			if ev.Focused {
				return false, "Hadron is focused"
			}
		}
	}
	return true, ""
}

// VoiceFor is the voice a workspace speaks with.
func (s Settings) VoiceFor(workspaceID string) Voice {
	if id := s.Workspaces[workspaceID].Speaker; id != "" {
		return VoiceByID(id)
	}
	return VoiceByID(s.Voice)
}

// VoiceIDs lists the voice ids.
func VoiceIDs() []string {
	var out []string
	for _, v := range Voices {
		out = append(out, v.ID)
	}
	return out
}

// VoicesFor are the per-engine voices for a workspace: the chosen friendly voice, then any
// advanced per-engine overrides.
func (s Settings) VoicesFor(workspaceID string) map[string]string {
	out := map[string]string{"kokoro": s.VoiceFor(workspaceID).ID}
	// The advanced say override is the only per-engine voice kept: the friendly voice decides
	// Kokoro's speaker.
	if v := s.Voices["say"]; v != "" {
		out["say"] = v
	}
	if v := s.Workspaces[workspaceID].Voices["say"]; v != "" {
		out["say"] = v
	}
	return out
}

// Batch gathers labels that arrive close together, per key, and hands them over once the key
// has been quiet for Wait: three cards done within a few seconds become one line.
type Batch struct {
	Wait  time.Duration
	Flush func(key string, labels []string)

	mu      sync.Mutex
	pending map[string][]string
	timers  map[string]*time.Timer
}

// Add records a label under key and restarts that key's wait.
func (b *Batch) Add(key, label string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil {
		b.pending, b.timers = map[string][]string{}, map[string]*time.Timer{}
	}
	if !slices.Contains(b.pending[key], label) {
		b.pending[key] = append(b.pending[key], label)
	}
	if t := b.timers[key]; t != nil {
		t.Stop()
	}
	b.timers[key] = time.AfterFunc(b.Wait, func() {
		b.mu.Lock()
		labels := b.pending[key]
		delete(b.pending, key)
		delete(b.timers, key)
		b.mu.Unlock()
		if len(labels) > 0 && b.Flush != nil {
			b.Flush(key, labels)
		}
	})
}

// DoneLine is the spoken line for cards that finished together.
func DoneLine(labels []string) string {
	switch len(labels) {
	case 0:
		return ""
	case 1:
		return labels[0] + " is done."
	}
	return fmt.Sprintf("%s cards are done: %s.", capitalize(countWord(len(labels))), joinAnd(labels))
}

func countWord(n int) string {
	words := []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}
	if n < len(words) {
		return words[n]
	}
	return strconv.Itoa(n)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func joinAnd(l []string) string {
	if len(l) <= 1 {
		return strings.Join(l, "")
	}
	return strings.Join(l[:len(l)-1], ", ") + " and " + l[len(l)-1]
}
