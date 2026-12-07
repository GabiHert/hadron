package actions

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/GabiHert/hadron/internal/chat"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/prompts"
	"github.com/GabiHert/hadron/internal/sessions"
	"github.com/GabiHert/hadron/internal/store"
)

const exitElsewhere = "Exit that conversation in its terminal first: two processes resuming one Claude Code conversation corrupt it."

// AdoptableListIn is the input of session_adoptable_list.
type AdoptableListIn struct {
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"the workspace; defaults to the active one"`
	Cwd         string `json:"cwd,omitempty" jsonschema:"list the conversations run in this folder instead of the workspace root: an absolute path to an existing folder, ~ is expanded"`
	All         bool   `json:"all,omitempty" jsonschema:"list the conversations of every folder; each result's cwd is the folder it was run in, read from its transcript"`
}

// AdoptableOut is one conversation Hadron could take over.
type AdoptableOut struct {
	sessions.Adoptable
	AlreadyInHadron bool   `json:"already_in_hadron"`
	HeldBy          string `json:"held_by,omitempty" jsonschema:"the card or planner that holds it, when already_in_hadron"`
}

// SessionAdoptIn is the input of session_adopt.
type SessionAdoptIn struct {
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"the workspace; defaults to the active one"`
	ClaudeSessionID string `json:"claude_session_id" jsonschema:"the conversation's id from session_adoptable_list"`
	Nick            string `json:"nick" jsonschema:"the new card's nickname, kebab-case"`
	Key             string `json:"key,omitempty" jsonschema:"an optional key such as ACME-508"`
	ColumnID        string `json:"column_id,omitempty" jsonschema:"the column; default is the first active one"`
	Start           *bool  `json:"start,omitempty" jsonschema:"resume it right away (default true)"`
	Handoff         *bool  `json:"handoff,omitempty" jsonschema:"type the handoff message once it is ready (default true)"`
	LaunchProfile   string `json:"launch_profile,omitempty" jsonschema:"the card's launch profile (name or id): its arguments such as --dangerously-skip-permissions, model, environment and prompt apply to the resumed launch and to later restarts. Its first prompt is not sent"`
	Cwd             string `json:"cwd,omitempty" jsonschema:"the folder the conversation was run in (its cwd in session_adoptable_list); the card runs there. Empty means the workspace root. ~ is expanded"`
}

