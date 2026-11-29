package voice

import (
	"archive/tar"
	"bufio"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// TTSRequest and TTSReply are the messages between Hadron and its Kokoro worker.
type TTSRequest struct {
	Text    string  `json:"text"`
	Speaker int     `json:"speaker"`
	Speed   float64 `json:"speed"`
	// Out is the WAV file the worker writes.
	Out string `json:"out"`
}

type TTSReply struct {
	Error string `json:"error,omitempty"`
}

// A Voice is one choice in the voice menu: a friendly name and the engine voice behind it.
type Voice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Engine string `json:"-"`
	// Speaker is the Kokoro speaker; Say is the macOS voice name ("" is the system voice).
	Speaker int    `json:"-"`
	Say     string `json:"-"`
	// KokoroName is the speaker's name in Kokoro's own table, for a Kokoro server override.
	KokoroName string `json:"-"`
}

//go:embed kokoro_speakers.json
var kokoroSpeakersJSON []byte

// kokoroSpeaker is the speaker id of a Kokoro voice name, from the model's own table.
func kokoroSpeaker(name string) (int, bool) {
	var table []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}
	if json.Unmarshal(kokoroSpeakersJSON, &table) != nil {
		return 0, false
	}
	for _, s := range table {
		if s.Name == name {
			return s.ID, true
		}
	}
	return 0, false
}

// Voices is the short menu, like Siri's: friendly names, and the Mac's own voice last.
var Voices = func() []Voice {
	pick := []struct{ id, name, kokoro string }{
		{"aria", "Aria", "af_heart"},
		{"bella", "Bella", "af_bella"},
		{"nova", "Nova", "af_nova"},
		{"theo", "Theo", "am_michael"},
		{"adam", "Adam", "am_adam"},
		{"george", "George", "bm_george"},
	}
	var out []Voice
	for _, p := range pick {
		if sid, ok := kokoroSpeaker(p.kokoro); ok {
			out = append(out, Voice{ID: p.id, Name: p.name, Engine: "kokoro", Speaker: sid, KokoroName: p.kokoro})
		}
	}
	return append(out, Voice{ID: "mac", Name: "Mac voice", Engine: "say"})
}()

// DefaultVoice is Aria.
const DefaultVoice = "aria"

// VoiceByID finds a voice; an unknown id is the default.
func VoiceByID(id string) Voice {
	for _, v := range Voices {
		if v.ID == id {
			return v
		}
	}
	for _, v := range Voices {
		if v.ID == DefaultVoice {
			return v
		}
	}
	return Voices[len(Voices)-1]
}

// KokoroModel is Hadron's own voice model, downloaded on first use. The pin comes from
// scripts/voice-model-pins.sh (GitHub's asset digest), never typed by hand.
var KokoroModel = ModelFile{
	Name:   "kokoro int8 multi-lang v1.0",
	URL:    "https://github.com/k2-fsa/sherpa-onnx/releases/download/tts-models/kokoro-int8-multi-lang-v1_0.tar.bz2",
	SHA256: "72c347230107ef8a31098ec4d468a605244beef5f1ed00db97efa13518800653",
	Size:   132353410,
	File:   "kokoro-int8-multi-lang-v1_0",
}

// kokoroFiles must all be in the model folder for it to count as installed.
var kokoroFiles = []string{"model.int8.onnx", "voices.bin", "tokens.txt", "espeak-ng-data", "dict", "lexicon-us-en.txt", "lexicon-zh.txt"}

// KokoroWorker is Hadron's own Kokoro voice: a worker process started on the first line it speaks
// and stopped once idle. Until its model is on disk it reports ErrVoiceNotReady (so say speaks),
// and the first such call starts the download in the background.
type KokoroWorker struct {
	Bin string
	// Dir holds the model folder; Tmp the WAV files.
	Dir  string
	Idle time.Duration
	// OnModel reports the download; Log gets the worker's stderr.
	OnModel func(ModelStatus)
	Log     func(string)
	Client  *http.Client

	mu        sync.Mutex
	proc      *workerProc
	timer     *time.Timer
	status    ModelStatus
	installMu sync.Mutex
}

