package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/GabiHert/hadron/internal/voice"
)

// eventConversation carries the conversation's state to the orb.
const eventConversation = "voice:conversation"

func newConversation(a *App, st *store.Store) *voice.Conversation {
	return &voice.Conversation{
		Open: func(ctx context.Context) (voice.Duplex, error) {
			// A check without anyone's microphone: a recorded line stands in for the user.
			if f := os.Getenv("HADRON_VOICE_MIC_FILE"); f != "" {
				return voice.NewFileDuplex(ctx, f)
			}
			s := actions.VoiceSettings(st)
			// Headphones need no echo cancellation: nothing Hadron says reaches the microphone,
			// so voice processing is skipped (it fails on some Bluetooth setups, and puts
			// Bluetooth headphones in call mode).
			worn := false
			if l, lerr := a.listDevices(ctx); lerr == nil {
				out, okOut := l.Output(s.OutputDevice)
				if okOut && out.Headphones {
					worn = true
				}
				in, _ := l.Input(s.InputDevice)
				a.log.Info("conversation devices", "input", in.Name, "input_transport", in.Transport, "input_chosen", s.InputDevice != "",
					"output", out.Name, "output_transport", out.Transport, "headphones", worn)
			}
			d, err := voice.HelperDuplex{Bin: helperPath("hadron-mic"), Input: s.InputDevice, Output: s.OutputDevice, Plain: worn}.Start(ctx)
			if err != nil {
				a.log.Warn("conversation microphone failed", "err", err)
				return nil, err
			}
			if n, ok := d.(interface{ InputName() string }); ok {
				a.log.Info("conversation microphone in use", "input", n.InputName())
			}
			// Without echo cancellation the conversation takes turns, unless the speaker is
			// headphones.
			if worn {
				return voice.Worn(d), nil
			}
			return d, nil
		},
		Speech:  a.voice,
		Router:  a.router,
		OnLevel: func(l float64) { a.emit(actions.EventVoiceLevel, l) },
		Transcribers: func() []voice.Transcriber {
			return a.dict.dict.Transcribers()
		},
		// The speech model loads while the user starts talking; the first time, it downloads.
		Prepare: func() {
			s := actions.VoiceSettings(st)
			a.dict.configure(s)
			if s.SttModel == "" && !a.dict.models.Installed() {
				a.dict.models.Install()
			}
			go a.dict.worker.Warm()
		},
		Send: func(b voice.Binding, text string) error {
			channel := "planner"
			if b.CardID != "" {
				channel = "card:" + b.CardID
			}
			args, _ := json.Marshal(actions.ChatUserSendIn{WorkspaceID: b.WorkspaceID, Channel: channel, Text: text, Via: "voice"})
			out, err := a.Invoke("chat_send", string(args))
			if err != nil {
				return err
			}
			var m domain.Message
			if json.Unmarshal([]byte(out), &m) == nil && !m.Delivered {
				if m.Reason == "planner_not_running" {
					return errors.New("The planner isn't running. Start it, then talk again.")
				}
				return errors.New("The planner didn't get that.")
			}
			return nil
		},
		Say: func(text string) {
			s := actions.VoiceSettings(st)
			_, _, _ = a.voice.Enqueue(voice.Item{Text: text, Priority: voice.High, Source: "speak", Options: voice.SpeakOptions{Voices: s.VoicesFor(""), Speed: s.Speed}})
		},
		// The waiting lines ("One moment.") in the chosen voice, rendered when a conversation starts.
		Render: func(ctx context.Context, text string) ([]byte, error) {
			s := actions.VoiceSettings(st)
			path, err := a.voice.Render(ctx, text, voice.SpeakOptions{Voices: s.VoicesFor(""), Speed: s.Speed})
			if err != nil {
				return nil, err
			}
			defer os.Remove(path)
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			return voice.DuplexPCM(data, s.Volume)
		},
		// Only Hadron's own voice has a worker to load; the Mac voice needs nothing.
		Wake: func() {
			s := actions.VoiceSettings(st)
			if s.KokoroURL == "" && voice.VoiceByID(s.Voice).Engine == "kokoro" {
				a.kokoro.Warm()
			}
		},
		// The voice helper answers status questions and small talk; the rest goes to the planner.
		Helper:   a.voiceHelper,
		OnState:  func(cs voice.ConversationState) { a.emit(eventConversation, cs) },
		Log:      func(msg string, kv ...any) { a.log.Info(msg, kv...) },
		Idle:     5 * time.Minute,
		Language: "en",
	}
}

// ConversationStart starts a hands-free conversation with the planner (cardID empty) or about a
// card. Only the window calls it, from the conversation button; it is not an action, so no agent
// can open the microphone.
func (a *App) ConversationStart(workspaceID, cardID, label string) error {
	if workspaceID == "" {
		return errors.New("no workspace is open")
	}
	if err := a.listenReady(); err != nil {
		return err
	}
	a.MicTestStop()
	return a.talk.Start(voice.Binding{WorkspaceID: workspaceID, CardID: cardID, Label: label})
}

// ConversationStop ends the conversation.
func (a *App) ConversationStop() {
	a.talk.Stop("")
}

// ConversationState is the conversation's state now, for a window that just loaded.
func (a *App) ConversationState() voice.ConversationState {
	return a.talk.State()
}
