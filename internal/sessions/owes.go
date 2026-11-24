package sessions

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// A session can be quiet at its prompt and still owe work: a background shell, a subagent, a
// monitor, a /loop wakeup or a scheduled prompt. All of them live inside the claude process, so a
// sleep would stop them. Claude Code 2.1.33x shows the first kinds in its footer and keeps the
// last two only in its memory and its transcript.

// footerPill is one count in Claude's footer, such as "· 1 shell ·" or "· 2 background tasks ·".
// "← 5 agents" is the agent switcher, shown with nothing running, so it is not one.
var footerPill = regexp.MustCompile(`(?:^|·)\s*(\d+ (?:background tasks?|shells?|monitors?|subagents?|background agents?|teammates?|workflows?|MCP tasks?))\s*(?:·|$)`)

// stillRunning is the end-of-turn line ("Sautéed for 14s · 1 shell still running") and the
// spinner line while a turn waits on background agents.
var stillRunning = regexp.MustCompile(`\d+ (?:background tasks?|shells?|monitors?|subagents?|agents?|teammates?|workflows?) still running|Waiting for \d+ background (?:agents?|tasks?|shells?)`)

// agentRow is a row of the agent list Claude draws under its footer: "⏺ main" is the session
// itself, any other row is a subagent.
var agentRow = regexp.MustCompile(`^\s*[◯◉●⏺]\s+(\S+)`)

// BackgroundOnScreen says what background work Claude's screen shows ("1 shell"), or "".
func BackgroundOnScreen(screen string) string {
	lines := strings.Split(plainSpaces(screen), "\n")
	// The footer is below the prompt box: from the last line that starts with the prompt mark.
	start := 0
	for i := len(lines) - 1; i >= 0; i-- {
		t := strings.TrimLeft(lines[i], " ")
		if strings.HasPrefix(t, "❯") || strings.HasPrefix(t, "│ >") || strings.HasPrefix(t, ">") {
			start = i + 1
			break
		}
	}
	var found []string
	for _, l := range lines[start:] {
		for _, m := range footerPill.FindAllStringSubmatch(l, -1) {
			found = append(found, m[1])
		}
		if m := agentRow.FindStringSubmatch(l); m != nil && m[1] != "main" {
			found = append(found, "a subagent")
		}
	}
	for _, l := range lines {
		if m := stillRunning.FindString(l); m != "" {
			found = append(found, m)
		}
	}
	if len(found) == 0 {
		return ""
	}
	return found[0]
}

// scheduleMarks prefilter the transcript lines worth decoding.
var scheduleMarks = [][]byte{[]byte(`"CronCreate"`), []byte(`"CronDelete"`), []byte(`"ScheduleWakeup"`), []byte(`"nextFireAt"`), []byte(`"scheduledFor"`)}

// recurringLife is how long Claude Code keeps a recurring scheduled prompt before it expires.
const recurringLife = 7 * 24 * time.Hour

