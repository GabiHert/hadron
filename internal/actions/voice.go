package actions

import (
	"encoding/json"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/GabiHert/hadron/internal/voice"
)

// SettingVoice holds the voice settings as one JSON object.
const SettingVoice = "voice"

// EventVoiceState is the Wails event that carries voice.State on every change; EventVoiceLevel
// carries the loudness (0 to 1) about 20 times a second while speaking, for the level meter;
// EventVoicePrep carries the download of Hadron's own voice.
const (
	EventVoiceState = "voice:state"
	EventVoiceLevel = "voice:level"
	EventVoicePrep  = "voice:prep"
)

// doneBatchWait is how long finished cards are gathered into one spoken line.
const doneBatchWait = 4 * time.Second

// VoiceSettings reads the voice settings, with the defaults for what is unset.
func VoiceSettings(st *store.Store) voice.Settings {
	raw, err := st.Settings.Get(SettingVoice)
	if err != nil || len(raw) == 0 {
		return voice.Defaults()
	}
	var s voice.Settings
	if json.Unmarshal(raw, &s) != nil {
		return voice.Defaults()
	}
	return s.Normalize()
}

// VoiceEngines builds the engines in the order the settings give. Kokoro is Hadron's own voice
// (own), unless the advanced kokoro_url override names a server. say is always there.
func VoiceEngines(s voice.Settings, own voice.Engine) []voice.Engine {
	var out []voice.Engine
	for _, name := range s.Engines {
		switch name {
		case "kokoro":
			if s.KokoroURL != "" {
				out = append(out, voice.KokoroEngine{BaseURL: s.KokoroURL})
			} else if own != nil {
				out = append(out, own)
			}
		case "say":
			out = append(out, voice.SayEngine{})
		}
	}
	return out
}

// NewDoneBatch gathers finished cards per workspace into one line, spoken when the burst ends.
func NewDoneBatch(deps func() Deps) *voice.Batch {
	return &voice.Batch{Wait: doneBatchWait, Flush: func(workspaceID string, labels []string) {
		d := deps()
		speakItem(d, voice.Event{Kind: voice.EventDone, WorkspaceID: workspaceID}, voice.Item{Text: voice.DoneLine(labels), Priority: voice.Low, Source: voice.EventDone, WorkspaceID: workspaceID}, true)
	}}
}

// focused reports whether Hadron's window has the focus, as the window last said.
func focused(deps Deps) bool {
	return deps.Notifications != nil && deps.Notifications.Presence().Focused
}

// speakItem speaks it when the settings allow ev. decided skips the check, for a batch whose
// parts were already checked. It says why when it does not speak.
func speakItem(deps Deps, ev voice.Event, it voice.Item, decided bool) (string, int, string) {
	if deps.Voice == nil {
		return "", 0, "voice is not available here"
	}
	s := VoiceSettings(deps.Store)
	// A conversation the user started speaks its own chat's replies whatever the switches say,
	// and holds everything else for one line when it ends.
	if talk := deps.VoiceTalk; talk != nil && !ev.Force {
		if talk.Claims(it) {
			it.Priority = voice.High
			it.Options = voice.SpeakOptions{Voices: s.VoicesFor(it.WorkspaceID), Speed: s.Speed}
			id, pos, err := deps.Voice.Enqueue(it)
			if err != nil {
				return "", 0, err.Error()
			}
			return id, pos, ""
		}
		if talk.Hold(it) {
			return "", 0, "held until the conversation ends"
		}
	}
	ev.Focused = focused(deps)
	if !decided {
		if ok, why := s.Decide(ev, time.Now()); !ok {
			return "", 0, why
		}
	}
	if it.WorkspaceID != "" && !ev.Force {
		if active := activeWorkspace(deps.Store); active != "" && active != it.WorkspaceID {
			if name := workspaceName(deps.Store, it.WorkspaceID); name != "" {
				it.Text = name + ": " + it.Text
			}
		}
	}
	it.Options = voice.SpeakOptions{Voices: s.VoicesFor(it.WorkspaceID), Speed: s.Speed}
	var (
		id  string
		pos int
		err error
	)
	if ev.Force {
		id, err = deps.Voice.SpeakNow(it)
		pos = 1
	} else {
		id, pos, err = deps.Voice.Enqueue(it)
	}
	if err != nil {
		return "", 0, err.Error()
	}
	return id, pos, ""
}

