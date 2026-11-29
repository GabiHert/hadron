package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// tone is n seconds of a 440 Hz tone at the given amplitude, as s16le 16 kHz.
func tone(sec, amp float64) []byte {
	n := int(sec * PCMRate)
	b := make([]byte, 2*n)
	for i := 0; i < n; i++ {
		v := int16(amp * 32767 * math.Sin(2*math.Pi*440*float64(i)/PCMRate))
		binary.LittleEndian.PutUint16(b[2*i:], uint16(v))
	}
	return b
}

// fakeMic plays a fixed recording, then waits for the context like a live mic.
type fakeMic struct {
	pcm []byte
	err error
}

func (m fakeMic) Start(ctx context.Context) (io.ReadCloser, error) {
	if m.err != nil {
		return nil, m.err
	}
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write(m.pcm)
		<-ctx.Done()
		pw.Close()
	}()
	return pr, nil
}

type fakeSTT struct {
	name string
	text string
	err  error
	mu   sync.Mutex
	got  []byte
}

func (f *fakeSTT) Name() string { return f.name }
func (f *fakeSTT) Transcribe(_ context.Context, pcm []byte, _ string) (string, error) {
	f.mu.Lock()
	f.got = pcm
	f.mu.Unlock()
	return f.text, f.err
}

func newDictation(mic Mic, stt ...Transcriber) (*Dictation, *[]DictationState) {
	var mu sync.Mutex
	var states []DictationState
	d := &Dictation{Mic: mic, Transcribers: func() []Transcriber { return stt },
		OnState: func(s DictationState) { mu.Lock(); states = append(states, s); mu.Unlock() }}
	return d, &states
}

func TestDictationTranscribesWhatWasSaid(t *testing.T) {
	stt := &fakeSTT{name: "fake", text: "  merge the billing fix  "}
	stopped := false
	d, states := newDictation(fakeMic{pcm: tone(1, 0.3)}, stt)
	d.BeforeStart = func() { stopped = true }
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	if !stopped {
		t.Fatal("speech must stop before the mic opens")
	}
	if !d.Recording() {
		t.Fatal("should be recording")
	}
	time.Sleep(30 * time.Millisecond)
	text, err := d.Stop(context.Background())
	if err != nil || text != "merge the billing fix" {
		t.Fatalf("Stop = %q, %v", text, err)
	}
	if len(stt.got) != len(tone(1, 0.3)) {
		t.Fatalf("transcriber got %d bytes", len(stt.got))
	}
	var sawLevel, sawTranscribing bool
	for _, s := range *states {
		sawLevel = sawLevel || (s.State == "recording" && s.Level > 0.1)
		sawTranscribing = sawTranscribing || s.State == "transcribing"
	}
	if !sawLevel || !sawTranscribing {
		t.Fatalf("states = %+v", *states)
	}
	if _, err := d.Stop(context.Background()); !errors.Is(err, ErrNotRecording) {
		t.Fatal("a second Stop has nothing to stop")
	}
}

func TestDictationIgnoresTapsAndSilence(t *testing.T) {
	stt := &fakeSTT{name: "fake", text: "should not be asked"}
	for name, pcm := range map[string][]byte{"tap": tone(0.1, 0.3), "silence": tone(1, 0)} {
		d, _ := newDictation(fakeMic{pcm: pcm}, stt)
		d.Start()
		time.Sleep(20 * time.Millisecond)
		text, err := d.Stop(context.Background())
		if err != nil || text != "" {
			t.Fatalf("%s: %q %v", name, text, err)
		}
	}
	if stt.got != nil {
		t.Fatal("no transcription for a tap or silence")
	}
}

func TestDictationFallsBackAndReportsErrors(t *testing.T) {
	bad := &fakeSTT{name: "server", err: errors.New("connection refused")}
	good := &fakeSTT{name: "worker", text: "hello"}
	d, _ := newDictation(fakeMic{pcm: tone(1, 0.3)}, bad, good)
	d.Start()
	time.Sleep(20 * time.Millisecond)
	if text, err := d.Stop(context.Background()); err != nil || text != "hello" {
		t.Fatalf("fallback: %q %v", text, err)
	}
	d2, states := newDictation(fakeMic{pcm: tone(1, 0.3)}, bad)
	d2.Start()
	time.Sleep(20 * time.Millisecond)
	_, err := d2.Stop(context.Background())
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("err = %v", err)
	}
	if last := (*states)[len(*states)-1]; last.State != "error" {
		t.Fatalf("last state = %+v", last)
	}
	d3, _ := newDictation(fakeMic{err: ErrMicDenied})
	if err := d3.Start(); !errors.Is(err, ErrMicDenied) {
		t.Fatalf("mic denied: %v", err)
	}
	if d3.Recording() {
		t.Fatal("a denied mic is not recording")
	}
}

