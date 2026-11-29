package usage

import (
	"context"
	"sync"
	"time"
)

// Interval is how often the sampler reads memory.
const Interval = 5 * time.Second

// Sampler reads memory on a timer and keeps the latest reading, so asking for it is free.
type Sampler struct {
	input func() Input
	now   func() time.Time

	run sync.Mutex // one reading at a time
	r   reader

	mu     sync.Mutex
	latest Snapshot
	have   bool
	peaks  map[string]uint64 // by session id, since Hadron started
}

// NewSampler returns a sampler that reads src and attributes against what input returns.
func NewSampler(src Source, input func() Input) *Sampler {
	return &Sampler{input: input, now: time.Now, r: reader{src: src, cache: map[key]execInfo{}}, peaks: map[string]uint64{}}
}

// Sample takes a reading now and keeps it.
func (s *Sampler) Sample() Snapshot {
	s.run.Lock()
	snap := s.r.read(s.input(), s.now())
	s.run.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	live := map[string]bool{}
	for i := range snap.Sessions {
		g := &snap.Sessions[i]
		live[g.SessionID] = true
		if g.Footprint > s.peaks[g.SessionID] {
			s.peaks[g.SessionID] = g.Footprint
		}
		g.Peak = s.peaks[g.SessionID]
	}
	for id := range s.peaks {
		if !live[id] {
			delete(s.peaks, id)
		}
	}
	s.latest, s.have = snap, true
	return snap
}

// Latest is the newest reading, taken now when there is none yet or it is older than maxAge.
func (s *Sampler) Latest(maxAge time.Duration) Snapshot {
	s.mu.Lock()
	snap, have := s.latest, s.have
	s.mu.Unlock()
	if !have || s.now().Sub(snap.At) > maxAge {
		return s.Sample()
	}
	return snap
}

// Footprint is the memory of a running session's process tree in the latest reading, in bytes;
// 0 when it is not known.
func (s *Sampler) Footprint(sessionID string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.latest.Sessions {
		if g.SessionID == sessionID {
			return g.Footprint
		}
	}
	return 0
}

// Run samples every interval until ctx ends.
func (s *Sampler) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		s.Sample()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