// PlannerAdoptIn is the input of planner_adopt.
type PlannerAdoptIn struct {
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"the workspace; defaults to the active one"`
	ClaudeSessionID string `json:"claude_session_id" jsonschema:"the conversation's id from session_adoptable_list"`
	Handoff         *bool  `json:"handoff,omitempty" jsonschema:"type the planner handoff message once it is ready (default true)"`
	LaunchProfile   string `json:"launch_profile,omitempty" jsonschema:"the planner's launch profile (name or id), kept for the workspace: its arguments, model and environment apply to this and every later planner start"`
	Cwd             string `json:"cwd,omitempty" jsonschema:"the folder the conversation was run in (its cwd in session_adoptable_list); it becomes the workspace's planner folder, used by every later planner start. Empty keeps the planner's folder (the root unless planner_cwd is set). ~ is expanded"`
}

// AdoptOut is the result of session_adopt and planner_adopt.
type AdoptOut struct {
	Card    *domain.Card  `json:"card,omitempty"`
	Status  SessionStatus `json:"status"`
	Warning string        `json:"warning"`
}

func claudeDir() string { return sessions.ClaudeConfigDir() }

// holder says which Hadron card or planner, in any workspace, already holds a Claude session id.
// One of another workspace than workspaceID is named with its workspace.
func holder(st *store.Store, workspaceID, id string) (string, bool) {
	rows, err := st.Sessions.ByClaudeID(id)
	if err != nil || len(rows) == 0 {
		return "", false
	}
	r := rows[0]
	where := ""
	if r.WorkspaceID != workspaceID {
		if w, err := st.Workspaces.Get(r.WorkspaceID); err == nil {
			where = fmt.Sprintf(" of workspace %q", w.Name)
		}
	}
	if r.CardID == "" {
		return "the planner" + where, true
	}
	if card, err := st.Cards.Get(r.CardID); err == nil {
		return "card " + card.Nick + where, true
	}
	return "a card that no longer exists", true
}

func registerAdopt(r *Registry) {
	Register(r, Spec{Name: "session_adoptable_list", Description: "List the Claude Code conversations on this Mac that could be brought into Hadron (read from ~/.claude/projects, or CLAUDE_CONFIG_DIR), newest first: id, the first thing the user typed, when it was last active, its size and cwd, the folder it was run in. By default they are the ones run in the workspace's root folder; cwd lists another folder's, and all: true every folder's. Conversations under 2 KB are skipped. already_in_hadron and held_by look at every workspace. " + exitElsewhere},
		func(ctx context.Context, c *Call, in AdoptableListIn) ([]AdoptableOut, error) {
			w, err := c.Workspace(in.WorkspaceID)
			if err != nil {
				return nil, err
			}
			folder, err := resolveFolder("cwd", in.Cwd)
			if err != nil {
				return nil, err
			}
			if in.All && folder != "" {
				return nil, errors.New("pass cwd or all, not both: cwd lists one folder, all lists every folder")
			}
			var list []sessions.Adoptable
			switch {
			case in.All:
				list, err = sessions.ListAllAdoptable(claudeDir())
			case folder != "":
				list, err = sessions.ListAdoptable(claudeDir(), folder)
			default:
				list, err = sessions.ListAdoptable(claudeDir(), w.Root)
			}
			if err != nil {
				return nil, err
			}
			out := make([]AdoptableOut, 0, len(list))
			for _, a := range list {
				o := AdoptableOut{Adoptable: a}
				o.HeldBy, o.AlreadyInHadron = holder(c.Store, w.ID, a.ClaudeSessionID)
				out = append(out, o)
			}
			return out, nil
		})

	Register(r, Spec{Name: "session_adopt", Description: "Bring an existing Claude Code conversation into Hadron as a new card and resume it with claude --resume, with Hadron's prompt and MCP server attached. Pass cwd, the folder the conversation was run in, when it is not the workspace root: the transcript is looked up under that folder and the card runs there. Refused if another Hadron card already holds that conversation. " + exitElsewhere,
		Mutates: true, Entities: []string{"cards", "sessions"}},
		func(ctx context.Context, c *Call, in SessionAdoptIn) (AdoptOut, error) {
			if err := userOrPlanner(c, "adopt sessions"); err != nil {
				return AdoptOut{}, err
			}
			w, err := c.Workspace(in.WorkspaceID)
			if err != nil {
				return AdoptOut{}, err
			}
			folder, cwdErr := resolveFolder("cwd", in.Cwd)
			if err := joinErrs(checkNick(in.Nick), cwdErr, checkSessionID(in.ClaudeSessionID)); err != nil {
				return AdoptOut{}, err
			}
			if folder == "" {
				folder = w.Root
			}
			if err := checkAdoptable(c, w, folder, in.ClaudeSessionID); err != nil {
				return AdoptOut{}, err
			}
			start := in.Start == nil || *in.Start
			if in.LaunchProfile != "" {
				p, err := sessions.FindProfile(c.Store, w.ID, in.LaunchProfile)
				if err != nil {
					return AdoptOut{}, err
				}
				if sessions.IsCodex(p.Command) {
					return AdoptOut{}, errors.New("choose a Claude launch profile for this Claude conversation")
				}
				in.LaunchProfile = p.Name
			}
			card, err := createCardFor(c, w, in.Nick, in.Key, in.ColumnID)
			if err != nil {
				return AdoptOut{}, err
			}
			if in.LaunchProfile != "" || storedFolder(w, folder) != "" {
				card.LaunchProfile = in.LaunchProfile
				card.Cwd = storedFolder(w, folder)
				if err := c.Store.Cards.Update(&card); err != nil {
					return AdoptOut{}, err
				}
			}
			row := domain.Session{WorkspaceID: w.ID, CardID: card.ID, Kind: "card", Command: "claude", Cwd: folder, Status: "exited", ClaudeSessionID: in.ClaudeSessionID}
			if err := c.Store.Sessions.Create(&row); err != nil {
				return AdoptOut{}, err
			}
			out := AdoptOut{Card: &card, Warning: exitElsewhere}
			out.Status = SessionStatus{WorkspaceID: w.ID, CardID: card.ID, Nick: card.Nick, Liveness: domain.LivenessEnded, Session: &row}
			if start {
				st, err := startSessionAdopted(c, card, in.Handoff == nil || *in.Handoff)
				if err != nil {
					return AdoptOut{}, err
				}
				out.Status = st
			}
			c.Touch("cards", "sessions")
			return out, nil
		})

	Register(r, Spec{Name: "planner_adopt", Description: "Make an existing Claude Code conversation the workspace's planner: Hadron resumes it with claude --resume, with the planner prompt and MCP server attached. Pass cwd, the folder the conversation was run in, when it is not the planner's folder: the transcript is looked up there and it becomes the planner's folder (planner_cwd) for every later start. Refused while the planner runs (stop it first) or if another Hadron card holds the conversation. " + exitElsewhere,
		Mutates: true, Entities: []string{"sessions"}},
		func(ctx context.Context, c *Call, in PlannerAdoptIn) (AdoptOut, error) {
			if err := userOrPlanner(c, "adopt the planner"); err != nil {
				return AdoptOut{}, err
			}
			w, err := c.Workspace(in.WorkspaceID)
			if err != nil {
				return AdoptOut{}, err
			}
			sv, err := svc(c)
			if err != nil {
				return AdoptOut{}, err
			}
			if t, terr := sv.Find(c.Store, w.ID, ""); terr == nil && t.Live != nil {
				return AdoptOut{}, errors.New("the planner is running. Stop it first (planner_restart starts a new one), then adopt")
			}
			folder, cwdErr := resolveFolder("cwd", in.Cwd)
			if err := joinErrs(cwdErr, checkSessionID(in.ClaudeSessionID)); err != nil {
				return AdoptOut{}, err
			}
			if folder == "" {
				folder = sessions.Folder(w, nil)
			}
			if err := checkAdoptable(c, w, folder, in.ClaudeSessionID); err != nil {
				return AdoptOut{}, err
			}
			if in.LaunchProfile == "" {
				if p, err := sessions.FindProfile(c.Store, w.ID, sessions.PlannerProfileName(c.Store, w.ID)); err == nil && sessions.IsCodex(p.Command) {
					if _, err := setPlannerProfile(c, w, ""); err != nil {
						return AdoptOut{}, err
					}
				}
			} else {
				p, err := sessions.FindProfile(c.Store, w.ID, in.LaunchProfile)
				if err != nil {
					return AdoptOut{}, err
				}
				if sessions.IsCodex(p.Command) {
					return AdoptOut{}, errors.New("choose a Claude launch profile for this Claude conversation")
				}
				if _, err := setPlannerProfile(c, w, p.Name); err != nil {
					return AdoptOut{}, err
				}
			}
			if stored := storedFolder(w, folder); stored != w.PlannerCwd {
				before := w
				w.PlannerCwd = stored
				if err := c.Store.Workspaces.Update(&w); err != nil {
					return AdoptOut{}, err
				}
				c.RecordChange(w.ID, before, w)
				c.Touch("workspaces")
			}
			row := domain.Session{WorkspaceID: w.ID, Kind: "planner", Command: "claude", Cwd: folder, Status: "exited", ClaudeSessionID: in.ClaudeSessionID}
			if err := c.Store.Sessions.Create(&row); err != nil {
				return AdoptOut{}, err
			}
			st, err := startPlannerAdopted(c, w, in.Handoff == nil || *in.Handoff)
			if err != nil {
				return AdoptOut{}, err
			}
			c.Touch("sessions")
			return AdoptOut{Status: st, Warning: exitElsewhere}, nil
		})
}

func checkSessionID(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("claude_session_id is required. session_adoptable_list shows the ids")
	}
	return nil
}

// checkAdoptable checks that the conversation id was run in folder and that no card or planner
// holds it yet.
func checkAdoptable(c *Call, w domain.Workspace, folder, id string) error {
	id = strings.TrimSpace(id)
	if err := checkSessionID(id); err != nil {
		return err
	}
	if !sessions.HasConversation(claudeDir(), folder, id) {
		return fmt.Errorf("that conversation has no transcript in %s (looked for %s.jsonl). session_adoptable_list shows the conversations that were run in %s; with all: true it shows every folder's, with the cwd to pass", filepath.Join(claudeDir(), "projects", sessions.EncodeProjectDir(folder)), id, folder)
	}
	if who, held := holder(c.Store, w.ID, id); held {
		return fmt.Errorf("that conversation is already in Hadron (%s). Open that card instead", who)
	}
	return nil
}

// createCardFor makes a card without starting it.
func createCardFor(c *Call, w domain.Workspace, nick, key, columnID string) (domain.Card, error) {
	if err := checkNick(nick); err != nil {
		return domain.Card{}, err
	}
	cols, err := c.Store.Columns.List(w.ID)
	if err != nil {
		return domain.Card{}, err
	}
	if columnID == "" {
		columnID = defaultColumn(cols)
	}
	found := false
	for _, col := range cols {
		found = found || col.ID == columnID
	}
	if !found {
		return domain.Card{}, fmt.Errorf("column %q is not in workspace %q. Call column_list for the ids", columnID, w.Name)
	}
	card := domain.Card{WorkspaceID: w.ID, ColumnID: columnID, Nick: nick, Key: strings.TrimSpace(key), Assignee: "You", Liveness: domain.LivenessIdle}
	if err := c.Store.Cards.Create(&card); err != nil {
		return card, nickError(err, nick, w.Name)
	}
	return card, nil
}

// handoffFor renders the handoff typed into an adopted card's session once it resumes, and records
// it on the card as an event. It is empty when the caller turned the handoff off.
func handoffFor(c *Call, card domain.Card, on bool) string {
	if !on {
		return ""
	}
	w, err := c.Workspace(card.WorkspaceID)
	if err != nil {
		return ""
	}
	text, err := sessions.RenderPrompt(c.Store, w, &card, prompts.KindHandoff)
	if err != nil || strings.TrimSpace(text) == "" {
		return ""
	}
	ev := domain.Message{WorkspaceID: w.ID, Channel: chat.CardChannel(card.ID), Author: "system", Kind: "event", Text: "Handoff message sent to the session once it was ready: " + text, Delivered: true}
	_ = c.Store.Messages.Create(&ev)
	return text
}

func plannerHandoffFor(c *Call, w domain.Workspace, on bool) string {
	if !on {
		return ""
	}
	text, err := sessions.RenderPrompt(c.Store, w, nil, prompts.KindHandoffPlanner)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(text)
}
