package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/pty"
	"github.com/GabiHert/hadron/internal/store"
)

// A card's session can sleep: Hadron stops its claude process to give its memory back, keeps the
// conversation id, and marks the card asleep. The next message to it (session_send, an answer to
// a question, keys typed in its terminal) wakes it first: the conversation is resumed with
// --resume, and the message goes in once Claude's prompt shows. The planner never sleeps.

// Settings keys.
const (
	// SettingSleepAfter is how many idle minutes put a card's session to sleep; 0 is never.
	SettingSleepAfter = "sessions.sleep_after_minutes"
	// SettingMemoryGuard says whether the memory guard sleeps idle sessions when macOS reports
	// memory pressure. On unless false.
	SettingMemoryGuard = "sessions.memory_guard"
)

// DefaultSleepAfterMinutes is the idle time before a session sleeps when the setting is not set.
const DefaultSleepAfterMinutes = 30

// Why a session went to sleep.
const (
	SleepIdle   = "idle"
	SleepMemory = "memory"
	SleepAsked  = "asked"
)

// GuardMinIdle is how long a session must have been quiet before the memory guard may put it to
// sleep. Two minutes slept sessions the user had just been reading or was about to answer.
const GuardMinIdle = 30 * time.Minute

// LowIdle is how long a low-priority card's session must be quiet before it sleeps, both on its own
// (when the sleep_after setting is longer) and under memory pressure.
const LowIdle = 10 * time.Minute

// priorityOf is a card's priority, normal when it was never set.
func priorityOf(c domain.Card) string {
	if c.Priority == "" {
		return domain.PriorityNormal
	}
	return c.Priority
}

// idleAfter is how long a card's session must be quiet before the idle timer puts it to sleep:
// never for a high card, at most LowIdle for a low one, the setting for the rest.
func idleAfter(c domain.Card, after time.Duration) time.Duration {
	switch priorityOf(c) {
	case domain.PriorityHigh:
		return 0
	case domain.PriorityLow:
		return min(after, LowIdle)
	}
	return after
}

// footprint is the memory a session's process tree uses, in bytes, or 0 when it is not known.
func (s *Service) footprint(row domain.Session) uint64 {
	f := s.footprintFn.Load()
	if f == nil {
		return 0
	}
	return (*f)(row.ID)
}

// SetFootprint sets how the guard reads the memory of a session's process tree, in bytes: the
// app's memory sampler. Tests set a fake one.
func (s *Service) SetFootprint(f func(sessionID string) uint64) { s.footprintFn.Store(&f) }

// DefaultInputQuiet is how long since the last input (keystrokes in the Terminal tab, a message
// sent to it) before a session may sleep on its own.
const DefaultInputQuiet = 15 * time.Minute

// DefaultGuardSettle is how long the guard waits after a sleep for the pressure to ease before it
// sleeps the next session.
const DefaultGuardSettle = 5 * time.Second

// childSample and childBusyCPU tune the check for work under a session: the processes below it
// are sampled for childSample, and childBusyCPU of CPU in that time means they are working.
const (
	childSample  = time.Second
	childBusyCPU = 50 * time.Millisecond
)

// SleepAfter reads the setting: how long a session must be idle before it sleeps; 0 is never.
func SleepAfter(st *store.Store) time.Duration {
	n := float64(DefaultSleepAfterMinutes)
	if raw, err := st.Settings.Get(SettingSleepAfter); err == nil {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			switch x := v.(type) {
			case float64:
				n = x
			case string:
				if strings.EqualFold(strings.TrimSpace(x), "never") {
					n = 0
				}
			case nil:
			}
		}
	}
	if n <= 0 {
		return 0
	}
	return time.Duration(n * float64(time.Minute))
}

// MemoryGuardOn reads the setting.
func MemoryGuardOn(st *store.Store) bool {
	if raw, err := st.Settings.Get(SettingMemoryGuard); err == nil {
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			return b
		}
	}
	return true
}

