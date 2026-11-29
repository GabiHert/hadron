package voice

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// HTTPTranscriber sends the audio to an OpenAI-compatible transcription endpoint on this Mac,
// such as whisper.cpp's server. Hadron never starts or stops that server.
type HTTPTranscriber struct {
	// URL is the full endpoint, such as http://127.0.0.1:2022/v1/audio/transcriptions.
	URL    string
	Client *http.Client
}

func (HTTPTranscriber) Name() string { return "whisper server" }

func (t HTTPTranscriber) Transcribe(ctx context.Context, pcm []byte, language string) (string, error) {
	u, err := LoopbackURL(t.URL)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	f, _ := w.CreateFormFile("file", "dictation.wav")
	_, _ = f.Write(PCMToWAV(pcm))
	_ = w.WriteField("model", "whisper-1")
	_ = w.WriteField("response_format", "json")
	if language != "" {
		_ = w.WriteField("language", language)
	}
	_ = w.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	c := t.Client
	if c == nil {
		c = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("%s did not answer: %w", u, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %d: %s", u, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Text  string `json:"text"`
		Error any    `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("%s sent no transcript: %w", u, err)
	}
	if out.Error != nil {
		return "", fmt.Errorf("%s: %v", u, out.Error)
	}
	return out.Text, nil
}

// WorkerRequest and WorkerReply are the messages between Hadron and its transcribe worker, each
// written as a 4-byte little-endian length and then that many bytes of JSON.
type WorkerRequest struct {
	// PCMPath is a file of 16 kHz mono s16le audio, removed by Hadron afterwards.
	PCMPath  string `json:"pcm_path"`
	Language string `json:"language"`
}

type WorkerReply struct {
	Text  string `json:"text"`
	Error string `json:"error,omitempty"`
}

// WriteFrame writes one length-prefixed JSON message.
func WriteFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var n [4]byte
	binary.LittleEndian.PutUint32(n[:], uint32(len(b)))
	if _, err := w.Write(n[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// ReadFrame reads one length-prefixed JSON message.
func ReadFrame(r io.Reader, v any) error {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return err
	}
	size := binary.LittleEndian.Uint32(n[:])
	if size > 16<<20 {
		return fmt.Errorf("message of %d bytes is too large", size)
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// WorkerTranscriber runs Hadron's own whisper.cpp worker, a child process that loads the model on
// its first request and is stopped once it has been idle for Idle, which returns all of its
// memory. Only the exact process it started is ever stopped.
type WorkerTranscriber struct {
	// Bin is the worker binary; Model and VAD are the model files it loads.
	Bin, Model, VAD string
	// Dir holds the audio files handed to the worker.
	Dir  string
	Idle time.Duration
	// Log, when set, gets the worker's stderr lines.
	Log func(line string)

	mu    sync.Mutex
	cmd   *exec.Cmd
	in    io.WriteCloser
	out   *bufio.Reader
	timer *time.Timer
	done  chan struct{}
}

func (*WorkerTranscriber) Name() string { return "Hadron's whisper" }

// ErrNoModel says the speech model is not installed.
var ErrNoModel = errors.New("Dictation is getting ready. Try again in a minute.")

func (t *WorkerTranscriber) Transcribe(ctx context.Context, pcm []byte, language string) (string, error) {
	if _, err := os.Stat(t.Model); err != nil {
		return "", ErrNoModel
	}
	if err := os.MkdirAll(t.Dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(t.Dir, "dictation-*.pcm")
	if err != nil {
		return "", err
	}
	path := f.Name()
	defer os.Remove(path)
	if _, err := f.Write(pcm); err != nil {
		f.Close()
		return "", err
	}
	f.Close()

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
	}
	if err := t.ensureLocked(); err != nil {
		return "", err
	}
	type result struct {
		r   WorkerReply
		err error
	}
	ch := make(chan result, 1)
	in, out := t.in, t.out
	go func() {
		if err := WriteFrame(in, WorkerRequest{PCMPath: path, Language: language}); err != nil {
			ch <- result{err: err}
			return
		}
		var r WorkerReply
		ch <- result{r: r, err: ReadFrame(out, &r)}
	}()
	var res result
	select {
	case res = <-ch:
	case <-ctx.Done():
		t.stopLocked()
		return "", ctx.Err()
	}
	if res.err != nil {
		t.stopLocked()
		return "", fmt.Errorf("the speech worker stopped: %w", res.err)
	}
	t.armLocked()
	if res.r.Error != "" {
		return "", errors.New(res.r.Error)
	}
	return res.r.Text, nil
}

// Warm starts the worker ahead of time (when the user presses the key), so the model loads while
// they talk.
func (t *WorkerTranscriber) Warm() {
	if _, err := os.Stat(t.Model); err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ensureLocked() == nil {
		t.armLocked()
	}
}

// PID is the worker's process id, or 0 when it is not running.
func (t *WorkerTranscriber) PID() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cmd == nil || t.cmd.Process == nil {
		return 0
	}
	return t.cmd.Process.Pid
}

// Close stops the worker.
func (t *WorkerTranscriber) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopLocked()
}

func (t *WorkerTranscriber) ensureLocked() error {
	if t.cmd != nil {
		select {
		case <-t.done:
			t.cmd = nil
		default:
			return nil
		}
	}
	if _, err := os.Stat(t.Bin); err != nil {
		return fmt.Errorf("the speech worker is missing (%s)", filepath.Base(t.Bin))
	}
	cmd := exec.Command(t.Bin, "--model", t.Model, "--vad", t.VAD)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start the speech worker: %w", err)
	}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if t.Log != nil {
				t.Log(sc.Text())
			}
		}
	}()
	go func() { _ = cmd.Wait(); close(done) }()
	t.cmd, t.in, t.out, t.done = cmd, in, bufio.NewReader(out), done
	return nil
}

func (t *WorkerTranscriber) armLocked() {
	idle := t.Idle
	if idle <= 0 {
		idle = 30 * time.Second
	}
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(idle, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.stopLocked()
	})
}

// stopLocked closes the worker's stdin, which makes it exit; one that does not within two
// seconds is killed by its pid.
func (t *WorkerTranscriber) stopLocked() {
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
	if t.cmd == nil {
		return
	}
	cmd, done := t.cmd, t.done
	t.cmd = nil
	_ = t.in.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}
