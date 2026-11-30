package voice

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// A Duplex is the microphone and the speaker through one echo-cancelling unit: what it plays is
// removed from what it hears, so the user can talk over Hadron without Hadron hearing itself.
type Duplex interface {
	// Audio is the microphone as PCM (16 kHz mono s16le).
	Audio() io.Reader
	// Play plays 24 kHz mono s16le to the end, or until ctx ends.
	Play(ctx context.Context, pcm []byte) error
	// Close stops the microphone and the speaker.
	Close() error
}

// EchoCanceller is a Duplex that may run without echo cancellation: when this Mac's audio devices
// cannot run Apple's voice processing, the helper starts without it.
type EchoCanceller interface {
	EchoCancelled() bool
}

// Worn marks a Duplex whose speaker is headphones: the microphone cannot hear what plays, so the
// user may talk over Hadron even when the helper runs without echo cancellation.
func Worn(d Duplex) Duplex { return worn{d} }

type worn struct{ Duplex }

func (worn) EchoCancelled() bool { return true }

// echoCancelled says whether d removes its own speech from the microphone; a Duplex that does
// not say is taken to.
func echoCancelled(d Duplex) bool {
	if e, ok := d.(EchoCanceller); ok {
		return e.EchoCancelled()
	}
	return true
}

// DuplexRate is the rate Play takes.
const DuplexRate = 24000

// HelperDuplex runs `hadron-mic converse`.
type HelperDuplex struct {
	Bin string
	// Input and Output are the chosen devices' UIDs; empty is the system default.
	Input, Output string
	// Ready bounds the wait for the microphone to open, the macOS permission prompt included.
	Ready time.Duration
	// Plain skips Apple's voice processing (echo cancellation): for headphones, where nothing
	// Hadron plays reaches the microphone, and as the fallback when voice processing fails.
	Plain bool
}

func (m HelperDuplex) args() []string {
	args := []string{"converse"}
	if m.Input != "" {
		args = append(args, "--input", m.Input)
	}
	if m.Output != "" {
		args = append(args, "--output", m.Output)
	}
	if m.Plain {
		args = append(args, "--plain")
	}
	return args
}

// Start opens the microphone and the speaker; it returns once both run. When the helper dies
// before it is ready (voice processing fails, or crashes, on some device setups), it starts once
// more without voice processing; the user only ever sees why the microphone could not open.
func (m HelperDuplex) Start(ctx context.Context) (Duplex, error) {
	d, err, early := m.start(ctx)
	if err == nil || !early || m.Plain || ctx.Err() != nil || errors.Is(err, ErrMicDenied) || errors.Is(err, errNoMicrophone) {
		return d, err
	}
	plain := m
	plain.Plain = true
	d, err, _ = plain.start(ctx)
	return d, err
}

// errNoMicrophone is the helper's exit code 4.
var errNoMicrophone = errors.New("no microphone is connected")

// start runs the helper once; early is true when it exited before it was ready.
func (m HelperDuplex) start(ctx context.Context) (Duplex, error, bool) {
	if _, err := os.Stat(m.Bin); err != nil {
		return nil, fmt.Errorf("the microphone helper is missing (%s)", m.Bin), false
	}
	perm, err := HelperMic{Bin: m.Bin}.Permission(ctx)
	if err != nil {
		return nil, err, false
	}
	if perm == "denied" || perm == "restricted" {
		return nil, ErrMicDenied, false
	}
	cmd := exec.Command(m.Bin, m.args()...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err, false
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err, false
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err, false
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start the microphone helper: %w", err), false
	}
	d := &helperDuplex{cmd: cmd, stdin: stdin, stdout: stdout, waiters: map[uint32]chan struct{}{}, ready: make(chan struct{}), exited: make(chan struct{})}
	go d.events(stderr)
	go func() {
		err := cmd.Wait()
		d.mu.Lock()
		d.waitErr = err
		for id, ch := range d.waiters {
			close(ch)
			delete(d.waiters, id)
		}
		d.mu.Unlock()
		close(d.exited)
	}()
	wait := m.Ready
	if wait <= 0 {
		wait = 60 * time.Second
	}
	select {
	case <-d.ready:
		return d, nil, false
	case <-d.exited:
		return nil, d.exitError(), true
	case <-time.After(wait):
		_ = d.Close()
		return nil, errors.New("the microphone did not open"), false
	case <-ctx.Done():
		_ = d.Close()
		return nil, ctx.Err(), false
	}
}