func TestDictationCancel(t *testing.T) {
	stt := &fakeSTT{name: "fake", text: "x"}
	d, _ := newDictation(fakeMic{pcm: tone(1, 0.3)}, stt)
	d.Start()
	d.Cancel()
	if d.Recording() || stt.got != nil {
		t.Fatal("cancel throws the audio away")
	}
}

func TestCleanTranscript(t *testing.T) {
	for in, want := range map[string]string{
		" Thank you. ": "", "[BLANK_AUDIO]": "", "you": "", "Thank you for the fix.": "Thank you for the fix.", "  ship   it ": "ship it",
		// From a live test: music, a list dash, and a whisper loop.
		"♪ To each day your name ♪": "",
		"- Can you hear me?":        "Can you hear me?",
		"I don't know what to do I don't know what to do I don't know what to do": "I don't know what to do",
		"Check the tests. Check the tests. Check the tests.":                      "Check the tests.",
		"(upbeat music) Open the pull request.":                                   "Open the pull request.",
		"[Laughter] Ship it.":                                                     "Ship it.",
		"Uh.":                                                                     "",
		"Um, uh...":                                                               "",
		// What must survive: words in brackets that are not sounds, and a real repeat of two.
		"Merge it (the billing fix) now.": "Merge it (the billing fix) now.",
		"No, no. Stop.":                   "No, no. Stop.",
		"Uh, open the card.":              "Uh, open the card.",
	} {
		if got := CleanTranscript(in); got != want {
			t.Errorf("CleanTranscript(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFramesRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrame(&buf, WorkerRequest{PCMPath: "/tmp/a.pcm", Language: "en"}); err != nil {
		t.Fatal(err)
	}
	var got WorkerRequest
	if err := ReadFrame(&buf, &got); err != nil || got.PCMPath != "/tmp/a.pcm" || got.Language != "en" {
		t.Fatalf("got %+v %v", got, err)
	}
	if err := ReadFrame(&buf, &got); !errors.Is(err, io.EOF) {
		t.Fatal("an empty stream ends with EOF")
	}
}

func TestPCMHelpers(t *testing.T) {
	pcm := tone(0.5, 0.5)
	if r := RMS(pcm); r < 0.3 || r > 0.4 {
		t.Fatalf("rms of a 0.5 sine = %v", r)
	}
	w := PCMToWAV(pcm)
	d, err := WAVDuration(w)
	if err != nil || d != 500*time.Millisecond {
		t.Fatalf("wav = %v %v", d, err)
	}
	if f := PCMToFloat(pcm); len(f) != len(pcm)/2 {
		t.Fatal("one float per sample")
	}
}

func TestHTTPTranscriber(t *testing.T) {
	var gotModel, gotLang string
	var gotWAV int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		gotModel, gotLang = r.FormValue("model"), r.FormValue("language")
		f, _, _ := r.FormFile("file")
		b, _ := io.ReadAll(f)
		gotWAV = len(b)
		w.Write([]byte(`{"text":" ship it "}`))
	}))
	defer srv.Close()
	pcm := tone(0.5, 0.2)
	text, err := HTTPTranscriber{URL: srv.URL + "/v1/audio/transcriptions"}.Transcribe(context.Background(), pcm, "en")
	if err != nil || text != " ship it " || gotModel == "" || gotLang != "en" || gotWAV != 44+len(pcm) {
		t.Fatalf("text %q err %v model %q lang %q wav %d", text, err, gotModel, gotLang, gotWAV)
	}
	if _, err := (HTTPTranscriber{URL: "http://198.51.100.1/x"}).Transcribe(context.Background(), pcm, "en"); err == nil {
		t.Fatal("a remote server is refused")
	}
}
