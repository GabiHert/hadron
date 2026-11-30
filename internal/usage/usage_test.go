package usage

import (
	"errors"
	"syscall"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/pty"
)

const mb = 1 << 20

// fakeProc is one process of a fake Mac.
type fakeProc struct {
	pid, ppid int
	uid       uint32
	start     int64
	exe       string
	marker    string
	fp        uint64
	hidden    bool // its arguments cannot be read
}

type fakeMac struct {
	procs []fakeProc
	execs int // how many times Exec was called
}

func (m *fakeMac) source() Source {
	return Source{
		Processes: func() []pty.Proc {
			out := make([]pty.Proc, len(m.procs))
			for i, p := range m.procs {
				out[i] = pty.Proc{PID: p.pid, PPID: p.ppid, UID: p.uid, Start: p.start, Comm: "comm"}
			}
			return out
		},
		Memory: func(pid int) (uint64, uint64, bool) {
			for _, p := range m.procs {
				if p.pid == pid {
					if p.uid != 501 {
						return 0, 0, false
					}
					return p.fp, p.fp, true
				}
			}
			return 0, 0, false
		},
		Exec: func(pid int) (string, string, bool) {
			m.execs++
			for _, p := range m.procs {
				if p.pid == pid {
					if p.hidden || p.uid != 501 {
						return "", "", false
					}
					return p.exe, p.marker, true
				}
			}
			return "", "", false
		},
		System: func() pty.Memory { return pty.Memory{Total: 16 << 30, Pressure: pty.PressureNormal} },
	}
}

func (m *fakeMac) remove(pid int) {
	for i, p := range m.procs {
		if p.pid == pid {
			m.procs = append(m.procs[:i], m.procs[i+1:]...)
			return
		}
	}
}

// board is a Mac with Hadron (pid 100) running two cards and a planner, one card having started
// a render whose headless browser is a grandchild, and a demo app that left the tree.
func board() *fakeMac {
	return &fakeMac{procs: []fakeProc{
		{pid: 1, ppid: 0, uid: 0, start: 1, exe: "/sbin/launchd", fp: 10 * mb},
		{pid: 100, ppid: 1, uid: 501, start: 10, exe: "/Applications/Hadron.app/Contents/MacOS/Hadron", fp: 95 * mb},
		{pid: 101, ppid: 100, uid: 501, start: 11, exe: "/Applications/Hadron.app/Contents/MacOS/hadron-tts", fp: 300 * mb},
		// card billing-fix: claude, a shell, node, a headless browser and ffmpeg under node
		{pid: 200, ppid: 100, uid: 501, start: 20, exe: "/usr/local/bin/claude", marker: "s-billing", fp: 300 * mb},
		{pid: 201, ppid: 200, uid: 501, start: 21, exe: "/bin/zsh", marker: "s-billing", fp: 2 * mb},
		{pid: 202, ppid: 201, uid: 501, start: 22, exe: "/usr/local/bin/node", marker: "s-billing", fp: 200 * mb},
		{pid: 203, ppid: 202, uid: 501, start: 23, exe: "/tmp/render/chrome-headless-shell", marker: "s-billing", fp: 4700 * mb},
		{pid: 204, ppid: 202, uid: 501, start: 24, exe: "/tmp/render/ffmpeg", marker: "s-billing", fp: 400 * mb},
		// card invoice-sync: claude only
		{pid: 300, ppid: 100, uid: 501, start: 30, exe: "/usr/local/bin/claude", marker: "s-invoice", fp: 250 * mb},
		// the planner
		{pid: 400, ppid: 100, uid: 501, start: 40, exe: "/usr/local/bin/claude", marker: "s-planner", fp: 350 * mb},
		// a demo app invoice-sync's earlier session started, detached, with a child of its own
		{pid: 500, ppid: 1, uid: 501, start: 50, exe: "/tmp/demo/Demo.app/Contents/MacOS/Demo", marker: "s-invoice-old", fp: 120 * mb},
		{pid: 501, ppid: 500, uid: 501, start: 51, exe: "/usr/local/bin/claude", marker: "s-other-hadron", fp: 180 * mb},
		// a process another Hadron's session left: not ours
		{pid: 600, ppid: 1, uid: 501, start: 60, exe: "/usr/local/bin/node", marker: "s-unknown", fp: 70 * mb},
		// other apps
		{pid: 700, ppid: 1, uid: 501, start: 70, exe: "/Applications/OrbStack.app/Contents/Frameworks/OrbStack Helper.app/Contents/MacOS/OrbStack Helper", fp: 4300 * mb},
		{pid: 701, ppid: 1, uid: 501, start: 71, exe: "/Applications/OrbStack.app/Contents/MacOS/OrbStack", fp: 60 * mb},
		{pid: 702, ppid: 1, uid: 501, start: 72, exe: "/opt/homebrew/bin/watchman", fp: 500 * mb},
		{pid: 800, ppid: 1, uid: 0, start: 80, exe: "/usr/libexec/rootd", fp: 900 * mb},
	}}
}

