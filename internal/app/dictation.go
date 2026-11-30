package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/run"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/GabiHert/hadron/internal/voice"
)

// Events the window listens to while dictating and while the model downloads.
const (
	eventDictation  = "voice:dictation"
	eventVoiceModel = "voice:model"
)

// dictationTimeout bounds one transcription after the key is released.
const dictationTimeout = 60 * time.Second

// helperPath is a binary next to Hadron's own, in Contents/MacOS of the bundle.
func helperPath(name string) string {
	exe, err := os.Executable()
	if err != nil {
		return name
	}
	return filepath.Join(filepath.Dir(exe), name)
}

// dictationParts are the pieces of push-to-talk: the mic helper, the transcribers and the model.
type dictationParts struct {
	mu     sync.Mutex
	worker *voice.WorkerTranscriber
	models *voice.Models
	dict   *voice.Dictation
}

func newDictation(st *store.Store, emit func(string, any), speech *voice.Service, logf func(string)) *dictationParts {
	home := run.Home()
	p := &dictationParts{}
	p.models = &voice.Models{Dir: filepath.Join(home, "voice", "models"), OnProgress: func(s voice.ModelStatus) { emit(eventVoiceModel, s) }}
	p.worker = &voice.WorkerTranscriber{Bin: helperPath("hadron-stt"), Dir: filepath.Join(home, "voice", "tmp"), Idle: 30 * time.Second, Log: logf}
	p.dict = &voice.Dictation{
		Mic:      voice.HelperMic{Bin: helperPath("hadron-mic"), Device: func() string { return actions.VoiceSettings(st).InputDevice }},
		Language: "en",
		OnState:  func(s voice.DictationState) { emit(eventDictation, s) },
		// Hadron never listens while it talks: pressing the key stops the current line, and the
		// speech model starts loading while the user speaks.
		BeforeStart: func() {
			speech.Stop(false)
			s := actions.VoiceSettings(st)
			p.configure(s)
			// The first dictation fetches the speech model by itself; nothing to set up.
			if s.SttModel == "" && !p.models.Installed() {
				p.models.Install()
			}
			go p.worker.Warm()
		},
		Transcribers: func() []voice.Transcriber {
			s := actions.VoiceSettings(st)
			p.configure(s)
			var out []voice.Transcriber
			if s.SttURL != "" {
				out = append(out, voice.HTTPTranscriber{URL: s.SttURL})
			}
			return append(out, p.worker)
		},
	}
	return p
}

// configure points the worker at the chosen model; a change stops the running worker.
func (p *dictationParts) configure(s voice.Settings) {
	p.mu.Lock()
	defer p.mu.Unlock()
	model := s.SttModel
	if model == "" {
		model = p.models.Path(voice.SpeechModels[0])
	}
	vad := p.models.Path(voice.SpeechModels[1])
	if p.worker.Model != model || p.worker.VAD != vad {
		p.worker.Close()
		p.worker.Model, p.worker.VAD = model, vad
	}
}

// DictationStart opens the microphone for push-to-talk. Only the window calls it, from the
// dictation key or the mic button; it is not an action, so no agent can open the mic.
func (a *App) DictationStart() error {
	if err := a.listenReady(); err != nil {
		return err
	}
	a.MicTestStop()
	a.talk.Stop("")
	return a.dict.dict.Start()
}

// DictationStop closes the microphone and returns what was said; empty means nothing was heard.
func (a *App) DictationStop() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dictationTimeout)
	defer cancel()
	return a.dict.dict.Stop(ctx)
}

// DictationCancel closes the microphone and drops the audio.
func (a *App) DictationCancel() {
	a.dict.dict.Cancel()
}
