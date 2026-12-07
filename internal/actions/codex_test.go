package actions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/complete"
	"github.com/GabiHert/hadron/internal/domain"
)

func TestCodexCardStartsSendsAndResumes(t *testing.T) {
	h := newSessionHarnessReady(t, false, 5*time.Second)
	const thread = "0199a213-81c0-7800-8aa1-bbab2a035a53"
	fakeCodex := `#!/bin/sh
out="$HADRON_TEST_OUT"
/usr/bin/printf '%s\0' "$@" > "$out.argv"
previous=
for arg do
  case "$previous" in resume) printf '%s\n' "$arg" >> "$out.resumes";; esac
  previous="$arg"
done
[ -n "$HADRON_CODEX_MCP_TOKEN" ] || exit 3
printf '› \n'
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$out.in"
  case "$line" in
    remember*) printf '%s\n' "` + thread + `" > "$HADRON_TEST_HOME/run/$HADRON_SESSION_ID.codex-thread-id";;
  esac
done
`
	fakeCodex = strings.ReplaceAll(fakeCodex, "$HADRON_TEST_HOME", h.home)
	if err := os.WriteFile(filepath.Join(h.bin, "codex"), []byte(fakeCodex), 0o700); err != nil {
		t.Fatal(err)
	}
	ws := h.workspace("Acme")
	for _, name := range []string{"planner", "harness"} {
		writeComposerFile(t, filepath.Join(ws.Root, ".agents/skills/command-"+name+"/SKILL.md"), "---\nname: command-"+name+"\ndescription: Workspace command\n---\n")
	}
	var card domain.Card
	h.do("card_create", m{"workspace_id": ws.ID, "nick": "codex-card", "launch_profile": "codex", "prompt": "Use the Acme test suite"}, &card)
	h.do("session_send", m{"card": card.ID, "text": "remember the test"}, nil)
	var commands []complete.Command
	h.do("session_commands_list", m{"card": card.ID}, &commands)
	for _, name := range []string{"planner", "harness"} {
		if c, ok := commandNamed(commands, name); !ok || c.Kind != complete.KindCommand {
			t.Fatalf("missing workspace command %s in %+v", name, commands)
		}
	}
	if _, ok := commandNamed(commands, "cost"); ok {
		t.Fatal("Codex menu contains Claude's /cost")
	}
	for _, text := range []string{"/planner -feedback make reports shorter", "/harness inspect the rules"} {
		var msg domain.Message
		h.do("chat_command", m{"workspace_id": ws.ID, "channel": "card:" + card.ID, "text": text}, &msg)
		if msg.Text != text {
			t.Fatalf("chat history changed to %q", msg.Text)
		}
		waitUntil(t, "Codex skill invocation", func() bool {
			return strings.Contains(h.file(".in"), "$command-"+text[1:])
		})
	}
	first := h.latest(ws.ID, card.ID)
	waitUntil(t, "Codex notification", func() bool {
		id, err := os.ReadFile(filepath.Join(h.home, "run", first.ID+".codex-thread-id"))
		return err == nil && strings.TrimSpace(string(id)) == thread
	})
	args := h.file(".argv")
	for _, want := range []string{"developer_instructions=", "Use the Acme test suite", "mcp_servers.hadron.url=", "HADRON_SESSION_ID"} {
		if !strings.Contains(args, want) {
			t.Errorf("Codex launch args missing %q", want)
		}
	}
	if !strings.Contains(h.file(".in"), "remember the test") {
		t.Fatal("message did not reach the Codex terminal")
	}
	for i := range 2 {
		h.do("session_restart", m{"card": card.ID}, nil)
		if got := h.latest(ws.ID, card.ID).CodexThreadID; got != thread {
			t.Fatalf("Codex thread = %q, want %q", got, thread)
		}
		waitUntil(t, "Codex resumed", func() bool {
			return strings.Count(h.file(".resumes"), thread) == i+1
		})
	}
	h.do("session_restart", m{"card": card.ID, "fresh": true}, nil)
	if got := h.latest(ws.ID, card.ID).CodexThreadID; got != "" {
		t.Fatalf("fresh Codex launch still has thread %q", got)
	}
}

func TestManualPlannerProviderSwitch(t *testing.T) {
	h := newSessionHarnessReady(t, false, 5*time.Second)
	ws := h.workspace("Acme")
	args := m{"workspace_id": ws.ID, "launch_profile": "codex"}
	var status SessionStatus
	h.do("planner_start", m{"workspace_id": ws.ID}, &status)
	first := status.Session.ID
	h.fails("planner_set_profile", args, "not found on PATH")
	h.do("planner_get", m{"workspace_id": ws.ID}, &status)
	if !status.Running || status.Session.ID != first || status.LaunchProfile != "" {
		t.Fatalf("failed switch changed planner: %+v", status)
	}
	if err := os.WriteFile(filepath.Join(h.bin, "codex"), []byte(fakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	h.do("planner_set_profile", args, &status)
	second := status.Session.ID
	if !status.Running || first == second || status.Session.Command != "codex" || status.LaunchProfile != "codex" {
		t.Fatalf("switch did not start Codex: %+v", status)
	}
	waitUntil(t, "Codex planner handoff", func() bool {
		return strings.Contains(h.file(".argv"), "chat_read") && strings.Contains(h.file(".argv"), "mcp_servers.hadron.url=")
	})
	h.do("planner_set_profile", args, &status)
	if status.Session.ID != second {
		t.Fatal("selecting the current provider replaced the planner")
	}
	h.do("planner_set_profile", m{"workspace_id": ws.ID}, &status)
	if !status.Running || status.Session.ID == second || status.Session.Command != "claude" {
		t.Fatalf("switch back did not start Claude: %+v", status)
	}
	waitUntil(t, "Claude planner handoff", func() bool {
		return strings.Contains(h.file(".argv"), "chat_read") && strings.Contains(h.file(".argv"), "--mcp-config")
	})
	h.do("planner_stop", m{"workspace_id": ws.ID}, nil)
	waitUntil(t, "planner stopped", func() bool {
		tgt, _ := h.svc.Find(h.reg.Deps().Store, ws.ID, "")
		return tgt.Live == nil
	})
	h.do("planner_set_profile", args, &status)
	if status.Running || status.LaunchProfile != "codex" {
		t.Fatalf("switching a stopped planner: %+v", status)
	}
}