type helperDuplex struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser

	wmu     sync.Mutex
	mu      sync.Mutex
	next    uint32
	waiters map[uint32]chan struct{}
	log     []string
	waitErr error
	echo    bool
	input   string
	ready   chan struct{}
	exited  chan struct{}
	once    sync.Once
}

func (d *helperDuplex) events(r io.Reader) {
	sc := bufio.NewScanner(r)
	readyOnce := sync.Once{}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "@ready" || strings.HasPrefix(line, "@ready "):
			readyOnce.Do(func() {
				d.mu.Lock()
				d.echo = line != "@ready plain"
				d.mu.Unlock()
				close(d.ready)
			})
		case strings.HasPrefix(line, "@done "):
			n, err := strconv.ParseUint(strings.TrimPrefix(line, "@done "), 10, 32)
			if err != nil {
				continue
			}
			d.mu.Lock()
			if ch, ok := d.waiters[uint32(n)]; ok {
				close(ch)
				delete(d.waiters, uint32(n))
			}
			d.mu.Unlock()
		case strings.HasPrefix(line, "@input "):
			d.mu.Lock()
			d.input = strings.TrimPrefix(line, "@input ")
			d.mu.Unlock()
		case strings.HasPrefix(line, "@"):
		case strings.Contains(line, "no echo cancellation"):
			// Voice processing failed and the helper falls back: a note, never an error to show.
		default:
			d.mu.Lock()
			d.log = append(d.log, strings.TrimPrefix(line, "hadron-mic: "))
			if len(d.log) > 5 {
				d.log = d.log[1:]
			}
			d.mu.Unlock()
		}
	}
}

func (d *helperDuplex) exitError() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var ee *exec.ExitError
	if errors.As(d.waitErr, &ee) {
		switch ee.ExitCode() {
		case 2:
			return ErrMicDenied
		case 4:
			return errNoMicrophone
		}
	}
	// A crash in Apple's audio code says nothing about permission, and the last log line is
	// only a warning before it.
	if errors.As(d.waitErr, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() && (ws.Signal() == syscall.SIGSEGV || ws.Signal() == syscall.SIGBUS) {
			return errors.New("the microphone helper stopped unexpectedly")
		}
	}
	if len(d.log) > 0 {
		return errors.New(d.log[len(d.log)-1])
	}
	// macOS ends a process that opens the microphone without the user's permission.
	if errors.As(d.waitErr, &ee) && !ee.Exited() {
		return errors.New("macOS stopped Hadron from opening the microphone: allow it in System Settings → Privacy & Security → Microphone")
	}
	if d.waitErr != nil {
		return d.waitErr
	}
	return errors.New("the microphone stopped")
}

func (d *helperDuplex) Audio() io.Reader { return d.stdout }

// InputName is the microphone the helper opened (it may have fallen back from the chosen one).
func (d *helperDuplex) InputName() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.input
}

func (d *helperDuplex) EchoCancelled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.echo
}

func (d *helperDuplex) send(op byte, id uint32, payload []byte) error {
	head := make([]byte, 9)
	head[0] = op
	binary.LittleEndian.PutUint32(head[1:], id)
	binary.LittleEndian.PutUint32(head[5:], uint32(len(payload)))
	d.wmu.Lock()
	defer d.wmu.Unlock()
	if _, err := d.stdin.Write(head); err != nil {
		return err
	}
	if len(payload) > 0 {
		_, err := d.stdin.Write(payload)
		return err
	}
	return nil
}

func (d *helperDuplex) Play(ctx context.Context, pcm []byte) error {
	d.mu.Lock()
	d.next++
	id := d.next
	done := make(chan struct{})
	d.waiters[id] = done
	d.mu.Unlock()
	if err := d.send('P', id, pcm); err != nil {
		return fmt.Errorf("could not play speech: %w", err)
	}
	// The helper reports done when the last sample has played; the watchdog covers a lost event.
	length := time.Duration(len(pcm)/2) * time.Second / DuplexRate
	watchdog := time.NewTimer(length + 5*time.Second)
	defer watchdog.Stop()
	select {
	case <-done:
		select {
		case <-d.exited:
			return d.exitError()
		default:
			return nil
		}
	case <-ctx.Done():
		_ = d.send('S', 0, nil)
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
		return ctx.Err()
	case <-watchdog.C:
		_ = d.send('S', 0, nil)
		return errPlaybackStuck
	}
}

// Close asks the helper to quit and kills exactly that process if it does not.
func (d *helperDuplex) Close() error {
	d.once.Do(func() {
		_ = d.send('Q', 0, nil)
		_ = d.stdin.Close()
		select {
		case <-d.exited:
		case <-time.After(2 * time.Second):
			_ = d.cmd.Process.Kill()
			<-d.exited
		}
	})
	return nil
}

