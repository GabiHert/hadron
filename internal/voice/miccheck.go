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
	// Done is the last reading; Error says why the check ended early.
	Done  bool   `json:"done"`
	Error string `json:"error,omitempty"`
}

// MeterMic reads 16 kHz mono s16le from r until ctx ends or r does, and gives a reading about
// every 100 ms, then a last one with Done. A microphone macOS gives Hadron no sound from reads
// as zeros: Sound stays false.
func MeterMic(ctx context.Context, r io.Reader, emit func(MicLevel)) {
	var cur MicLevel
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
		case f, ok := <-frames:
			if !ok {
				cur.Done = true
				emit(cur)
				return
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
