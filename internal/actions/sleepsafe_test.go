package actions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/dlog"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/pty"
	"github.com/GabiHert/hadron/internal/sessions"
)

// Hadron put sessions the user was using to sleep: the memory guard took any session quiet for two
// minutes. These pin what a sleep must never stop.

func underPressure(t *testing.T) (*sessionHarness, domain.Workspace) {
	h := sleepHarness(t, idleChildren, func() int { return pty.PressureWarning })
	w := h.workspace("Acme")
	h.sleepAfter(0)
	return h, w
}

func sleptNames(res sessions.GuardResult) string {
	var names []string
	for _, s := range res.Slept {
		names = append(names, s.Card.Nick)
	}
	return strings.Join(names, ",")
}

func TestTheGuardNeverSleepsTheCardOpenInTheCardPanel(t *testing.T) {
	h, w := underPressure(t)
	c := h.startedCard(w, "billing-fix")
	h.svc.SetShownForTest(func() (string, string) { return w.ID, c.ID })
	time.Sleep(300 * time.Millisecond)
	res := h.svc.GuardTick()
	if len(res.Slept) != 0 || h.status("billing-fix").Asleep {
		t.Fatalf("the guard slept the card open in the panel: %+v", res)
	}
	if len(res.Awake) != 1 || res.Awake[0].Blocker != "it is open in the card panel" {
		t.Fatalf("awake = %+v", res.Awake)
	}
	// Closing the panel lets it sleep.
	h.svc.SetShownForTest(func() (string, string) { return w.ID, "" })
	if res := h.svc.GuardTick(); sleptNames(res) != "billing-fix" {
		t.Fatalf("guard = %+v, want billing-fix asleep once the panel shows another card", res)
	}
}

func TestTheGuardNeverSleepsASessionTypedIntoInTheLastMinutes(t *testing.T) {
	h, w := underPressure(t)
	h.startedCard(w, "billing-fix")
	h.svc.SetInputQuietForTest(time.Hour)
	h.svc.SetGuardMinIdleForTest(10 * time.Millisecond)
	// A key typed in its Terminal tab, then quiet for longer than the guard's minimum idle.
	h.do("session_keys", m{"card": "billing-fix", "keys": []string{"a"}}, nil)
	time.Sleep(300 * time.Millisecond)
	res := h.svc.GuardTick()
	if len(res.Slept) != 0 || h.status("billing-fix").Asleep {
		t.Fatalf("the guard slept a session typed into %v ago: %+v", 300*time.Millisecond, res)
	}
	if len(res.Awake) != 1 || !strings.HasPrefix(res.Awake[0].Blocker, "it was typed into ") {
		t.Fatalf("awake = %+v", res.Awake)
	}
}

func TestTheGuardNeverSleepsASessionWithABackgroundShell(t *testing.T) {
	h, w := underPressure(t)
	h.startedCard(w, "billing-fix")
	// A background shell waits without CPU: only the shell count shows it.
	h.svc.SetClaudeShellsForTest(func(int) int { return 1 })
	time.Sleep(300 * time.Millisecond)
	res := h.svc.GuardTick()
	if len(res.Slept) != 0 || len(res.Awake) != 1 || !strings.Contains(res.Awake[0].Blocker, "background work") {
		t.Fatalf("guard = %+v, want billing-fix kept awake by its shell", res)
	}
	if err := h.as(You, "session_sleep", m{"card": "billing-fix"}, nil); err == nil || !strings.Contains(err.Error(), "background work") {
		t.Fatalf("session_sleep = %v, want refused: stopping claude would kill the shell", err)
	}
}

func TestTheGuardNeverSleepsASessionThatHasAScheduledPromptOwed(t *testing.T) {
	h, w := underPressure(t)
	h.startedCard(w, "heatmap")
	row := h.latest(w.ID, h.status("heatmap").CardID)
	// Claude scheduled its own check for later (CronCreate): the job lives only in the claude process.
	dir := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", sessions.EncodeProjectDir(row.Cwd))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	use, _ := json.Marshal(m{"type": "assistant", "message": m{"content": []any{m{"type": "tool_use", "id": "t1", "name": "CronCreate", "input": m{"cron": "55 23 24 11 *", "prompt": "run the check", "recurring": false}}}}})
	res, _ := json.Marshal(m{"type": "user", "toolUseResult": m{"id": "9b44206b", "recurring": false, "durable": false, "nextFireAt": time.Now().Add(2 * time.Hour).UnixMilli()}, "message": m{"content": []any{m{"type": "tool_result", "tool_use_id": "t1", "content": "Scheduled"}}}})
	if err := os.WriteFile(filepath.Join(dir, row.ClaudeSessionID+".jsonl"), append(append(use, '\n'), append(res, '\n')...), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	g := h.svc.GuardTick()
	if len(g.Slept) != 0 || h.status("heatmap").Asleep {
		t.Fatalf("the guard slept a session with a scheduled prompt owed: %+v", g)
	}
	if len(g.Awake) != 1 || !strings.Contains(g.Awake[0].Blocker, "a scheduled prompt at") {
		t.Fatalf("awake = %+v", g.Awake)
	}
}

func TestTheGuardSleepsDoneAndBacklogCardsFirst(t *testing.T) {
	h, w := underPressure(t)
	active := h.startedCard(w, "active-old") // the longest idle, but in an active column
	time.Sleep(150 * time.Millisecond)
	done := h.startedCard(w, "done-new")
	var cols []domain.Column
	h.do("column_list", m{"workspace_id": w.ID}, &cols)
	for _, c := range cols {
		if c.Role == domain.RoleDone {
			h.do("card_move", m{"card_id": done.ID, "column_id": c.ID}, nil)
		}
	}
	time.Sleep(300 * time.Millisecond)
	// One sleep eases the pressure.
	calls := 0
	h.svc.SetPressureForTest(func() int {
		calls++
		if calls >= 2 {
			return pty.PressureNormal
		}
		return pty.PressureWarning
	})
	if res := h.svc.GuardTick(); sleptNames(res) != "done-new" {
		t.Fatalf("the guard slept %q, want the Done card before the longer-idle active one", sleptNames(res))
	}
	_ = active
}

func TestEverySleepIsLoggedWithItsTriggerWithoutDebugLogging(t *testing.T) {
	h, w := underPressure(t)
	log := dlog.New(t.TempDir())
	h.svc.SetLogForTest(log)
	h.startedCard(w, "billing-fix")
	time.Sleep(300 * time.Millisecond)
	if res := h.svc.GuardTick(); len(res.Slept) != 1 {
		t.Fatalf("guard = %+v", res)
	}
	lines := log.Tail(50, "", "session sleeps")
	if len(lines) != 1 {
		t.Fatalf("log lines = %d, want 1 sleep line written with debug logging off", len(lines))
	}
	for _, want := range []string{`"trigger":"memory guard"`, `"reason":"memory"`, `"nick":"billing-fix"`, `"pressure":"warning"`, `"input_idle":`, `"idle":`, `"shown":false`} {
		if !strings.Contains(lines[0].Raw, want) {
			t.Fatalf("sleep line %s lacks %s", lines[0].Raw, want)
		}
	}
}
