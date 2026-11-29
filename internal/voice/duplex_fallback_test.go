package voice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// crashingHelper stands in for hadron-mic on a Mac where voice processing fails and the helper
// then crashes (as with Bluetooth headphones and virtual devices): converse without --plain logs
// the failure and dies of SIGSEGV; with --plain it is ready without echo cancellation.
func crashingHelper(t *testing.T) (bin, log string) {
	t.Helper()
	dir := t.TempDir()
	bin, log = filepath.Join(dir, "hadron-mic"), filepath.Join(dir, "args.log")
	script := `#!/bin/sh
echo "$@" >> "` + log + `"
case "$1" in
status) echo authorized ;;
converse)
  case " $* " in
  *" --plain "*) echo "@ready plain" >&2; cat >/dev/null ;;
  *) echo "hadron-mic: no echo cancellation: The operation couldn't be completed. (com.apple.coreaudio.avfaudio error -10875.)" >&2
     kill -SEGV $$ ;;
  esac ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

// When voice processing makes the helper die before it is ready, the conversation still opens,
// without echo cancellation, and the user never sees the voice-processing error.
func TestAFailedVoiceProcessingFallsBackSilently(t *testing.T) {
	bin, log := crashingHelper(t)
	d, err := HelperDuplex{Bin: bin, Ready: 5 * time.Second}.Start(context.Background())
	if err != nil {
		t.Fatalf("Start = %v; want the plain fallback, not an error", err)
	}
	defer d.Close()
	if echoCancelled(d) {
		t.Fatal("the fallback claims echo cancellation")
	}
	runs := strings.Split(strings.TrimSpace(readLog(t, log)), "\n")
	var converse []string
	for _, r := range runs {
		if strings.HasPrefix(r, "converse") {
			converse = append(converse, r)
		}
	}
	if len(converse) != 2 || converse[0] != "converse" || converse[1] != "converse --plain" {
		t.Fatalf("helper runs = %q; want converse, then converse --plain", converse)
	}
}

// With headphones Hadron asks for no voice processing at all: one run, with --plain.
func TestHeadphonesSkipVoiceProcessing(t *testing.T) {
	bin, log := crashingHelper(t)
	d, err := HelperDuplex{Bin: bin, Plain: true, Ready: 5 * time.Second}.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := readLog(t, log); strings.Count(got, "converse") != 1 || !strings.Contains(got, "converse --plain") {
		t.Fatalf("helper runs = %q; want one converse --plain", got)
	}
}

// A helper that crashes even without voice processing reports a plain reason, not the
// voice-processing log line and not a permission problem.
func TestACrashWithoutVoiceProcessingIsNotShownAsAnEchoError(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "hadron-mic")
	script := `#!/bin/sh
case "$1" in
status) echo authorized ;;
converse) echo "hadron-mic: no echo cancellation: error -10875" >&2; kill -SEGV $$ ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := HelperDuplex{Bin: bin, Ready: 5 * time.Second}.Start(context.Background())
	if err == nil {
		t.Fatal("Start worked with a helper that always crashes")
	}
	if msg := err.Error(); strings.Contains(msg, "echo") || strings.Contains(msg, "10875") || strings.Contains(msg, "System Settings") {
		t.Fatalf("error = %q; want a plain reason", msg)
	}
}