// ErrNotAsleep says a session that was to be woken is not asleep.
var ErrNotAsleep = errors.New("the session is not asleep")

// Sleeper is a card session that is running, with what keeps it awake.
type Sleeper struct {
	Session domain.Session
	Card    domain.Card
	// Idle is how long it has been quiet (no output, no input).
	Idle time.Duration
	// Blocker says why it cannot sleep now; empty when it can.
	Blocker string
	// Footprint is the memory its process tree uses, in bytes; 0 when not known.
	Footprint uint64
}

// childBusy reports whether processes under pid are working.
func (s *Service) childBusy(pid int) bool {
	if s.cfg.ChildBusy != nil {
		return s.cfg.ChildBusy(pid)
	}
	return pty.ChildrenBusy(pid, childSample, childBusyCPU)
}

// pressure is the system's memory pressure level.
func (s *Service) pressure() int {
	if s.cfg.Pressure != nil {
		return s.cfg.Pressure()
	}
	return pty.MemoryPressure()
}

// SetPressureForTest swaps the memory pressure reading. Tests use it.
func (s *Service) SetPressureForTest(f func() int) { s.cfg.Pressure = f }

// SetGuardCalmForTest swaps how long the pressure must stay low before the guard may warn again.
func (s *Service) SetGuardCalmForTest(d time.Duration) { s.cfg.GuardCalm = d }

// SetInputQuietForTest swaps how long since its last input a session must be before it sleeps.
func (s *Service) SetInputQuietForTest(d time.Duration) { s.cfg.InputQuiet = d }

// SetShownForTest swaps the reading of the card open in the card panel.
func (s *Service) SetShownForTest(f func() (string, string)) { s.cfg.Shown = f }

// SetClaudeShellsForTest swaps the count of Bash tool shells under a session.
func (s *Service) SetClaudeShellsForTest(f func(pid int) int) { s.cfg.ClaudeShells = f }

// SetClaudeConfigDirForTest swaps where Claude Code's transcripts are read from.
func (s *Service) SetClaudeConfigDirForTest(dir string) { s.cfg.ClaudeConfigDir = dir }

func (s *Service) claudeShells(pid int) int {
	if s.cfg.ClaudeShells != nil {
		return s.cfg.ClaudeShells(pid)
	}
	return pty.ClaudeShells(pid)
}

func (s *Service) claudeConfigDir() string {
	if s.cfg.ClaudeConfigDir != "" {
		return s.cfg.ClaudeConfigDir
	}
	return ClaudeConfigDir()
}

func (s *Service) inputQuiet() time.Duration {
	if s.cfg.InputQuiet > 0 {
		return s.cfg.InputQuiet
	}
	return DefaultInputQuiet
}

// shown reports whether the card is the one open in the app's card panel.
func (s *Service) shown(workspaceID, cardID string) bool {
	if s.cfg.Shown == nil || cardID == "" {
		return false
	}
	ws, id := s.cfg.Shown()
	return id == cardID && (ws == "" || ws == workspaceID)
}

// SetGuardMinIdleForTest swaps how long a session must be quiet before the guard may sleep it.
func (s *Service) SetGuardMinIdleForTest(d time.Duration) { s.cfg.GuardMinIdle = d }

// Pressure is the system's memory pressure level (pty.PressureNormal, Warning or Critical).
func (s *Service) Pressure() int { return s.pressure() }

// Sleepers lists the running card sessions with how long each has been idle and, when it cannot
// sleep, why. With children it also samples the processes under each one (a second each), which
// is the slow check; without it a session whose children are working may show no blocker.
func (s *Service) Sleepers(children bool) []Sleeper {
	var out []Sleeper
	for _, row := range s.LiveSessions() {
		if row.CardID == "" || row.Kind != "card" || !s.isLatest(row, row.CardID) {
			continue
		}
		ps, ok := s.pty.Get(row.ID)
		if !ok {
			continue
		}
		card, err := s.cfg.Store.Cards.Get(row.CardID)
		if err != nil {
			continue
		}
		out = append(out, Sleeper{Session: row, Card: card, Idle: ps.IdleFor(), Blocker: s.blocker(row, ps, true), Footprint: s.footprint(row)})
	}
	if children {
		for i := range out {
			if out[i].Blocker == "" {
				out[i].Blocker = s.childBlocker(out[i].Session)
			}
		}
	}
	return out
}

