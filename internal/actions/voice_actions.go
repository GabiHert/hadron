package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/GabiHert/hadron/internal/voice"
)

// VoiceSpeakIn is the input of voice_speak.
type VoiceSpeakIn struct {
	Text      string `json:"text,omitempty" jsonschema:"what to say; Markdown and code are left out of the speech"`
	MessageID string `json:"message_id,omitempty" jsonschema:"a chat message to read instead of text: the speak button on a message bubble. Pressed again while that message is speaking, it stops it"`
	Priority  string `json:"priority,omitempty" jsonschema:"low or normal (default); questions and gates outrank both"`
	Card      string `json:"card,omitempty" jsonschema:"the card it is about (id, nickname or key); defaults to the caller's card"`
}

// VoiceSpeakOut is what voice_speak returns, at once: speech plays on its own.
type VoiceSpeakOut struct {
	ID       string `json:"id,omitempty" jsonschema:"the queued item"`
	Position int    `json:"position,omitempty" jsonschema:"its place in the queue; 1 is next"`
	Queued   bool   `json:"queued"`
	Stopped  bool   `json:"stopped,omitempty" jsonschema:"the message was speaking and was stopped instead"`
	Reason   string `json:"reason,omitempty" jsonschema:"why it was not queued: voice off, muted, quiet hours, an event switched off"`
}

// VoiceStopIn is the input of voice_stop.
type VoiceStopIn struct {
	KeepQueue bool `json:"keep_queue,omitempty" jsonschema:"stop only what plays now and go on with the queue (skip); default clears the queue too"`
}

// VoiceStatusOut is what voice_status returns.
type VoiceStatusOut struct {
	voice.State
	Waiting []voice.Spoken `json:"waiting"`
	Engines []EngineStatus `json:"engines"`
	Muted   bool           `json:"muted"`
	Quiet   bool           `json:"quiet_hours_now"`
	Setting voice.Settings `json:"settings"`
	Events  []string       `json:"events"`
	Modes   []string       `json:"reply_modes"`
}

// EngineStatus says whether an engine can speak now.
type EngineStatus struct {
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled" jsonschema:"listed in the settings' engine order"`
	Available bool   `json:"available"`
	Detail    string `json:"detail,omitempty"`
}

// VoiceSettingsSetIn is the input of voice_settings_set. Fields left out are kept.
type VoiceSettingsSetIn struct {
	Enabled    *bool                               `json:"enabled,omitempty" jsonschema:"voice at all"`
	Engines    *[]string                           `json:"engines,omitempty" jsonschema:"the whole engine order: kokoro, say"`
	KokoroURL  *string                             `json:"kokoro_url,omitempty" jsonschema:"the Kokoro server on this Mac; only loopback addresses"`
	Voices     map[string]string                   `json:"voices,omitempty" jsonschema:"voices to set, by engine; an empty value goes back to the engine's default; engines left out are kept"`
	Speed      *float64                            `json:"speed,omitempty" jsonschema:"0.5 to 2"`
	Volume     *float64                            `json:"volume,omitempty" jsonschema:"0 to 1"`
	Events     map[string]bool                     `json:"events,omitempty" jsonschema:"events to switch on or off: question, gate, planner_reply, done, blocked, speak; others are kept"`
	ReplyMode  *string                             `json:"reply_mode,omitempty" jsonschema:"always, unfocused or on_press"`
	Quiet      *voice.QuietHours                   `json:"quiet_hours,omitempty" jsonschema:"the whole quiet-hours setting"`
	Mute       *string                             `json:"mute,omitempty" jsonschema:"off, 1h (one hour) or tomorrow (until 08:00 tomorrow)"`
	Workspaces map[string]*voice.WorkspaceSettings `json:"workspaces,omitempty" jsonschema:"workspace overrides to set, by workspace id; null removes one; others are kept"`
}

// VoiceSettingsOut is what voice_settings_get and _set return.
type VoiceSettingsOut struct {
	Settings voice.Settings `json:"settings"`
	Events   []string       `json:"events"`
	Modes    []string       `json:"reply_modes"`
	Engines  []string       `json:"engine_names"`
}

// VoiceTestIn is the input of voice_test.
type VoiceTestIn struct {
	Text   string `json:"text,omitempty" jsonschema:"what to say; a short test line when left out"`
	Engine string `json:"engine,omitempty" jsonschema:"kokoro or say: test only that engine; left out, the settings' order"`
	Voice  string `json:"voice,omitempty" jsonschema:"a voice to try for that engine, without saving it"`
}

