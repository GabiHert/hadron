package actions

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/pty"
	"github.com/GabiHert/hadron/internal/usage"
)

// MemoryStatusIn is the input of memory_status.
type MemoryStatusIn struct {
	Fresh bool `json:"fresh,omitempty" jsonschema:"read memory now instead of returning the reading from the last 5 seconds"`
}

// MemorySystem is the Mac's memory in memory_status, in bytes.
type MemorySystem struct {
	Total      uint64 `json:"total"`
	Available  uint64 `json:"available"`
	Wired      uint64 `json:"wired"`
	Compressed uint64 `json:"compressed"`
	SwapTotal  uint64 `json:"swap_total"`
	SwapUsed   uint64 `json:"swap_used"`
	// Pressure is normal, warning, critical or unknown.
	Pressure string `json:"pressure"`
}

// MemoryCard is one card's memory: its running session's process tree and what it left running.
type MemoryCard struct {
	CardID      string `json:"card_id"`
	WorkspaceID string `json:"workspace_id"`
	Nick        string `json:"nick"`
	Priority    string `json:"priority"`
	Liveness    string `json:"liveness"`
	// Footprint is the card's total: Session plus Left.
	Footprint uint64 `json:"footprint"`
	// Session is its running session's processes; nil when it runs none (ended or asleep).
	Session *usage.Group `json:"session,omitempty"`
	// Left is the memory of the processes it left running (listed under left).
	Left uint64 `json:"left"`
}

// MemoryTotals add up memory_status, in bytes.
type MemoryTotals struct {
	// Hadron is the app and its helpers, without any session.
	Hadron uint64 `json:"hadron"`
	// Cards is every card's sessions and what they left running.
	Cards uint64 `json:"cards"`
	// Sessions is the planners and free sessions.
	Sessions uint64 `json:"sessions"`
	// Left is what any session left running (part of Cards and Sessions too).
	Left uint64 `json:"left"`
	// Board is everything Hadron accounts for: Hadron, Cards and Sessions.
	Board  uint64 `json:"board"`
	Others uint64 `json:"others"`
}

// MemoryStatusOut is the result of memory_status.
type MemoryStatusOut struct {
	At     time.Time    `json:"at"`
	System MemorySystem `json:"system"`
	Totals MemoryTotals `json:"totals"`
	// Hadron is the app itself and the helpers it runs outside every session.
	Hadron usage.Group `json:"hadron"`
	// Cards are the cards that use memory, largest first, across every workspace.
	Cards []MemoryCard `json:"cards"`
	// Sessions are the planners and free sessions, largest first.
	Sessions []usage.Group `json:"sessions"`
	// Left are processes a session started that run outside it now, largest first.
	Left []usage.Leftover `json:"left"`
	// Others are the largest other apps.
	Others []usage.App `json:"others"`
}

// ProcessStopIn is the input of process_stop.
type ProcessStopIn struct {
	PID   int   `json:"pid" jsonschema:"the process id, from memory_status left"`
	Start int64 `json:"start" jsonschema:"its start time, from memory_status left: with the pid it names the process, so a reused pid is never stopped"`
}

// ProcessStopOut is the result of process_stop.
type ProcessStopOut struct {
	Stopped usage.Leftover `json:"stopped"`
	Note    string         `json:"note"`
}

func sampler(c *Call) (*usage.Sampler, error) {
	if c.Deps.Usage == nil {
		return nil, errors.New("memory is not measured in this build")
	}
	return c.Deps.Usage, nil
}

