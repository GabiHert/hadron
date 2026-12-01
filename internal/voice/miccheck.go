package voice

import (
	"context"
	"io"
	"time"
)

// MicLevel is one reading of a microphone check: how loud it is now and at most so far.
type MicLevel struct {
	// Level and Peak are 0 to 1 (RMS, scaled like the conversation orb's level).
	Level float64 `json:"level"`
	Peak  float64 `json:"peak"`
	// Sound is true once the microphone gave anything above digital silence.
	Sound bool `json:"sound"`
	// Done is the last reading; Error says why the microphone did not start (it names the
	// device and the stage), and Input is the microphone the helper opened.
	Done  bool   `json:"done"`
	Error string `json:"error,omitempty"`
	Input string `json:"input,omitempty"`
}

// CheckMic runs the microphone test: it opens m, gives readings for listen after the first
// audio (a helper trying several microphones may take a while to start), and a last reading
// with Done, plus the microphone in use or why none started.
func CheckMic(ctx context.Context, m Mic, listen time.Duration, emit func(MicLevel)) MicLevel {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r, err := m.Start(ctx)
	if err != nil {
		l := MicLevel{Done: true, Error: err.Error()}
		emit(l)
		return l
	}
	var last MicLevel
	meterMic(ctx, r, listen, func(l MicLevel) {
		last = l
		if !l.Done {
			emit(l)
		}
	})
	// Ending ctx asks the helper to stop; Close then waits for it and says why it failed, if it did.
	cancel()
	if cerr := r.Close(); cerr != nil {
		last.Error = cerr.Error()
	}
	if n, ok := r.(interface{ InputName() string }); ok {
		last.Input = n.InputName()
	}
	last.Done = true
	emit(last)
	return last
}

// MeterMic reads 16 kHz mono s16le from r until ctx ends or r does, and gives a reading about
// every 100 ms, then a last one with Done. A microphone macOS gives Hadron no sound from reads
// as zeros: Sound stays false.
func MeterMic(ctx context.Context, r io.Reader, emit func(MicLevel)) { meterMic(ctx, r, 0, emit) }

// meterMic is MeterMic that ends listen after the first audio (0: when r or ctx ends).
func meterMic(ctx context.Context, r io.Reader, listen time.Duration, emit func(MicLevel)) {
	var cur MicLevel
	var deadline <-chan time.Time
	frames := make(chan []byte, 16)
	go func() {
		defer close(frames)
		for {
			f := make([]byte, frameBytes)
			if _, err := io.ReadFull(r, f); err != nil {
				return
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var level float64
	for {
		select {
		case <-ctx.Done():
			cur.Done = true
			emit(cur)
			return
		case <-deadline:
			cur.Done = true
			emit(cur)
			return
		case f, ok := <-frames:
			if !ok {
				cur.Done = true
				emit(cur)
				return
			}
			if deadline == nil && listen > 0 {
				deadline = time.After(listen)
			}
			rms := RMS(f)
			if rms > micSilentRMS {
				cur.Sound = true
			}
			// The same scale as the orb: speech near 0.1 RMS reads near full.
			l := min(1, rms*8)
			level = max(l, level*0.7)
			cur.Peak = max(cur.Peak, l)
		case <-tick.C:
			cur.Level = level
			emit(cur)
		}
	}
}