// DuplexPlayer plays Hadron's speech through a Duplex, so the echo canceller knows it.
type DuplexPlayer struct {
	D       Duplex
	OnLevel func(float64)
}

func (p DuplexPlayer) Play(ctx context.Context, path string, volume float64) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	pcm, rate, ch := wavPCM16(data)
	if rate == 0 || ch == 0 {
		return fmt.Errorf("cannot play %s: not 16-bit PCM", path)
	}
	out := toDuplexPCM(pcm, rate, ch, min(max(volume, 0), 1))
	if p.OnLevel != nil {
		stop := make(chan struct{})
		defer close(stop)
		go playLevels(data, p.OnLevel, stop)
	}
	return p.D.Play(ctx, out)
}

// DuplexPCM turns a 16-bit WAV into what a Duplex plays: mono at DuplexRate, at volume.
func DuplexPCM(wav []byte, volume float64) ([]byte, error) {
	pcm, rate, ch := wavPCM16(wav)
	if rate == 0 || ch == 0 {
		return nil, errors.New("not a 16-bit PCM WAV")
	}
	return toDuplexPCM(pcm, rate, ch, min(max(volume, 0), 1)), nil
}

// toDuplexPCM mixes to mono, applies the volume and resamples to DuplexRate (linear: speech only).
func toDuplexPCM(pcm []byte, rate, ch int, volume float64) []byte {
	frames := len(pcm) / (2 * ch)
	mono := make([]float64, frames)
	for i := range frames {
		var sum float64
		for c := range ch {
			sum += float64(int16(binary.LittleEndian.Uint16(pcm[(i*ch+c)*2:])))
		}
		mono[i] = sum / float64(ch) * volume
	}
	n := frames
	if rate != DuplexRate && frames > 0 {
		n = int(int64(frames) * DuplexRate / int64(rate))
	}
	out := make([]byte, 2*n)
	for i := range n {
		var v float64
		if rate == DuplexRate {
			v = mono[i]
		} else {
			pos := float64(i) * float64(rate) / DuplexRate
			j := int(pos)
			f := pos - float64(j)
			a := mono[min(j, frames-1)]
			b := mono[min(j+1, frames-1)]
			v = a + (b-a)*f
		}
		v = max(-32768, min(32767, v))
		binary.LittleEndian.PutUint16(out[2*i:], uint16(int16(v)))
	}
	return out
}

// RoutedPlayer plays through Default, or through the player set with Route while a
// conversation runs.
type RoutedPlayer struct {
	Default Player
	mu      sync.Mutex
	over    Player
}

// Route sends playback to p; nil goes back to Default.
func (r *RoutedPlayer) Route(p Player) {
	r.mu.Lock()
	r.over = p
	r.mu.Unlock()
}

func (r *RoutedPlayer) Play(ctx context.Context, path string, volume float64) error {
	r.mu.Lock()
	p := r.over
	r.mu.Unlock()
	if p == nil {
		p = r.Default
	}
	return p.Play(ctx, path, volume)
}

// FileDuplex is a stand-in microphone for checks without anyone's microphone: it "hears" a
// 16 kHz mono WAV after a second of quiet, then quiet, in real time; what it plays is silent.
// Hadron uses it only when HADRON_VOICE_MIC_FILE names a file.
type FileDuplex struct {
	pr *io.PipeReader
}

// NewFileDuplex starts feeding the file; ctx ends it.
func NewFileDuplex(ctx context.Context, path string) (*FileDuplex, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pcm, rate, ch := wavPCM16(data)
	if rate != PCMRate || ch != 1 {
		return nil, fmt.Errorf("%s must be a 16 kHz mono 16-bit WAV", path)
	}
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		quiet := make([]byte, frameBytes)
		feed := append(append(make([]byte, 33*frameBytes), pcm...), make([]byte, frameBytes-len(pcm)%frameBytes)...)
		t := time.NewTicker(frameDur)
		defer t.Stop()
		for i := 0; ; i += frameBytes {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			f := quiet
			if i+frameBytes <= len(feed) {
				f = feed[i : i+frameBytes]
			}
			if _, err := pw.Write(f); err != nil {
				return
			}
		}
	}()
	return &FileDuplex{pr: pr}, nil
}

func (f *FileDuplex) Audio() io.Reader { return f.pr }

func (f *FileDuplex) Play(ctx context.Context, pcm []byte) error {
	select {
	case <-time.After(time.Duration(len(pcm)/2) * time.Second / DuplexRate):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *FileDuplex) Close() error { return f.pr.Close() }