// blocker says why a card's running session must stay awake, or "" when it may sleep. auto is set
// for the sleeps Hadron starts on its own (the memory guard, the idle timer): those also leave
// alone the card open in the card panel and a session typed into in the last minutes. It does not
// sample the CPU of the processes under it (childBlocker does).
func (s *Service) blocker(row domain.Session, ps *pty.Session, auto bool) string {
	select {
	case <-ps.Done():
		return "it is not running"
	default:
	}
	if row.CardID == "" {
		return "the planner never sleeps"
	}
	if !isClaude(row.Command) || row.ClaudeSessionID == "" {
		return "it does not run claude, so it could not be resumed"
	}
	switch ps.Liveness() {
	case pty.Working:
		return "it is working"
	case pty.Waiting:
		return "it has a question waiting for an answer"
	}
	if open, err := s.cfg.Store.Questions.List(row.WorkspaceID, row.CardID, "open"); err == nil && len(open) > 0 {
		return "it has a question waiting for an answer"
	}
	if auto {
		if s.shown(row.WorkspaceID, row.CardID) {
			return "it is open in the card panel"
		}
		if in := ps.InputIdleFor(); in >= 0 && in < s.inputQuiet() {
			return fmt.Sprintf("it was typed into %s ago", humanAgo(in))
		}
	}
	screen := ps.Screen(0, false)
	if !ScreenShowsInput(screen) {
		return "it is not at Claude's prompt (a dialog or menu may be open)"
	}
	return s.owesWork(row.Cwd, row.ClaudeSessionID, screen, ps.PID())
}

// inputIdle is how long since the session's last input, for the log.
func inputIdle(ps *pty.Session) string {
	if in := ps.InputIdleFor(); in >= 0 {
		return in.Round(time.Second).String()
	}
	return "never"
}

// humanAgo is a short duration for a blocker: "40 seconds", "3 minutes".
func humanAgo(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	}
	return humanMinutes(d)
}

// childBlocker samples the processes under a session.
func (s *Service) childBlocker(row domain.Session) string {
	ps, ok := s.pty.Get(row.ID)
	if !ok {
		return "it is not running"
	}
	if s.childBusy(ps.PID()) {
		return "a process it started (a test, a build) is still working"
	}
	return ""
}

// SleepCard puts a card's running session to sleep now, whatever its idle time, unless something
// keeps it awake (it is working, has a question open, shows a dialog, or a process under it is
// working). The planner never sleeps.
func (s *Service) SleepCard(st *store.Store, workspaceID, cardID string) error {
	return s.SleepCardBy(st, workspaceID, cardID, "")
}

// SleepCardBy is SleepCard with who asked, for the log.
func (s *Service) SleepCardBy(st *store.Store, workspaceID, cardID, by string) error {
	if cardID == "" {
		return errors.New("the planner never sleeps")
	}
	t, err := s.Find(st, workspaceID, cardID)
	if err != nil {
		return err
	}
	if t.Asleep {
		return nil
	}
	if t.Live == nil {
		return errors.New("its session is not running")
	}
	if why := s.blocker(t.Row, t.Live, false); why != "" {
		return fmt.Errorf("it cannot sleep now: %s", why)
	}
	if why := s.childBlocker(t.Row); why != "" {
		return fmt.Errorf("it cannot sleep now: %s", why)
	}
	s.sleep(t.Row, t.Live, SleepAsked, 0, trigger{name: "session_sleep", by: by})
	return nil
}

