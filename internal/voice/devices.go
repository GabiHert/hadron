package voice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// AudioDevice is a microphone or a speaker, named by its UID, which stays the same across
// restarts and replugging.
type AudioDevice struct {
	UID       string `json:"uid"`
	Name      string `json:"name"`
	Transport string `json:"transport" jsonschema:"builtin, usb, bluetooth, virtual, display, airplay or other"`
	Default   bool   `json:"default" jsonschema:"the system default"`
	// Headphones is true for an output worn on the head: no sound leaks into the microphone.
	Headphones bool `json:"headphones,omitempty"`
}

// DeviceList is the Mac's microphones and speakers now.
type DeviceList struct {
	Inputs  []AudioDevice `json:"inputs"`
	Outputs []AudioDevice `json:"outputs"`
}

// pick is the device with uid, or the default when uid is empty or not connected.
func pick(list []AudioDevice, uid string) (AudioDevice, bool) {
	if uid != "" {
		for _, d := range list {
			if d.UID == uid {
				return d, true
			}
		}
	}
	for _, d := range list {
		if d.Default {
			return d, true
		}
	}
	return AudioDevice{}, false
}

// Input is the microphone in use for the chosen uid: it, or the default when it is not connected.
func (l DeviceList) Input(uid string) (AudioDevice, bool) { return pick(l.Inputs, uid) }

// Output is the speaker in use for the chosen uid, as Input.
func (l DeviceList) Output(uid string) (AudioDevice, bool) { return pick(l.Outputs, uid) }

// Devices lists the microphones and speakers. It needs no permission.
func (m HelperMic) Devices(ctx context.Context) (DeviceList, error) {
	if _, err := os.Stat(m.Bin); err != nil {
		return DeviceList{}, fmt.Errorf("the microphone helper is missing (%s)", m.Bin)
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, m.Bin, "devices").Output()
	if err != nil {
		return DeviceList{}, fmt.Errorf("could not list the audio devices: %w", err)
	}
	var l DeviceList
	if err := json.Unmarshal(out, &l); err != nil {
		return DeviceList{}, fmt.Errorf("could not read the audio devices: %w", err)
	}
	return l, nil
}

// DeviceWatch keeps the device list current while someone looks at it: the helper runs while
// at least one Hold is open, and OnChange gets the list at the start and on every change
// (a device plugged in or out, headphones in the jack, a new system default).
type DeviceWatch struct {
	Bin      string
	OnChange func(DeviceList)

	mu     sync.Mutex
	holds  int
	stdin  io.WriteCloser
	cmd    *exec.Cmd
	exited chan struct{}
	last   DeviceList
	have   bool
}

// Hold starts watching if nobody was; release stops it when the last holder lets go.
func (w *DeviceWatch) Hold() (release func(), err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.holds == 0 {
		if err := w.startLocked(); err != nil {
			return func() {}, err
		}
	}
	w.holds++
	var once sync.Once
	return func() { once.Do(w.release) }, nil
}

func (w *DeviceWatch) release() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.holds--
	if w.holds <= 0 {
		w.holds = 0
		w.stopLocked()
	}
}

// Last is the newest list seen while watching.
func (w *DeviceWatch) Last() (DeviceList, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last, w.have
}

func (w *DeviceWatch) startLocked() error {
	if _, err := os.Stat(w.Bin); err != nil {
		return fmt.Errorf("the microphone helper is missing (%s)", w.Bin)
	}
	cmd := exec.Command(w.Bin, "devices", "--watch")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not watch the audio devices: %w", err)
	}
	exited := make(chan struct{})
	w.cmd, w.stdin, w.exited = cmd, stdin, exited
	go func() {
		defer close(exited)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			var l DeviceList
			if json.Unmarshal(sc.Bytes(), &l) != nil {
				continue
			}
			w.mu.Lock()
			w.last, w.have = l, true
			w.mu.Unlock()
			if w.OnChange != nil {
				w.OnChange(l)
			}
		}
		_ = cmd.Wait()
	}()
	return nil
}

// stopLocked closes the helper's stdin, which ends it; one that does not is killed by its pid.
func (w *DeviceWatch) stopLocked() {
	if w.cmd == nil {
		return
	}
	cmd, stdin, exited := w.cmd, w.stdin, w.exited
	w.cmd, w.stdin, w.exited = nil, nil, nil
	_ = stdin.Close()
	go func() {
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
		}
	}()
}

// Close stops watching whoever holds it.
func (w *DeviceWatch) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.holds = 0
	w.stopLocked()
}

// DevicePlayer plays on the chosen speaker. With none chosen it plays through Default (afplay,
// which can only use the system default); with one it plays through the helper.
type DevicePlayer struct {
	Default Player
	Bin     string
	// Output is the chosen speaker's UID, read for each play; empty is the system default.
	Output  func() string
	OnLevel func(float64)
	// Slack is added to the file's length before the watchdog stops a stuck playback.
	Slack time.Duration
}

func (p *DevicePlayer) Play(ctx context.Context, path string, volume float64) error {
	uid := ""
	if p.Output != nil {
		uid = p.Output()
	}
	if uid == "" {
		return p.Default.Play(ctx, path, volume)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	length, err := WAVDuration(data)
	if err != nil {
		return fmt.Errorf("cannot play %s: %w", path, err)
	}
	slack := p.Slack
	if slack <= 0 {
		slack = 5 * time.Second
	}
	volume = min(max(volume, 0), 1)
	cmd := exec.Command(p.Bin, "play", "--output", uid, "--volume", strconv.FormatFloat(volume, 'f', 2, 64), path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not play speech: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if p.OnLevel != nil {
		stopLevels := make(chan struct{})
		defer close(stopLevels)
		go playLevels(data, p.OnLevel, stopLevels)
	}
	// Closing stdin stops the helper; one that does not within a second is killed by its pid.
	stop := func() {
		_ = stdin.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	watchdog := time.NewTimer(length + slack)
	defer watchdog.Stop()
	select {
	case err := <-done:
		_ = stdin.Close()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return fmt.Errorf("the speaker could not play: exit %d", ee.ExitCode())
			}
			return fmt.Errorf("the speaker could not play: %w", err)
		}
		return nil
	case <-ctx.Done():
		stop()
		return ctx.Err()
	case <-watchdog.C:
		stop()
		return errPlaybackStuck
	}
}