// activeWorkspace is the workspace the window shows, or "".
func activeWorkspace(st *store.Store) string {
	raw, err := st.Settings.Get(SettingActiveWorkspace)
	if err != nil {
		return ""
	}
	var id string
	_ = json.Unmarshal(raw, &id)
	return id
}

// speakQuestion says a card's new question; it is dropped if answered before its turn.
func speakQuestion(deps Deps, card domain.Card, q domain.Question) {
	st := deps.Store
	speakItem(deps, voice.Event{Kind: voice.EventQuestion, WorkspaceID: card.WorkspaceID}, voice.Item{
		Text: cardLabel(card) + " asks: " + q.Text, Priority: voice.High, Source: voice.EventQuestion,
		WorkspaceID: card.WorkspaceID, CardID: card.ID,
		Stale: func() bool { cur, err := st.Questions.Get(q.ID); return err != nil || cur.Status != "open" },
	}, false)
}

// speakGate says that a card waits for the user's go; it is dropped once the gate is gone.
func speakGate(deps Deps, card domain.Card, g domain.Gate) {
	st := deps.Store
	speakItem(deps, voice.Event{Kind: voice.EventGate, WorkspaceID: card.WorkspaceID}, voice.Item{
		Text: cardLabel(card) + " waits for your go to " + g.Kind + ": " + g.Summary, Priority: voice.High, Source: voice.EventGate,
		WorkspaceID: card.WorkspaceID, CardID: card.ID,
		Stale: func() bool { _, err := st.Gates.Get(g.ID); return err != nil },
	}, false)
}

// speakPlannerReply reads a planner reply under the reply mode.
func speakPlannerReply(deps Deps, workspaceID string, card *domain.Card, m domain.Message) {
	it := voice.Item{Text: m.Text, Priority: voice.Normal, Source: voice.EventPlannerReply, WorkspaceID: workspaceID, MessageID: m.ID}
	if card != nil {
		it.CardID = card.ID
	}
	speakItem(deps, voice.Event{Kind: voice.EventPlannerReply, WorkspaceID: workspaceID}, it, false)
}

// speakReport says a card's done or blocked report. Done cards are gathered into one line.
func speakReport(deps Deps, card domain.Card, kind, text string) {
	if talk := deps.VoiceTalk; talk != nil && deps.Voice != nil {
		if b, ok := talk.Active(); ok && b.CardID == card.ID {
			// Talking about this card: every report on it is the answer.
			speakItem(deps, voice.Event{Kind: voice.EventBlocked, WorkspaceID: card.WorkspaceID}, voice.Item{
				Text: text, Priority: voice.High, Source: "report", WorkspaceID: card.WorkspaceID, CardID: card.ID,
			}, true)
			return
		}
	}
	if kind != "done" && kind != "blocked" {
		return
	}
	if kind == "done" {
		if deps.VoiceDone == nil || deps.Voice == nil {
			return
		}
		s := VoiceSettings(deps.Store)
		if ok, _ := s.Decide(voice.Event{Kind: voice.EventDone, WorkspaceID: card.WorkspaceID, Focused: focused(deps)}, time.Now()); ok {
			deps.VoiceDone.Add(card.WorkspaceID, cardLabel(card))
		}
		return
	}
	speakItem(deps, voice.Event{Kind: voice.EventBlocked, WorkspaceID: card.WorkspaceID}, voice.Item{
		Text: cardLabel(card) + " is blocked: " + text, Priority: voice.Normal, Source: voice.EventBlocked,
		WorkspaceID: card.WorkspaceID, CardID: card.ID,
	}, false)
}
