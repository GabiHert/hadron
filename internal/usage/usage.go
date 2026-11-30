// Package usage measures memory: Hadron's own, each session's (its claude process and everything
// under it: tests, builds, headless browsers, demo apps), what a card left running after its
// session moved on, and the largest other apps. macOS shows all of a card's processes under
// Hadron, which is why Hadron can look like it uses tens of gigabytes; this tells them apart.
//
// Memory is the physical footprint (Activity Monitor's Memory column), not the resident size:
// it counts compressed and swapped memory and leaves out shared libraries.
//
// A process belongs to:
//  1. a running session when it is that session's process or below it in the process tree;
//  2. Hadron when it is below Hadron and below no session (the voice helper, a speech model);
//  3. a card it was started from, when it left the tree (a detached demo app, a daemon, a server
//     whose session ended) and its environment still names one of this Hadron's sessions in
//     HADRON_SESSION_ID. Its own children come with it. It is "left running";
//  4. otherwise another app, grouped by app name.
package usage

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/GabiHert/hadron/internal/pty"
)

// MarkerEnv is the environment variable every session's processes inherit.
const MarkerEnv = "HADRON_SESSION_ID"

// Kinds of a group.
const (
	KindCard    = "card"
	KindPlanner = "planner"
	KindFree    = "free"
)

