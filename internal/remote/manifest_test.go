package remote

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/testwait"
)

// manualClock only moves when a test calls Advance.
type manualClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []*mcWaiter
}

type mcWaiter struct {
	at time.Time
	d  time.Duration
	ch chan time.Time
}

func newManualClock() *manualClock { return &manualClock{now: time.Now()} }

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := &mcWaiter{at: c.now.Add(d), d: d, ch: make(chan time.Time, 1)}
	c.waiters = append(c.waiters, w)
	return w.ch
}

func (c *manualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	keep := c.waiters[:0]
	for _, w := range c.waiters {
		if !w.at.After(c.now) {
			w.ch <- c.now
		} else {
			keep = append(keep, w)
		}
	}
	c.waiters = keep
}

func (c *manualClock) waiting(d time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.waiters {
		if w.d == d {
			return true
		}
	}
	return false
}

func TestBuildManifestSummary(t *testing.T) {
	m := BuildManifest("1.2.3", true,
		[]string{"chat_send", "card_list", "card_create"},
		[]IntegrationCap{{Name: "Linear", Status: "enabled", UsedHere: true}, {Name: "Jira", Status: "enabled"}, {Name: "Slack", Status: "disabled", UsedHere: true}})
	want := "Hadron 1.2.3. Planner: running. Integrations on here: Linear. Action groups: card (2), chat (1). 3 actions in all."
	if m.Summary != want {
		t.Fatalf("summary = %q\nwant      %q", m.Summary, want)
	}
	if m.Capabilities.HadronVersion != "1.2.3" || !m.Capabilities.PlannerRunning || len(m.Capabilities.Actions) != 3 {
		t.Fatalf("capabilities = %+v", m.Capabilities)
	}
	if m.Version != m.GeneratedAt.UnixMilli() || m.Version == 0 {
		t.Fatalf("version %d is not generated_at in ms (%v)", m.Version, m.GeneratedAt)
	}
	none := BuildManifest("1.0.0", false, nil, nil)
	if !strings.Contains(none.Summary, "Planner: stopped. Integrations on here: none.") || !strings.HasSuffix(none.Summary, "0 actions in all.") {
		t.Fatalf("empty summary = %q", none.Summary)
	}
	var many []string
	for i := 0; i < 400; i++ {
		many = append(many, strings.Repeat("g", 6)+string(rune('a'+i%26))+string(rune('a'+i/26%26))+"_x")
	}
	if got := BuildManifest("1", false, many, nil).Summary; len(got) > 1500 {
		t.Fatalf("summary is %d characters", len(got))
	}
	if a, b := BuildManifest("1", true, []string{"b_x", "a_y"}, nil).Hash(), BuildManifest("1", true, []string{"a_y", "b_x"}, nil).Hash(); a != b || len(a) != 64 {
		t.Fatalf("hash depends on order or is not SHA-256: %q %q", a, b)
	}
	if BuildManifest("1", true, nil, nil).Hash() == BuildManifest("1", false, nil, nil).Hash() {
		t.Fatal("the hash ignores the planner state")
	}
}

func TestManifestPublish(t *testing.T) {
	clk := newManualClock()
	var calls atomic.Int32
	var planner atomic.Bool
	r := newRig(t, clk, func(c *Config) {
		c.HeartbeatEvery = 1000 * time.Hour
		c.Manifest = func(ctx context.Context) (Manifest, error) {
			calls.Add(1)
			return BuildManifest("1.0.0", planner.Load(), []string{"card_list", "chat_send"}, nil), nil
		}
	})
	r.run()
	if n := len(r.mb.Manifests()); n != 0 {
		t.Fatalf("%d manifests before pairing", n)
	}
	r.pair(t)
	testwait.Until(t, "the first manifest", func() bool { return len(r.mb.Manifests()) == 1 })
	if calls.Load() != 1 {
		t.Fatalf("manifest built %d times", calls.Load())
	}
	st, _ := r.st.Remote.State()
	if st.ManifestHash == "" || st.ManifestPublishedAt.IsZero() {
		t.Fatalf("state after the first publish = %+v", st)
	}

	tick := func(want int32) {
		t.Helper()
		testwait.Until(t, "the manifest tick to wait", func() bool { return clk.waiting(time.Minute) })
		clk.Advance(time.Minute)
		testwait.Until(t, "the manifest to be checked", func() bool { return calls.Load() == want })
	}
	tick(2) // nothing changed at 60 s
	time.Sleep(100 * time.Millisecond)
	if n := len(r.mb.Manifests()); n != 1 {
		t.Fatalf("an unchanged manifest was published again (%d)", n)
	}

	planner.Store(true)
	tick(3) // changed at 120 s
	testwait.Until(t, "the changed manifest", func() bool { return len(r.mb.Manifests()) == 2 })
	if !strings.Contains(r.mb.Manifests()[1].Summary, "Planner: running") {
		t.Fatalf("second manifest = %+v", r.mb.Manifests()[1])
	}

	testwait.Until(t, "the manifest tick to wait", func() bool { return clk.waiting(time.Minute) })
	clk.Advance(30 * time.Minute) // unchanged for 30 minutes: published again
	testwait.Until(t, "the 30 minute republish", func() bool { return len(r.mb.Manifests()) == 3 })

	// A 409 is stored as published and not retried.
	r.mb.FailNextOn("manifest", 1, 409, "stale_manifest", 0)
	planner.Store(false)
	tick(5)
	testwait.Until(t, "the 409", func() bool { return r.mb.Failed() == 1 })
	tick(6)
	time.Sleep(100 * time.Millisecond)
	if n, f := len(r.mb.Manifests()), r.mb.Failed(); n != 3 || f != 1 {
		t.Fatalf("after a 409: %d manifests, %d failed requests", n, f)
	}
}