// trigger is what started a sleep, for the log.
type trigger struct {
	name     string // memory guard, idle timer, session_sleep
	by       string // who called session_sleep
	pressure int
	after    time.Duration // the idle timer's setting, or the guard's minimum idle
	priority string        // the card's priority, for the sleeps Hadron starts on its own
}

// sleep stops a session as asleep and waits until its row says so. Every sleep is logged, with or
// without debug logging, with what triggered it and what the session was doing.
func (s *Service) sleep(row domain.Session, ps *pty.Session, why string, idle time.Duration, tr trigger) {
	s.mu.Lock()
	s.asleep[row.ID] = sleepNote{why: why, idle: idle}
	s.mu.Unlock()
	nick, column := "", ""
	if c, err := s.cfg.Store.Cards.Get(row.CardID); err == nil {
		nick = c.Nick
		if col, err := s.cfg.Store.Columns.Get(c.ColumnID); err == nil {
			column = col.Role
		}
	}
	kv := []any{"session", row.ID, "workspace", row.WorkspaceID, "card", row.CardID, "nick", nick, "column", column,
		"reason", why, "trigger", tr.name, "liveness", ps.Liveness(),
		"idle", ps.IdleFor().Round(time.Second).String(), "input_idle", inputIdle(ps),
		"shown", s.shown(row.WorkspaceID, row.CardID)}
	if tr.by != "" {
		kv = append(kv, "by", tr.by)
	}
	if tr.pressure != 0 {
		kv = append(kv, "pressure", pty.PressureName(tr.pressure))
	}
	if tr.after > 0 {
		kv = append(kv, "after", tr.after.String())
	}
	if tr.priority != "" {
		kv = append(kv, "priority", tr.priority)
	}
	if fp := s.footprint(row); fp > 0 {
		kv = append(kv, "footprint_mb", fp>>20)
	}
	s.cfg.Log.Event("session sleeps", kv...)
	ps.Stop()
	select {
	case <-ps.Done():
	case <-time.After(15 * time.Second):
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cur, err := s.cfg.Store.Sessions.Get(row.ID); err == nil && cur.Asleep {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Its scrollback and terminal model are dropped too: the card shows that it sleeps, and a wake
	// starts a new session that redraws the conversation.
	s.pty.Forget(row.ID)
}

type sleepNote struct {
	why  string
	idle time.Duration
}

// sleepEvent is the line kept on a card that went to sleep.
func sleepEvent(n sleepNote) string {
	wake := " A message wakes it: it resumes its conversation first."
	switch n.why {
	case SleepIdle:
		return fmt.Sprintf("Asleep after %s idle, to save memory.%s", humanMinutes(n.idle), wake)
	case SleepMemory:
		return "Asleep: the Mac was short of memory and this session was idle the longest." + wake
	}
	return "Asleep, as asked." + wake
}

// HumanBytes is a memory size for people: "410 MB", "2.3 GB".
func HumanBytes(b uint64) string {
	const mb, gb = 1 << 20, 1 << 30
	if b >= gb {
		return fmt.Sprintf("%.1f GB", float64(b)/gb)
	}
	return fmt.Sprintf("%d MB", (b+mb/2)/mb)
}

func humanMinutes(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	if m == 1 {
		return "1 minute"
	}
	if m >= 120 && m%60 == 0 {
		return fmt.Sprintf("%d hours", m/60)
	}
	return fmt.Sprintf("%d minutes", m)
}

// markAsleep finishes a sleep once the process is gone: the row and the card say asleep, and the
// card's chat says why and how it wakes. It reports false when the session was not put to sleep.
func (s *Service) markAsleep(row domain.Session, cardID string) bool {
	s.mu.Lock()
	n, ok := s.asleep[row.ID]
	delete(s.asleep, row.ID)
	s.mu.Unlock()
	if !ok || s.closing.Load() {
		return false
	}
	st := s.cfg.Store
	_ = st.Sessions.SetRestore(row.ID, false)
	if cur, err := st.Sessions.Get(row.ID); err == nil {
		now := time.Now().UTC()
		cur.Status, cur.EndedAt = "exited", &now
		_ = st.Sessions.Update(&cur)
	}
	_ = st.Sessions.SetAsleep(row.ID, true)
	if cardID != "" && s.isLatest(row, cardID) {
		_ = st.Cards.SetLiveness(cardID, domain.LivenessAsleep)
		ev := domain.Message{WorkspaceID: row.WorkspaceID, Channel: "card:" + cardID, Author: "system", Kind: "event", Text: sleepEvent(n), Delivered: true}
		_ = st.Messages.Create(&ev)
	}
	s.changed(row.WorkspaceID, "cards", "sessions", "messages")
	return true
}

// SleepIdle puts to sleep every card session that has been idle for the sleep_after setting and
// that nothing keeps awake. It returns the sessions it put to sleep. One run at a time.
func (s *Service) SleepIdle() []Sleeper {
	after := SleepAfter(s.cfg.Store)
	if after <= 0 || !s.sweeping.CompareAndSwap(false, true) {
		return nil
	}
	defer s.sweeping.Store(false)
	var slept []Sleeper
	for _, c := range s.Sleepers(false) {
		wait := idleAfter(c.Card, after)
		if wait <= 0 || c.Blocker != "" || c.Idle < wait {
			continue // a high card never sleeps on its own
		}
		if why := s.childBlocker(c.Session); why != "" {
			continue
		}
		ps, ok := s.pty.Get(c.Session.ID)
		if !ok || s.blocker(c.Session, ps, true) != "" || ps.IdleFor() < wait {
			continue // it woke up while the children were sampled
		}
		s.sleep(c.Session, ps, SleepIdle, ps.IdleFor(), trigger{name: "idle timer", after: wait, priority: priorityOf(c.Card)})
		slept = append(slept, c)
	}
	return slept
}

// GuardResult is what one run of the memory guard did.
type GuardResult struct {
	// Level is the pressure it found (pty.PressureNormal, Warning or Critical; 0 unknown).
	Level int
	// Slept are the sessions it put to sleep, longest idle first.
	Slept []Sleeper
	// Awake are the sessions held awake by their work (each with its Blocker), set when it slept
	// none and none was merely active a moment ago: the caller warns.
	Awake []Sleeper
	// Warn is set the first time in a stretch of pressure that it could sleep nothing.
	Warn bool
}

// GuardTick runs the memory guard once: under warning pressure it puts the longest-idle sessions to
// sleep, one at a time, until the pressure eases or none is left. It never stops a session that is
// working. It does nothing while the setting is off or the pressure is normal.
func (s *Service) GuardTick() GuardResult {
	if !MemoryGuardOn(s.cfg.Store) {
		return GuardResult{}
	}
	level := s.pressure()
	res := GuardResult{Level: level}
	if level < pty.PressureWarning {
		s.calm(level)
		return res
	}
	s.guardCalmSince.Store(0)
	if !s.sweeping.CompareAndSwap(false, true) {
		return res
	}
	defer s.sweeping.Store(false)
	all := s.Sleepers(false)
	SortForGuard(all, func(c domain.Card) bool {
		col, err := s.cfg.Store.Columns.Get(c.ColumnID)
		return err == nil && (col.Role == domain.RoleDone || col.Role == domain.RoleBacklog)
	})
	settle := s.cfg.GuardSettle
	if settle <= 0 {
		settle = DefaultGuardSettle
	}
	// What keeps the others awake: a real blocker (working, a question, a busy child), or only
	// that they were active a moment ago. The latter may sleep at the next run, so no warning yet.
	var blocked []Sleeper
	recent := 0
	for _, c := range all {
		if c.Blocker != "" {
			blocked = append(blocked, c)
			continue
		}
		if priorityOf(c.Card) == domain.PriorityHigh {
			c.Blocker = BlockerHigh
			blocked = append(blocked, c)
			continue
		}
		minIdle := s.guardMinIdleFor(c.Card)
		if c.Idle < minIdle {
			recent++
			continue
		}
		if why := s.childBlocker(c.Session); why != "" {
			c.Blocker = why
			blocked = append(blocked, c)
			continue
		}
		ps, ok := s.pty.Get(c.Session.ID)
		if !ok {
			continue
		}
		// The children took a second to sample: look again right before stopping it.
		if why := s.blocker(c.Session, ps, true); why != "" {
			c.Blocker = why
			blocked = append(blocked, c)
			continue
		}
		if ps.IdleFor() < minIdle {
			recent++
			continue
		}
		s.sleep(c.Session, ps, SleepMemory, ps.IdleFor(), trigger{name: "memory guard", pressure: level, after: minIdle, priority: priorityOf(c.Card)})
		res.Slept = append(res.Slept, c)
		time.Sleep(settle)
		if res.Level = s.pressure(); res.Level < pty.PressureWarning {
			break
		}
	}
	if len(res.Slept) > 0 {
		return res
	}
	// Warn only when every session is held awake by its work, once per stretch of pressure.
	if recent > 0 || len(blocked) == 0 {
		return res
	}
	res.Awake = blocked
	if !s.guardWarned.Swap(true) {
		res.Warn = true
	}
	return res
}

// DefaultGuardCalm is how long the pressure must stay below warning before a new stretch of pressure
// may warn again. macOS's reading flickers between normal and warning for minutes on a full Mac,
// and resetting on every normal reading repeated the warning every few minutes.
const DefaultGuardCalm = 10 * time.Minute

// calm notes a reading below warning, and ends the stretch of pressure once the pressure has stayed
// low for the calm period. An unknown reading (0) changes nothing.
func (s *Service) calm(level int) {
	if level <= 0 {
		return
	}
	now := time.Now().UnixNano()
	s.guardCalmSince.CompareAndSwap(0, now)
	wait := s.cfg.GuardCalm
	if wait <= 0 {
		wait = DefaultGuardCalm
	}
	if since := s.guardCalmSince.Load(); since != 0 && time.Duration(now-since) >= wait {
		s.guardWarned.Store(false)
	}
}

func (s *Service) guardMinIdle() time.Duration {
	if s.cfg.GuardMinIdle > 0 {
		return s.cfg.GuardMinIdle
	}
	return GuardMinIdle
}

// guardMinIdleFor is the guard's minimum quiet time for a card: shorter for a low one.
func (s *Service) guardMinIdleFor(c domain.Card) time.Duration {
	if priorityOf(c) == domain.PriorityLow {
		return min(s.guardMinIdle(), LowIdle)
	}
	return s.guardMinIdle()
}

// BlockerHigh is why the memory guard leaves a high-priority card awake.
const BlockerHigh = "it has high priority, so Hadron never puts it to sleep on its own"

// priorityRank orders priorities for the guard: low sleeps first.
func priorityRank(c domain.Card) int {
	switch priorityOf(c) {
	case domain.PriorityLow:
		return 0
	case domain.PriorityHigh:
		return 2
	}
	return 1
}

// SortForGuard orders sessions the way the memory guard tries them: low priority first, then
// normal (high ones never sleep on their own); within a priority, cards in Done or Backlog
// (parked) first; then the largest memory first, so fewer sessions need to sleep; then the
// longest idle.
func SortForGuard(all []Sleeper, parked func(domain.Card) bool) {
	park := make(map[string]bool, len(all))
	for _, c := range all {
		park[c.Card.ID] = parked != nil && parked(c.Card)
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if ra, rb := priorityRank(a.Card), priorityRank(b.Card); ra != rb {
			return ra < rb
		}
		if pa, pb := park[a.Card.ID], park[b.Card.ID]; pa != pb {
			return pa
		}
		if a.Footprint != b.Footprint {
			return a.Footprint > b.Footprint
		}
		return a.Idle > b.Idle
	})
}

// GuardNotices are the chat lines a guard run leaves, one per workspace: the planner's channel gets
// it, and the planner is told.
func GuardNotices(res GuardResult) map[string]string {
	out := map[string]string{}
	level := pty.PressureName(res.Level)
	if len(res.Slept) > 0 {
		by := map[string][]string{}
		freed := map[string]uint64{}
		for _, c := range res.Slept {
			name := c.Card.Nick
			var notes []string
			if p := priorityOf(c.Card); p != domain.PriorityNormal {
				notes = append(notes, p+" priority")
			}
			if c.Footprint > 0 {
				notes = append(notes, HumanBytes(c.Footprint))
				freed[c.Session.WorkspaceID] += c.Footprint
			}
			if len(notes) > 0 {
				name += " (" + strings.Join(notes, ", ") + ")"
			}
			by[c.Session.WorkspaceID] = append(by[c.Session.WorkspaceID], name)
		}
		for ws, names := range by {
			line := fmt.Sprintf("The Mac is short of memory, so Hadron put these idle sessions to sleep, low priority first: %s.", strings.Join(names, ", "))
			if f := freed[ws]; f > 0 {
				line += fmt.Sprintf(" That frees about %s.", HumanBytes(f))
			}
			out[ws] = line + " A message to one wakes it."
		}
		return out
	}
	if !res.Warn {
		return out
	}
	// Each session is listed under what keeps it awake, in the order the reasons first appear.
	type group struct {
		why   string
		names []string
	}
	by := map[string][]*group{}
	for _, c := range res.Awake {
		why := awakeReason(c.Blocker)
		var g *group
		for _, x := range by[c.Session.WorkspaceID] {
			if x.why == why {
				g = x
			}
		}
		if g == nil {
			g = &group{why: why}
			by[c.Session.WorkspaceID] = append(by[c.Session.WorkspaceID], g)
		}
		g.names = append(g.names, c.Card.Nick)
	}
	for ws, groups := range by {
		parts := make([]string, len(groups))
		for i, g := range groups {
			parts[i] = g.why + ": " + strings.Join(g.names, ", ")
		}
		out[ws] = fmt.Sprintf("The Mac is short of memory (pressure: %s), and Hadron could put no session to sleep. %s. Stopping one you do not need frees its memory.", level, strings.Join(parts, "; "))
	}
	return out
}

// awakeReason turns a blocker ("it is working") into the start of a notice line ("Working").
func awakeReason(blocker string) string {
	switch {
	case blocker == "":
		return "Kept awake"
	case blocker == BlockerHigh:
		return "High priority"
	case strings.HasPrefix(blocker, "it is working"):
		return "Working"
	case strings.Contains(blocker, "question"):
		return "Waiting for an answer"
	case strings.Contains(blocker, "process it started"):
		return "Running a test or build"
	case strings.Contains(blocker, "not at Claude's prompt"):
		return "Not at Claude's prompt (a dialog or menu may be open)"
	case strings.Contains(blocker, "open in the card panel"):
		return "Open in the card panel"
	case strings.Contains(blocker, "typed into"):
		return "Typed into in the last minutes"
	case strings.Contains(blocker, "background work"):
		return "Running background work (a shell or an agent)"
	case strings.Contains(blocker, "sleeping would cancel"):
		return "Has a scheduled prompt or /loop wakeup"
	case strings.Contains(blocker, "does not run claude"):
		return "Not resumable (it does not run claude)"
	}
	b := strings.TrimPrefix(blocker, "it ")
	return strings.ToUpper(b[:1]) + b[1:]
}

// Wake brings a card's sleeping session back: it resumes the same Claude conversation and returns
// once Claude's prompt shows, so text sent next is not lost. Two wakes of one card at once share
// the same start. A session that is already running is returned as it is.
func (s *Service) Wake(ctx context.Context, workspaceID, cardID string) (Target, error) {
	s.mu.Lock()
	if op, ok := s.waking[cardID]; ok {
		s.mu.Unlock()
		select {
		case <-op.done:
			return op.t, op.err
		case <-ctx.Done():
			return Target{}, ctx.Err()
		}
	}
	op := &wakeOp{done: make(chan struct{})}
	s.waking[cardID] = op
	s.mu.Unlock()
	op.t, op.err = s.wake(ctx, workspaceID, cardID)
	s.mu.Lock()
	delete(s.waking, cardID)
	s.mu.Unlock()
	close(op.done)
	return op.t, op.err
}

type wakeOp struct {
	done chan struct{}
	t    Target
	err  error
}

func (s *Service) wake(ctx context.Context, workspaceID, cardID string) (Target, error) {
	st := s.cfg.Store
	t, err := s.Find(st, workspaceID, cardID)
	if err != nil {
		return t, err
	}
	if t.Live != nil {
		return t, nil
	}
	if !t.Asleep {
		return t, ErrNotAsleep
	}
	ws, err := st.Workspaces.Get(workspaceID)
	if err != nil {
		return t, err
	}
	card, err := st.Cards.Get(cardID)
	if err != nil {
		return t, err
	}
	var launch func()
	if err := st.Tx(func(tx *store.Store) error {
		var perr error
		_, launch, perr = s.Prepare(tx, Request{Workspace: ws, Card: &card, Restore: true})
		return perr
	}); err != nil {
		return t, fmt.Errorf("could not wake %q: %w", card.Nick, err)
	}
	launch()
	t, err = s.Find(st, workspaceID, cardID)
	if err != nil {
		return t, err
	}
	if t.Live == nil {
		why := t.Err
		if why == "" {
			why = "the session ended as it started"
		}
		return t, fmt.Errorf("could not wake %q: %s", card.Nick, why)
	}
	s.cfg.Log.Info("session woke", "session", t.Row.ID, "card", cardID, "claude_session", t.Row.ClaudeSessionID)
	ev := domain.Message{WorkspaceID: workspaceID, Channel: "card:" + cardID, Author: "system", Kind: "event", Text: "Woke up for a message: resumed its conversation.", Delivered: true}
	_ = st.Messages.Create(&ev)
	s.changed(workspaceID, "cards", "sessions", "messages")
	if err := s.waitPrompt(ctx, t.Live); err != nil {
		return t, fmt.Errorf("woke %q, but %w", card.Nick, err)
	}
	return t, nil
}

// waitPrompt waits for Claude's input box on a session that just started, up to ReadyTimeout.
func (s *Service) waitPrompt(ctx context.Context, ps *pty.Session) error {
	deadline := time.Now().Add(s.cfg.ReadyTimeout)
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		if ScreenShowsInput(ps.Screen(0, false)) {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("%w: Claude's prompt did not show within %s of waking", ErrNotReady, s.cfg.ReadyTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ps.Done():
			return fmt.Errorf("%w: the session ended before Claude was ready", ErrNotReady)
		case <-tick.C:
		}
	}
}

// WakeAndSend wakes a card's session when it sleeps and types text into it once its prompt
// shows. It is for deliveries that cannot wait on the caller (an answer to a question): it logs a
// failure and leaves a line on the card.
func (s *Service) WakeAndSend(workspaceID, cardID, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.ReadyTimeout+time.Minute)
	defer cancel()
	t, err := s.Wake(ctx, workspaceID, cardID)
	if err == nil {
		err = t.Live.Send(text, true)
	}
	if err != nil {
		s.cfg.Log.Warn("wake and send", "card", cardID, "error", err.Error())
		ev := domain.Message{WorkspaceID: workspaceID, Channel: "card:" + cardID, Author: "system", Kind: "event", Text: "Could not wake the session to deliver a message: " + err.Error(), Delivered: true}
		_ = s.cfg.Store.Messages.Create(&ev)
		s.changed(workspaceID, "messages")
	}
}
