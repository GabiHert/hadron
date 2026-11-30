package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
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
	Outcome  string `json:"outcome,omitempty" jsonschema:"with wait: spoken, failed, stopped or dropped"`
	Engine   string `json:"engine,omitempty" jsonschema:"with wait: the engine that spoke"`
	Error    string `json:"error,omitempty" jsonschema:"with wait: why it failed, for logs"`
	Note     string `json:"note,omitempty" jsonschema:"with wait: one plain line for the user when something is off, such as the Mac's sound being off"`
	Reason   string `json:"reason,omitempty" jsonschema:"why it was not queued: voice off, muted, quiet hours, an event switched off"`
}

// VoiceStopIn is the input of voice_stop.
type VoiceStopIn struct {
	KeepQueue bool `json:"keep_queue,omitempty" jsonschema:"stop only what plays now and go on with the queue (skip); default clears the queue too"`
}

// VoiceStatusOut is what voice_status returns.
type VoiceStatusOut struct {
	voice.State
	Waiting   []voice.Spoken  `json:"waiting"`
	Engines   []EngineStatus  `json:"engines"`
	Muted     bool            `json:"muted"`
	Quiet     bool            `json:"quiet_hours_now"`
	Setting   voice.Settings  `json:"settings"`
	Events    []string        `json:"events"`
	Modes     []string        `json:"reply_modes"`
	Dictation DictationStatus `json:"dictation"`
}

// DictationStatus says what dictation would use and what runs now.
type DictationStatus struct {
	Model     voice.ModelStatus `json:"model"`
	WorkerPID int               `json:"worker_pid,omitempty" jsonschema:"the speech worker's process while it is loaded; it exits after 30 s idle"`
	SttURL    string            `json:"stt_url,omitempty"`
}

func dictationStatus(c *Call, s voice.Settings) DictationStatus {
	d := DictationStatus{SttURL: s.SttURL}
	if m := c.Deps.VoiceModels; m != nil {
		d.Model = m.Status()
	}
	d.Model.Custom = s.SttModel
	if c.Deps.STTWorkerPID != nil {
		d.WorkerPID = c.Deps.STTWorkerPID()
	}
	return d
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
	Enabled      *bool                               `json:"enabled,omitempty" jsonschema:"voice at all"`
	Voice        *string                             `json:"voice,omitempty" jsonschema:"the voice: aria, bella, nova, theo, adam, george, or mac (the Mac's own voice)"`
	Seen         *bool                               `json:"seen,omitempty" jsonschema:"the first-use popover was answered"`
	Engines      *[]string                           `json:"engines,omitempty" jsonschema:"advanced: the whole engine order, kokoro and say; Hadron picks it by itself"`
	KokoroURL    *string                             `json:"kokoro_url,omitempty" jsonschema:"advanced: a Kokoro server on this Mac to use instead of Hadron's own voice; empty goes back to Hadron's own"`
	Voices       map[string]string                   `json:"voices,omitempty" jsonschema:"voices to set, by engine; an empty value goes back to the engine's default; engines left out are kept"`
	Speed        *float64                            `json:"speed,omitempty" jsonschema:"0.5 to 2"`
	Volume       *float64                            `json:"volume,omitempty" jsonschema:"0 to 1"`
	Events       map[string]bool                     `json:"events,omitempty" jsonschema:"events to switch on or off: question, gate, planner_reply, done, blocked, speak; others are kept"`
	ReplyMode    *string                             `json:"reply_mode,omitempty" jsonschema:"always, unfocused or on_press"`
	Quiet        *voice.QuietHours                   `json:"quiet_hours,omitempty" jsonschema:"the whole quiet-hours setting"`
	Mute         *string                             `json:"mute,omitempty" jsonschema:"off, 1h (one hour) or tomorrow (until 08:00 tomorrow)"`
	SttURL       *string                             `json:"stt_url,omitempty" jsonschema:"a transcription server on this Mac tried first for dictation; empty removes it"`
	SttModel     *string                             `json:"stt_model,omitempty" jsonschema:"a whisper.cpp model file to use instead of the downloaded one; empty goes back to the download"`
	InputDevice  *string                             `json:"input_device,omitempty" jsonschema:"the microphone by uid from voice_devices; empty goes back to the system default"`
	OutputDevice *string                             `json:"output_device,omitempty" jsonschema:"the speaker by uid from voice_devices; empty goes back to the system default"`
	Helper       *bool                               `json:"helper,omitempty" jsonschema:"in a conversation, let the voice helper answer status questions and small talk (true, the default) or send every turn to the planner (false)"`
	HelperModel  *string                             `json:"helper_model,omitempty" jsonschema:"the voice helper's model: haiku or sonnet"`
	Workspaces   map[string]*voice.WorkspaceSettings `json:"workspaces,omitempty" jsonschema:"workspace overrides to set, by workspace id; null removes one; others are kept"`
}

