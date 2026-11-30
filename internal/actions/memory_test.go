package actions

import (
	"strings"
	"testing"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/pty"
	"github.com/GabiHert/hadron/internal/usage"
)

// memoryHarness is a harness whose memory sampler reads a fake Mac: Hadron (pid 10) runs
// billing-fix's session (pid 20, with a test run under it) and the planner (pid 30), and an
// earlier session of billing-fix left a server running (pid 40).
func memoryHarness(t *testing.T) (*harness, domain.Workspace, domain.Card) {
	t.Helper()
	deps, rec := testDeps(t)
	h := &harness{t: t, rec: rec}
	h.reg = NewRegistry(deps)
	RegisterAll(h.reg)
	w := h.workspace("Acme")
	var c domain.Card
	h.do("card_create", m{"workspace_id": w.ID, "nick": "billing-fix", "start": false, "priority": "low"}, &c)
	const mb = 1 << 20
	procs := []pty.Proc{
		{PID: 10, PPID: 1, UID: 501, Start: 1},
		{PID: 20, PPID: 10, UID: 501, Start: 2},
		{PID: 21, PPID: 20, UID: 501, Start: 3},
		{PID: 30, PPID: 10, UID: 501, Start: 4},
		{PID: 40, PPID: 1, UID: 501, Start: 5},
		{PID: 50, PPID: 1, UID: 501, Start: 6},
	}
	fp := map[int]uint64{10: 90 * mb, 20: 300 * mb, 21: 1200 * mb, 30: 250 * mb, 40: 500 * mb, 50: 4000 * mb}
	exe := map[int][2]string{
		10: {"/Applications/Hadron.app/Contents/MacOS/Hadron", ""}, 20: {"/bin/claude", "s-now"}, 21: {"/bin/go", "s-now"},
		30: {"/bin/claude", "s-plan"}, 40: {"/bin/node", "s-old"}, 50: {"/Applications/Acme VM.app/Contents/MacOS/vm", ""},
	}
	src := usage.Source{
		Processes: func() []pty.Proc { return procs },
		Memory:    func(pid int) (uint64, uint64, bool) { return fp[pid], fp[pid], fp[pid] > 0 },
		Exec:      func(pid int) (string, string, bool) { e := exe[pid]; return e[0], e[1], e[0] != "" },
		System:    func() pty.Memory { return pty.Memory{Total: 16 << 30, Available: 2 << 30, Pressure: pty.PressureWarning} },
	}
	s := usage.NewSampler(src, func() usage.Input {
		return usage.Input{Self: 10,
			Owners: []usage.Owner{
				{SessionID: "s-now", WorkspaceID: w.ID, CardID: c.ID, Kind: usage.KindCard, Name: c.Nick, PID: 20},
				{SessionID: "s-plan", WorkspaceID: w.ID, Kind: usage.KindPlanner, Name: "Planner", PID: 30},
			},
			Lookup: func(id string) (usage.SessionRef, bool) {
				if id == "s-old" {
					return usage.SessionRef{SessionID: id, WorkspaceID: w.ID, CardID: c.ID, Kind: usage.KindCard, Name: c.Nick}, true
				}
				return usage.SessionRef{}, false
			}}
	})
	h.reg.deps.Usage = s
	return h, w, c
}

func TestMemoryStatusSeparatesHadronFromEachCardAndCountsWhatTheCardLeftRunning(t *testing.T) {
	h, w, c := memoryHarness(t)
	var out MemoryStatusOut
	h.do("memory_status", m{"fresh": true}, &out)
	const mb = 1 << 20
	if out.Totals.Hadron != 90*mb || out.Hadron.Count != 1 {
		t.Fatalf("Hadron = %d MB in %d, want only the app's 90 MB", out.Totals.Hadron/mb, out.Hadron.Count)
	}
	if len(out.Cards) != 1 {
		t.Fatalf("cards = %+v", out.Cards)
	}
	mc := out.Cards[0]
	if mc.CardID != c.ID || mc.Nick != "billing-fix" || mc.Priority != domain.PriorityLow || mc.Session == nil || mc.Session.Footprint != 1500*mb || mc.Left != 500*mb || mc.Footprint != 2000*mb {
		t.Fatalf("card = %+v", mc)
	}
	if len(out.Sessions) != 1 || out.Sessions[0].Kind != usage.KindPlanner || out.Totals.Sessions != 250*mb {
		t.Fatalf("sessions = %+v", out.Sessions)
	}
	if len(out.Left) != 1 || out.Left[0].PID != 40 || out.Left[0].WorkspaceID != w.ID {
		t.Fatalf("left = %+v", out.Left)
	}
	if out.Totals.Board != (90+2000+250)*mb || out.Totals.Others != 4000*mb || out.Others[0].Name != "Acme VM" {
		t.Fatalf("totals = %+v, others %+v", out.Totals, out.Others)
	}
	if out.System.Pressure != "warning" || out.System.Total != 16<<30 {
		t.Fatalf("system = %+v", out.System)
	}
}

func TestOnlyTheUserAndThePlannerOfItsWorkspaceStopALeftover(t *testing.T) {
	h, w, c := memoryHarness(t)
	var out MemoryStatusOut
	h.do("memory_status", m{}, &out)
	left := out.Left[0]
	stop := m{"pid": left.PID, "start": left.Start}
	session := Actor{Kind: KindSession, Name: c.Nick, WorkspaceID: w.ID, CardID: c.ID}
	if err := h.as(session, "process_stop", stop, nil); err == nil || !strings.Contains(err.Error(), "may not stop") {
		t.Fatalf("a session stopping a process = %v, want refused", err)
	}
	other := Actor{Kind: KindPlanner, WorkspaceID: "another-workspace"}
	if err := h.as(other, "process_stop", stop, nil); err == nil || !strings.Contains(err.Error(), "another workspace") {
		t.Fatalf("another workspace's planner = %v, want refused", err)
	}
	if err := h.as(You, "process_stop", m{"pid": 20, "start": 2}, nil); err == nil || !strings.Contains(err.Error(), "left running") {
		t.Fatalf("stopping a running session's claude = %v, want refused", err)
	}
}