// VoiceVoicesIn is the input of voice_voices.
type VoiceVoicesIn struct {
	Engine string `json:"engine,omitempty" jsonschema:"kokoro or say; both when left out"`
}

// VoiceVoicesOut is what voice_voices returns.
type VoiceVoicesOut struct {
	Voices map[string][]string `json:"voices" jsonschema:"voice names by engine"`
	Errors map[string]string   `json:"errors,omitempty" jsonschema:"why an engine's voices could not be listed"`
}

// VoiceHistoryIn is the input of voice_history.
type VoiceHistoryIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"how many, newest first; all kept (50) when left out"`
}

func voiceSettingsOut(c *Call) VoiceSettingsOut {
	return VoiceSettingsOut{Settings: VoiceSettings(c.Store), Events: voice.Events, Modes: voice.ReplyModes, Engines: voice.EngineNames}
}

func needVoice(c *Call) (*voice.Service, error) {
	if c.Deps.Voice == nil {
		return nil, errors.New("voice is not available here")
	}
	return c.Deps.Voice, nil
}

// engineStatus checks each engine quickly: say is always there; Kokoro must answer.
func engineStatus(ctx context.Context, s voice.Settings) []EngineStatus {
	var out []EngineStatus
	for _, name := range voice.EngineNames {
		es := EngineStatus{Name: name, Enabled: contains(s.Engines, name)}
		switch name {
		case "say":
			es.Available, es.Detail = true, "macOS say"
		case "kokoro":
			cctx, cancel := context.WithTimeout(ctx, time.Second)
			v, err := voice.KokoroEngine{BaseURL: s.KokoroURL}.Voices(cctx)
			cancel()
			if err != nil {
				es.Detail = err.Error()
			} else {
				es.Available, es.Detail = true, fmt.Sprintf("%d voices at %s", len(v), s.KokoroURL)
			}
		}
		out = append(out, es)
	}
	return out
}

func registerVoice(r *Registry) {
	Register(r, Spec{Name: "voice_speak", Description: "Say something aloud through Hadron's voice. It returns at once with the queued item; speech plays on its own, one item at a time, after questions and gates. It follows Settings, Voice: off, muted, quiet hours and the speak switch hold it, and the result says why. With message_id it reads that chat message now (the speak button on a bubble), and pressed again while that message speaks, it stops it."},
		func(ctx context.Context, c *Call, in VoiceSpeakIn) (VoiceSpeakOut, error) {
			if _, err := needVoice(c); err != nil {
				return VoiceSpeakOut{}, err
			}
			pr, err := voice.ParsePriority(in.Priority)
			if err != nil {
				return VoiceSpeakOut{}, err
			}
			if pr == voice.High {
				return VoiceSpeakOut{}, errors.New("priority must be low or normal: high is kept for questions and gates")
			}
			it := voice.Item{Text: in.Text, Priority: pr, Source: voice.EventSpeak, WorkspaceID: c.Actor.WorkspaceID, CardID: c.Actor.CardID}
			ev := voice.Event{Kind: voice.EventSpeak}
			if in.MessageID != "" {
				msg, err := c.Store.Messages.Get(in.MessageID)
				if err != nil {
					return VoiceSpeakOut{}, fmt.Errorf("no message %q", in.MessageID)
				}
				if c.Deps.Voice.StopMessage(msg.ID) {
					return VoiceSpeakOut{Stopped: true}, nil
				}
				if strings.TrimSpace(msg.Text) == "" {
					return VoiceSpeakOut{}, errors.New("that message has no text to read")
				}
				it.Text, it.MessageID, it.WorkspaceID = msg.Text, msg.ID, msg.WorkspaceID
				if id, ok := strings.CutPrefix(msg.Channel, "card:"); ok {
					it.CardID = id
				}
				// A press on a bubble is the user asking: it plays now, whatever the modes say.
				ev.Force = c.Actor.Kind == KindYou
			} else if strings.TrimSpace(in.Text) == "" {
				return VoiceSpeakOut{}, errors.New("give text, or message_id to read a chat message")
			}
			if in.Card != "" {
				card, err := cardByRef(c, in.Card)
				if err != nil {
					return VoiceSpeakOut{}, err
				}
				it.CardID, it.WorkspaceID = card.ID, card.WorkspaceID
			}
			if it.WorkspaceID == "" {
				if w, err := c.Workspace(""); err == nil {
					it.WorkspaceID = w.ID
				}
			}
			ev.WorkspaceID = it.WorkspaceID
			id, pos, why := speakItem(c.Deps, ev, it, false)
			if why != "" {
				return VoiceSpeakOut{Reason: why}, nil
			}
			return VoiceSpeakOut{ID: id, Position: pos, Queued: true}, nil
		})

	Register(r, Spec{Name: "voice_stop", Description: "Stop Hadron's speech now. By default it also clears the queue; keep_queue stops only the current item and goes on with the next (skip)."},
		func(ctx context.Context, c *Call, in VoiceStopIn) (struct {
			Stopped bool `json:"stopped"`
		}, error) {
			out := struct {
				Stopped bool `json:"stopped"`
			}{}
			v, err := needVoice(c)
			if err != nil {
				return out, err
			}
			out.Stopped = v.Stop(!in.KeepQueue)
			return out, nil
		})

	Register(r, Spec{Name: "voice_status", Description: "Hadron's voice now: what is speaking, the queue, the last error, whether each engine (kokoro, say) can speak, whether voice is muted or in quiet hours, and the settings."},
		func(ctx context.Context, c *Call, in struct{}) (VoiceStatusOut, error) {
			s := VoiceSettings(c.Store)
			now := time.Now()
			out := VoiceStatusOut{Engines: engineStatus(ctx, s), Muted: now.Before(s.MutedUntil), Quiet: s.Quiet.InQuietHours(now),
				Setting: s, Events: voice.Events, Modes: voice.ReplyModes, Waiting: []voice.Spoken{}}
			if v := c.Deps.Voice; v != nil {
				out.State = v.State()
				if w := v.Waiting(); w != nil {
					out.Waiting = w
				}
			}
			return out, nil
		})

	Register(r, Spec{Name: "voice_settings_get", Description: "Read the voice settings: on or off, the engine order (kokoro, say), the Kokoro URL, voices, speed, volume, each event (question, gate, planner_reply, done, blocked, speak), the planner reply mode (always, unfocused, on_press), quiet hours, mute and per-workspace overrides."},
		func(ctx context.Context, c *Call, in struct{}) (VoiceSettingsOut, error) {
			return voiceSettingsOut(c), nil
		})

	Register(r, Spec{Name: "voice_settings_set", Description: "Change the voice settings. Fields left out are kept: events and voices merge, workspaces merge by id (null removes one). mute is off, 1h or tomorrow. The Kokoro URL must be on this Mac. Turning voice off or muting it stops what is speaking.",
		Mutates: true, Entities: []string{"settings"}},
		func(ctx context.Context, c *Call, in VoiceSettingsSetIn) (VoiceSettingsOut, error) {
			if err := userOrPlanner(c, "change the voice settings"); err != nil {
				return VoiceSettingsOut{}, err
			}
			s := VoiceSettings(c.Store)
			if in.Enabled != nil {
				s.Enabled = *in.Enabled
			}
			if in.Engines != nil {
				s.Engines = *in.Engines
			}
			if in.KokoroURL != nil {
				u, err := voice.LoopbackURL(*in.KokoroURL)
				if err != nil {
					return VoiceSettingsOut{}, err
				}
				s.KokoroURL = u
			}
			for k, v := range in.Voices {
				if !contains(voice.EngineNames, k) {
					return VoiceSettingsOut{}, fmt.Errorf("voices: engine %q must be one of %s", k, strings.Join(voice.EngineNames, ", "))
				}
				if v == "" {
					delete(s.Voices, k)
				} else {
					s.Voices[k] = v
				}
			}
			if in.Speed != nil {
				if *in.Speed < 0.5 || *in.Speed > 2 {
					return VoiceSettingsOut{}, errors.New("speed must be between 0.5 and 2")
				}
				s.Speed = *in.Speed
			}
			if in.Volume != nil {
				if *in.Volume < 0 || *in.Volume > 1 {
					return VoiceSettingsOut{}, errors.New("volume must be between 0 and 1")
				}
				s.Volume = *in.Volume
			}
			for k, v := range in.Events {
				if !contains(voice.Events, k) {
					return VoiceSettingsOut{}, fmt.Errorf("event %q must be one of %s", k, strings.Join(voice.Events, ", "))
				}
				s.Events[k] = v
			}
			if in.ReplyMode != nil {
				s.ReplyMode = *in.ReplyMode
			}
			if in.Quiet != nil {
				s.Quiet = *in.Quiet
			}
			if in.Mute != nil {
				now := time.Now()
				switch *in.Mute {
				case "off":
					s.MutedUntil = time.Time{}
				case "1h":
					s.MutedUntil = now.Add(time.Hour)
				case "tomorrow":
					t := now.AddDate(0, 0, 1)
					s.MutedUntil = time.Date(t.Year(), t.Month(), t.Day(), 8, 0, 0, 0, now.Location())
				default:
					return VoiceSettingsOut{}, fmt.Errorf("mute %q must be off, 1h or tomorrow", *in.Mute)
				}
			}
			for id, w := range in.Workspaces {
				if _, err := c.Store.Workspaces.Get(id); err != nil {
					return VoiceSettingsOut{}, fmt.Errorf("no workspace %q. workspace_list shows the ids", id)
				}
				if w == nil {
					delete(s.Workspaces, id)
					continue
				}
				s.Workspaces[id] = *w
			}
			if s.ReplyMode == "" {
				s.ReplyMode = voice.ReplyAlways
			}
			if err := s.Validate(); err != nil {
				return VoiceSettingsOut{}, err
			}
			s = s.Normalize()
			b, _ := json.Marshal(s)
			if err := c.Store.Settings.Set(SettingVoice, b); err != nil {
				return VoiceSettingsOut{}, err
			}
			if v := c.Deps.Voice; v != nil && (!s.Enabled || time.Now().Before(s.MutedUntil)) {
				v.Stop(true)
			}
			return voiceSettingsOut(c), nil
		})

	Register(r, Spec{Name: "voice_test", Description: "Speak a test line now, whatever the switches, mute and quiet hours say, to hear a voice. engine tests only kokoro or only say; voice tries a voice without saving it. It returns at once; voice_history shows how it went."},
		func(ctx context.Context, c *Call, in VoiceTestIn) (VoiceSpeakOut, error) {
			if _, err := needVoice(c); err != nil {
				return VoiceSpeakOut{}, err
			}
			if in.Engine != "" && !contains(voice.EngineNames, in.Engine) {
				return VoiceSpeakOut{}, fmt.Errorf("engine %q must be one of %s", in.Engine, strings.Join(voice.EngineNames, ", "))
			}
			text := strings.TrimSpace(in.Text)
			if text == "" {
				text = "Hadron's voice works."
				if in.Engine != "" {
					text = "Hadron's voice works, with " + in.Engine + "."
				}
			}
			s := VoiceSettings(c.Store)
			voices := s.Voices
			if in.Voice != "" {
				voices = map[string]string{}
				for k, v := range s.Voices {
					voices[k] = v
				}
				voices[firstNonBlank(in.Engine, firstEngine(s))] = in.Voice
			}
			it := voice.Item{Text: text, Source: "test", Engine: in.Engine, Options: voice.SpeakOptions{Voices: voices, Speed: s.Speed}}
			id, err := c.Deps.Voice.SpeakNow(it)
			if err != nil {
				return VoiceSpeakOut{}, err
			}
			return VoiceSpeakOut{ID: id, Position: 1, Queued: true}, nil
		})

	Register(r, Spec{Name: "voice_voices", Description: "List the voices each engine offers: macOS say's installed voices and the Kokoro server's voices. An engine that cannot be reached is named in errors."},
		func(ctx context.Context, c *Call, in VoiceVoicesIn) (VoiceVoicesOut, error) {
			if in.Engine != "" && !contains(voice.EngineNames, in.Engine) {
				return VoiceVoicesOut{}, fmt.Errorf("engine %q must be one of %s", in.Engine, strings.Join(voice.EngineNames, ", "))
			}
			out := VoiceVoicesOut{Voices: map[string][]string{}, Errors: map[string]string{}}
			s := VoiceSettings(c.Store)
			cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if in.Engine == "" || in.Engine == "say" {
				if v, err := voice.SayVoices(cctx); err != nil {
					out.Errors["say"] = err.Error()
				} else {
					out.Voices["say"] = v
				}
			}
			if in.Engine == "" || in.Engine == "kokoro" {
				if v, err := (voice.KokoroEngine{BaseURL: s.KokoroURL}).Voices(cctx); err != nil {
					out.Errors["kokoro"] = err.Error()
				} else {
					out.Voices["kokoro"] = v
				}
			}
			return out, nil
		})

	Register(r, Spec{Name: "voice_history", Description: "The last things Hadron's voice said or dropped, newest first: the text, why it spoke (question, gate, planner_reply, done, blocked, speak, test), the engine, and the outcome (spoken, stopped, dropped, failed) with the error."},
		func(ctx context.Context, c *Call, in VoiceHistoryIn) ([]voice.Spoken, error) {
			v, err := needVoice(c)
			if err != nil {
				return nil, err
			}
			h := v.History(in.Limit)
			if h == nil {
				h = []voice.Spoken{}
			}
			return h, nil
		})
}

func firstEngine(s voice.Settings) string {
	if len(s.Engines) > 0 {
		return s.Engines[0]
	}
	return "say"
}
