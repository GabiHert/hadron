package voice

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// wav builds a tiny valid WAV of n samples, 16-bit mono at 16 kHz.
func wav(n int) []byte {
	data := make([]byte, n*2)
	b := make([]byte, 0, 44+len(data))
	le32 := func(v uint32) []byte { x := make([]byte, 4); binary.LittleEndian.PutUint32(x, v); return x }
	le16 := func(v uint16) []byte { x := make([]byte, 2); binary.LittleEndian.PutUint16(x, v); return x }
	b = append(b, "RIFF"...)
	b = append(b, le32(uint32(36+len(data)))...)
	b = append(b, "WAVEfmt "...)
	b = append(b, le32(16)...)
	b = append(b, le16(1)...)
	b = append(b, le16(1)...)
	b = append(b, le32(16000)...)
	b = append(b, le32(32000)...)
	b = append(b, le16(2)...)
	b = append(b, le16(16)...)
	b = append(b, "data"...)
	b = append(b, le32(uint32(len(data)))...)
	return append(b, data...)
}

// fakeEngine writes a WAV, or fails, and remembers what it was asked.
type fakeEngine struct {
	name string
	fail error
	mu   sync.Mutex
	said []string
}

func (e *fakeEngine) Name() string { return e.name }
func (e *fakeEngine) Synthesize(ctx context.Context, text string, _ SpeakOptions, out string) error {
	e.mu.Lock()
	e.said = append(e.said, text)
	e.mu.Unlock()
	if e.fail != nil {
		return e.fail
	}
	return os.WriteFile(out, wav(160), 0o600)
}
func (e *fakeEngine) calls() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.said...)
}

// fakePlayer records each play; when block is set, a play waits until released or cancelled.
type fakePlayer struct {
	mu      sync.Mutex
	played  []string
	block   bool
	started chan string
	release chan struct{}
}

func newPlayer(block bool) *fakePlayer {
	return &fakePlayer{block: block, started: make(chan string, 100), release: make(chan struct{}, 100)}
}

func (p *fakePlayer) Play(ctx context.Context, path string, _ float64) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	p.mu.Lock()
	p.played = append(p.played, path)
	p.mu.Unlock()
	p.started <- path
	if !p.block {
		return nil
	}
	select {
	case <-p.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *fakePlayer) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.played)
}

