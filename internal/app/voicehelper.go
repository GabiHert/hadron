package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/run"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/GabiHert/hadron/internal/voice"
)

// voiceHelper makes the voice helper for one conversation: a small Claude session (Haiku unless
// the settings say Sonnet) that may only read the board, through a per-conversation MCP header
// the server maps to the read-only voice actor. Nil when it is switched off or the MCP server is
// not up: every turn then goes to the planner, as before.
func (a *App) voiceHelper(b voice.Binding) voice.Assistant {
	s := actions.VoiceSettings(a.st)
	if s.HelperOff || a.mcp == nil || a.mcp.URL() == "" {
		return nil
	}
	token, err := a.mcp.Token()
	if err != nil {
		return nil
	}
	model := s.HelperModel
	if model == "" {
		model = "haiku"
	}
	header, remove := a.mcp.AddVoice(b.WorkspaceID, b.CardID)
	runDir := filepath.Join(run.Home(), "run")
	dir := filepath.Join(runDir, "voice-helper")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		remove()
		return nil
	}
	cfgPath := filepath.Join(runDir, header+".mcp.json")
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"hadron": map[string]any{
		"type": "http", "url": a.mcp.URL(),
		"headers": map[string]string{"Authorization": "Bearer " + token, "X-Hadron-Session": header},
	}}})
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		remove()
		return nil
	}
	var tools []string
	for name := range actions.VoiceReadable {
		tools = append(tools, "mcp__hadron__"+name)
	}
	sort.Strings(tools)
	inner := &voice.ClaudeAssistant{
		Command: a.sess.Command(),
		Args: []string{
			"-p", "--model", model,
			"--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
			"--strict-mcp-config", "--mcp-config", cfgPath,
			// No built-in tools, only the read-only board tools; no user or project settings,
			// skills or saved transcript: its whole context is the prompt and the turns.
			"--tools", "", "--allowedTools", strings.Join(tools, ","),
			"--setting-sources", "local", "--disable-slash-commands", "--no-session-persistence",
			"--system-prompt", voice.HelperPrompt,
		},
		Dir: dir,
		Env: a.sess.Env(),
		Log: func(msg string, kv ...any) { a.log.Info(msg, kv...) },
	}
	return &boardHelper{inner: inner, st: a.st, b: b, spoken: a.talk.Spoken, cleanup: func() {
		remove()
		_ = os.Remove(cfgPath)
	}}
}

// boardHelper gives each turn the board as it is now and what was said recently, so most status
// questions need no tool call at all.
type boardHelper struct {
	inner   *voice.ClaudeAssistant
	st      *store.Store
	b       voice.Binding
	spoken  func() []voice.SpokenTurn
	cleanup func()
}

func (h *boardHelper) Start() error { return h.inner.Start() }

func (h *boardHelper) Ask(ctx context.Context, said string) (voice.AssistantReply, error) {
	var spoken []voice.SpokenTurn
	if h.spoken != nil {
		spoken = h.spoken()
	}
	return h.inner.Ask(ctx, helperTurn(h.st, h.b, said, spoken))
}

func (h *boardHelper) Close() {
	h.inner.Close()
	h.cleanup()
}

// helperTurn is one turn for the voice helper: the board summary, the chat this conversation
// is on (for a card, the card itself), the last few lines of that chat, what was said earlier in
// this voice session (also on other chats), and the user's words.
func helperTurn(st *store.Store, b voice.Binding, said string, spoken []voice.SpokenTurn) string {
	var sb strings.Builder
	ws, _ := st.Workspaces.Get(b.WorkspaceID)
	fmt.Fprintf(&sb, "Board now (workspace %s):\n%s\n", ws.Name, BoardSummary(st, b.WorkspaceID))
	channel := "planner"
	if b.CardID != "" {
		channel = "card:" + b.CardID
		fmt.Fprintf(&sb, "This conversation is on the card %s's session: forwarded turns go to it.\n", b.Label)
		if c, err := st.Cards.Get(b.CardID); err == nil {
			fmt.Fprintf(&sb, "The card: %s (card_id %s)", c.Nick, c.ID)
			if c.Title != "" {
				fmt.Fprintf(&sb, ", %q", clip(c.Title, 160))
			}
			if col, err := st.Columns.Get(c.ColumnID); err == nil {
				fmt.Fprintf(&sb, ", in %s", col.Name)
			}
			if c.Stage != "" {
				fmt.Fprintf(&sb, ", stage %s", c.Stage)
			}
			sb.WriteString(".\n")
		}
	} else {
		sb.WriteString("This conversation is on the planner's chat: forwarded turns go to the planner.\n")
	}
	if msgs, err := st.Messages.ListNewest(b.WorkspaceID, channel, "", 6); err == nil && len(msgs) > 0 {
		sb.WriteString("\nRecently said on this chat:\n")
		writeLines(&sb, msgs)
	}
	writeSpoken(&sb, st, b, said, spoken)
	fmt.Fprintf(&sb, "\nThe user said: %s", said)
	return sb.String()
}

