package voice

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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
	// State is ready, downloading, failed or missing.
	State      string `json:"state"`
	Installed  bool   `json:"installed"`
	Installing bool   `json:"installing"`
	Done       int64  `json:"done"`
	Total      int64  `json:"total"`
	Percent    int    `json:"percent"`
	// Error is one plain line for the user ("Couldn't download the listening model: …").
	Error string `json:"error,omitempty"`
	// Detail is the underlying error, and Host the server it came from, for diagnosis.
	Detail string `json:"detail,omitempty"`
	Host   string `json:"host,omitempty"`
	// Attempts is how many tries the last download took.
	Attempts int    `json:"attempts,omitempty"`
	Dir      string `json:"dir"`
	// Files is each model file: present, its size, and whether its sha256 matched the pin.
	Files []ModelFileStatus `json:"files,omitempty"`
	// Custom is a model file the user chose instead of downloading one.
	Custom string `json:"custom,omitempty"`
}

// ModelFileStatus is one installed (or missing) model file.
type ModelFileStatus struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Want     int64  `json:"want"`
	Verified bool   `json:"verified"`
}

// ModelFailed starts every download error the user sees.
const ModelFailed = "Couldn't download the listening model"

// Models installs the speech models into Dir.
type Models struct {
	Dir string
	// Client downloads; nil is a client that trusts what macOS trusts (the keychain, and
	// certificates a managed Mac installs) and uses no proxy. Nothing turns TLS checks off.
	Client *http.Client
	// OnProgress is called while downloading.
	OnProgress func(ModelStatus)
	// Backoff is the wait before each retry; nil is 2 s then 8 s (three tries in all).
	Backoff []time.Duration

	mu     sync.Mutex
	status ModelStatus
	cancel context.CancelFunc
	// checked remembers files whose sha256 was computed here: path → size and mtime.
	checked map[string]string
}

// Path is where a model file lives once installed.
func (m *Models) Path(f ModelFile) string { return filepath.Join(m.Dir, f.File) }

// okPath is the marker written once a file's sha256 matched its pin.
func (m *Models) okPath(f ModelFile) string { return m.Path(f) + ".sha256" }

