//go:build !whisper

package whispercpp

import "errors"

// SampleRate is the only rate whisper.cpp takes.
const SampleRate = 16000

// Segment is one piece of text with its times in milliseconds from the start of the input.
type Segment struct {
	StartMs int64
	EndMs   int64
	Text    string
}

// Params configures one Transcribe call.
type Params struct {
	Language string
	VADModel string
	Threads  int
}

// Model is a loaded whisper.cpp model; without the whisper build tag there is none.
type Model struct{}

// ErrNotBuilt says this binary was built without whisper.cpp.
var ErrNotBuilt = errors.New("this build has no whisper.cpp: build hadron-stt with -tags whisper (make stt)")

// Load always fails without the whisper build tag.
func Load(string, bool) (*Model, error) { return nil, ErrNotBuilt }

// Close does nothing.
func (*Model) Close() {}

// Transcribe always fails without the whisper build tag.
func (*Model) Transcribe([]float32, Params) ([]Segment, error) { return nil, ErrNotBuilt }
