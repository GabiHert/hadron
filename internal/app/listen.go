package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/voice"
)

// eventMicLevel carries the microphone check's readings to the speaker menu.
const eventMicLevel = "voice:miclevel"

// listenReady is the check before Hadron listens (a conversation or dictation): a speech server
// or a chosen model file needs nothing; otherwise the downloaded model must be there and match
// its pins. When it is not, the download starts (or goes on) and the error says how it goes, so
// the microphone never opens with nothing to turn speech into text.
func (a *App) listenReady() error {
	s := actions.VoiceSettings(a.st)
	if s.SttURL != "" {
		return nil
	}
	if s.SttModel != "" {
		if _, err := os.Stat(s.SttModel); err != nil {
			return fmt.Errorf("The listening model you chose is missing (%s). Pick another in Settings → General → Voice.", s.SttModel)
		}
		return nil
	}
	ok, st := a.dict.models.Ensure()
	if ok {
		return nil
	}
	if st.State == "failed" && st.Error != "" {
		return errors.New(st.Error)
	}
	return fmt.Errorf("Hadron is getting its listening model (%d%%). It can listen once that's done.", st.Percent)
}

// micCheck is the speaker menu's microphone test: one at a time.
var micCheck struct {
	mu     sync.Mutex
	cancel context.CancelFunc
}

// MicTest opens the chosen microphone for a few seconds and sends its level (voice:miclevel), so
// the user can see whether Hadron hears anything. Only the window calls it, from the speaker
// menu; it is not an action, so no agent can open the microphone.
func (a *App) MicTest() error {
	if a.talk.State().State != "off" {
		return errors.New("A conversation is using the microphone.")
	}
	a.MicTestStop()
	// Room for the helper to try several microphones before the 5 s of listening.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	micCheck.mu.Lock()
	micCheck.cancel = cancel
	micCheck.mu.Unlock()
	if perm, err := (voice.HelperMic{Bin: helperPath("hadron-mic")}).Permission(ctx); err == nil && (perm == "denied" || perm == "restricted") {
		cancel()
		return errors.New("macOS doesn't let Hadron use the microphone: allow it in System Settings → Privacy & Security → Microphone.")
	}
	go func() {
		defer cancel()
		last := voice.CheckMic(ctx, a.dict.dict.Mic, 5*time.Second, func(l voice.MicLevel) { a.emit(eventMicLevel, l) })
		a.log.Info("microphone test", "chosen", actions.VoiceSettings(a.st).InputDevice, "input", last.Input, "sound", last.Sound, "peak", last.Peak, "error", last.Error)
	}()
	return nil
}

// MicTestStop ends the microphone test.
func (a *App) MicTestStop() {
	micCheck.mu.Lock()
	c := micCheck.cancel
	micCheck.cancel = nil
	micCheck.mu.Unlock()
	if c != nil {
		c()
	}
}
