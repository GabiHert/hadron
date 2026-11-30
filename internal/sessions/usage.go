package sessions

import (
	"github.com/GabiHert/hadron/internal/usage"
)

// UsageOwners lists the running sessions whose process trees the memory sampler measures: every
// card's and planner's session, and every free session.
func (s *Service) UsageOwners() []usage.Owner {
	st := s.cfg.Store
	var out []usage.Owner
	for _, row := range s.LiveSessions() {
		ps, ok := s.pty.Get(row.ID)
		if !ok {
			continue
		}
		select {
		case <-ps.Done():
			continue
		default:
		}
		o := usage.Owner{SessionID: row.ID, WorkspaceID: row.WorkspaceID, CardID: row.CardID, Kind: usage.KindPlanner, Name: "Planner", PID: ps.PID()}
		if row.CardID != "" {
			o.Kind = usage.KindCard
			if c, err := st.Cards.Get(row.CardID); err == nil {
				o.Name = c.Nick
			}
		}
		out = append(out, o)
	}
	if rows, err := st.FreeSessions.List(); err == nil {
		for _, r := range rows {
			if ps, ok := s.FreeLive(r.ID); ok {
				out = append(out, usage.Owner{SessionID: r.ID, WorkspaceID: r.WorkspaceID, Kind: usage.KindFree, Name: r.Name, PID: ps.PID()})
			}
		}
	}
	return out
}

// UsageLookup resolves the session a process's HADRON_SESSION_ID names: a card's or planner's
// session of any age. Free sessions do not carry the variable (they are plain terminals), so
// their processes are measured only while under them. ok is false for an id this Hadron does not
// know.
func (s *Service) UsageLookup(id string) (usage.SessionRef, bool) {
	st := s.cfg.Store
	if row, err := st.Sessions.Get(id); err == nil {
		ref := usage.SessionRef{SessionID: row.ID, WorkspaceID: row.WorkspaceID, CardID: row.CardID, Kind: usage.KindPlanner, Name: "Planner"}
		if row.CardID != "" {
			ref.Kind = usage.KindCard
			if c, err := st.Cards.Get(row.CardID); err == nil {
				ref.Name = c.Nick
			} else {
				ref.Name = "a deleted card"
			}
		}
		return ref, true
	}
	return usage.SessionRef{}, false
}
