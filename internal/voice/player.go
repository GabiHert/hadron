package voice

import (
	"context"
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