type transcriptLine struct {
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Timestamp     time.Time       `json:"timestamp"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
}

type contentItem struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
}

type schedule struct {
	cron      map[string]cronJob // by the job id Claude gave it
	wakeAt    time.Time          // the newest /loop wakeup, zero when none or stopped
	wakeStops bool
}

type cronJob struct {
	recurring bool
	next      time.Time
	created   time.Time
}

// Owed says what a transcript has scheduled that has not fired yet ("a scheduled prompt at
// 19:56"), or "". A missing or unreadable transcript owes nothing.
func Owed(path string, now time.Time) string {
	sc := readSchedule(path)
	if sc == nil {
		return ""
	}
	if !sc.wakeStops && !sc.wakeAt.IsZero() && sc.wakeAt.After(now.Add(-time.Minute)) {
		return "a /loop wakeup at " + sc.wakeAt.Local().Format("15:04")
	}
	for _, j := range sc.cron {
		switch {
		case j.recurring && now.Sub(j.created) < recurringLife:
			return "a recurring scheduled prompt"
		case !j.recurring && j.next.After(now.Add(-time.Minute)):
			return "a scheduled prompt at " + j.next.Local().Format("15:04")
		}
	}
	return ""
}

var scheduleCache struct {
	sync.Mutex
	m map[string]cachedSchedule
}

type cachedSchedule struct {
	size int64
	mod  time.Time
	sc   *schedule
}

// readSchedule reads the scheduled prompts and wakeups out of a transcript, caching by size and
// modification time so the guard's runs do not reread a large file that has not changed.
func readSchedule(path string) *schedule {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return nil
	}
	scheduleCache.Lock()
	if c, ok := scheduleCache.m[path]; ok && c.size == fi.Size() && c.mod.Equal(fi.ModTime()) {
		scheduleCache.Unlock()
		return c.sc
	}
	scheduleCache.Unlock()
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := parseSchedule(f)
	scheduleCache.Lock()
	if scheduleCache.m == nil {
		scheduleCache.m = map[string]cachedSchedule{}
	}
	scheduleCache.m[path] = cachedSchedule{size: fi.Size(), mod: fi.ModTime(), sc: sc}
	scheduleCache.Unlock()
	return sc
}

func parseSchedule(r io.Reader) *schedule {
	sc := &schedule{cron: map[string]cronJob{}}
	uses := map[string]contentItem{} // tool_use id → the call
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && hasScheduleMark(line) {
			sc.add(line, uses)
		}
		if err != nil {
			break
		}
	}
	return sc
}

func hasScheduleMark(line []byte) bool {
	for _, m := range scheduleMarks {
		if bytes.Contains(line, m) {
			return true
		}
	}
	return false
}

func (sc *schedule) add(line []byte, uses map[string]contentItem) {
	var tl transcriptLine
	if json.Unmarshal(line, &tl) != nil {
		return
	}
	var items []contentItem
	if json.Unmarshal(tl.Message.Content, &items) != nil {
		return
	}
	for _, it := range items {
		switch it.Type {
		case "tool_use":
			uses[it.ID] = it
			if it.Name == "CronDelete" {
				var in struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(it.Input, &in) == nil {
					delete(sc.cron, in.ID)
				}
			}
			if it.Name == "ScheduleWakeup" {
				var in struct {
					Stop bool `json:"stop"`
				}
				if json.Unmarshal(it.Input, &in) == nil && in.Stop {
					sc.wakeStops, sc.wakeAt = true, time.Time{}
				}
			}
		case "tool_result":
			use, ok := uses[it.ToolUseID]
			if !ok || len(tl.ToolUseResult) == 0 {
				continue
			}
			switch use.Name {
			case "CronCreate":
				var res struct {
					ID         string `json:"id"`
					Recurring  bool   `json:"recurring"`
					NextFireAt int64  `json:"nextFireAt"`
				}
				if json.Unmarshal(tl.ToolUseResult, &res) == nil && res.ID != "" {
					sc.cron[res.ID] = cronJob{recurring: res.Recurring, next: time.UnixMilli(res.NextFireAt), created: tl.Timestamp}
				}
			case "ScheduleWakeup":
				var res struct {
					ScheduledFor int64 `json:"scheduledFor"`
				}
				if json.Unmarshal(tl.ToolUseResult, &res) == nil && res.ScheduledFor > 0 {
					sc.wakeStops, sc.wakeAt = false, time.UnixMilli(res.ScheduledFor)
				}
			}
		}
	}
}

// transcriptPath is where Claude Code keeps a session's conversation, or "" when it is not found.
func transcriptPath(configDir, cwd, claudeSessionID string) string {
	if claudeSessionID == "" {
		return ""
	}
	name := claudeSessionID + ".jsonl"
	p := filepath.Join(configDir, "projects", EncodeProjectDir(cwd), name)
	if _, err := os.Stat(p); err == nil {
		return p
	}
	if m, _ := filepath.Glob(filepath.Join(configDir, "projects", "*", name)); len(m) > 0 {
		return m[0]
	}
	return ""
}

// owesWork says why a session that looks idle still has work in its claude process, or "".
func (s *Service) owesWork(cwd, claudeSessionID, screen string, pid int) string {
	if bg := BackgroundOnScreen(screen); bg != "" {
		return fmt.Sprintf("it still runs background work (%s), which sleeping would stop", bg)
	}
	if n := s.claudeShells(pid); n > 0 {
		return fmt.Sprintf("it still runs background work (%d shell), which sleeping would stop", n)
	}
	if what := Owed(transcriptPath(s.claudeConfigDir(), cwd, claudeSessionID), time.Now()); what != "" {
		return fmt.Sprintf("it has %s, which sleeping would cancel", what)
	}
	return ""
}
