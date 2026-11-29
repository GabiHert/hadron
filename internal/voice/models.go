package voice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ModelFile is one file dictation needs. The sha256 and size are pinned; scripts/voice-model-pins.sh
// prints them from the host's listing, so they are never typed by hand.
type ModelFile struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	File   string `json:"file"`
}

// SpeechModels are the speech-to-text model and the voice-activity model whisper.cpp uses.
var SpeechModels = []ModelFile{
	{Name: "whisper small.en q5_1", URL: "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-small.en-q5_1.bin",
		SHA256: "bfdff4894dcb76bbf647d56263ea2a96645423f1669176f4844a1bf8e478ad30", Size: 190098681, File: "ggml-small.en-q5_1.bin"},
	{Name: "silero vad v5.1.2", URL: "https://huggingface.co/ggml-org/whisper-vad/resolve/main/ggml-silero-v5.1.2.bin",
		SHA256: "29940d98d42b91fbd05ce489f3ecf7c72f0a42f027e4875919a28fb4c04ea2cf", Size: 885098, File: "ggml-silero-v5.1.2.bin"},
}

// ModelStatus says whether the speech models are installed, and how a download goes.
type ModelStatus struct {
	Installed  bool   `json:"installed"`
	Installing bool   `json:"installing"`
	Done       int64  `json:"done"`
	Total      int64  `json:"total"`
	Error      string `json:"error,omitempty"`
	Dir        string `json:"dir"`
	// Custom is a model file the user chose instead of downloading one.
	Custom string `json:"custom,omitempty"`
}

// Models installs the speech models into Dir.
type Models struct {
	Dir    string
	Client *http.Client
	// OnProgress is called while downloading.
	OnProgress func(ModelStatus)

	mu     sync.Mutex
	status ModelStatus
	cancel context.CancelFunc
}

// Path is where a model file lives once installed.
func (m *Models) Path(f ModelFile) string { return filepath.Join(m.Dir, f.File) }

// Installed reports whether every file is there with its pinned size.
func (m *Models) Installed() bool {
	for _, f := range SpeechModels {
		st, err := os.Stat(m.Path(f))
		if err != nil || st.Size() != f.Size {
			return false
		}
	}
	return true
}

// Status is the current state.
func (m *Models) Status() ModelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.status
	s.Installed, s.Dir = m.Installed(), m.Dir
	return s
}

func (m *Models) set(f func(*ModelStatus)) {
	// Checked before the change is published, so whoever sees the change sees this check done.
	installed := m.Installed()
	m.mu.Lock()
	f(&m.status)
	s := m.status
	m.mu.Unlock()
	s.Installed, s.Dir = installed, m.Dir
	if m.OnProgress != nil {
		m.OnProgress(s)
	}
}

// Install downloads what is missing, in the background. It returns at once; Status and
// OnProgress tell how it goes. A second call while one runs does nothing.
func (m *Models) Install() {
	m.mu.Lock()
	if m.status.Installing {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	m.cancel = cancel
	var total int64
	for _, f := range SpeechModels {
		total += f.Size
	}
	m.status = ModelStatus{Installing: true, Total: total}
	m.mu.Unlock()
	go func() {
		defer cancel()
		err := m.install(ctx)
		m.set(func(s *ModelStatus) {
			s.Installing = false
			if err != nil {
				s.Error = err.Error()
			}
		})
	}()
}

// CancelInstall stops a download.
func (m *Models) CancelInstall() {
	m.mu.Lock()
	c := m.cancel
	m.mu.Unlock()
	if c != nil {
		c()
	}
}

// Remove deletes the installed files.
func (m *Models) Remove() error {
	m.CancelInstall()
	var errs []error
	for _, f := range SpeechModels {
		if err := os.Remove(m.Path(f)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	m.set(func(s *ModelStatus) { *s = ModelStatus{} })
	return errors.Join(errs...)
}

func (m *Models) install(ctx context.Context) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	var base int64
	for _, f := range SpeechModels {
		if st, err := os.Stat(m.Path(f)); err == nil && st.Size() == f.Size {
			base += f.Size
			m.set(func(s *ModelStatus) { s.Done = base })
			continue
		}
		if err := m.fetch(ctx, f, base); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		base += f.Size
	}
	return nil
}

// fetch downloads one file to a .part file, checks its sha256 and moves it into place.
func (m *Models) fetch(ctx context.Context, f ModelFile, base int64) error {
	part := m.Path(f) + ".part"
	defer os.Remove(part)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	c := m.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}
	out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	var got int64
	buf := make([]byte, 256<<10)
	last := time.Time{}
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				return err
			}
			h.Write(buf[:n])
			got += int64(n)
			if time.Since(last) > 200*time.Millisecond {
				last = time.Now()
				m.set(func(s *ModelStatus) { s.Done = base + got })
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			return fmt.Errorf("download failed: %w", rerr)
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if got != f.Size {
		return fmt.Errorf("got %d bytes, want %d", got, f.Size)
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != f.SHA256 {
		return fmt.Errorf("checksum mismatch: got %s", sum)
	}
	return os.Rename(part, m.Path(f))
}