// ErrVoiceNotReady says Hadron's own voice is still being fetched; another engine speaks.
var ErrVoiceNotReady = errors.New("Hadron's voice is getting ready")

func (*KokoroWorker) Name() string { return "kokoro" }

// ModelDir is the installed model folder.
func (k *KokoroWorker) ModelDir() string { return filepath.Join(k.Dir, KokoroModel.File) }

// Installed reports whether the model is on disk.
func (k *KokoroWorker) Installed() bool {
	for _, f := range kokoroFiles {
		if _, err := os.Stat(filepath.Join(k.ModelDir(), f)); err != nil {
			return false
		}
	}
	return true
}

// Status is the download state.
func (k *KokoroWorker) Status() ModelStatus {
	k.mu.Lock()
	s := k.status
	k.mu.Unlock()
	s.Installed, s.Dir = k.Installed(), k.Dir
	return s
}

func (k *KokoroWorker) setStatus(f func(*ModelStatus)) {
	k.mu.Lock()
	f(&k.status)
	s := k.status
	k.mu.Unlock()
	s.Installed, s.Dir = k.Installed(), k.Dir
	if k.OnModel != nil {
		k.OnModel(s)
	}
}

// Prepare starts the model download in the background when it is missing. Calling it again
// while it runs does nothing.
func (k *KokoroWorker) Prepare() {
	if k.Installed() {
		return
	}
	if !k.installMu.TryLock() {
		return
	}
	k.setStatus(func(s *ModelStatus) { *s = ModelStatus{Installing: true, Total: KokoroModel.Size} })
	go func() {
		defer k.installMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		err := k.install(ctx)
		k.setStatus(func(s *ModelStatus) {
			s.Installing = false
			if err != nil {
				s.Error = err.Error()
			}
		})
	}()
}

// Speaker finds the Kokoro speaker for a voice id.
func speakerFor(opts SpeakOptions) int {
	v := VoiceByID(opts.VoiceFor("kokoro"))
	if v.Engine == "kokoro" {
		return v.Speaker
	}
	return VoiceByID(DefaultVoice).Speaker
}

func (k *KokoroWorker) Synthesize(ctx context.Context, text string, opts SpeakOptions, out string) error {
	if !k.Installed() {
		k.Prepare()
		return ErrVoiceNotReady
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.timer != nil {
		k.timer.Stop()
	}
	if k.proc == nil || k.proc.dead() {
		p, err := startWorker(k.Bin, []string{"--model", k.ModelDir()}, k.Log)
		if err != nil {
			return err
		}
		k.proc = p
	}
	var reply TTSReply
	err := k.proc.call(ctx, TTSRequest{Text: text, Speaker: speakerFor(opts), Speed: opts.Speed, Out: out}, &reply)
	if err != nil {
		k.proc.stop()
		k.proc = nil
		return err
	}
	k.armIdleLocked()
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	return nil
}

// armIdleLocked stops the worker after Idle without a line. Caller holds mu.
func (k *KokoroWorker) armIdleLocked() {
	if k.timer != nil {
		k.timer.Stop()
	}
	idle := k.Idle
	if idle <= 0 {
		idle = 90 * time.Second
	}
	k.timer = time.AfterFunc(idle, func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		if k.proc != nil {
			k.proc.stop()
			k.proc = nil
		}
	})
}

// Warm starts the worker now, when the voice is installed, so the next line does not wait for
// it to load; it stops again after Idle as usual.
func (k *KokoroWorker) Warm() {
	if !k.Installed() {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.proc == nil || k.proc.dead() {
		p, err := startWorker(k.Bin, []string{"--model", k.ModelDir()}, k.Log)
		if err != nil {
			return
		}
		k.proc = p
	}
	k.armIdleLocked()
}

// PID is the worker's process while it runs, or 0.
func (k *KokoroWorker) PID() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.proc == nil {
		return 0
	}
	return k.proc.pid()
}

