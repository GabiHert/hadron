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

func scriptHelper(t *testing.T, converse string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "hadron-mic")
	script := "#!/bin/sh\ncase \"$1\" in\nstatus) echo authorized ;;\nconverse)\n" + converse + "\n;;\nesac\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// When the default microphone fails to start (a virtual driver, -10875), the helper falls back
// to another; the conversation opens, and Hadron knows which microphone it uses.
func TestAMicrophoneThatFailsFallsBackToAnother(t *testing.T) {
	bin := scriptHelper(t, `echo "hadron-mic: could not start the microphone Acme Virtual Audio: The operation couldn't be completed. (com.apple.coreaudio.avfaudio error -10875.)" >&2
echo "@input Built-in Microphone" >&2
echo "@ready plain" >&2
cat >/dev/null`)
	d, err := HelperDuplex{Bin: bin, Plain: true, Ready: 5 * time.Second}.Start(context.Background())
	if err != nil {
		t.Fatalf("Start = %v; want the fallback microphone", err)
	}
	defer d.Close()
	n, ok := d.(interface{ InputName() string })
	if !ok || n.InputName() != "Built-in Microphone" {
		t.Fatalf("input in use = %v", d)
	}
}

// When no microphone starts, the error names the device that failed, not a bare -10875.
func TestWhenNoMicrophoneStartsTheErrorNamesIt(t *testing.T) {
	bin := scriptHelper(t, `echo "hadron-mic: could not start the microphone Acme Virtual Audio: error -10875" >&2
echo "hadron-mic: could not start the microphone Built-in Microphone: error -10875" >&2
echo "hadron-mic: could not start the microphone Acme Virtual Audio: error -10875" >&2
exit 1`)
	_, err := HelperDuplex{Bin: bin, Plain: true, Ready: 5 * time.Second}.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Acme Virtual Audio") {
		t.Fatalf("err = %v; want the failing device named", err)
	}
}

// Dictation's recorder reports the line it exited on, without the helper's event lines.
func TestTheRecordersErrorIsItsLastMessage(t *testing.T) {
	got := lastHelperLine("@input Built-in Microphone\nhadron-mic: could not start the microphone Acme Virtual Audio: error -10875\n")
	if got != "could not start the microphone Acme Virtual Audio: error -10875" {
		t.Fatalf("lastHelperLine = %q", got)
	}
}

func recordHelper(t *testing.T, record string) HelperMic {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "hadron-mic")
	script := "#!/bin/sh\ncase \"$1\" in\nstatus) echo authorized ;;\nrecord)\n" + record + "\n;;\nesac\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return HelperMic{Bin: bin}
}

// The microphone test reports why no microphone started, naming the device and the stage, as
// the helper said it (-10868 is a format the device's unit refused).
func TestTheMicrophoneTestNamesTheDeviceAndStage(t *testing.T) {
	m := recordHelper(t, `echo "hadron-mic: could not start the microphone Acme Virtual Audio (capture, start): no audio arrived within 3 seconds" >&2
echo "hadron-mic: could not start the microphone Acme Virtual Audio (engine, engine start): The operation couldn't be completed. (com.apple.coreaudio.avfaudio error -10868.)" >&2
echo "hadron-mic: could not start the microphone Acme Virtual Audio (capture, start): no audio arrived within 3 seconds; also tried MacBook Pro Microphone" >&2
exit 1`)
	l := CheckMic(context.Background(), m, 200*time.Millisecond, func(MicLevel) {})
	if !l.Done || l.Sound || !strings.Contains(l.Error, "Acme Virtual Audio (capture, start)") || !strings.Contains(l.Error, "also tried MacBook Pro Microphone") {
		t.Fatalf("check = %+v; want the device and stage named", l)
	}
}

// A microphone that works reports sound and which device the helper opened (after a fallback).
func TestTheMicrophoneTestSaysWhichMicrophoneItHeard(t *testing.T) {
	m := recordHelper(t, `echo "hadron-mic: could not start the microphone Acme Virtual Audio (engine, format): the engine reports 48000 Hz, 2 channels; the device runs at 16000 Hz" >&2
echo "@input MacBook Pro Microphone" >&2
head -c 32000 /dev/urandom
cat >/dev/null`)
	var n int
	l := CheckMic(context.Background(), m, 300*time.Millisecond, func(MicLevel) { n++ })
	if !l.Done || !l.Sound || l.Error != "" || l.Input != "MacBook Pro Microphone" || n < 2 {
		t.Fatalf("check = %+v after %d readings; want sound from the fallback microphone", l, n)
	}
}
