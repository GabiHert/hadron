package voice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// An Engine turns text into a WAV file. Engines never play audio; the Player does.
type Engine interface {
	// Name is the engine's settings name: say or kokoro.
	Name() string
	// Synthesize writes the spoken text as a WAV file at out.
	Synthesize(ctx context.Context, text string, opts SpeakOptions, out string) error
}

// SpeakOptions are the per-utterance voice settings.
type SpeakOptions struct {
	// Voices names the voice for each engine, by engine name; a missing one is the engine's
	// default. Voice names differ between engines, so one name cannot serve them all.
	Voices map[string]string
	// Speed is a rate multiplier, 1 is normal.
	Speed float64
}

// VoiceFor is the voice set for an engine, or "".
func (o SpeakOptions) VoiceFor(engine string) string { return o.Voices[engine] }

// SayEngine is macOS say. It is always there and costs no memory in Hadron.
type SayEngine struct {
	// Bin is the say binary; tests point it at a fake.
	Bin string
}

func (SayEngine) Name() string { return "say" }

// sayBaseRate is say's default rate in words per minute; Speed scales it.
const sayBaseRate = 185

func (e SayEngine) Synthesize(ctx context.Context, text string, opts SpeakOptions, out string) error {
	bin := e.Bin
	if bin == "" {
		bin = "/usr/bin/say"
	}
	args := []string{"--file-format=WAVE", "--data-format=LEI16@22050", "-o", out}
	if v := opts.VoiceFor("say"); v != "" {
		args = append(args, "-v", v)
	}
	if opts.Speed > 0 && opts.Speed != 1 {
		args = append(args, "-r", strconv.Itoa(int(sayBaseRate*opts.Speed)))
	}
	// The text goes on stdin, so a line starting with "-" is never read as a flag.
	args = append(args, "-f", "-")
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = strings.NewReader(text)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return fmt.Errorf("say failed: %s", msg)
		}
		return fmt.Errorf("say failed: %w", err)
	}
	return nil
}

// KokoroEngine speaks through an OpenAI-compatible speech server on this Mac, such as
// Kokoro-FastAPI. Hadron never starts or stops that server; it only uses it while it answers.
type KokoroEngine struct {
	// BaseURL is the server, such as http://127.0.0.1:8880. It must be a loopback address.
	BaseURL string
	Client  *http.Client
}

func (KokoroEngine) Name() string { return "kokoro" }

// DefaultKokoroVoice is used when no voice is set.
const DefaultKokoroVoice = "af_heart"

func (e KokoroEngine) client() *http.Client {
	if e.Client != nil {
		return e.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (e KokoroEngine) Synthesize(ctx context.Context, text string, opts SpeakOptions, out string) error {
	base, err := LoopbackURL(e.BaseURL)
	if err != nil {
		return err
	}
	voice := opts.VoiceFor("kokoro")
	if v := VoiceByID(voice); v.ID == voice && v.KokoroName != "" {
		voice = v.KokoroName
	}
	if voice == "" {
		voice = DefaultKokoroVoice
	}
	speed := opts.Speed
	if speed <= 0 {
		speed = 1
	}
	body, _ := json.Marshal(map[string]any{"model": "kokoro", "input": text, "voice": voice, "speed": speed, "response_format": "wav"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/audio/speech", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client().Do(req)
	if err != nil {
		return fmt.Errorf("kokoro at %s did not answer: %w", base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("kokoro at %s answered %d: %s", base, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("kokoro at %s: %w", base, err)
	}
	if _, err := WAVDuration(data); err != nil {
		return fmt.Errorf("kokoro at %s sent audio Hadron cannot play: %w", base, err)
	}
	return os.WriteFile(out, data, 0o600)
}

// Voices lists the server's voices.
func (e KokoroEngine) Voices(ctx context.Context) ([]string, error) {
	base, err := LoopbackURL(e.BaseURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/audio/voices", nil)
	if err != nil {
		return nil, err
	}
	resp, err := e.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("kokoro at %s did not answer: %w", base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kokoro at %s answered %d", base, resp.StatusCode)
	}
	var v struct {
		Voices []json.RawMessage `json:"voices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v); err != nil {
		return nil, fmt.Errorf("kokoro at %s: %w", base, err)
	}
	names := make([]string, 0, len(v.Voices))
	for _, raw := range v.Voices {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			names = append(names, s)
			continue
		}
		var o struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &o) == nil && (o.ID != "" || o.Name != "") {
			names = append(names, firstNonEmpty(o.ID, o.Name))
		}
	}
	return names, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// LoopbackURL checks that raw is an http URL on this Mac (127.0.0.1, ::1 or localhost) and
// returns it without a trailing slash. Voice never sends text or audio anywhere else.
func LoopbackURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not a URL such as http://127.0.0.1:8880", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%q must start with http://", raw)
	}
	host := u.Hostname()
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return "", fmt.Errorf("%q is not on this Mac: voice only talks to 127.0.0.1, ::1 or localhost", raw)
		}
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q must be a plain address with no user, query or fragment", raw)
	}
	return strings.TrimSuffix(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

// WAVDuration reads a RIFF WAVE header and returns how long the audio plays.
func WAVDuration(b []byte) (time.Duration, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return 0, errors.New("not a WAV file")
	}
	var byteRate uint32
	for off := 12; off+8 <= len(b); {
		id := string(b[off : off+4])
		size := binary.LittleEndian.Uint32(b[off+4 : off+8])
		body := off + 8
		switch id {
		case "fmt ":
			if body+16 > len(b) {
				return 0, errors.New("short fmt chunk")
			}
			byteRate = binary.LittleEndian.Uint32(b[body+8 : body+12])
		case "data":
			if byteRate == 0 {
				return 0, errors.New("data before fmt")
			}
			n := uint64(size)
			// Streamed WAVs may carry 0 or 0xFFFFFFFF as the size; use what is there.
			if n == 0 || n == 0xFFFFFFFF || body+int(n) > len(b) {
				n = uint64(len(b) - body)
			}
			return time.Duration(float64(n) / float64(byteRate) * float64(time.Second)), nil
		}
		next := body + int(size)
		if size%2 == 1 {
			next++
		}
		if next <= off {
			break
		}
		off = next
	}
	return 0, errors.New("no data chunk")
}

// SayVoices lists the voices macOS say knows, with their language, such as "Samantha (en_US)".
func SayVoices(ctx context.Context) ([]string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/say", "-v", "?").Output()
	if err != nil {
		return nil, fmt.Errorf("say -v ? failed: %w", err)
	}
	return parseSayVoices(string(out)), nil
}

// parseSayVoices reads say -v ? lines: a name (which may have spaces), a locale, # and a sample.
func parseSayVoices(out string) []string {
	var names []string
	for _, line := range strings.Split(out, "\n") {
		head, _, ok := strings.Cut(line, "#")
		if !ok {
			continue
		}
		f := strings.Fields(head)
		if len(f) < 2 {
			continue
		}
		names = append(names, strings.Join(f[:len(f)-1], " "))
	}
	return names
}
