//go:build darwin

package pty

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// A Bash tool shell of Claude Code sources a snapshot from ~/.claude/shell-snapshots; one that
// waits (a background sleep) uses no CPU, so only its command line shows it is there.
func TestClaudeShellsCountsAWaitingBashToolShell(t *testing.T) {
	before := ClaudeShells(os.Getpid())
	cmd := exec.Command("/bin/sh", "-c", "sleep 30; : source /Users/x/.claude/shell-snapshots/snapshot-zsh-1-abc.sh")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if !strings.Contains(ProcessArgs(cmd.Process.Pid), "shell-snapshots/snapshot-zsh") {
		t.Fatalf("args = %q", ProcessArgs(cmd.Process.Pid))
	}
	if got := ClaudeShells(os.Getpid()); got != before+1 {
		t.Fatalf("ClaudeShells = %d, want %d", got, before+1)
	}
	plain := exec.Command("/bin/sleep", "30")
	if err := plain.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = plain.Process.Kill(); _ = plain.Wait() }()
	if got := ClaudeShells(os.Getpid()); got != before+1 {
		t.Fatalf("a plain child counted as a Bash tool shell: %d", got)
	}
}
