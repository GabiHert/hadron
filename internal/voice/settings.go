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
	// Engines is the order engines are tried in; one left out is not used. say is the fallback
	// that always works.
	Engines   []string          `json:"engines" jsonschema:"engines in the order they are tried: kokoro, say"`
	KokoroURL string            `json:"kokoro_url" jsonschema:"the Kokoro server on this Mac, such as http://127.0.0.1:8880; only loopback addresses"`
	Voices    map[string]string `json:"voices" jsonschema:"the voice for each engine, such as {\"kokoro\": \"af_heart\", \"say\": \"Samantha\"}; missing means the engine's default"`
	Speed     float64           `json:"speed" jsonschema:"speaking rate, 0.5 to 2; 1 is normal"`
	Volume    float64           `json:"volume" jsonschema:"0 to 1"`
	Events    map[string]bool   `json:"events" jsonschema:"each event on or off: question, gate, planner_reply, done, blocked, speak"`
	ReplyMode string            `json:"reply_mode" jsonschema:"when planner replies are read: always, unfocused (only when Hadron is not focused) or on_press (only from a message's speak button)"`
	Quiet     QuietHours        `json:"quiet_hours" jsonschema:"hours when Hadron does not speak on its own"`
	// MutedUntil silences voice until then; the zero time is not muted.
	MutedUntil time.Time                    `json:"muted_until,omitzero" jsonschema:"silent until this time; empty is not muted"`
	Workspaces map[string]WorkspaceSettings `json:"workspaces" jsonschema:"per-workspace overrides, by workspace id"`
}

// QuietHours is a daily window, in local time, when Hadron speaks only when asked to.
type QuietHours struct {
	Enabled bool   `json:"enabled"`
	From    string `json:"from" jsonschema:"start, HH:MM in local time"`
	To      string `json:"to" jsonschema:"end, HH:MM in local time; earlier than from means the window crosses midnight"`
}

// WorkspaceSettings override the global settings for one workspace.
type WorkspaceSettings struct {
	Voice     string            `json:"voice" jsonschema:"inherit, on or off"`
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
	return Settings{Engines: slices.Clone(EngineNames), KokoroURL: DefaultKokoroURL, Voices: map[string]string{},
		Speed: 1, Volume: 0.8, Events: ev, ReplyMode: ReplyAlways,
		Quiet: QuietHours{From: "22:00", To: "08:00"}, Workspaces: map[string]WorkspaceSettings{}}
}

// Normalize fills what is unset with the defaults and keeps values in range.
func (s Settings) Normalize() Settings {
	d := Defaults()
	if s.Engines == nil {
		s.Engines = d.Engines
	}
	if s.KokoroURL == "" {
		s.KokoroURL = d.KokoroURL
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
	if _, err := LoopbackURL(s.KokoroURL); err != nil {
		return fmt.Errorf("kokoro_url: %w", err)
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

// VoicesFor are the per-engine voices for a workspace: its overrides over the global ones.
func (s Settings) VoicesFor(workspaceID string) map[string]string {
	out := map[string]string{}
	for k, v := range s.Voices {
		out[k] = v
	}
	for k, v := range s.Workspaces[workspaceID].Voices {
		if v != "" {
			out[k] = v
		}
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
