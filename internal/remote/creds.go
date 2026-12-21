package remote

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// KeychainService is the login keychain service that holds the pairing credentials.
const KeychainService = "Hadron remote"

// Credentials are what Hadron needs to talk to the mailbox again after a restart.
type Credentials struct {
	DeviceID     string `json:"device_id"`
	RefreshToken string `json:"refresh_token"`
	Server       string `json:"server"`
}

// CredentialStore keeps the credentials. Load reports ok=false when nothing is saved, or when what
// is saved belongs to another server than ServerURL().
type CredentialStore interface {
	Load() (Credentials, bool, error)
	Save(Credentials) error
	Delete() error
}

// NewCredentialStore returns the file store when HADRON_SECRETS=file, else the login keychain.
func NewCredentialStore(home string) CredentialStore {
	if os.Getenv("HADRON_SECRETS") == "file" {
		return &FileStore{Path: filepath.Join(home, "remote-credentials.json")}
	}
	return &KeychainStore{Account: KeychainAccount(home)}
}

// KeychainAccount names the keychain item of a data directory, so two homes never share one.
func KeychainAccount(home string) string {
	abs, err := filepath.Abs(home)
	if err != nil {
		abs = home
	}
	sum := sha256.Sum256([]byte(filepath.Clean(abs)))
	return "device-" + hex.EncodeToString(sum[:])[:16]
}

func forThisServer(c Credentials) bool { return c.Server != "" && c.Server == ServerURL() }

// FileStore keeps the credentials in a 0600 JSON file.
type FileStore struct {
	Path string
	mu   sync.Mutex
}

// Load implements CredentialStore.
func (f *FileStore) Load() (Credentials, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Credentials{}, false, nil
	}
	if err != nil {
		return Credentials{}, false, err
	}
	var c Credentials
	if err := json.Unmarshal(b, &c); err != nil {
		return Credentials{}, false, fmt.Errorf("%s is not valid JSON: %w", f.Path, err)
	}
	if !forThisServer(c) {
		return Credentials{}, false, nil
	}
	return c, true, nil
}

// Save implements CredentialStore.
func (f *FileStore) Save(c Credentials) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := json.Marshal(c)
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	tmp := f.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.Path)
}

// Delete implements CredentialStore.
func (f *FileStore) Delete() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.Remove(f.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// keychainNotFound is the exit code security(1) uses for "the item could not be found".
const keychainNotFound = 44

// KeychainStore keeps the credentials in the macOS login keychain, as base64 JSON. The value
// reaches security(1) on stdin, never on a command line.
type KeychainStore struct {
	Bin     string // /usr/bin/security; tests replace it
	Account string
}

func (k *KeychainStore) bin() string {
	if k.Bin != "" {
		return k.Bin
	}
	return "/usr/bin/security"
}

// Load implements CredentialStore.
func (k *KeychainStore) Load() (Credentials, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, k.bin(), "find-generic-password", "-s", KeychainService, "-a", k.Account, "-w").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == keychainNotFound {
			return Credentials{}, false, nil
		}
		// A locked keychain, a refused prompt or a timeout says nothing about the item: report it, so
		// the caller retries instead of treating the credentials as gone.
		return Credentials{}, false, errors.New("could not read the remote connection from your keychain")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return Credentials{}, false, errors.New("the keychain item for the remote connection is not one Hadron wrote")
	}
	var c Credentials
	if err := json.Unmarshal(raw, &c); err != nil {
		return Credentials{}, false, errors.New("the keychain item for the remote connection is not one Hadron wrote")
	}
	if !forThisServer(c) {
		return Credentials{}, false, nil
	}
	return c, true, nil
}

// Save implements CredentialStore.
func (k *KeychainStore) Save(c Credentials) error {
	b, _ := json.Marshal(c)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, k.bin(), "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %q -a %q -l %q -w %s\n",
		KeychainService, k.Account, KeychainService, base64.StdEncoding.EncodeToString(b)))
	if out, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(out), "error") {
		return errors.New("macOS did not save the connection in your keychain")
	}
	return nil
}

// Delete implements CredentialStore.
func (k *KeychainStore) Delete() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, k.bin(), "delete-generic-password", "-s", KeychainService, "-a", k.Account).Run()
	return nil
}