var refs = map[string]SessionRef{
	"s-billing":     {SessionID: "s-billing", WorkspaceID: "w", CardID: "c-billing", Kind: KindCard, Name: "billing-fix"},
	"s-invoice":     {SessionID: "s-invoice", WorkspaceID: "w", CardID: "c-invoice", Kind: KindCard, Name: "invoice-sync"},
	"s-invoice-old": {SessionID: "s-invoice-old", WorkspaceID: "w", CardID: "c-invoice", Kind: KindCard, Name: "invoice-sync"},
	"s-planner":     {SessionID: "s-planner", WorkspaceID: "w", Kind: KindPlanner, Name: "Planner"},
}

func input() Input {
	return Input{
		Self: 100,
		Owners: []Owner{
			{SessionID: "s-billing", WorkspaceID: "w", CardID: "c-billing", Kind: KindCard, Name: "billing-fix", PID: 200},
			{SessionID: "s-invoice", WorkspaceID: "w", CardID: "c-invoice", Kind: KindCard, Name: "invoice-sync", PID: 300},
			{SessionID: "s-planner", WorkspaceID: "w", Kind: KindPlanner, Name: "Planner", PID: 400},
		},
		Lookup: func(id string) (SessionRef, bool) { r, ok := refs[id]; return r, ok },
	}
}

func session(t *testing.T, snap Snapshot, id string) Group {
	t.Helper()
	for _, g := range snap.Sessions {
		if g.SessionID == id {
			return g
		}
	}
	t.Fatalf("no session %s in %+v", id, snap.Sessions)
	return Group{}
}

func TestACardCountsEveryProcessBelowItsSessionIncludingGrandchildren(t *testing.T) {
	mac := board()
	snap := NewSampler(mac.source(), input).Sample()
	g := session(t, snap, "s-billing")
	if want := uint64(300+2+200+4700+400) * mb; g.Footprint != want {
		t.Fatalf("billing-fix footprint = %d MB, want %d MB", g.Footprint/mb, want/mb)
	}
	if g.Count != 5 || g.Procs[0].Name != "chrome-headless-shell" {
		t.Fatalf("procs = %d, largest %q; want 5 with the headless browser first", g.Count, g.Procs[0].Name)
	}
	if g.Peak != g.Footprint {
		t.Fatalf("peak = %d, want the first reading %d", g.Peak, g.Footprint)
	}
}

func TestHadronItselfIsOnlyTheAppAndItsHelpersOutsideSessions(t *testing.T) {
	snap := NewSampler(board().source(), input).Sample()
	if want := uint64(95+300) * mb; snap.Hadron.Footprint != want || snap.Hadron.Count != 2 {
		t.Fatalf("Hadron = %d MB in %d processes, want %d MB in 2", snap.Hadron.Footprint/mb, snap.Hadron.Count, want/mb)
	}
}

func TestADetachedProcessIsTracedToItsCardWithItsChildren(t *testing.T) {
	snap := NewSampler(board().source(), input).Sample()
	if len(snap.Left) != 1 {
		t.Fatalf("left = %+v, want only the demo app", snap.Left)
	}
	l := snap.Left[0]
	if l.PID != 500 || l.CardID != "c-invoice" || l.Owner != "invoice-sync" || l.Start != 50 {
		t.Fatalf("left = %+v, want the demo app of invoice-sync", l)
	}
	// The demo app's own child carries another Hadron's marker, and still comes with it.
	if l.Total != (120+180)*mb || l.Count != 2 || l.Name != "Demo" {
		t.Fatalf("left total = %d MB in %d (%q), want 300 MB in 2 (Demo)", l.Total/mb, l.Count, l.Name)
	}
}

func TestEverythingElseIsAnOtherAppGroupedByBundle(t *testing.T) {
	snap := NewSampler(board().source(), input).Sample()
	if len(snap.Others) < 2 || snap.Others[0].Name != "OrbStack" || snap.Others[0].Footprint != (4300+60)*mb || snap.Others[0].Count != 2 {
		t.Fatalf("others = %+v, want OrbStack first with its helper", snap.Others)
	}
	for _, a := range snap.Others {
		if a.Name == "rootd" {
			t.Fatal("another user's process was counted")
		}
	}
	// node with an unknown marker, watchman, OrbStack, launchd is root.
	if want := uint64(70+500+4300+60) * mb; snap.OthersTotal != want {
		t.Fatalf("others total = %d MB, want %d MB", snap.OthersTotal/mb, want/mb)
	}
}