// VoiceDevicesOut is what voice_devices returns, and what the window gets when devices change.
type VoiceDevicesOut struct {
	Inputs  []voice.AudioDevice `json:"inputs"`
	Outputs []voice.AudioDevice `json:"outputs"`
	// Input and Output are the chosen devices' uids; empty is the system default.
	Input  string `json:"input"`
	Output string `json:"output"`
	// InputMissing and OutputMissing are true when the chosen device is not connected now.
	InputMissing  bool `json:"input_missing,omitempty"`
	OutputMissing bool `json:"output_missing,omitempty"`
}

// DevicesOut joins the device list with the chosen devices.
func DevicesOut(l voice.DeviceList, s voice.Settings) VoiceDevicesOut {
	out := VoiceDevicesOut{Inputs: l.Inputs, Outputs: l.Outputs, Input: s.InputDevice, Output: s.OutputDevice}
	if out.Inputs == nil {
		out.Inputs = []voice.AudioDevice{}
	}
	if out.Outputs == nil {
		out.Outputs = []voice.AudioDevice{}
	}
	has := func(list []voice.AudioDevice, uid string) bool {
		for _, d := range list {
			if d.UID == uid {
				return true
			}
		}
		return false
	}
	out.InputMissing = s.InputDevice != "" && !has(l.Inputs, s.InputDevice)
	out.OutputMissing = s.OutputDevice != "" && !has(l.Outputs, s.OutputDevice)
	return out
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
	Voice  string `json:"voice,omitempty" jsonschema:"a voice to play a sample of, without choosing it: aria, bella, nova, theo, adam, george or mac"`
	Wait   bool   `json:"wait,omitempty" jsonschema:"wait (up to 40 s) until the line has played or failed, and return the outcome and any error"`
}

// VoiceVoicesOut is what voice_voices returns.
type VoiceVoicesOut struct {
	Chosen string        `json:"chosen"`
	Voices []VoiceChoice `json:"voices"`
}

// VoiceChoice is one voice in the menu.
type VoiceChoice struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Ready       bool    `json:"ready" jsonschema:"on this Mac now; until then the Mac voice speaks for it"`
	Downloading bool    `json:"downloading,omitempty"`
	Progress    float64 `json:"progress,omitempty" jsonschema:"0 to 1 while downloading"`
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

// engineStatus says which engines can speak now: say always; Hadron's own Kokoro voice once its
// model is on disk, or a Kokoro server override when one is set and answers.
func engineStatus(ctx context.Context, c *Call, s voice.Settings) []EngineStatus {
	var out []EngineStatus
	for _, name := range voice.EngineNames {
		es := EngineStatus{Name: name, Enabled: contains(s.Engines, name)}
		switch name {
		case "say":
			es.Available, es.Detail = true, "macOS say"
		case "kokoro":
			if s.KokoroURL != "" {
				cctx, cancel := context.WithTimeout(ctx, time.Second)
				_, err := voice.KokoroEngine{BaseURL: s.KokoroURL}.Voices(cctx)
				cancel()
				es.Available, es.Detail = err == nil, "server override "+s.KokoroURL
				if err != nil {
					es.Detail = err.Error()
				}
			} else if k := c.Deps.VoiceKokoro; k != nil {
				st := k.Status()
				es.Available = st.Installed
				switch {
				case st.Installed:
					es.Detail = "Hadron's voice is ready"
				case st.Installing:
					es.Detail = fmt.Sprintf("getting ready, %d%%", int(100*float64(st.Done)/float64(max(st.Total, 1))))
				case st.Error != "":
					es.Detail = st.Error
				default:
					es.Detail = "downloads the first time voice is on"
				}
			}
		}
		out = append(out, es)
	}
	return out
}

