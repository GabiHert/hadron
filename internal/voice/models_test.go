package voice

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestModelPinsAreWellFormed(t *testing.T) {
	hex64 := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, f := range SpeechModels {
		if !hex64.MatchString(f.SHA256) || f.Size <= 0 || !strings.HasPrefix(f.URL, "https://huggingface.co/") || f.File == "" {
			t.Errorf("bad pin %+v", f)
		}
	}
}

func TestModelsInstallVerifiesChecksums(t *testing.T) {
	body := map[string][]byte{"/a.bin": []byte("model a"), "/b.bin": []byte("vad b")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body[r.URL.Path]) }))
	defer srv.Close()
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	saved := SpeechModels
	defer func() { SpeechModels = saved }()
	SpeechModels = []ModelFile{
		{Name: "a", URL: srv.URL + "/a.bin", SHA256: sum(body["/a.bin"]), Size: int64(len(body["/a.bin"])), File: "a.bin"},
		{Name: "b", URL: srv.URL + "/b.bin", SHA256: sum(body["/b.bin"]), Size: int64(len(body["/b.bin"])), File: "b.bin"},
	}
	m := &Models{Dir: t.TempDir(), Backoff: []time.Duration{time.Millisecond, time.Millisecond}}
	if m.Installed() {
		t.Fatal("nothing installed yet")
	}
	m.Install()
	waitFor(t, "install", func() bool { s := m.Status(); return !s.Installing && (s.Installed || s.Error != "") })
	if s := m.Status(); !s.Installed || s.Error != "" {
		t.Fatalf("status = %+v", s)
	}
	if err := m.Remove(); err != nil || m.Installed() {
		t.Fatal("remove")
	}
	SpeechModels[1].SHA256 = strings.Repeat("0", 64)
	m.Install()
	waitFor(t, "install", func() bool { s := m.Status(); return !s.Installing && s.Error != "" })
	if s := m.Status(); s.Installed || s.State != "failed" || !strings.HasPrefix(s.Error, ModelFailed) || !strings.Contains(s.Error, "damaged") {
		t.Fatalf("status = %+v", s)
	}
	if _, err := os.Stat(m.Path(SpeechModels[1]) + ".part"); err == nil {
		t.Fatal("a failed download leaves no .part file")
	}
}

// pinned serves body at /m.bin and pins SpeechModels to it (one file) for the test.
func pinned(t *testing.T, body []byte, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	saved := SpeechModels
	t.Cleanup(func() { SpeechModels = saved })
	sum := sha256.Sum256(body)
	SpeechModels = []ModelFile{{Name: "m", URL: srv.URL + "/m.bin", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body)), File: "m.bin"}}
	return srv
}

func settle(t *testing.T, m *Models) ModelStatus {
	t.Helper()
	waitFor(t, "the download to end", func() bool { return !m.Status().Installing })
	return m.Status()
}

// A download that fails twice works on the third try.
func TestModelDownloadRetries(t *testing.T) {
	body := []byte("the listening model")
	var mu sync.Mutex
	n := 0
	pinned(t, body, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		n++
		k := n
		mu.Unlock()
		if k < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write(body)
	})
	m := &Models{Dir: t.TempDir(), Backoff: []time.Duration{time.Millisecond, time.Millisecond}}
	m.Install()
	if s := settle(t, m); s.State != "ready" || s.Attempts != 3 || s.Error != "" {
		t.Fatalf("status = %+v; want ready after 3 tries", s)
	}
}

// A download cut off half way resumes from where it stopped (HTTP Range) on the next try.
func TestModelDownloadResumes(t *testing.T) {
	body := []byte(strings.Repeat("0123456789", 1000))
	var mu sync.Mutex
	var ranges []string
	first := true
	pinned(t, body, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		cut := first
		first = false
		mu.Unlock()
		if cut {
			w.Header().Set("Content-Length", "10000")
			w.Write(body[:4000])
			// Hang up mid-body.
			if hj, ok := w.(http.Hijacker); ok {
				c, _, _ := hj.Hijack()
				c.Close()
			}
			return
		}
		http.ServeContent(w, r, "m.bin", time.Time{}, strings.NewReader(string(body)))
	})
	m := &Models{Dir: t.TempDir(), Backoff: []time.Duration{time.Millisecond, time.Millisecond}}
	m.Install()
	if s := settle(t, m); s.State != "ready" {
		t.Fatalf("status = %+v", s)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ranges) != 2 || ranges[0] != "" || ranges[1] != "bytes=4000-" {
		t.Fatalf("requests' Range = %q; want a fresh one, then bytes=4000-", ranges)
	}
}

// A blocked host says so plainly, after the retries, and nothing is installed.
func TestABlockedModelHostIsSaidPlainly(t *testing.T) {
	pinned(t, []byte("x"), func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) })
	m := &Models{Dir: t.TempDir(), Backoff: []time.Duration{time.Millisecond, time.Millisecond}}
	m.Install()
	s := settle(t, m)
	if s.State != "failed" || s.Installed || s.Attempts != 3 || !strings.Contains(s.Error, "the network blocks 127.0.0.1 (HTTP 403)") || s.Host != "127.0.0.1" {
		t.Fatalf("status = %+v", s)
	}
}

// The download trusts only what macOS trusts: a certificate nobody vouches for (as a network
// security check presents when its root is not installed) fails, and says why. No TLS bypass.
func TestAnUntrustedCertificateFailsAndSaysWhy(t *testing.T) {
	body := []byte("x")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	saved := SpeechModels
	defer func() { SpeechModels = saved }()
	sum := sha256.Sum256(body)
	SpeechModels = []ModelFile{{Name: "m", URL: srv.URL + "/m.bin", SHA256: hex.EncodeToString(sum[:]), Size: 1, File: "m.bin"}}
	m := &Models{Dir: t.TempDir(), Backoff: []time.Duration{time.Millisecond, time.Millisecond}}
	m.Install()
	s := settle(t, m)
	if s.State != "failed" || !strings.Contains(s.Error, "doesn't trust the certificate") {
		t.Fatalf("status = %+v", s)
	}
}

// A file of the right size but the wrong content (no marker) is checked, deleted and not used;
// Ensure then starts the download.
func TestADamagedModelFileIsDeletedAndDownloadedAgain(t *testing.T) {
	body := []byte("the real model")
	pinned(t, body, func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
	m := &Models{Dir: t.TempDir(), Backoff: []time.Duration{time.Millisecond}}
	path := m.Path(SpeechModels[0])
	if err := os.WriteFile(path, []byte("the fake model"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok, s := m.Ensure()
	if ok {
		t.Fatal("a wrong file of the right size counts as installed")
	}
	if s.State != "downloading" {
		t.Fatalf("Ensure did not start the download: %+v", s)
	}
	if s := settle(t, m); s.State != "ready" || len(s.Files) != 1 || !s.Files[0].Verified {
		t.Fatalf("status = %+v", s)
	}
	if got, _ := os.ReadFile(path); string(got) != string(body) {
		t.Fatalf("model = %q", got)
	}
}