// writeSpoken adds the voice session's earlier turns, and for each other chat they went to its
// newest lines, so "as I said before" still works after a switch.
func writeSpoken(sb *strings.Builder, st *store.Store, b voice.Binding, said string, spoken []voice.SpokenTurn) {
	// The newest entry is this turn, noted before the helper is asked.
	if n := len(spoken); n > 0 && spoken[n-1].Said == said && spoken[n-1].Answer == "" {
		spoken = spoken[:n-1]
	}
	if len(spoken) == 0 {
		return
	}
	sb.WriteString("\nEarlier in this voice session:\n")
	var others []voice.Binding
	seen := map[voice.Binding]bool{b: true}
	for _, t := range spoken {
		fmt.Fprintf(sb, "- to %s, the user said: %s", t.To.Label, clip(t.Said, 300))
		if t.Answer != "" {
			fmt.Fprintf(sb, " (you answered: %s)", clip(t.Answer, 200))
		}
		sb.WriteString("\n")
		if !seen[t.To] {
			seen[t.To] = true
			others = append(others, t.To)
		}
	}
	for _, o := range others {
		channel := "planner"
		if o.CardID != "" {
			channel = "card:" + o.CardID
		}
		if msgs, err := st.Messages.ListNewest(o.WorkspaceID, channel, "", 2); err == nil && len(msgs) > 0 {
			fmt.Fprintf(sb, "Last said on %s's chat:\n", o.Label)
			writeLines(sb, msgs)
		}
	}
}

func writeLines(sb *strings.Builder, msgs []domain.Message) {
	for _, m := range msgs {
		if m.Kind == "widget" {
			continue
		}
		fmt.Fprintf(sb, "- %s: %s\n", m.Author, clip(m.Text, 300))
	}
}

// BoardSummary is the board in a few lines: open questions and gates first, then each column's
// cards with their stage.
func BoardSummary(st *store.Store, workspaceID string) string {
	var sb strings.Builder
	cards, _ := st.Cards.List(workspaceID, store.CardFilter{})
	nick := map[string]string{}
	for _, c := range cards {
		nick[c.ID] = c.Nick
	}
	if qs, err := st.Questions.List(workspaceID, "", "open"); err == nil {
		for _, q := range qs {
			var opts []string
			for _, o := range q.Options {
				opts = append(opts, o.Label)
			}
			fmt.Fprintf(&sb, "Open question from %s: %s", nick[q.CardID], clip(q.Text, 200))
			if len(opts) > 0 {
				fmt.Fprintf(&sb, " (options: %s)", strings.Join(opts, "; "))
			}
			sb.WriteString("\n")
		}
	}
	if gs, err := st.Gates.List(workspaceID, ""); err == nil {
		for _, g := range gs {
			fmt.Fprintf(&sb, "Waiting for your go: %s, %s\n", nick[g.CardID], clip(g.Summary, 160))
		}
	}
	cols, _ := st.Columns.List(workspaceID)
	byCol := map[string][]domain.Card{}
	for _, c := range cards {
		byCol[c.ColumnID] = append(byCol[c.ColumnID], c)
	}
	for _, col := range cols {
		in := byCol[col.ID]
		if len(in) == 0 {
			continue
		}
		var parts []string
		for i, c := range in {
			if i == 12 {
				parts = append(parts, fmt.Sprintf("and %d more", len(in)-12))
				break
			}
			p := c.Nick
			if c.Stage != "" {
				p += " (" + c.Stage + ")"
			}
			parts = append(parts, p)
		}
		fmt.Fprintf(&sb, "%s: %s\n", col.Name, strings.Join(parts, ", "))
	}
	if sb.Len() == 0 {
		return "The board is empty.\n"
	}
	return sb.String()
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