func TestAReusedPidIsReadAgain(t *testing.T) {
	mac := board()
	s := NewSampler(mac.source(), input)
	s.Sample()
	first := mac.execs
	s.Sample()
	if mac.execs != first {
		t.Fatalf("a second reading read %d executables again; they are cached", mac.execs-first)
	}
	// pid 600 ends, and the system gives the pid to a new process of invoice-sync's old session.
	mac.remove(600)
	mac.procs = append(mac.procs, fakeProc{pid: 600, ppid: 1, uid: 501, start: 99, exe: "/usr/local/bin/vite", marker: "s-invoice-old", fp: 90 * mb})
	snap := s.Sample()
	found := false
	for _, l := range snap.Left {
		found = found || (l.PID == 600 && l.Start == 99 && l.Name == "vite")
	}
	if !found {
		t.Fatalf("left = %+v, want the new process on pid 600", snap.Left)
	}
}

func TestPeakKeepsTheLargestReading(t *testing.T) {
	mac := board()
	s := NewSampler(mac.source(), input)
	s.Sample()
	mac.remove(203) // the render's browser ends
	g := session(t, s.Sample(), "s-billing")
	if g.Footprint != (300+2+200+400)*mb || g.Peak != (300+2+200+4700+400)*mb {
		t.Fatalf("footprint %d MB, peak %d MB", g.Footprint/mb, g.Peak/mb)
	}
	if s.Footprint("s-billing") != g.Footprint {
		t.Fatalf("Footprint() = %d, want %d", s.Footprint("s-billing"), g.Footprint)
	}
}

func TestStopSignalsOnlyALeftoverAndChecksItIsTheSameProcess(t *testing.T) {
	old := StopGrace
	StopGrace = 300 * time.Millisecond
	t.Cleanup(func() { StopGrace = old })
	mac := board()
	s := NewSampler(mac.source(), input)
	s.Sample()

	var sent []syscall.Signal
	signal := func(pid int, sig syscall.Signal) error {
		if pid != 500 {
			t.Fatalf("signalled pid %d", pid)
		}
		sent = append(sent, sig)
		mac.remove(500) // it ends on SIGTERM
		return nil
	}
	if _, err := s.Stop(300, 30, signal); !errors.Is(err, ErrNotLeftover) {
		t.Fatalf("stopping a running session's claude: err = %v, want ErrNotLeftover", err)
	}
	if _, err := s.Stop(500, 49, signal); !errors.Is(err, ErrNotLeftover) {
		t.Fatalf("a wrong start time: err = %v, want ErrNotLeftover", err)
	}
	left, err := s.Stop(500, 50, signal)
	if err != nil || left.PID != 500 {
		t.Fatalf("stop = %+v, %v", left, err)
	}
	if len(sent) != 1 || sent[0] != syscall.SIGTERM {
		t.Fatalf("signals = %v, want only SIGTERM", sent)
	}
}

func TestStopKillsAProcessThatIgnoresTerm(t *testing.T) {
	old := StopGrace
	StopGrace = 200 * time.Millisecond
	t.Cleanup(func() { StopGrace = old })
	mac := board()
	s := NewSampler(mac.source(), input)
	s.Sample()
	var sent []syscall.Signal
	_, err := s.Stop(500, 50, func(pid int, sig syscall.Signal) error {
		sent = append(sent, sig)
		if sig == syscall.SIGKILL {
			mac.remove(500)
		}
		return nil
	})
	if err != nil || len(sent) != 2 || sent[1] != syscall.SIGKILL {
		t.Fatalf("signals = %v, err %v; want SIGTERM then SIGKILL", sent, err)
	}
}

func TestAppName(t *testing.T) {
	for _, c := range []struct{ exe, comm, want string }{
		{"/Applications/OrbStack.app/Contents/Frameworks/OrbStack Helper.app/Contents/MacOS/OrbStack Helper", "", "OrbStack"},
		{"/opt/homebrew/bin/watchman", "", "watchman"},
		{"", "kernel_task", "kernel_task"},
		{"", "", "unknown"},
	} {
		if got := appName(c.exe, c.comm); got != c.want {
			t.Errorf("appName(%q) = %q, want %q", c.exe, got, c.want)
		}
	}
}
