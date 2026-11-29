package voice

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// A Player plays one WAV file to the end, or until ctx is cancelled.
type Player interface {
	Play(ctx context.Context, path string, volume float64) error
}

// AfplayPlayer plays with macOS afplay, as Hadron's chimes do. It stops only the exact process
// it started, never one found by name.
type AfplayPlayer struct {
	// Bin is the afplay binary; tests point it at a fake.
	Bin string
	// Slack is added to the file's length before the watchdog stops a stuck playback.
	Slack time.Duration
	// OnLevel, when set, gets the loudness (0 to 1) about 20 times a second while it plays, and 0
	// at the end: the title-bar speaker's level meter. It is read from the file, not the device.
	OnLevel func(float64)

	mu  sync.Mutex
	pid int
}

// errPlaybackStuck is returned when afplay runs well past the file's length.
var errPlaybackStuck = errors.New("playback did not finish in time and was stopped")

func (p *AfplayPlayer) Play(ctx context.Context, path string, volume float64) error {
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
	bin := p.Bin
	if bin == "" {
		bin = "/usr/bin/afplay"
	}
	volume = min(max(volume, 0), 1)
	cmd := exec.Command(bin, "-v", strconv.FormatFloat(volume, 'f', 2, 64), path)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not play speech: %w", err)
	}
	p.mu.Lock()
	p.pid = cmd.Process.Pid
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.pid = 0
		p.mu.Unlock()
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	if p.OnLevel != nil {
		stopLevels := make(chan struct{})
		defer close(stopLevels)
		go playLevels(data, p.OnLevel, stopLevels)
	}
	watchdog := time.NewTimer(length + slack)
	defer watchdog.Stop()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("afplay failed: %w", err)
		}
		return nil
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return ctx.Err()
	case <-watchdog.C:
		_ = cmd.Process.Kill()
		<-done
		return errPlaybackStuck
	}
}

// PID is the afplay process playing now, or 0.
func (p *AfplayPlayer) PID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pid
}

// playLevels walks a WAV's 16-bit samples in step with the clock and reports their loudness.
func playLevels(data []byte, onLevel func(float64), stop <-chan struct{}) {
	defer onLevel(0)
	pcm, rate, ch := wavPCM16(data)
	if rate == 0 || ch == 0 {
		return
	}
	frame := 2 * ch
	start := time.Now()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		at := int(time.Since(start).Seconds()*float64(rate)) * frame
		end := at + rate/20*frame
		if at >= len(pcm) {
			return
		}
		end = min(end, len(pcm))
		onLevel(min(1, RMS(pcm[at:end])*3))
	}
}

// wavPCM16 finds the data of a 16-bit PCM WAV, with its rate and channel count; zero when the
// file is something else.
func wavPCM16(b []byte) ([]byte, int, int) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, 0
	}
	var rate, ch, bits int
	for off := 12; off+8 <= len(b); {
		id := string(b[off : off+4])
		size := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		body := off + 8
		switch id {
		case "fmt ":
			if body+16 > len(b) {
				return nil, 0, 0
			}
			ch = int(binary.LittleEndian.Uint16(b[body+2:]))
			rate = int(binary.LittleEndian.Uint32(b[body+4:]))
			bits = int(binary.LittleEndian.Uint16(b[body+14:]))
		case "data":
			if bits != 16 {
				return nil, 0, 0
			}
			end := min(body+size, len(b))
			if size == 0 || size == 0x7FFFFFFF {
				end = len(b)
			}
			return b[body:end], rate, ch
		}
		next := body + size + size%2
		if next <= off {
			break
		}
		off = next
	}
	return nil, 0, 0
}