// verified reports whether f is installed and matches its pin. A file with the right size but
// no marker (installed by an older Hadron, or copied in) is hashed once; a wrong one is deleted.
func (m *Models) verified(f ModelFile) bool {
	path := m.Path(f)
	st, err := os.Stat(path)
	if err != nil || st.Size() != f.Size {
		return false
	}
	if b, err := os.ReadFile(m.okPath(f)); err == nil && strings.TrimSpace(string(b)) == f.SHA256 {
		return true
	}
	key := fmt.Sprintf("%d %d", st.Size(), st.ModTime().UnixNano())
	m.mu.Lock()
	seen := m.checked[path] == key
	m.mu.Unlock()
	if seen {
		return false
	}
	sum, err := fileSHA256(path)
	if err != nil {
		return false
	}
	if sum != f.SHA256 {
		_ = os.Remove(path)
		return false
	}
	_ = os.WriteFile(m.okPath(f), []byte(f.SHA256+"\n"), 0o600)
	m.mu.Lock()
	if m.checked == nil {
		m.checked = map[string]string{}
	}
	m.checked[path] = key
	m.mu.Unlock()
	return true
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Installed reports whether every file is there, with its pinned size and sha256.
func (m *Models) Installed() bool {
	for _, f := range SpeechModels {
		if !m.verified(f) {
			return false
		}
	}
	return true
}

// Status is the current state.
func (m *Models) Status() ModelStatus {
	installed := m.Installed()
	m.mu.Lock()
	s := m.status
	m.mu.Unlock()
	return m.finish(s, installed)
}

// finish fills in what is derived: the state, the percentage and each file.
func (m *Models) finish(s ModelStatus, installed bool) ModelStatus {
	s.Installed, s.Dir = installed, m.Dir
	if s.Total > 0 {
		s.Percent = int(100 * s.Done / s.Total)
	}
	switch {
	case s.Installing:
		s.State = "downloading"
	case installed:
		s.State, s.Error = "ready", ""
	case s.Error != "":
		s.State = "failed"
	default:
		s.State = "missing"
	}
	s.Files = nil
	for _, f := range SpeechModels {
		fs := ModelFileStatus{Name: f.Name, Path: m.Path(f), Want: f.Size}
		if st, err := os.Stat(fs.Path); err == nil {
			fs.Size = st.Size()
		}
		if b, err := os.ReadFile(m.okPath(f)); err == nil && strings.TrimSpace(string(b)) == f.SHA256 && fs.Size == f.Size {
			fs.Verified = true
		}
		s.Files = append(s.Files, fs)
	}
	return s
}

func (m *Models) set(f func(*ModelStatus)) {
	m.mu.Lock()
	f(&m.status)
	s := m.status
	m.mu.Unlock()
	if m.OnProgress != nil {
		// Only the end of a download checks the files; progress stays cheap.
		installed := false
		if !s.Installing {
			installed = m.Installed()
		}
		m.OnProgress(m.finish(s, installed))
	}
}

// Ensure is the check before Hadron listens: true when the models are installed and verified;
// otherwise it starts (or keeps) the download and returns the status to show.
func (m *Models) Ensure() (bool, ModelStatus) {
	if m.Installed() {
		return true, m.Status()
	}
	m.Install()
	return false, m.Status()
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
	m.set(func(*ModelStatus) {})
	go func() {
		defer cancel()
		err := m.install(ctx)
		m.set(func(s *ModelStatus) {
			s.Installing = false
			if err != nil {
				s.Error, s.Detail, s.Host = explainDownload(err)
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
		_ = os.Remove(m.okPath(f))
		_ = os.Remove(m.Path(f) + ".part")
	}
	m.set(func(s *ModelStatus) { *s = ModelStatus{} })
	return errors.Join(errs...)
}

func (m *Models) install(ctx context.Context) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	backoff := m.Backoff
	if backoff == nil {
		backoff = []time.Duration{2 * time.Second, 8 * time.Second}
	}
	var base int64
	for _, f := range SpeechModels {
		if m.verified(f) {
			base += f.Size
			m.set(func(s *ModelStatus) { s.Done = base })
			continue
		}
		var err error
		for try := 0; ; try++ {
			m.set(func(s *ModelStatus) { s.Attempts = try + 1 })
			if err = m.fetch(ctx, f, base); err == nil || ctx.Err() != nil || try >= len(backoff) {
				break
			}
			select {
			case <-time.After(backoff[try]):
			case <-ctx.Done():
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		base += f.Size
	}
	return nil
}

// errDamaged is a download whose size or sha256 does not match the pin.
var errDamaged = errors.New("the file arrived damaged")

// defaultClient trusts what macOS trusts (Go asks the system's verifier, so the keychain and a
// managed Mac's certificates count) and uses no proxy.
var defaultClient = &http.Client{Transport: &http.Transport{
	Proxy:               nil,
	TLSHandshakeTimeout: 20 * time.Second,
	DialContext:         (&net.Dialer{Timeout: 20 * time.Second}).DialContext,
	ForceAttemptHTTP2:   true,
}}

// explainDownload turns a download error into one plain line, the raw error and the host.
func explainDownload(err error) (msg, detail, host string) {
	detail = err.Error()
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, perr := url.Parse(ue.URL); perr == nil {
			host = u.Hostname()
		}
	}
	var he httpStatusError
	if errors.As(err, &he) {
		host = he.host
	}
	where := host
	if where == "" {
		where = "huggingface.co"
	}
	var unknownCA x509.UnknownAuthorityError
	var certInvalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	var tlsErr *tls.CertificateVerificationError
	var dns *net.DNSError
	var nerr net.Error
	reason := ""
	switch {
	case errors.As(err, &unknownCA), errors.As(err, &certInvalid), errors.As(err, &hostname), errors.As(err, &tlsErr):
		reason = "this Mac doesn't trust the certificate " + where + " showed (a network security check may be in the way)"
	case errors.As(err, &dns):
		reason = "this Mac can't find " + where + "; the network may block it"
	case errors.As(err, &he) && (he.code == 401 || he.code == 403 || he.code == 407 || he.code == 451):
		reason = fmt.Sprintf("the network blocks %s (HTTP %d)", where, he.code)
	case errors.As(err, &he):
		reason = fmt.Sprintf("%s answered HTTP %d", where, he.code)
	case errors.Is(err, errDamaged):
		reason = "the file arrived damaged, so Hadron deleted it"
	case errors.Is(err, syscall.ENOSPC):
		reason = "the disk is full"
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET):
		reason = "the network blocks " + where + " or dropped the connection"
	case errors.As(err, &nerr) && nerr.Timeout():
		reason = where + " didn't answer in time; the network may block it"
	case errors.As(err, &ue):
		reason = "the connection to " + where + " failed"
	default:
		reason = "something went wrong while saving it"
	}
	return ModelFailed + ": " + reason + ".", detail, host
}

// httpStatusError is a response other than 200 or 206.
type httpStatusError struct {
	code int
	host string
}

func (e httpStatusError) Error() string {
	return fmt.Sprintf("download failed: HTTP %d from %s", e.code, e.host)
}

// fetch downloads one file to a .part file, checks its size and sha256 and moves it into place.
// A .part left by a broken download is resumed; a damaged one is deleted, never used.
func (m *Models) fetch(ctx context.Context, f ModelFile, base int64) error {
	part := m.Path(f) + ".part"
	var have int64
	if st, err := os.Stat(part); err == nil && st.Size() < f.Size {
		have = st.Size()
	} else {
		_ = os.Remove(part)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	c := m.Client
	if c == nil {
		c = defaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		flags |= os.O_APPEND
	case resp.StatusCode == http.StatusOK:
		have = 0
		flags |= os.O_TRUNC
	default:
		return httpStatusError{code: resp.StatusCode, host: resp.Request.URL.Hostname()}
	}
	h := sha256.New()
	if have > 0 {
		pf, err := os.Open(part)
		if err != nil {
			return err
		}
		_, err = io.Copy(h, pf)
		pf.Close()
		if err != nil {
			return err
		}
	}
	out, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return err
	}
	got := have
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
			if got > f.Size {
				out.Close()
				_ = os.Remove(part)
				return fmt.Errorf("%w: more than %d bytes", errDamaged, f.Size)
			}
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
			// The .part stays: the next try resumes it.
			return fmt.Errorf("download failed: %w", rerr)
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if got != f.Size {
		if got > f.Size {
			_ = os.Remove(part)
		}
		return fmt.Errorf("%w: got %d bytes, want %d", errDamaged, got, f.Size)
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != f.SHA256 {
		_ = os.Remove(part)
		return fmt.Errorf("%w: sha256 %s", errDamaged, sum)
	}
	// The marker first, so the file is never seen in place without it.
	if err := os.WriteFile(m.okPath(f), []byte(f.SHA256+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Rename(part, m.Path(f)); err != nil {
		return err
	}
	m.set(func(s *ModelStatus) { s.Done = base + got })
	return nil
}
