package voice

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"time"
)

// PCM is 16 kHz mono signed 16-bit little-endian audio, the one format dictation uses end to end:
// the mic helper writes it, the transcribers read it.
const (
	PCMRate        = 16000
	pcmBytesPerSec = PCMRate * 2
)

// A Mic records PCM until the context ends. Start returns a reader of the audio as it comes; the
// reader ends (io.EOF) after the context is cancelled and the recorder has stopped.
type Mic interface {
	Start(ctx context.Context) (io.ReadCloser, error)
}

// A Transcriber turns PCM into text.
type Transcriber interface {
	Name() string
	Transcribe(ctx context.Context, pcm []byte, language string) (string, error)
}

// DictationState is what the composer shows while dictating.
type DictationState struct {
	// State is idle, recording, transcribing or error.
	State   string  `json:"state"`
	Level   float64 `json:"level"`
	Seconds float64 `json:"seconds"`
	Error   string  `json:"error,omitempty"`
}

// MaxDictation is the longest single dictation; recording stops by itself at the limit.
const MaxDictation = 2 * time.Minute

// minSpeech is the shortest audio worth transcribing; a tap on the key is not speech.
const minSpeech = 300 * time.Millisecond

// Dictation is push-to-talk: Start opens the mic, Stop closes it and returns the transcript. Only
// the user's own button and key reach it; it is not an MCP tool.
type Dictation struct {
	Mic Mic
	// Transcribers are tried in order: the first that works gives the text.
	Transcribers func() []Transcriber
	// OnState is called on every change and about 15 times a second while recording.
	OnState func(DictationState)
	// BeforeStart runs when the mic opens; voice uses it to stop speaking first (no echo).
	BeforeStart func()
	Language    string
	Now         func() time.Time

	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan []byte
	started time.Time
	busy    bool
}

// ErrNotRecording is returned by Stop when nothing records.
var ErrNotRecording = errors.New("not dictating")

func (d *Dictation) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Dictation) emit(s DictationState) {
	if d.OnState != nil {
		d.OnState(s)
	}
}

// Start opens the mic. A second Start while recording does nothing.
func (d *Dictation) Start() error {
	d.mu.Lock()
	if d.cancel != nil || d.busy {
		d.mu.Unlock()
		return nil
	}
	if d.BeforeStart != nil {
		d.BeforeStart()
	}
	ctx, cancel := context.WithTimeout(context.Background(), MaxDictation)
	r, err := d.Mic.Start(ctx)
	if err != nil {
		cancel()
		d.mu.Unlock()
		d.emit(DictationState{State: "error", Error: err.Error()})
		return err
	}
	d.cancel, d.done, d.started = cancel, make(chan []byte, 1), d.now()
	done, started := d.done, d.started
	d.mu.Unlock()
	d.emit(DictationState{State: "recording"})
	go d.read(r, done, started)
	return nil
}

// read gathers the audio and reports the level as it comes.
func (d *Dictation) read(r io.ReadCloser, done chan<- []byte, started time.Time) {
	defer r.Close()
	var all []byte
	buf := make([]byte, pcmBytesPerSec/15)
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			all = append(all, buf[:n]...)
			d.emit(DictationState{State: "recording", Level: RMS(buf[:n]), Seconds: d.now().Sub(started).Seconds()})
		}
		if err != nil {
			break
		}
	}
	done <- all
}

// Cancel closes the mic and throws the audio away.
func (d *Dictation) Cancel() {
	d.mu.Lock()
	cancel, done := d.cancel, d.done
	d.cancel = nil
	d.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	d.emit(DictationState{State: "idle"})
}

// Stop closes the mic and returns what was said. Empty text with no error means nothing was
// heard.
func (d *Dictation) Stop(ctx context.Context) (string, error) {
	d.mu.Lock()
	cancel, done := d.cancel, d.done
	if cancel == nil {
		d.mu.Unlock()
		return "", ErrNotRecording
	}
	d.cancel, d.busy = nil, true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.busy = false
		d.mu.Unlock()
	}()
	cancel()
	pcm := <-done
	if time.Duration(len(pcm))*time.Second/pcmBytesPerSec < minSpeech || RMS(pcm) < 0.003 {
		d.emit(DictationState{State: "idle"})
		return "", nil
	}
	d.emit(DictationState{State: "transcribing"})
	var errs []error
	for _, t := range d.Transcribers() {
		text, err := t.Transcribe(ctx, pcm, d.Language)
		if err == nil {
			d.emit(DictationState{State: "idle"})
			return CleanTranscript(text), nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", t.Name(), err))
	}
	err := errors.Join(errs...)
	if err == nil {
		err = errors.New("Dictation is getting ready. Try again in a minute.")
	}
	d.emit(DictationState{State: "error", Error: err.Error()})
	return "", err
}

// Recording reports whether the mic is open.
func (d *Dictation) Recording() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cancel != nil
}

// RMS is the loudness of s16le audio, 0 to 1.
func RMS(pcm []byte) float64 {
	n := len(pcm) / 2
	if n == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[2*i:]))) / 32768
		sum += v * v
	}
	return math.Sqrt(sum / float64(n))
}

// hallucinations are what Whisper is known to write for silence or noise; a transcript that is
// only one of them is dropped.
var hallucinations = []string{"thank you", "thanks for watching", "thank you for watching", "you", "bye", "[blank_audio]", "(silence)", "[silence]", "[music]", "(music)"}

// CleanTranscript trims whisper's output and drops known noise-only lines.
func CleanTranscript(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	low := strings.ToLower(strings.Trim(s, " .!?,"))
	for _, h := range hallucinations {
		if low == strings.Trim(h, ".") {
			return ""
		}
	}
	return s
}

// PCMToFloat converts s16le to samples in [-1, 1].
func PCMToFloat(pcm []byte) []float32 {
	out := make([]float32, len(pcm)/2)
	for i := range out {
		out[i] = float32(int16(binary.LittleEndian.Uint16(pcm[2*i:]))) / 32768
	}
	return out
}

// PCMToWAV wraps s16le 16 kHz mono in a WAV header.
func PCMToWAV(pcm []byte) []byte {
	b := make([]byte, 44, 44+len(pcm))
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+len(pcm)))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], PCMRate)
	binary.LittleEndian.PutUint32(b[28:], pcmBytesPerSec)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(len(pcm)))
	return append(b, pcm...)
}
