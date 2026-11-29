package voice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Assistant answers a spoken turn itself or hands it to the planner. Hadron keeps the user's
// words: Forward means "send the transcript as it is", never text the assistant wrote.
type Assistant interface {
	Ask(ctx context.Context, said string) (AssistantReply, error)
	Close()
}

// AssistantReply is the assistant's decision for one turn.
type AssistantReply struct {
	Forward bool
	Text    string // what to say when it answers itself
}

// ForwardWord is the whole reply that hands a turn to the planner.
const ForwardWord = "FORWARD"

// ParseAssistantReply reads a reply: FORWARD (alone, any case, any punctuation) or nothing means
// forward; anything else is the answer to speak.
func ParseAssistantReply(text string) AssistantReply {
	t := strings.TrimSpace(text)
	bare := strings.Trim(strings.ToUpper(t), " .!*`\"'")
	if bare == "" || bare == ForwardWord || strings.HasPrefix(bare, ForwardWord+"\n") {
		return AssistantReply{Forward: true}
	}
	return AssistantReply{Text: t}
}

// ClaudeAssistant is a Claude Code process in stream-json mode: one process for a conversation,
// each Ask one user message, the turn's result line its reply. It starts on the first Ask (or
// Start) and stops on Close.
type ClaudeAssistant struct {
	Command string
	Args    []string
	Dir     string
	Env     []string
	Log     func(msg string, args ...any)

	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	results chan streamResult
	exited  chan struct{}
	// skip counts replies still owed to turns that already gave up waiting: they are dropped.
	skip int
}

type streamResult struct {
	text  string
	isErr bool
}

// Start launches the process now, so the first Ask does not wait for it.
func (a *ClaudeAssistant) Start() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.startLocked()
}

func (a *ClaudeAssistant) startLocked() error {
	if a.cmd != nil {
		select {
		case <-a.exited:
			a.cmd = nil
		default:
			return nil
		}
	}
	cmd := exec.Command(a.Command, a.Args...)
	cmd.Dir, cmd.Env = a.Dir, a.Env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start the voice helper: %w", err)
	}
	results, exited := make(chan streamResult, 8), make(chan struct{})
	a.cmd, a.stdin, a.results, a.exited, a.skip = cmd, stdin, results, exited, 0
	go func() {
		defer close(exited)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
		for sc.Scan() {
			var line struct {
				Type    string `json:"type"`
				Result  string `json:"result"`
				IsError bool   `json:"is_error"`
			}
			if json.Unmarshal(sc.Bytes(), &line) != nil || line.Type != "result" {
				continue
			}
			select {
			case results <- streamResult{text: line.Result, isErr: line.IsError}:
			default: // nobody will read it; never block the reader
			}
		}
		_ = cmd.Wait()
	}()
	a.log("voice helper started", "pid", cmd.Process.Pid)
	return nil
}

// Ask sends what the user said and waits for the reply, or ctx.
func (a *ClaudeAssistant) Ask(ctx context.Context, said string) (AssistantReply, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.startLocked(); err != nil {
		return AssistantReply{}, err
	}
	msg, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": said}})
	if _, err := a.stdin.Write(append(msg, '\n')); err != nil {
		return AssistantReply{}, fmt.Errorf("the voice helper is not listening: %w", err)
	}
	for {
		select {
		case r := <-a.results:
			if a.skip > 0 {
				a.skip--
				continue
			}
			if r.isErr {
				return AssistantReply{}, errors.New("the voice helper failed: " + r.text)
			}
			return ParseAssistantReply(r.text), nil
		case <-a.exited:
			a.cmd = nil
			return AssistantReply{}, errors.New("the voice helper stopped")
		case <-ctx.Done():
			a.skip++ // its reply, when it comes, belongs to this turn
			return AssistantReply{}, ctx.Err()
		}
	}
}

// Close ends the process: stdin closes, and one that has not exited two seconds later is killed
// by its pid.
func (a *ClaudeAssistant) Close() {
	a.mu.Lock()
	cmd, stdin, exited := a.cmd, a.stdin, a.exited
	a.cmd, a.stdin = nil, nil
	a.mu.Unlock()
	if cmd == nil {
		return
	}
	_ = stdin.Close()
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		<-exited
	}
	a.log("voice helper stopped", "pid", cmd.Process.Pid)
}

func (a *ClaudeAssistant) log(msg string, args ...any) {
	if a.Log != nil {
		a.Log(msg, args...)
	}
}
