package usage

import (
	"errors"
	"fmt"
	"syscall"
	"time"
)

// StopGrace is how long a stopped process gets after SIGTERM before it is killed. Tests shorten it.
var StopGrace = 3 * time.Second

// Signaller sends a signal to one process. Tests fake it.
type Signaller func(pid int, sig syscall.Signal) error

// ErrNotLeftover says the process to stop is not one a card left running.
var ErrNotLeftover = errors.New("not a process a card left running")

// Stop ends one process a card left running, named by its pid and start time: SIGTERM, then
// SIGKILL if it is still there after StopGrace. Only that process gets the signals, never its
// group and never anything found by name; its children usually end with it, and any that stay are
// listed again. It refuses a process that is not in the latest reading's leftovers, and checks the
// start time before each signal so a reused pid is never hit.
func (s *Sampler) Stop(pid int, start int64, signal Signaller) (Leftover, error) {
	snap := s.Latest(Interval)
	var found *Leftover
	for i := range snap.Left {
		if snap.Left[i].PID == pid && snap.Left[i].Start == start {
			found = &snap.Left[i]
		}
	}
	if found == nil {
		return Leftover{}, fmt.Errorf("process %d is %w. memory_status lists those under left", pid, ErrNotLeftover)
	}
	if signal == nil {
		signal = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
	}
	same := func() bool {
		for _, p := range s.r.src.Processes() {
			if p.PID == pid {
				return p.Start == start
			}
		}
		return false
	}
	if !same() {
		return *found, nil // already gone
	}
	if err := signal(pid, syscall.SIGTERM); err != nil {
		return *found, fmt.Errorf("could not stop %s (%d): %w", found.Name, pid, err)
	}
	deadline := s.now().Add(StopGrace)
	for s.now().Before(deadline) {
		if !same() {
			s.Sample()
			return *found, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if same() {
		if err := signal(pid, syscall.SIGKILL); err != nil {
			return *found, fmt.Errorf("could not kill %s (%d): %w", found.Name, pid, err)
		}
	}
	time.Sleep(200 * time.Millisecond)
	s.Sample()
	return *found, nil
}