func start(t *testing.T, cfg Config) (*Service, func()) {
	t.Helper()
	if cfg.Dir == "" {
		cfg.Dir = t.TempDir()
	}
	s := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	return s, func() { s.Close(); cancel(); <-done }
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestEnqueueReturnsAtOnceAndSpeaks(t *testing.T) {
	e := &fakeEngine{name: "say"}
	p := newPlayer(true)
	s, stop := start(t, Config{Engines: []Engine{e}, Player: p})
	defer stop()
	begin := time.Now()
	id, pos, err := s.Enqueue(Item{Text: "**billing-fix** is done.", Source: "done"})
	if err != nil || id == "" || pos != 1 {
		t.Fatalf("Enqueue = %q, %d, %v", id, pos, err)
	}
	if time.Since(begin) > 100*time.Millisecond {
		t.Fatal("Enqueue waited for speech")
	}
	<-p.started
	if got := e.calls(); len(got) != 1 || got[0] != "billing-fix is done." {
		t.Fatalf("engine got %q, want the cleaned text", got)
	}
	if !s.State().Speaking {
		t.Fatal("state should say speaking")
	}
	p.release <- struct{}{}
	waitFor(t, "history", func() bool { h := s.History(0); return len(h) == 1 && h[0].Outcome == "spoken" })
	if s.History(0)[0].Engine != "say" {
		t.Fatal("history should name the engine")
	}
}

func TestEmptyTextIsRefused(t *testing.T) {
	s, stop := start(t, Config{Engines: []Engine{&fakeEngine{name: "say"}}, Player: newPlayer(false)})
	defer stop()
	if _, _, err := s.Enqueue(Item{Text: "  \n "}); err == nil {
		t.Fatal("empty text should be refused")
	}
}

func TestPriorityOrder(t *testing.T) {
	e := &fakeEngine{name: "say"}
	p := newPlayer(true)
	s, stop := start(t, Config{Engines: []Engine{e}, Player: p})
	defer stop()
	s.Enqueue(Item{Text: "first, playing", Priority: Low})
	<-p.started
	s.Enqueue(Item{Text: "low one", Priority: Low})
	s.Enqueue(Item{Text: "normal one", Priority: Normal})
	_, pos, _ := s.Enqueue(Item{Text: "high one", Priority: High})
	if pos != 1 {
		t.Fatalf("a high item should be next, got position %d", pos)
	}
	for range 4 {
		p.release <- struct{}{}
	}
	waitFor(t, "all spoken", func() bool { return len(s.History(0)) == 4 })
	want := []string{"first, playing", "high one", "normal one", "low one"}
	if got := e.calls(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("order = %q, want %q", got, want)
	}
}

func TestStopKillsCurrentAndClears(t *testing.T) {
	p := newPlayer(true)
	s, stop := start(t, Config{Engines: []Engine{&fakeEngine{name: "say"}}, Player: p})
	defer stop()
	s.Enqueue(Item{Text: "one"})
	<-p.started
	s.Enqueue(Item{Text: "two"})
	if !s.Stop(true) {
		t.Fatal("Stop should report that something was playing")
	}
	waitFor(t, "stopped", func() bool { return !s.State().Speaking })
	if s.State().Queue != 0 {
		t.Fatal("Stop(true) should clear the queue")
	}
	time.Sleep(30 * time.Millisecond)
	if p.count() != 1 {
		t.Fatal("nothing should play after Stop")
	}
	if h := s.History(0); h[0].Outcome != "dropped" && h[1].Outcome != "dropped" {
		t.Fatalf("history = %+v", h)
	}
}

func TestSkipPlaysNext(t *testing.T) {
	p := newPlayer(true)
	s, stop := start(t, Config{Engines: []Engine{&fakeEngine{name: "say"}}, Player: p})
	defer stop()
	s.Enqueue(Item{Text: "one"})
	<-p.started
	s.Enqueue(Item{Text: "two"})
	s.Stop(false)
	<-p.started
	p.release <- struct{}{}
	waitFor(t, "two spoken", func() bool { h := s.History(0); return len(h) == 2 && h[0].Outcome == "spoken" })
	if s.History(0)[1].Outcome != "stopped" {
		t.Fatal("the skipped item should be recorded as stopped")
	}
}

func TestEngineFallbackAndBackoff(t *testing.T) {
	kokoro := &fakeEngine{name: "kokoro", fail: errors.New("connection refused")}
	say := &fakeEngine{name: "say"}
	p := newPlayer(false)
	s, stop := start(t, Config{Engines: []Engine{kokoro, say}, Player: p})
	defer stop()
	s.Enqueue(Item{Text: "one."})
	waitFor(t, "spoken", func() bool { return len(s.History(0)) == 1 })
	if h := s.History(0)[0]; h.Outcome != "spoken" || h.Engine != "say" {
		t.Fatalf("should fall back to say: %+v", h)
	}
	if !strings.Contains(s.State().LastError, "connection refused") {
		t.Fatal("the failure should show as the last error")
	}
	s.Enqueue(Item{Text: "two."})
	waitFor(t, "spoken", func() bool { return len(s.History(0)) == 2 })
	if n := len(kokoro.calls()); n != 1 {
		t.Fatalf("a failed engine should be skipped for a while, was asked %d times", n)
	}
}

func TestAllEnginesFail(t *testing.T) {
	s, stop := start(t, Config{Engines: []Engine{&fakeEngine{name: "say", fail: errors.New("no voice")}}, Player: newPlayer(false)})
	defer stop()
	s.Enqueue(Item{Text: "hello"})
	waitFor(t, "failed", func() bool { return len(s.History(0)) == 1 })
	if h := s.History(0)[0]; h.Outcome != "failed" || !strings.Contains(h.Error, "no voice") {
		t.Fatalf("history = %+v", h)
	}
}

func TestStaleAndExpiredAreDropped(t *testing.T) {
	now := time.Now()
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	e := &fakeEngine{name: "say"}
	p := newPlayer(true)
	s, stop := start(t, Config{Engines: []Engine{e}, Player: p, Now: clock, TTL: time.Minute})
	defer stop()
	s.Enqueue(Item{Text: "playing"})
	<-p.started
	s.Enqueue(Item{Text: "answered question", Stale: func() bool { return true }})
	s.Enqueue(Item{Text: "old news"})
	mu.Lock()
	now = now.Add(2 * time.Minute)
	mu.Unlock()
	s.Enqueue(Item{Text: "fresh"})
	p.release <- struct{}{}
	<-p.started
	p.release <- struct{}{}
	waitFor(t, "done", func() bool { return len(s.History(0)) == 4 })
	if got := e.calls(); strings.Join(got, "|") != "playing|fresh" {
		t.Fatalf("spoken = %q", got)
	}
}

func TestFullQueueDropsLowest(t *testing.T) {
	p := newPlayer(true)
	s, stop := start(t, Config{Engines: []Engine{&fakeEngine{name: "say"}}, Player: p, MaxQueue: 2})
	defer stop()
	s.Enqueue(Item{Text: "playing"})
	<-p.started
	s.Enqueue(Item{Text: "low", Priority: Low})
	s.Enqueue(Item{Text: "normal", Priority: Normal})
	if _, _, err := s.Enqueue(Item{Text: "high", Priority: High}); err != nil {
		t.Fatal(err)
	}
	if w := s.Waiting(); len(w) != 2 || w[0].Text != "high" || w[1].Text != "normal" {
		t.Fatalf("waiting = %+v", w)
	}
	if _, _, err := s.Enqueue(Item{Text: "another low", Priority: Low}); err == nil {
		t.Fatal("a low item should be refused when everything waiting outranks it")
	}
}

func TestSpeakNowJumpsAndStopMessage(t *testing.T) {
	e := &fakeEngine{name: "say"}
	p := newPlayer(true)
	s, stop := start(t, Config{Engines: []Engine{e}, Player: p})
	defer stop()
	s.Enqueue(Item{Text: "long reply"})
	<-p.started
	s.Enqueue(Item{Text: "a question", Priority: High})
	if _, err := s.SpeakNow(Item{Text: "that message", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}
	<-p.started
	if got := e.calls(); got[len(got)-1] != "that message" {
		t.Fatalf("the pressed message should play next, engine got %q", got)
	}
	if !s.StopMessage("m1") {
		t.Fatal("StopMessage should stop the message playing")
	}
	if s.StopMessage("m2") {
		t.Fatal("StopMessage of another message should do nothing")
	}
	<-p.started
	p.release <- struct{}{}
	waitFor(t, "question spoken", func() bool { return len(s.History(0)) == 3 })
	if s.History(0)[0].Text != "a question" {
		t.Fatal("the queue should continue after StopMessage")
	}
}

func TestLongTextIsPipelined(t *testing.T) {
	e := &fakeEngine{name: "say"}
	p := newPlayer(true)
	s, stop := start(t, Config{Engines: []Engine{e}, Player: p})
	defer stop()
	text := strings.Repeat("This sentence is long enough to count. ", 30)
	s.Enqueue(Item{Text: text})
	<-p.started
	waitFor(t, "second piece made while the first plays", func() bool { return len(e.calls()) == 2 })
	n := len(Split(Clean(text)))
	for range n {
		p.release <- struct{}{}
	}
	waitFor(t, "spoken", func() bool { return len(s.History(0)) == 1 })
	if len(e.calls()) != n || p.count() != n {
		t.Fatalf("pieces made %d, played %d, want %d", len(e.calls()), p.count(), n)
	}
}

func TestFilesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	s, stop := start(t, Config{Engines: []Engine{&fakeEngine{name: "say"}}, Player: newPlayer(false), Dir: dir})
	s.Enqueue(Item{Text: "one. two."})
	waitFor(t, "spoken", func() bool { return len(s.History(0)) == 1 })
	stop()
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("%d WAV files left behind", len(left))
	}
}

