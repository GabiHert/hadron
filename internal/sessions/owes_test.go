package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The bg_*.txt and cron_only.txt screens are Claude Code 2.1.331 at its prompt with work left in
// the background, captured through Hadron's screen read (paths made up).
func TestBackgroundWorkInClaudesFooterKeepsASessionAwake(t *testing.T) {
	for name, want := range map[string]string{
		"bg_shell_and_cron.txt": "2 background tasks",
		"bg_agent_shell.txt":    "1 shell",
		"bg_waiting_agent.txt":  "2 background tasks",
	} {
		s := prompt(t, name)
		if !ScreenShowsInput(s) {
			t.Fatalf("%s: not read as the prompt", name)
		}
		if got := BackgroundOnScreen(s); got != want {
			t.Fatalf("%s: background = %q, want %q", name, got, want)
		}
	}
}

func TestTheAgentSwitcherAloneIsNotBackgroundWork(t *testing.T) {
	// "← 5 agents" is drawn with nothing running; a scheduled prompt shows nothing in the footer.
	for _, name := range []string{"fresh.txt", "resumed_agents.txt", "cron_only.txt"} {
		if got := BackgroundOnScreen(prompt(t, name)); got != "" {
			t.Fatalf("%s: background = %q, want none", name, got)
		}
	}
}

func TestASubagentRowOrAStillRunningLineIsBackgroundWork(t *testing.T) {
	s := strings.Replace(prompt(t, "bg_agent_shell.txt"), "· 1 shell ·", "·", 1)
	if got := BackgroundOnScreen(s); got != "a subagent" {
		t.Fatalf("background = %q, want the subagent row", got)
	}
	s = strings.Replace(prompt(t, "bg_shell_and_cron.txt"), "· 2 background tasks ·", "·", 1)
	if got := BackgroundOnScreen(s); got != "1 shell still running" {
		t.Fatalf("background = %q, want the end-of-turn line", got)
	}
}

// transcript writes a Claude Code transcript holding the given lines, shaped like 2.1.331's.
func transcript(t *testing.T, lines ...map[string]any) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "conv.jsonl")
	var b strings.Builder
	b.WriteString(`{"type":"user","message":{"role":"user","content":"start"}}` + "\n")
	for _, l := range lines {
		j, _ := json.Marshal(l)
		b.Write(j)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func use(id, name string, input map[string]any) map[string]any {
	return map[string]any{"type": "assistant", "timestamp": time.Now().UTC().Format(time.RFC3339), "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}}}}
}

func result(id string, res map[string]any) map[string]any {
	return map[string]any{"type": "user", "timestamp": time.Now().UTC().Format(time.RFC3339), "toolUseResult": res, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": "ok"}}}}
}

func TestAScheduledPromptThatHasNotFiredIsOwed(t *testing.T) {
	now := time.Now()
	soon := now.Add(25 * time.Minute).UnixMilli()
	p := transcript(t,
		use("t1", "CronCreate", map[string]any{"cron": "56 19 24 11 *", "prompt": "say hi", "recurring": false}),
		result("t1", map[string]any{"id": "9b44206b", "humanSchedule": "56 19 24 11 *", "recurring": false, "durable": false, "nextFireAt": soon}))
	if got := Owed(p, now); !strings.HasPrefix(got, "a scheduled prompt at ") {
		t.Fatalf("owed = %q, want the scheduled prompt", got)
	}
	// Once its time has passed it fired (and Claude deleted it), so nothing is owed.
	if got := Owed(p, now.Add(time.Hour)); got != "" {
		t.Fatalf("owed after it fired = %q", got)
	}
}

func TestADeletedScheduleIsNotOwedButARecurringOneIs(t *testing.T) {
	now := time.Now()
	p := transcript(t,
		use("t1", "CronCreate", map[string]any{"cron": "*/5 * * * *", "prompt": "check", "recurring": true}),
		result("t1", map[string]any{"id": "aaaa1111", "recurring": true, "nextFireAt": now.Add(5 * time.Minute).UnixMilli()}))
	if got := Owed(p, now); got != "a recurring scheduled prompt" {
		t.Fatalf("owed = %q", got)
	}
	p = transcript(t,
		use("t1", "CronCreate", map[string]any{"cron": "*/5 * * * *", "prompt": "check", "recurring": true}),
		result("t1", map[string]any{"id": "aaaa1111", "recurring": true, "nextFireAt": now.Add(5 * time.Minute).UnixMilli()}),
		use("t2", "CronDelete", map[string]any{"id": "aaaa1111"}))
	if got := Owed(p, now); got != "" {
		t.Fatalf("a deleted schedule is owed: %q", got)
	}
}

func TestALoopWakeupIsOwedUntilTheLoopStops(t *testing.T) {
	now := time.Now()
	wake := []map[string]any{
		use("w1", "ScheduleWakeup", map[string]any{"delaySeconds": 1200, "prompt": "<<autonomous-loop-dynamic>>", "reason": "watching CI"}),
		result("w1", map[string]any{"scheduledFor": now.Add(20 * time.Minute).UnixMilli(), "clampedDelaySeconds": 1200, "wasClamped": false}),
	}
	if got := Owed(transcript(t, wake...), now); !strings.HasPrefix(got, "a /loop wakeup at ") {
		t.Fatalf("owed = %q, want the wakeup", got)
	}
	stopped := append(wake, use("w2", "ScheduleWakeup", map[string]any{"stop": true}))
	if got := Owed(transcript(t, stopped...), now); got != "" {
		t.Fatalf("a stopped loop is owed: %q", got)
	}
}

func TestAMissingTranscriptOwesNothing(t *testing.T) {
	if got := Owed(filepath.Join(t.TempDir(), "none.jsonl"), time.Now()); got != "" {
		t.Fatal(got)
	}
	if transcriptPath(t.TempDir(), "/x", "") != "" {
		t.Fatal("a session without a conversation id has no transcript")
	}
}
