package voice

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const deviceJSON = `{"inputs":[{"uid":"BuiltInMic","name":"Built-in Microphone","transport":"builtin","default":true},{"uid":"usb-1","name":"Acme USB Mic","transport":"usb","default":false}],"outputs":[{"uid":"BuiltInSpeaker","name":"Built-in Speakers","transport":"builtin","default":true},{"uid":"bt-1","name":"Beta Buds","transport":"bluetooth","default":false,"headphones":true}]}`

// fakeHelper writes a stand-in hadron-mic that logs its arguments to log. devices prints the
// list (and with --watch, waits for stdin to close); play waits for stdin to close when the file
// is named "long.wav", and otherwise ends at once.
func fakeHelper(t *testing.T) (bin, log string) {
	t.Helper()
	dir := t.TempDir()
	bin, log = filepath.Join(dir, "hadron-mic"), filepath.Join(dir, "args.log")
	script := `#!/bin/sh
echo "$@" >> "` + log + `"
case "$1" in
devices)
  echo '` + deviceJSON + `'
  if [ "$2" = "--watch" ]; then cat >/dev/null; fi ;;
play)
  for a in "$@"; do last="$a"; done
  case "$last" in *long.wav) cat >/dev/null ;; esac ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func readLog(t *testing.T, log string) string {
	t.Helper()
	b, _ := os.ReadFile(log)
	return string(b)
}

func TestDevicesListsAndPicks(t *testing.T) {
	bin, _ := fakeHelper(t)
	l, err := HelperMic{Bin: bin}.Devices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Inputs) != 2 || len(l.Outputs) != 2 {
		t.Fatalf("got %+v", l)
	}
	if d, _ := l.Output("bt-1"); !d.Headphones {
		t.Fatal("the buds are headphones")
	}
	if d, _ := l.Output(""); d.UID != "BuiltInSpeaker" {
		t.Fatalf("no choice is the default, got %q", d.UID)
	}
	if d, _ := l.Input("unplugged"); d.UID != "BuiltInMic" {
		t.Fatalf("a device that is not connected falls back to the default, got %q", d.UID)
	}
}

func TestDeviceWatchRunsWhileHeld(t *testing.T) {
	bin, log := fakeHelper(t)
	var mu sync.Mutex
	var got []DeviceList
	w := &DeviceWatch{Bin: bin, OnChange: func(l DeviceList) { mu.Lock(); got = append(got, l); mu.Unlock() }}
	r1, err := w.Hold()
	if err != nil {
		t.Fatal(err)
	}
	r2, _ := w.Hold()
	waitFor(t, "the first list", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 1 })
	if l, ok := w.Last(); !ok || len(l.Outputs) != 2 {
		t.Fatal("Last keeps the newest list")
	}
	if n := strings.Count(readLog(t, log), "devices --watch"); n != 1 {
		t.Fatalf("two holders share one watcher, started %d", n)
	}
	r1()
	r1() // a second release by the same holder does nothing
	w.mu.Lock()
	running := w.cmd != nil
	w.mu.Unlock()
	if !running {
		t.Fatal("the watcher stopped while someone still holds it")
	}
	r2()
	w.mu.Lock()
	running = w.cmd != nil
	w.mu.Unlock()
	if running {
		t.Fatal("the watcher runs with nobody holding it")
	}
}

type recordPlayer struct {
	mu    sync.Mutex
	paths []string
}

func (p *recordPlayer) Play(ctx context.Context, path string, volume float64) error {
	p.mu.Lock()
	p.paths = append(p.paths, path)
	p.mu.Unlock()
	return nil
}

func TestDevicePlayerUsesTheChosenSpeaker(t *testing.T) {
	bin, log := fakeHelper(t)
	dir := t.TempDir()
	short, long := filepath.Join(dir, "short.wav"), filepath.Join(dir, "long.wav")
	_ = os.WriteFile(short, wav(1600), 0o600)
	_ = os.WriteFile(long, wav(160000), 0o600)
	chosen := ""
	def := &recordPlayer{}
	p := &DevicePlayer{Default: def, Bin: bin, Output: func() string { return chosen }}

	if err := p.Play(context.Background(), short, 0.5); err != nil {
		t.Fatal(err)
	}
	if len(def.paths) != 1 || readLog(t, log) != "" {
		t.Fatal("with no speaker chosen it plays through the default player")
	}

	chosen = "bt-1"
	if err := p.Play(context.Background(), short, 0.5); err != nil {
		t.Fatal(err)
	}
	if got := readLog(t, log); !strings.Contains(got, "play --output bt-1 --volume 0.50 "+short) {
		t.Fatalf("helper got %q", got)
	}

	// Stopping speech stops the helper.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Play(ctx, long, 1) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the helper kept playing after stop")
	}
}

func TestHelpersGetTheChosenDevices(t *testing.T) {
	bin, _ := fakeHelper(t)
	args := []string{"converse", "--input", "usb-1", "--output", "bt-1"}
	d := HelperDuplex{Bin: bin, Input: "usb-1", Output: "bt-1"}
	if got := d.args(); strings.Join(got, " ") != strings.Join(args, " ") {
		t.Fatalf("converse args = %q", got)
	}
	if got := (HelperDuplex{Bin: bin}).args(); strings.Join(got, " ") != "converse" {
		t.Fatalf("no choice adds no flags, got %q", got)
	}
	m := HelperMic{Bin: bin, Device: func() string { return "usb-1" }}
	if got := m.args(); strings.Join(got, " ") != "record --input usb-1" {
		t.Fatalf("record args = %q", got)
	}
}