func registerMemory(r *Registry) {
	Register(r, Spec{Name: "memory_status", Description: "Show where the Mac's memory goes, as physical footprint (Activity Monitor's Memory column), in bytes: the Mac's RAM, available memory, swap and memory pressure; Hadron itself (the app and its helpers, without any session); every card that uses memory, largest first, with its priority and its session's processes (claude and everything under it: tests, builds, headless browsers, servers); planners and free sessions; processes a session left running outside it (a detached demo app, a server whose session ended), traced back to their card, which process_stop can end; and the largest other apps. macOS counts every card's processes under Hadron, so this is how to tell Hadron apart from its cards. Across all workspaces. Read every 5 seconds."},
		func(ctx context.Context, c *Call, in MemoryStatusIn) (MemoryStatusOut, error) {
			s, err := sampler(c)
			if err != nil {
				return MemoryStatusOut{}, err
			}
			snap := s.Latest(usage.Interval)
			if in.Fresh {
				snap = s.Sample()
			}
			return memoryOut(c, snap), nil
		})

	Register(r, Spec{Name: "process_stop", Description: "Stop one process a session left running (from memory_status left), named by its pid and start time: SIGTERM, then SIGKILL after 3 seconds if it is still there. Only that process is signalled, never its group or anything matched by name; children that outlive it are listed again. Refused for anything not in memory_status left. The user and the planner may stop processes; a card session may not.",
		Mutates: true, NoTx: true, Entities: []string{"memory"}},
		func(ctx context.Context, c *Call, in ProcessStopIn) (ProcessStopOut, error) {
			if c.Actor.Kind == KindSession {
				return ProcessStopOut{}, fmt.Errorf("%s may not stop processes. Ask the planner with card_report, or stop it yourself in your own shell", c.Actor)
			}
			s, err := sampler(c)
			if err != nil {
				return ProcessStopOut{}, err
			}
			if c.Actor.Kind == KindPlanner {
				for _, l := range s.Latest(usage.Interval).Left {
					if l.PID == in.PID && l.Start == in.Start && l.WorkspaceID != c.Actor.WorkspaceID {
						return ProcessStopOut{}, fmt.Errorf("process %d belongs to another workspace's session, so the planner may not stop it", in.PID)
					}
				}
			}
			left, err := s.Stop(in.PID, in.Start, nil)
			if err != nil {
				return ProcessStopOut{}, err
			}
			c.SetWorkspace(left.WorkspaceID)
			return ProcessStopOut{Stopped: left, Note: fmt.Sprintf("Stopped %s (%d), left running by %s.", left.Name, left.PID, left.Owner)}, nil
		})
}

// memoryOut turns a reading into memory_status: cards with their names and priorities, totals.
func memoryOut(c *Call, snap usage.Snapshot) MemoryStatusOut {
	sys := snap.System
	out := MemoryStatusOut{
		At: snap.At,
		System: MemorySystem{Total: sys.Total, Available: sys.Available, Wired: sys.Wired, Compressed: sys.Compressed,
			SwapTotal: sys.SwapTotal, SwapUsed: sys.SwapUsed, Pressure: pty.PressureName(sys.Pressure)},
		Hadron:   snap.Hadron,
		Cards:    []MemoryCard{},
		Sessions: []usage.Group{},
		Left:     snap.Left,
		Others:   snap.Others,
	}
	cards := map[string]*MemoryCard{}
	card := func(id, ws string) *MemoryCard {
		if m := cards[id]; m != nil {
			return m
		}
		m := &MemoryCard{CardID: id, WorkspaceID: ws, Priority: domain.PriorityNormal}
		if cd, err := c.Store.Cards.Get(id); err == nil {
			m.Nick, m.Priority, m.Liveness = cd.Nick, cd.Priority, cd.Liveness
		}
		cards[id] = m
		return m
	}
	for i := range snap.Sessions {
		g := snap.Sessions[i]
		if g.Kind == usage.KindCard && g.CardID != "" {
			m := card(g.CardID, g.WorkspaceID)
			if m.Session == nil || g.Footprint > m.Session.Footprint {
				m.Session = &g
			}
			m.Footprint += g.Footprint
			continue
		}
		out.Sessions = append(out.Sessions, g)
		out.Totals.Sessions += g.Footprint
	}
	for _, l := range snap.Left {
		out.Totals.Left += l.Total
		if l.Kind == usage.KindCard && l.CardID != "" {
			m := card(l.CardID, l.WorkspaceID)
			m.Left += l.Total
			m.Footprint += l.Total
			continue
		}
		out.Totals.Sessions += l.Total
	}
	for _, m := range cards {
		out.Cards = append(out.Cards, *m)
		out.Totals.Cards += m.Footprint
	}
	sort.SliceStable(out.Cards, func(i, j int) bool {
		if out.Cards[i].Footprint != out.Cards[j].Footprint {
			return out.Cards[i].Footprint > out.Cards[j].Footprint
		}
		return out.Cards[i].Nick < out.Cards[j].Nick
	})
	sort.SliceStable(out.Sessions, func(i, j int) bool { return out.Sessions[i].Footprint > out.Sessions[j].Footprint })
	out.Totals.Hadron = snap.Hadron.Footprint
	out.Totals.Board = out.Totals.Hadron + out.Totals.Cards + out.Totals.Sessions
	out.Totals.Others = snap.OthersTotal
	return out
}
