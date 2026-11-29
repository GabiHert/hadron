package app

import (
	"context"

	"github.com/GabiHert/hadron/internal/voice"
)

// eventVoiceDevices carries the device list to the Microphone and Speaker pickers.
const eventVoiceDevices = "voice:devices"

// listDevices is the newest list the watcher saw, or a fresh one from the helper.
func (a *App) listDevices(ctx context.Context) (voice.DeviceList, error) {
	if l, ok := a.devices.Last(); ok && a.watchingDevices() {
		return l, nil
	}
	return voice.HelperMic{Bin: helperPath("hadron-mic")}.Devices(ctx)
}

func (a *App) watchingDevices() bool {
	a.devMu.Lock()
	defer a.devMu.Unlock()
	return a.devRelease != nil
}

// VoiceDevicesWatch keeps the device list current while a picker is open (on) and stops when the
// last one closes (off). The list arrives as the voice:devices event. Window-only: it only lists
// devices, but it has no use for an agent.
func (a *App) VoiceDevicesWatch(on bool) error {
	a.devMu.Lock()
	defer a.devMu.Unlock()
	if on {
		if a.devRelease != nil {
			return nil
		}
		release, err := a.devices.Hold()
		if err != nil {
			return err
		}
		a.devRelease = release
		return nil
	}
	if a.devRelease != nil {
		a.devRelease()
		a.devRelease = nil
	}
	return nil
}