// Owner is a running session whose process tree is measured.
type Owner struct {
	SessionID   string `json:"session_id"`
	WorkspaceID string `json:"workspace_id"`
	CardID      string `json:"card_id,omitempty"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	PID         int    `json:"pid"`
}

// SessionRef is what a marker names: a session of this Hadron, running or not.
type SessionRef struct {
	SessionID   string
	WorkspaceID string
	CardID      string
	Kind        string
	Name        string
}

// Proc is one measured process.
type Proc struct {
	PID       int    `json:"pid"`
	PPID      int    `json:"ppid"`
	Start     int64  `json:"start"`
	Name      string `json:"name"`
	Footprint uint64 `json:"footprint"`
	Peak      uint64 `json:"peak"`
}

// Group is a set of processes and their total.
type Group struct {
	Owner
	Footprint uint64 `json:"footprint"`
	// Peak is the largest total seen for this session since Hadron started.
	Peak uint64 `json:"peak"`
	// Procs are its processes, largest first, at most MaxProcs.
	Procs []Proc `json:"procs"`
	// Count is how many processes it has, also those left out of Procs.
	Count int `json:"count"`
}

// Leftover is a process a card's session started that is no longer under a running session: it
// was detached or its session ended. Its total includes its children.
type Leftover struct {
	Proc
	SessionID   string `json:"session_id"`
	WorkspaceID string `json:"workspace_id"`
	CardID      string `json:"card_id,omitempty"`
	Kind        string `json:"kind"`
	// Owner is the card's nickname, "planner" or the free session's name.
	Owner string `json:"owner"`
	// Total is its footprint and its children's.
	Total uint64 `json:"total"`
	// Count is how many processes it is, with its children.
	Count int `json:"count"`
}

// App is an app no session started, with the footprint of all its processes.
type App struct {
	Name      string `json:"name"`
	Footprint uint64 `json:"footprint"`
	Count     int    `json:"count"`
}

// Snapshot is one reading.
type Snapshot struct {
	At     time.Time  `json:"at"`
	System pty.Memory `json:"system"`
	// Hadron is the app itself and the helpers it runs that belong to no session.
	Hadron   Group      `json:"hadron"`
	Sessions []Group    `json:"sessions"`
	Left     []Leftover `json:"left"`
	// Others are the largest other apps, at most MaxApps.
	Others []App `json:"others"`
	// OthersTotal is the footprint of every other app, also those left out of Others.
	OthersTotal uint64 `json:"others_total"`
}

// MaxProcs and MaxApps bound the lists a snapshot keeps.
const (
	MaxProcs = 8
	MaxApps  = 5
)

// Source is how a reading looks at the system. Tests fake it.
type Source struct {
	Processes func() []pty.Proc
	// Memory reads a process's footprint and peak; ok is false when it cannot.
	Memory func(pid int) (footprint, peak uint64, ok bool)
	// Exec reads a process's executable path and the marker in its environment.
	Exec   func(pid int) (exe, marker string, ok bool)
	System func() pty.Memory
}

// Real reads this Mac.
func Real() Source {
	return Source{
		Processes: pty.Processes,
		Memory:    pty.ProcessMemory,
		Exec:      func(pid int) (string, string, bool) { return pty.ProcessExec(pid, MarkerEnv) },
		System:    pty.SystemMemory,
	}
}

// key names a process for good: a reused pid has another start time.
type key struct {
	pid   int
	start int64
}

type execInfo struct {
	exe, marker string
}

// reader keeps what does not change during a process's life: its executable and marker.
type reader struct {
	src   Source
	cache map[key]execInfo
}

func (r *reader) exec(p pty.Proc) execInfo {
	k := key{p.PID, p.Start}
	if e, ok := r.cache[k]; ok {
		return e
	}
	var e execInfo
	if exe, marker, ok := r.src.Exec(p.PID); ok {
		e = execInfo{exe: exe, marker: marker}
	}
	r.cache[k] = e
	return e
}

// prune drops the cache entries of processes that are gone.
func (r *reader) prune(procs []pty.Proc) {
	alive := make(map[key]bool, len(procs))
	for _, p := range procs {
		alive[key{p.PID, p.Start}] = true
	}
	for k := range r.cache {
		if !alive[k] {
			delete(r.cache, k)
		}
	}
}

// Input is what one reading attributes against.
type Input struct {
	// Self is Hadron's own pid.
	Self int
	// Owners are the running sessions.
	Owners []Owner
	// Lookup resolves a marker to a session of this Hadron; ok is false for one it does not know
	// (another Hadron's session, such as a demo Hadron a card runs).
	Lookup func(sessionID string) (SessionRef, bool)
}

// read takes one reading.
func (r *reader) read(in Input, now time.Time) Snapshot {
	procs := r.src.Processes()
	r.prune(procs)
	snap := Snapshot{At: now, Sessions: []Group{}, Left: []Leftover{}, Others: []App{}}
	if r.src.System != nil {
		snap.System = r.src.System()
	}
	byPID := make(map[int]pty.Proc, len(procs))
	kids := map[int][]int{}
	var selfUID uint32
	haveSelf := false
	for _, p := range procs {
		byPID[p.PID] = p
		if p.PPID != p.PID {
			kids[p.PPID] = append(kids[p.PPID], p.PID)
		}
		if p.PID == in.Self {
			selfUID, haveSelf = p.UID, true
		}
	}
	owner := map[int]string{} // pid → what it belongs to: "s:<session>", "h", "l:<root pid>"
	// subtree assigns pid and every unassigned process below it.
	subtree := func(root int, tag string) []int {
		var out []int
		queue := []int{root}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if _, taken := owner[cur]; taken {
				continue
			}
			if _, exists := byPID[cur]; !exists {
				continue
			}
			owner[cur] = tag
			out = append(out, cur)
			queue = append(queue, kids[cur]...)
		}
		return out
	}
	mem := func(pid int) Proc {
		p := byPID[pid]
		out := Proc{PID: pid, PPID: p.PPID, Start: p.Start, Name: r.name(p)}
		if fp, pk, ok := r.src.Memory(pid); ok {
			out.Footprint, out.Peak = fp, pk
		}
		return out
	}
	group := func(o Owner, pids []int) Group {
		g := Group{Owner: o, Count: len(pids)}
		for _, pid := range pids {
			m := mem(pid)
			g.Footprint += m.Footprint
			g.Procs = append(g.Procs, m)
		}
		sortProcs(g.Procs)
		if len(g.Procs) > MaxProcs {
			g.Procs = g.Procs[:MaxProcs]
		}
		if g.Procs == nil {
			g.Procs = []Proc{}
		}
		return g
	}

	// 1. Running sessions, each with its tree.
	for _, o := range in.Owners {
		if o.PID <= 0 || o.PID == in.Self {
			continue
		}
		if _, ok := byPID[o.PID]; !ok {
			continue
		}
		snap.Sessions = append(snap.Sessions, group(o, subtree(o.PID, "s:"+o.SessionID)))
	}
	// 2. Hadron and what it runs outside every session.
	snap.Hadron = group(Owner{Kind: "hadron", Name: "Hadron", PID: in.Self}, subtree(in.Self, "h"))

	// 3. Left running: processes of this user, outside every tree, whose marker names one of our
	// sessions. Parents first, so a detached root takes its children.
	rest := make([]pty.Proc, 0, len(procs))
	for _, p := range procs {
		if _, taken := owner[p.PID]; taken || p.PID <= 1 {
			continue
		}
		rest = append(rest, p)
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Start < rest[j].Start })
	for _, p := range rest {
		if _, taken := owner[p.PID]; taken {
			continue
		}
		if haveSelf && p.UID != selfUID {
			continue
		}
		e := r.exec(p)
		if e.marker == "" || in.Lookup == nil {
			continue
		}
		ref, ok := in.Lookup(e.marker)
		if !ok {
			continue
		}
		pids := subtree(p.PID, "l")
		left := Leftover{Proc: mem(p.PID), SessionID: ref.SessionID, WorkspaceID: ref.WorkspaceID, CardID: ref.CardID, Kind: ref.Kind, Owner: ref.Name, Count: len(pids)}
		left.Total = left.Footprint
		for _, pid := range pids[1:] {
			left.Total += mem(pid).Footprint
		}
		snap.Left = append(snap.Left, left)
	}
	sort.SliceStable(snap.Left, func(i, j int) bool { return snap.Left[i].Total > snap.Left[j].Total })

	// 4. Every other process, by app.
	apps := map[string]*App{}
	for _, p := range procs {
		if _, taken := owner[p.PID]; taken || p.PID == 0 {
			continue
		}
		fp, _, ok := r.src.Memory(p.PID)
		if !ok || fp == 0 {
			continue
		}
		name := appName(r.exec(p).exe, p.Comm)
		a := apps[name]
		if a == nil {
			a = &App{Name: name}
			apps[name] = a
		}
		a.Footprint += fp
		a.Count++
		snap.OthersTotal += fp
	}
	for _, a := range apps {
		snap.Others = append(snap.Others, *a)
	}
	sort.Slice(snap.Others, func(i, j int) bool {
		if snap.Others[i].Footprint != snap.Others[j].Footprint {
			return snap.Others[i].Footprint > snap.Others[j].Footprint
		}
		return snap.Others[i].Name < snap.Others[j].Name
	})
	if len(snap.Others) > MaxApps {
		snap.Others = snap.Others[:MaxApps]
	}
	return snap
}

// name is a process's name for people: its executable's file name, else the kernel's short name.
func (r *reader) name(p pty.Proc) string {
	if exe := r.exec(p).exe; exe != "" {
		return filepath.Base(exe)
	}
	return p.Comm
}

// appName groups a process under its app: the outermost .app bundle in its path
// (/Applications/OrbStack.app/.../OrbStack Helper is OrbStack), else its executable's name.
func appName(exe, comm string) string {
	if i := strings.Index(exe, ".app/"); i >= 0 {
		return filepath.Base(exe[:i])
	}
	if exe != "" {
		return filepath.Base(exe)
	}
	if comm != "" {
		return comm
	}
	return "unknown"
}

func sortProcs(ps []Proc) {
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Footprint > ps[j].Footprint })
}