func registerVoice(r *Registry) {
	Register(r, Spec{Name: "voice_speak", Description: "Say something aloud through Hadron's voice. It returns at once with the queued item; speech plays on its own, one item at a time, after questions and gates. It follows the voice settings: off, muted, quiet hours and the speak switch hold it, and the result says why. With message_id it reads that chat message now (the speak button on a bubble), and pressed again while that message speaks, it stops it."},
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
			out := VoiceStatusOut{Engines: engineStatus(ctx, c, s), Muted: now.Before(s.MutedUntil), Quiet: s.Quiet.InQuietHours(now),
				Setting: s, Events: voice.Events, Modes: voice.ReplyModes, Waiting: []voice.Spoken{}, Dictation: dictationStatus(c, s)}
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
			if in.Voice != nil {
				s.Voice = *in.Voice
			}
			if in.Seen != nil {
				s.Seen = *in.Seen
			}
			if in.Engines != nil {
				s.Engines = *in.Engines
			}
			if in.KokoroURL != nil {
				s.KokoroURL = ""
				if strings.TrimSpace(*in.KokoroURL) != "" {
					u, err := voice.LoopbackURL(*in.KokoroURL)
					if err != nil {
						return VoiceSettingsOut{}, err
					}
					s.KokoroURL = u
				}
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
			if in.SttURL != nil {
				s.SttURL = strings.TrimSpace(*in.SttURL)
			}
			if in.SttModel != nil {
				s.SttModel = strings.TrimSpace(*in.SttModel)
			}
			if in.InputDevice != nil {
				s.InputDevice = strings.TrimSpace(*in.InputDevice)
			}
			if in.OutputDevice != nil {
				s.OutputDevice = strings.TrimSpace(*in.OutputDevice)
			}
			if in.Helper != nil {
				s.HelperOff = !*in.Helper
			}
			if in.HelperModel != nil {
				m := strings.ToLower(strings.TrimSpace(*in.HelperModel))
				if m != "" && m != "haiku" && m != "sonnet" {
					return VoiceSettingsOut{}, errors.New("helper_model must be haiku or sonnet")
				}
				s.HelperModel = m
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
			// On, and Hadron's own voice is used: fetch it now, quietly, while the Mac voice speaks.
			if k := c.Deps.VoiceKokoro; k != nil && s.Enabled && s.KokoroURL == "" {
				k.Prepare()
			}
			return voiceSettingsOut(c), nil
		})

	Register(r, Spec{Name: "voice_test", Description: "Speak a line now, whatever the switches, mute and quiet hours say: the play button on a voice, or a check. voice plays a sample of that voice without choosing it (aria, bella, nova, theo, adam, george, mac); a voice still downloading is played by the Mac voice. With wait it returns how it went and a plain note when something is wrong, such as the Mac's sound being off."},
		func(ctx context.Context, c *Call, in VoiceTestIn) (VoiceSpeakOut, error) {
			if _, err := needVoice(c); err != nil {
				return VoiceSpeakOut{}, err
			}
			if in.Engine != "" && !contains(voice.EngineNames, in.Engine) {
				return VoiceSpeakOut{}, fmt.Errorf("engine %q must be one of %s", in.Engine, strings.Join(voice.EngineNames, ", "))
			}
			s := VoiceSettings(c.Store)
			v := s.VoiceFor("")
			if in.Voice != "" {
				if voice.VoiceByID(in.Voice).ID != in.Voice {
					return VoiceSpeakOut{}, fmt.Errorf("voice %q must be one of %s", in.Voice, strings.Join(voice.VoiceIDs(), ", "))
				}
				v = voice.VoiceByID(in.Voice)
			}
			text := strings.TrimSpace(in.Text)
			if text == "" {
				text = "Hi, I'm " + v.Name + "."
				if v.ID == "mac" {
					text = "Hi, this is your Mac's voice."
				}
			}
			voices := s.VoicesFor("")
			voices["kokoro"] = v.ID
			it := voice.Item{Text: text, Source: "test", Engine: in.Engine, Options: voice.SpeakOptions{Voices: voices, Speed: s.Speed}}
			id, err := c.Deps.Voice.SpeakNow(it)
			if err != nil {
				return VoiceSpeakOut{}, err
			}
			out := VoiceSpeakOut{ID: id, Position: 1, Queued: true}
			if in.Wait {
				wctx, cancel := context.WithTimeout(ctx, 40*time.Second)
				defer cancel()
				h, ok := c.Deps.Voice.Outcome(wctx, id)
				if !ok {
					out.Outcome, out.Error = "failed", "the line did not finish within 40 seconds"
				} else {
					out.Outcome, out.Engine, out.Error = h.Outcome, h.Engine, h.Error
				}
				out.Note = voiceNote(ctx, out, v)
			}
			return out, nil
		})

	Register(r, Spec{Name: "voice_voices", Description: "The voices to choose from, by friendly name, with whether each is ready on this Mac or still downloading. Hadron fetches its voices by itself; the Mac voice is always ready."},
		func(ctx context.Context, c *Call, in struct{}) (VoiceVoicesOut, error) {
			s := VoiceSettings(c.Store)
			st := voice.ModelStatus{Installed: true}
			if k := c.Deps.VoiceKokoro; k != nil && s.KokoroURL == "" {
				st = k.Status()
			}
			out := VoiceVoicesOut{Chosen: s.Voice, Voices: []VoiceChoice{}}
			for _, v := range voice.Voices {
				ch := VoiceChoice{ID: v.ID, Name: v.Name, Ready: true}
				if v.Engine == "kokoro" {
					ch.Ready = st.Installed
					ch.Downloading = st.Installing
					if st.Total > 0 {
						ch.Progress = float64(st.Done) / float64(st.Total)
					}
				}
				out.Voices = append(out.Voices, ch)
			}
			return out, nil
		})

	Register(r, Spec{Name: "voice_devices", Description: "The Mac's microphones and speakers now, each by uid and name, with the system default, whether a speaker is headphones, and the ones chosen in the voice settings (empty is the system default). A chosen device that is not connected is listed as missing and the default is used."},
		func(ctx context.Context, c *Call, in struct{}) (VoiceDevicesOut, error) {
			if c.Deps.VoiceDevices == nil {
				return VoiceDevicesOut{}, errors.New("audio devices are not available here")
			}
			l, err := c.Deps.VoiceDevices(ctx)
			if err != nil {
				return VoiceDevicesOut{}, err
			}
			s := VoiceSettings(c.Store)
			return DevicesOut(l, s), nil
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

func registerVoiceModels(r *Registry) {
	Register(r, Spec{Name: "voice_model_status", Description: "The listening model (speech to text: whisper small.en, about 190 MB, plus a small voice-activity model): state ready, downloading, failed or missing; percent; on a failure a plain error, the underlying detail and the host it came from; each file's size against its pin and whether its sha256 was verified; a model file chosen instead; and the speech worker's process while it runs. Downloads are checked against pinned sizes and sha256, retried three times and resumed; a damaged file is deleted, never used."},
		func(ctx context.Context, c *Call, in struct{}) (DictationStatus, error) {
			return dictationStatus(c, VoiceSettings(c.Store)), nil
		})

	Register(r, Spec{Name: "voice_model_install", Description: "Download the speech model for dictation (about 190 MB) in the background, checking its pinned sha256. It returns at once; voice_model_status shows the progress. Only the user and the planner may.",
		Mutates: true, Entities: []string{"settings"}},
		func(ctx context.Context, c *Call, in struct{}) (DictationStatus, error) {
			if err := userOrPlanner(c, "install the speech model"); err != nil {
				return DictationStatus{}, err
			}
			if c.Deps.VoiceModels == nil {
				return DictationStatus{}, errors.New("dictation is not available here")
			}
			c.Deps.VoiceModels.Install()
			return dictationStatus(c, VoiceSettings(c.Store)), nil
		})

	Register(r, Spec{Name: "voice_model_remove", Description: "Delete the downloaded speech model, or stop a download. Dictation then needs it installed again or another model file. Only the user and the planner may.",
		Mutates: true, Entities: []string{"settings"}},
		func(ctx context.Context, c *Call, in struct{}) (DictationStatus, error) {
			if err := userOrPlanner(c, "remove the speech model"); err != nil {
				return DictationStatus{}, err
			}
			if c.Deps.VoiceModels == nil {
				return DictationStatus{}, errors.New("dictation is not available here")
			}
			if err := c.Deps.VoiceModels.Remove(); err != nil {
				return DictationStatus{}, err
			}
			return dictationStatus(c, VoiceSettings(c.Store)), nil
		})
}

// voiceNote is one plain line for the user about a test, or "" when all is well. It never shows
// a URL, a path or an error trace: the detail stays in voice_history.
func voiceNote(ctx context.Context, out VoiceSpeakOut, chosen voice.Voice) string {
	switch out.Outcome {
	case "spoken":
		if macSoundOff(ctx) {
			return "Your Mac's sound is off."
		}
		if chosen.Engine == "kokoro" && out.Engine == "say" {
			return chosen.Name + " is still getting ready, so the Mac voice spoke for now."
		}
		return ""
	case "stopped":
		return ""
	}
	return "Hadron couldn't speak just now."
}

// macSoundOff reads the output volume; muted or at zero means nothing will be heard.
var macSoundOff = func(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	b, err := exec.CommandContext(cctx, "/usr/bin/osascript", "-e", "set v to get volume settings", "-e", "(output muted of v as text) & \" \" & (output volume of v as text)").Output()
	if err != nil {
		return false
	}
	f := strings.Fields(string(b))
	return len(f) == 2 && (f[0] == "true" || f[1] == "0")
}
