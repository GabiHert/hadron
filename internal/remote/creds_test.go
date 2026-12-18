package remote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSecurity writes a stand-in for /usr/bin/security that keeps items as files in dir and logs
// every call, so a test never touches the real keychain.
func fakeSecurity(t *testing.T) (bin, dir string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "security")
	script := `#!/bin/sh
D="$(dirname "$0")"
echo "$@" >> "$D/calls.log"
case "$1" in
-i)
  line="$(cat)"
  echo "$line" >> "$D/stdin.log"
  acct="$(echo "$line" | sed -n 's/.* -a "\([^"]*\)".*/\1/p')"
  val="$(echo "$line" | sed -n 's/.* -w \([^ ]*\)$/\1/p')"
  echo "$val" > "$D/item-$acct"
  ;;
find-generic-password)
  acct=""; prev=""
  for a in "$@"; do [ "$prev" = "-a" ] && acct="$a"; prev="$a"; done
  [ -f "$D/exit" ] && exit "$(cat "$D/exit")"
  [ -f "$D/item-$acct" ] || exit 44
  cat "$D/item-$acct"
  ;;
delete-generic-password)
  acct=""; prev=""
  for a in "$@"; do [ "$prev" = "-a" ] && acct="$a"; prev="$a"; done
  rm -f "$D/item-$acct"
  ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, dir
}

func TestCredentialStores(t *testing.T) {
	t.Setenv("HADRON_REMOTE_SERVER", "http://127.0.0.1:9001")
	want := Credentials{DeviceID: "dev-1", RefreshToken: "rt-secret", Server: "http://127.0.0.1:9001"}

	t.Run("file", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HADRON_HOME", home)
		t.Setenv("HADRON_SECRETS", "file")
		s := NewCredentialStore(home)
		if _, ok, err := s.Load(); ok || err != nil {
			t.Fatalf("empty load = %v, %v", ok, err)
		}
		if err := s.Save(want); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(filepath.Join(home, "remote-credentials.json"))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("file = %v, %v", fi, err)
		}
		got, ok, err := s.Load()
		if err != nil || !ok || got != want {
			t.Fatalf("load = %+v %v %v", got, ok, err)
		}
		t.Setenv("HADRON_REMOTE_SERVER", "http://127.0.0.1:9002")
		if _, ok, _ := s.Load(); ok {
			t.Fatal("credentials for another server were returned")
		}
		t.Setenv("HADRON_REMOTE_SERVER", "http://127.0.0.1:9001")
		if err := s.Delete(); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := s.Load(); ok {
			t.Fatal("credentials survive Delete")
		}
		if err := s.Delete(); err != nil {
			t.Fatalf("second delete: %v", err)
		}
	})

	t.Run("keychain", func(t *testing.T) {
		bin, dir := fakeSecurity(t)
		homeA, homeB := t.TempDir(), t.TempDir()
		a := &KeychainStore{Bin: bin, Account: KeychainAccount(homeA)}
		b := &KeychainStore{Bin: bin, Account: KeychainAccount(homeB)}
		if a.Account == b.Account || !strings.HasPrefix(a.Account, "device-") || len(a.Account) != len("device-")+16 {
			t.Fatalf("accounts = %q %q", a.Account, b.Account)
		}
		if KeychainAccount(homeA+"/") != a.Account {
			t.Fatal("account is not derived from the cleaned path")
		}
		if err := a.Save(want); err != nil {
			t.Fatal(err)
		}
		got, ok, err := a.Load()
		if err != nil || !ok || got != want {
			t.Fatalf("load = %+v %v %v", got, ok, err)
		}
		if _, ok, _ := b.Load(); ok {
			t.Fatal("two homes share an item")
		}
		calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
		if strings.Contains(string(calls), "rt-secret") {
			t.Fatal("the token reached argv")
		}
		stdin, _ := os.ReadFile(filepath.Join(dir, "stdin.log"))
		if !strings.Contains(string(stdin), `-s "Hadron remote"`) || strings.Contains(string(stdin), "rt-secret") {
			t.Fatalf("stdin = %q", stdin)
		}
		t.Setenv("HADRON_REMOTE_SERVER", "http://127.0.0.1:9002")
		if _, ok, _ := a.Load(); ok {
			t.Fatal("credentials for another server were returned")
		}
		t.Setenv("HADRON_REMOTE_SERVER", "http://127.0.0.1:9001")
		if err := a.Delete(); err != nil {
			t.Fatal(err)
		}
		if _, ok, _ := a.Load(); ok {
			t.Fatal("item survives Delete")
		}
	})

	t.Run("keychain failures are not a missing item", func(t *testing.T) {
		bin, dir := fakeSecurity(t)
		k := &KeychainStore{Bin: bin, Account: KeychainAccount(t.TempDir())}
		if err := k.Save(want); err != nil {
			t.Fatal(err)
		}
		// 36: the keychain is locked. The item exists; Load must say it could not read it.
		if err := os.WriteFile(filepath.Join(dir, "exit"), []byte("36"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := k.Load(); ok || err == nil {
			t.Fatalf("exit 36: ok=%v err=%v, want an error", ok, err)
		}
		// 44: not found is a plain "nothing saved".
		if err := os.WriteFile(filepath.Join(dir, "exit"), []byte("44"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := k.Load(); ok || err != nil {
			t.Fatalf("exit 44: ok=%v err=%v, want not found without an error", ok, err)
		}
	})

	t.Run("selection", func(t *testing.T) {
		t.Setenv("HADRON_SECRETS", "file")
		if _, ok := NewCredentialStore(t.TempDir()).(*FileStore); !ok {
			t.Fatal("HADRON_SECRETS=file should give the file store")
		}
		t.Setenv("HADRON_SECRETS", "")
		if _, ok := NewCredentialStore(t.TempDir()).(*KeychainStore); !ok {
			t.Fatal("default should be the keychain store")
		}
	})
}

func TestServerURL(t *testing.T) {
	cases := map[string]string{
		"https://mail.example.test/path?q=1#f": "https://mail.example.test",
		"http://127.0.0.1:8080":                "http://127.0.0.1:8080",
		"http://localhost:8080/":               "http://localhost:8080",
		"http://mail.example.test":             "",
		"ftp://mail.example.test":              "",
		"not a url":                            "",
		"":                                     "",
	}
	for in, want := range cases {
		t.Setenv("HADRON_REMOTE_SERVER", in)
		if got := ServerURL(); got != want {
			t.Errorf("ServerURL(%q) = %q, want %q", in, got, want)
		}
	}
	t.Setenv("HADRON_REMOTE_SERVER", "")
	if ServerURL() != "" {
		t.Error("default server should be empty in a source build")
	}
}
