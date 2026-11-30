package actions

import (
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/pty"
	"github.com/GabiHert/hadron/internal/sessions"
)

func (h *harness) cardNow(id string) domain.Card {
	h.t.Helper()
	c, err := h.reg.Deps().Store.Cards.Get(id)
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *harness) events(w domain.Workspace, c domain.Card) string {
	h.t.Helper()
	msgs, err := h.reg.Deps().Store.Messages.List(w.ID, "card:"+c.ID, "")
	if err != nil {
		h.t.Fatal(err)
	}
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Text + "\n")
	}
	return b.String()
}

func TestTheUserAndThePlannerSetACardsPriorityAndTheCardSaysWho(t *testing.T) {
	h := newHarness(t)
	w := h.workspace("Acme")
	var c domain.Card
	h.do("card_create", m{"workspace_id": w.ID, "nick": "billing-fix", "start": false}, &c)
	if c.Priority != domain.PriorityNormal {
		t.Fatalf("a new card's priority = %q, want normal", c.Priority)
	}
	var up CardUpdateOut
	h.do("card_update", m{"card_id": c.ID, "priority": "High"}, &up)
	if up.Priority != domain.PriorityHigh {
		t.Fatalf("priority = %q, want high", up.Priority)
	}
	planner := Actor{Kind: KindPlanner, WorkspaceID: w.ID}
	var set CardFieldSetOut
	if err := h.as(planner, "card_field_set", m{"card": c.ID, "path": "card.priority", "value": "low"}, &set); err != nil {
		t.Fatal(err)
	}
	if set.Card.Priority != domain.PriorityLow || set.Old != domain.PriorityHigh {
		t.Fatalf("card_field_set = %+v", set)
	}
	ev := h.events(w, c)
	if !strings.Contains(ev, "Priority changed from normal to high by you") || !strings.Contains(ev, "from high to low by the planner") || !strings.Contains(ev, "10 idle minutes") {
		t.Fatalf("the card's chat does not say who changed the priority:\n%s", ev)
	}
	// Filters read it.
	var ids FilterEvalOut
	h.do("filter_eval", m{"workspace_id": w.ID, "expr": "card.priority == 'low'"}, &ids)
	if len(ids.CardIDs) != 1 || ids.CardIDs[0] != c.ID {
		t.Fatalf("filter on card.priority = %v", ids.CardIDs)
	}
	if err := h.as(You, "card_update", m{"card_id": c.ID, "priority": "urgent"}, nil); err == nil || !strings.Contains(err.Error(), "high, normal or low") {
		t.Fatalf("an unknown priority = %v, want refused", err)
	}
	var created domain.Card
	h.do("card_create", m{"workspace_id": w.ID, "nick": "invoice-sync", "start": false, "priority": "low"}, &created)
	if created.Priority != domain.PriorityLow {
		t.Fatalf("card_create priority = %q, want low", created.Priority)
	}
}

func TestACardSessionCannotChangeAnyPriority(t *testing.T) {
	h := newHarness(t)
	w := h.workspace("Acme")
	var c domain.Card
	h.do("card_create", m{"workspace_id": w.ID, "nick": "billing-fix", "start": false}, &c)
	self := Actor{Kind: KindSession, Name: c.Nick, WorkspaceID: w.ID, CardID: c.ID}
	if err := h.as(self, "card_field_set", m{"path": "card.priority", "value": "high"}, nil); err == nil {
		t.Fatal("a session raised its own priority with card_field_set")
	}
	if err := h.as(self, "card_update", m{"card_id": c.ID, "priority": "high"}, nil); err == nil || !strings.Contains(err.Error(), "priority") {
		t.Fatalf("card_update by a session = %v, want refused", err)
	}
	if err := h.as(self, "card_create", m{"workspace_id": w.ID, "nick": "other", "start": false, "priority": "high"}, nil); err == nil {
		t.Fatal("a session created a high-priority card")
	}
	if got := h.cardNow(c.ID).Priority; got != domain.PriorityNormal {
		t.Fatalf("priority = %q, want normal", got)
	}
}

func TestAHighCardNeverSleepsOnItsOwnAndALowOneDoes(t *testing.T) {
	h := sleepHarness(t, idleChildren, nil)
	w := h.workspace("Acme")
	high := h.startedCard(w, "high-card")
	low := h.startedCard(w, "low-card")
	h.do("card_update", m{"card_id": high.ID, "priority": "high"}, nil)
	h.do("card_update", m{"card_id": low.ID, "priority": "low"}, nil)
	h.sleepAfter(0.002) // 120 ms
	time.Sleep(250 * time.Millisecond)
	slept := h.svc.SleepIdle()
	if len(slept) != 1 || slept[0].Card.ID != low.ID {
		t.Fatalf("slept = %+v, want only the low card", slept)
	}
	if h.status("high-card").Asleep {
		t.Fatal("a high-priority card slept on its own")
	}
	// Asked to, it still sleeps: priority only governs what Hadron does on its own.
	h.do("session_sleep", m{"card": "high-card"}, nil)
	if !h.status("high-card").Asleep {
		t.Fatal("session_sleep did not put a high card to sleep")
	}
}

func TestTheMemoryGuardSleepsLowFirstThenTheLargestAndNeverHigh(t *testing.T) {
	h := sleepHarness(t, idleChildren, func() int { return pty.PressureWarning })
	w := h.workspace("Acme")
	h.sleepAfter(0)
	small := h.startedCard(w, "small-normal")
	big := h.startedCard(w, "big-normal")
	low := h.startedCard(w, "small-low")
	high := h.startedCard(w, "big-high")
	h.do("card_update", m{"card_id": low.ID, "priority": "low"}, nil)
	h.do("card_update", m{"card_id": high.ID, "priority": "high"}, nil)
	sizes := map[string]uint64{}
	for nick, mb := range map[string]uint64{"small-normal": 200, "big-normal": 2000, "small-low": 100, "big-high": 5000} {
		c, _ := h.reg.Deps().Store.Cards.ByNick(w.ID, nick)
		sizes[h.latest(w.ID, c.ID).ID] = mb << 20
	}
	h.svc.SetFootprint(func(id string) uint64 { return sizes[id] })
	time.Sleep(300 * time.Millisecond)

	res := h.svc.GuardTick()
	var names []string
	for _, s := range res.Slept {
		names = append(names, s.Card.Nick)
	}
	if strings.Join(names, ",") != "small-low,big-normal,small-normal" {
		t.Fatalf("the guard slept %v, want the low card, then the normal ones largest first, and never the high one", names)
	}
	if h.status("big-high").Asleep {
		t.Fatal("the guard put a high-priority card to sleep")
	}
	note := sessions.GuardNotices(res)[w.ID]
	if !strings.Contains(note, "small-low (low priority, 100 MB)") || !strings.Contains(note, "big-normal (2.0 GB)") || !strings.Contains(note, "frees about 2.2 GB") {
		t.Fatalf("notice = %q", note)
	}
	// Only the high card is left, and pressure stays: the warning says it is high priority.
	res = h.svc.GuardTick()
	if !res.Warn || !strings.Contains(sessions.GuardNotices(res)[w.ID], "High priority: big-high") {
		t.Fatalf("guard = %+v, notice %q", res, sessions.GuardNotices(res)[w.ID])
	}
	_, _ = small, big
}
