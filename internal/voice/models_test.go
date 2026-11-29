package voice

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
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
	m := &Models{Dir: t.TempDir()}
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
	if s := m.Status(); s.Installed || !strings.Contains(s.Error, "checksum mismatch") {
		t.Fatalf("status = %+v", s)
	}
	if _, err := os.Stat(m.Path(SpeechModels[1]) + ".part"); err == nil {
		t.Fatal("a failed download leaves no .part file")
	}
}