func TestLoopbackURL(t *testing.T) {
	ok := map[string]string{
		"http://127.0.0.1:8880":   "http://127.0.0.1:8880",
		"http://localhost:8880/":  "http://localhost:8880",
		"http://[::1]:2022":       "http://[::1]:2022",
		" http://127.0.0.2:9000 ": "http://127.0.0.2:9000",
	}
	for in, want := range ok {
		if got, err := LoopbackURL(in); err != nil || got != want {
			t.Errorf("LoopbackURL(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"https://api.example.com", "http://192.168.1.5:8880", "ftp://127.0.0.1", "127.0.0.1:8880", "http://user@127.0.0.1:8880", "http://localhost.example.com"} {
		if _, err := LoopbackURL(in); err == nil {
			t.Errorf("LoopbackURL(%q) should be refused", in)
		}
	}
}

func TestKokoroEngine(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/speech":
			_ = jsonDecode(r, &got)
			w.Write(wav(160))
		case "/v1/audio/voices":
			w.Write([]byte(`{"voices":[{"id":"af_heart","name":"af_heart"},"am_michael"]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	k := KokoroEngine{BaseURL: srv.URL}
	out := t.TempDir() + "/a.wav"
	if err := k.Synthesize(context.Background(), "hi", SpeakOptions{Speed: 1.2, Voices: map[string]string{"kokoro": "am_michael", "say": "Samantha"}}, out); err != nil {
		t.Fatal(err)
	}
	if got["voice"] != "am_michael" || got["input"] != "hi" || got["response_format"] != "wav" || got["speed"] != 1.2 {
		t.Fatalf("request = %v", got)
	}
	if b, _ := os.ReadFile(out); len(b) == 0 {
		t.Fatal("no file written")
	}
	v, err := k.Voices(context.Background())
	if err != nil || strings.Join(v, ",") != "af_heart,am_michael" {
		t.Fatalf("voices = %v, %v", v, err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not audio")) }))
	defer bad.Close()
	if err := (KokoroEngine{BaseURL: bad.URL}).Synthesize(context.Background(), "hi", SpeakOptions{}, out); err == nil {
		t.Fatal("non-WAV audio should be an error")
	}
	if err := (KokoroEngine{BaseURL: "http://10.0.0.1:8880"}).Synthesize(context.Background(), "hi", SpeakOptions{}, out); err == nil || !strings.Contains(err.Error(), "not on this Mac") {
		t.Fatalf("a remote URL must be refused before any request: %v", err)
	}
}

func TestWAVDuration(t *testing.T) {
	d, err := WAVDuration(wav(16000))
	if err != nil || d != time.Second {
		t.Fatalf("duration = %v, %v", d, err)
	}
	if _, err := WAVDuration([]byte("RIFF....WAVE")); err == nil {
		t.Fatal("a WAV with no data should fail")
	}
}

func jsonDecode(r *http.Request, v any) error { return json.NewDecoder(r.Body).Decode(v) }

// Regression: with nothing playing, SpeakNow used to start its own item and then stop it, so the
// Test button and every speak button were silent.
func TestSpeakNowWhenIdlePlays(t *testing.T) {
	for range 20 {
		p := newPlayer(false)
		s, stop := start(t, Config{Engines: []Engine{&fakeEngine{name: "say"}}, Player: p})
		if _, err := s.SpeakNow(Item{Text: "Hadron's voice works."}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "spoken", func() bool { return len(s.History(0)) == 1 })
		if h := s.History(0)[0]; h.Outcome != "spoken" {
			t.Fatalf("SpeakNow while idle: %+v", h)
		}
		stop()
	}
}