// Close stops the worker.
func (k *KokoroWorker) Close() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.timer != nil {
		k.timer.Stop()
	}
	if k.proc != nil {
		k.proc.stop()
		k.proc = nil
	}
}

// install downloads the archive, checks its sha256 while it streams, and unpacks it into a
// scratch folder that is moved into place whole, so a failed download never leaves half a model.
func (k *KokoroWorker) install(ctx context.Context) error {
	if err := os.MkdirAll(k.Dir, 0o700); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, KokoroModel.URL, nil)
	if err != nil {
		return err
	}
	c := k.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}
	part := filepath.Join(k.Dir, KokoroModel.File+".tar.bz2.part")
	defer os.Remove(part)
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	pr := &progressReader{r: resp.Body, every: 250 * time.Millisecond, on: func(n int64) { k.setStatus(func(s *ModelStatus) { s.Done = n }) }}
	n, err := io.Copy(io.MultiWriter(f, h), pr)
	f.Close()
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	if n != KokoroModel.Size {
		return fmt.Errorf("got %d bytes, want %d", n, KokoroModel.Size)
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != KokoroModel.SHA256 {
		return fmt.Errorf("checksum mismatch: got %s", sum)
	}
	scratch, err := os.MkdirTemp(k.Dir, ".unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	if err := untarBz2(part, scratch); err != nil {
		return err
	}
	dst := k.ModelDir()
	_ = os.RemoveAll(dst)
	return os.Rename(filepath.Join(scratch, KokoroModel.File), dst)
}

type progressReader struct {
	r     io.Reader
	n     int64
	last  time.Time
	every time.Duration
	on    func(int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.n += int64(n)
	if time.Since(p.last) > p.every || err != nil {
		p.last = time.Now()
		p.on(p.n)
	}
	return n, err
}

// untarBz2 unpacks a .tar.bz2 into dir, refusing paths that leave it.
func untarBz2(path, dir string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	tr := tar.NewReader(bzip2.NewReader(bufio.NewReaderSize(f, 1<<20)))
	root := filepath.Clean(dir) + string(os.PathSeparator)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
		target := filepath.Join(dir, hdr.Name)
		if !strings.HasPrefix(target, root) {
			return fmt.Errorf("unpack: %q leaves the folder", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
}

// workerProc is a running worker speaking length-prefixed JSON on stdin and stdout.
type workerProc struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	done chan struct{}
}

func startWorker(bin string, args []string, logf func(string)) (*workerProc, error) {
	if _, err := os.Stat(bin); err != nil {
		return nil, fmt.Errorf("the worker is missing (%s)", filepath.Base(bin))
	}
	cmd := exec.Command(bin, args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start %s: %w", filepath.Base(bin), err)
	}
	p := &workerProc{cmd: cmd, in: in, out: bufio.NewReader(out), done: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if logf != nil {
				logf(sc.Text())
			}
		}
	}()
	go func() { _ = cmd.Wait(); close(p.done) }()
	return p, nil
}

func (p *workerProc) dead() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *workerProc) pid() int {
	if p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *workerProc) call(ctx context.Context, req, reply any) error {
	ch := make(chan error, 1)
	go func() {
		if err := WriteFrame(p.in, req); err != nil {
			ch <- err
			return
		}
		ch <- ReadFrame(p.out, reply)
	}()
	select {
	case err := <-ch:
		if err != nil {
			return fmt.Errorf("the worker stopped: %w", err)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stop closes stdin, which makes the worker exit; one that does not within two seconds is
// killed by its pid.
func (p *workerProc) stop() {
	_ = p.in.Close()
	select {
	case <-p.done:
	case <-time.After(2 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}
