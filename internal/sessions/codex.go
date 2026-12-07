package sessions

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/GabiHert/hadron/internal/complete"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/run"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/google/uuid"
)

// IsCodex reports whether the launch command is the Codex CLI.
func IsCodex(command string) bool { return filepath.Base(command) == "codex" }

// PlannerProviderChanged identifies a handoff between the two supported planner CLIs.
// Launch profiles with an empty command use Claude Code.
func PlannerProviderChanged(from, to string) bool {
	return IsClaude(from) && IsCodex(to) || IsCodex(from) && (to == "" || IsClaude(to))
}

// Both CLIs accept an initial user turn as a positional argument. Passing the
// handoff at launch also preserves it across a CLI trust or sign-in dialog.
const plannerContinuation = "Continue as the planner of this same Hadron workspace. Read the recent planner conversation using chat_read on the planner channel. Check chat_list, relevant card chats, the board, and open questions for current work. Use these records as conversation history. Resume unanswered requests from before %s in their original channel, respecting recorded decisions and approvals. Newer requests will arrive as chat messages. If nothing is pending, wait for the next message."

// Codex quotes configuration values as TOML. JSON strings encode the same escapes for
// ordinary text. Avoid JSON's HTML escaping so the overrides remain readable.
func codexConfig(key string, value any) string {
	var encoded strings.Builder
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return key + "=" + strings.TrimSuffix(encoded.String(), "\n")
}

func codexTurnPath(home, id string) string {
	return filepath.Join(home, "run", id+".codex-thread-id")
}

func codexThread(home string, row domain.Session) string {
	// A new launch may exit without another completed turn. Keep the last known thread in that case.
	b, err := os.ReadFile(codexTurnPath(home, row.ID))
	if err == nil {
		if id, err := uuid.Parse(strings.TrimSpace(string(b))); err == nil {
			return id.String()
		}
	}
	return row.CodexThreadID
}

func (s *Service) codexOptions(tx *store.Store, row domain.Session, profile domain.LaunchProfile, model, prompt, resume string, env []string) ([]string, []string, error) {
	token, err := run.EnsureMCPToken(filepath.Join(s.cfg.Home, "mcp-token"))
	if err != nil {
		return nil, nil, fmt.Errorf("could not create the MCP token: %w", err)
	}
	path := codexTurnPath(s.cfg.Home, row.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, err
	}
	// The payload and destination are positional parameters, never interpolated into shell code.
	notify := []string{"/bin/sh", "-c", `umask 077
id=$(/usr/bin/printf '%s' "$2" | /usr/bin/plutil -extract thread-id raw -o - -) || exit 1
tmp=$(/usr/bin/mktemp "$1.XXXXXX") || exit 1
/usr/bin/printf '%s' "$id" > "$tmp" && /bin/mv -f "$tmp" "$1"
result=$?
/bin/rm -f "$tmp"
exit "$result"`, "hadron-codex", path}
	args := []string{
		"--no-daemon", "--no-alt-screen",
		"-c", codexConfig("developer_instructions", prompt),
		"-c", codexConfig("mcp_servers.hadron.url", fmt.Sprintf("http://127.0.0.1:%d/mcp", s.port(tx))),
		"-c", codexConfig("mcp_servers.hadron.bearer_token_env_var", "HADRON_CODEX_MCP_TOKEN"),
		"-c", `mcp_servers.hadron.env_http_headers={"X-Hadron-Session" = "HADRON_SESSION_ID"}`,
		"-c", codexConfig("notify", notify),
	}
	profileArgs := profile.Args
	if model != "" {
		args = append(args, "--model", model)
		profileArgs = dropModelArg(profileArgs)
	}
	args = append(args, profileArgs...)
	if resume != "" {
		args = append(args, "resume", resume)
	}
	return args, withEnv(env, "HADRON_CODEX_MCP_TOKEN="+token), nil
}

// Numbered Codex menus also start with ›. They must not receive queued prompts.
var codexInputBox = regexp.MustCompile(`^\s*›(\s*$|\s+[^\d\s])`)

func sessionShowsInput(command, screen string) bool {
	if IsCodex(command) {
		for _, line := range strings.Split(plainSpaces(screen), "\n") {
			if codexInputBox.MatchString(line) {
				return true
			}
		}
		return false
	}
	return ScreenShowsInput(screen)
}

// Send routes a submitted Hadron composer command to its provider's native syntax.
func (t Target) Send(text string, enter bool) error {
	if enter && IsCodex(t.Row.Command) {
		text = complete.CodexInput(t.Row.Cwd, text)
	}
	return t.Live.Send(text, enter)
}
