package voice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// HelperMic records through the hadron-mic helper in the app bundle. The helper runs only while
// the user holds the key; Hadron stops exactly the process it started.
type HelperMic struct {
	Bin string
	// Device is the chosen microphone's UID, read at each start; nil or empty is the default.
	Device func() string
}

// ErrMicDenied says macOS does not let Hadron use the microphone.
var ErrMicDenied = errors.New("macOS does not let Hadron use the microphone: allow it in System Settings → Privacy & Security → Microphone")

// Permission asks the helper for the microphone permission without asking the user.
func (m HelperMic) Permission(ctx context.Context) (string, error) {
	if _, err := os.Stat(m.Bin); err != nil {
		return "", fmt.Errorf("the microphone helper is missing (%s)", m.Bin)
	}
	out, err := exec.CommandContext(ctx, m.Bin, "status").Output()
	if err != nil {
		return "", fmt.Errorf("hadron-mic status: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (m HelperMic) args() []string {
	args := []string{"record"}
	if m.Device != nil {
		if uid := m.Device(); uid != "" {
			args = append(args, "--input", uid)
		}
	}
	return args
}

func (m HelperMic) Start(ctx context.Context) (io.ReadCloser, error) {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	perm, err := m.Permission(cctx)
	cancel()
	if err != nil {
		return nil, err
	}
	if perm == "denied" || perm == "restricted" {
		return nil, ErrMicDenied
	}
	cmd := exec.Command(m.Bin, m.args()...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start the microphone helper: %w", err)
	}
	done := make(chan error, 1)
	r := &helperStream{ReadCloser: stdout, done: done, stderr: &stderr}
	go func() {
		<-ctx.Done()
		// Closing stdin asks the helper to stop; one that does not is killed by its pid.
		_ = stdin.Close()
		select {
		case <-r.exited():
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
		}
	}()
	go func() { done <- cmd.Wait() }()
	return r, nil
}

// helperStream is the helper's audio; Close waits for the helper to exit.
type helperStream struct {
	io.ReadCloser
	done   chan error
	stderr *bytes.Buffer
	once   sync.Once
	exit   chan struct{}
	err    error
	mu     sync.Mutex
}

func (h *helperStream) exited() <-chan struct{} {
	h.once.Do(func() {
		h.exit = make(chan struct{})
		go func() {
			h.err = <-h.done
			close(h.exit)
		}()
	})
	return h.exit
}

func (h *helperStream) Close() error {
	_ = h.ReadCloser.Close()
	<-h.exited()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		var ee *exec.ExitError
		if errors.As(h.err, &ee) && ee.ExitCode() == 2 {
			return ErrMicDenied
		}
		if msg := lastHelperLine(h.stderr.String()); msg != "" {
			return errors.New(msg)
		}
	}
	return nil
}

// lastHelperLine is the helper's last message: its "@" event lines are not messages, and the
// last line is the one it exited on (it names the device that failed).
func lastHelperLine(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" || strings.HasPrefix(l, "@") {
			continue
		}
		return strings.TrimPrefix(l, "hadron-mic: ")
	}
	return ""
}

// InputName is the microphone the helper opened ("@input <name>"), once it has exited.
func (h *helperStream) InputName() string {
	select {
	case <-h.exited():
	default:
		return ""
	}
	for _, l := range strings.Split(h.stderr.String(), "\n") {
		if strings.HasPrefix(l, "@input ") {
			return strings.TrimSpace(strings.TrimPrefix(l, "@input "))
		}
	}
	return ""
}
