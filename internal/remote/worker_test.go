package remote

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote/remotetest"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/GabiHert/hadron/internal/testwait"
)

// fastClock fast-forwards: After records the duration, advances a virtual offset and fires almost
// at once, so a backoff of a minute costs a few milliseconds. A wait of an hour or more never fires
// (the heartbeat), so it does not spin.
type fastClock struct {
	mu     sync.Mutex
	off    time.Duration
	delays []time.Duration
}

func (c *fastClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.off)
}

func (c *fastClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	c.delays = append(c.delays, d)
	if d >= time.Hour {
		c.mu.Unlock()
		return make(chan time.Time)
	}
	c.off += d
	c.mu.Unlock()
	ch := make(chan time.Time, 1)
	time.AfterFunc(5*time.Millisecond, func() { ch <- time.Now() })
	return ch
}

// backoffs returns the recorded waits that are backoffs, not the 5 s outbox tick.
func (c *fastClock) backoffs() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []time.Duration
	for _, d := range c.delays {
		if d != 5*time.Second && d < time.Hour {
			out = append(out, d)
		}
	}
	return out
}

type rig struct {
	w     *Worker
	mb    *remotetest.FakeMailbox
	st    *store.Store
	creds CredentialStore
	ws    domain.Workspace
	ctx   context.Context
	stop  context.CancelFunc
	done  chan struct{}
}

func newRig(t *testing.T, clk Clock, mod func(*Config)) *rig {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HADRON_HOME", home)
	t.Setenv("HADRON_SECRETS", "file")
	mb := remotetest.New()
	t.Cleanup(mb.Close)
	t.Setenv("HADRON_REMOTE_SERVER", mb.URL())
	st, err := store.Open(filepath.Join(home, "hadron.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws := domain.Workspace{Name: "Acme", Color: "#24408e", Root: filepath.Join(home, "acme")}
	if err := st.Workspaces.Create(&ws); err != nil {
		t.Fatal(err)
	}
	creds := NewCredentialStore(home)
	cfg := Config{Store: st, Home: home, Server: ServerURL(), Creds: creds, Clock: clk, Version: "1.0.0", DeviceName: "Studio Mac", HeartbeatEvery: time.Hour}
	if mod != nil {
		mod(&cfg)
	}
	r := &rig{w: New(cfg), mb: mb, st: st, creds: creds, ws: ws, done: make(chan struct{})}
	r.ctx, r.stop = context.WithCancel(context.Background())
	t.Cleanup(func() {
		r.stop()
		select {
		case <-r.done:
		case <-time.After(10 * time.Second):
		}
	})
	return r
}

func (r *rig) run() {
	go func() { r.w.Run(r.ctx); close(r.done) }()
}

func (r *rig) pair(t *testing.T) Status {
	t.Helper()
	r.mb.AddCode("123456", "Personal")
	s, err := r.w.Pair(r.ctx, "123456", r.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (r *rig) inboxItem(t *testing.T, id string) domain.RemoteInboxItem {
	t.Helper()
	it, err := r.st.Remote.InboxItem(id)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func TestWorkerAcksAfterCommit(t *testing.T) {
	r := newRig(t, nil, nil)
	r.run()
	var mu sync.Mutex
	var rowAtAck []string
	r.mb.SetAckHook(func(id string) {
		_, err := r.st.Remote.InboxItem(id)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			rowAtAck = append(rowAtAck, id)
		} else {
			rowAtAck = append(rowAtAck, "MISSING:"+id)
		}
	})
	r.pair(t)
	sent := r.mb.Enqueue("run the tests", remotetest.Attachment{FileID: "f1", Name: "a.txt", MIME: "text/plain", Size: 2, SHA256: "aa"})
	testwait.Until(t, "the ack", func() bool { return len(r.mb.Acks()) == 1 })
	mu.Lock()
	got := append([]string(nil), rowAtAck...)
	mu.Unlock()
	if len(got) != 1 || got[0] != sent.ItemID {
		t.Fatalf("the inbox row was not committed before the ack: %v", got)
	}
	testwait.Until(t, "acked_at", func() bool { return !r.inboxItem(t, sent.ItemID).AckedAt.IsZero() })
	it := r.inboxItem(t, sent.ItemID)
	if it.State != domain.RemoteReceived || it.Text != "run the tests" || it.RemoteRequestID != sent.RequestID || it.LocalWorkspaceID != r.ws.ID || len(it.Attachments) != 1 {
		t.Fatalf("row = %+v", it)
	}
}

func TestWorkerRedeliveryKeepsOneRow(t *testing.T) {
	r := newRig(t, nil, nil)
	r.mb.LeaseTTL = 50 * time.Millisecond
	r.run()
	r.pair(t)
	// the first ack fails, so the item is stored without an ack and is retried
	r.mb.FailNextOn("/ack", 1, 503, "unavailable", 0)
	sent := r.mb.Enqueue("once")
	testwait.Until(t, "the ack after a failed one", func() bool { return len(r.mb.Acks()) == 1 })
	all, _ := r.st.Remote.Inbox()
	if len(all) != 1 || all[0].ItemID != sent.ItemID {
		t.Fatalf("rows = %+v", all)
	}
	testwait.Until(t, "acked_at", func() bool { return !r.inboxItem(t, sent.ItemID).AckedAt.IsZero() })
}

func TestBackoff(t *testing.T) {
	one := func() float64 { return 1 }
	zero := func() float64 { return 0 }
	b := Backoff{Min: time.Second, Max: time.Minute, Rand: one}
	for attempt, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, 60 * time.Second, 60 * time.Second} {
		if got := b.Delay(attempt, 0); got != want {
			t.Errorf("attempt %d = %s, want %s", attempt, got, want)
		}
	}
	if got := (Backoff{Min: time.Second, Max: time.Minute, Rand: zero}).Delay(3, 0); got != 4*time.Second {
		t.Errorf("jitter floor = %s", got)
	}
	if got := b.Delay(0, 90*time.Second); got != 90*time.Second {
		t.Errorf("Retry-After 90s = %s", got)
	}
	if got := b.Delay(6, 5*time.Second); got != time.Minute {
		t.Errorf("a short Retry-After must not shorten the delay: %s", got)
	}
	if got := b.Delay(1000, 0); got != time.Minute {
		t.Errorf("huge attempt = %s", got)
	}
	if d := (Backoff{}).Delay(0, 0); d < 500*time.Millisecond || d > time.Second {
		t.Errorf("defaults = %s", d)
	}

	// The worker uses it: 1 s, 2 s, then a Retry-After of 90 s, then a success resets it to 1 s.
	clk := &fastClock{}
	r := newRig(t, clk, func(c *Config) { c.Backoff = Backoff{Min: time.Second, Max: time.Minute, Rand: one} })
	r.pair(t)
	r.mb.FailNextOn("/inbox", 1, 503, "unavailable", 0)
	r.mb.FailNextOn("/inbox", 1, 503, "unavailable", 0)
	r.mb.FailNextOn("/inbox", 1, 429, "rate_limited", 90*time.Second)
	r.run()
	testwait.Until(t, "three failed polls", func() bool { return r.mb.Failed() == 3 })
	testwait.Until(t, "waits recorded", func() bool { return len(clk.backoffs()) >= 3 })
	if got := clk.backoffs()[:3]; got[0] != time.Second || got[1] != 2*time.Second || got[2] != 90*time.Second {
		t.Fatalf("waits = %v", clk.backoffs())
	}
	polls := r.mb.Polls()
	testwait.Until(t, "polls succeed again", func() bool { return r.mb.Polls() >= polls+2 })
	r.mb.FailNextOn("/inbox", 1, 503, "unavailable", 0)
	testwait.Until(t, "a fourth failure", func() bool { return r.mb.Failed() == 4 })
	testwait.Until(t, "a fourth wait", func() bool { return len(clk.backoffs()) >= 4 })
	if got := clk.backoffs()[3]; got != time.Second {
		t.Fatalf("after a success the wait should restart at 1s, got %s (%v)", got, clk.backoffs())
	}
}

func TestOutboxRetriesUntilAccepted(t *testing.T) {
	clk := &fastClock{}
	r := newRig(t, clk, nil)
	r.run()
	r.pair(t)
	sent := r.mb.Enqueue("work")
	testwait.Until(t, "the item", func() bool { return len(r.mb.Acks()) == 1 })

	r.mb.FailNextOn("/events", 2, 503, "unavailable", 0)
	if err := r.w.Emit(sent.ItemID, "progress", "working on it", nil); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the event to be accepted", func() bool { return len(r.mb.Events(sent.RequestID)) == 1 })
	if r.mb.Failed() != 2 {
		t.Fatalf("failed = %d, want 2", r.mb.Failed())
	}
	ev := r.mb.Events(sent.RequestID)[0]
	if ev.Text != "working on it" || ev.Kind != "progress" || ev.Sequence != 1 {
		t.Fatalf("event = %+v", ev)
	}
	testwait.Until(t, "the outbox to empty", func() bool {
		d, _ := r.st.Remote.DueEvents(time.Now().Add(24*time.Hour), 10)
		return len(d) == 0
	})
	// a second event takes the next sequence
	if err := r.w.Emit(sent.ItemID, "done", "finished", nil); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the second event", func() bool { return len(r.mb.Events(sent.RequestID)) == 2 })
	if got := r.mb.Events(sent.RequestID)[1]; got.Sequence != 2 || got.Kind != "done" {
		t.Fatalf("second = %+v", got)
	}

	// a refusal is not retried: the event is dropped and the Settings tab gets a line
	r.mb.FailNextOn("/events", 1, 422, "bad_event", 0)
	if err := r.w.Emit(sent.ItemID, "progress", "bad", nil); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the refusal", func() bool {
		s, _ := r.st.Remote.State()
		return s.LastError == "An update was refused by the server (bad_event)."
	})
	if n := len(r.mb.Events(sent.RequestID)); n != 2 {
		t.Fatalf("a refused event reached the server: %d events", n)
	}
	testwait.Until(t, "the refused event to leave the outbox", func() bool {
		d, _ := r.st.Remote.DueEvents(time.Now().Add(24*time.Hour), 10)
		return len(d) == 0
	})
}

func TestWorkerLifecycle(t *testing.T) {
	r := newRig(t, nil, nil)
	r.run()
	time.Sleep(250 * time.Millisecond)
	if p := r.mb.Polls(); p != 0 {
		t.Fatalf("polled %d times before pairing", p)
	}
	if s := r.w.Status(); s.State != "unpaired" || !s.Available || s.Paired {
		t.Fatalf("status = %+v", s)
	}

	r.mb.AddCode("123456", "Personal")
	if _, err := r.w.Pair(r.ctx, "123456", "no-such-workspace"); err == nil {
		t.Fatal("pairing with a missing local workspace should fail")
	}
	if _, err := r.w.Pair(r.ctx, "999999", r.ws.ID); err == nil || err.Error() != "the pairing code is not valid or has expired" {
		t.Fatalf("bad code err = %v", err)
	}
	if _, ok, _ := r.creds.Load(); ok {
		t.Fatal("credentials saved by a failed pairing")
	}
	s, err := r.w.Pair(r.ctx, "123456", r.ws.ID)
	if err != nil || !s.Paired || !s.Enabled || s.RemoteWorkspaceName != "Personal" || s.LocalWorkspaceID != r.ws.ID || s.DeviceID == "" {
		t.Fatalf("pair = %+v, %v", s, err)
	}
	if c, ok, _ := r.creds.Load(); !ok || c.DeviceID != s.DeviceID || c.RefreshToken == "" {
		t.Fatalf("creds = %+v %v", c, ok)
	}
	if body := r.mb.PairRequests()[len(r.mb.PairRequests())-1]; body["device_name"] != "Studio Mac" || body["hadron_version"] != "1.0.0" {
		t.Fatalf("pair body = %v", body)
	}
	if _, err := r.w.Pair(r.ctx, "123456", r.ws.ID); err == nil {
		t.Fatal("pairing twice should fail")
	}
	testwait.Until(t, "online", func() bool { return r.w.Status().State == "online" })

	// off: no more polls
	s, err = r.w.SetEnabled(false)
	if err != nil || s.State != "off" || s.Enabled {
		t.Fatalf("off = %+v, %v", s, err)
	}
	time.Sleep(300 * time.Millisecond)
	p1 := r.mb.Polls()
	time.Sleep(300 * time.Millisecond)
	if p2 := r.mb.Polls(); p2 != p1 {
		t.Fatalf("polls went from %d to %d while off", p1, p2)
	}
	if st, _ := r.st.Remote.State(); st.Enabled || st.DeviceID == "" {
		t.Fatalf("state = %+v", st)
	}

	// on again: it takes a request
	if _, err := r.w.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	r.mb.Enqueue("hello again")
	testwait.Until(t, "an ack after turning on", func() bool { return len(r.mb.Acks()) == 1 })
	if s := r.w.Status(); s.Pending != 1 {
		t.Fatalf("pending = %d", s.Pending)
	}

	// the phone app disconnects this Hadron: it becomes unpaired
	r.mb.Revoke()
	testwait.Until(t, "unpaired after a revoke", func() bool { return r.w.Status().State == "unpaired" })
	if _, ok, _ := r.creds.Load(); ok {
		t.Fatal("credentials survive a revoke")
	}
	if s := r.w.Status(); s.Paired || !strings.Contains(s.LastError, "Pair it again") {
		t.Fatalf("status = %+v", s)
	}

	// pair again, then unpair for good
	r.mb.AddCode("654321", "Personal")
	if _, err := r.w.Pair(r.ctx, "654321", r.ws.ID); err != nil {
		t.Fatal(err)
	}
	s, err = r.w.Unpair(r.ctx)
	if err != nil || s.Paired || s.State != "unpaired" {
		t.Fatalf("unpair = %+v, %v", s, err)
	}
	if !r.mb.Unpaired() {
		t.Fatal("the server was not told")
	}
	if _, ok, _ := r.creds.Load(); ok {
		t.Fatal("credentials survive Unpair")
	}
	if st, _ := r.st.Remote.State(); st.DeviceID != "" || st.Enabled || st.LocalWorkspaceID != "" {
		t.Fatalf("state not cleared: %+v", st)
	}
	if _, err := r.w.SetEnabled(true); err == nil {
		t.Fatal("enabling an unpaired Hadron should fail")
	}
}

// flakyCreds fails Load on demand, like a locked keychain.
type flakyCreds struct {
	CredentialStore
	mu   sync.Mutex
	fail bool
}

func (f *flakyCreds) setFail(v bool) { f.mu.Lock(); f.fail = v; f.mu.Unlock() }

func (f *flakyCreds) Load() (Credentials, bool, error) {
	f.mu.Lock()
	fail := f.fail
	f.mu.Unlock()
	if fail {
		return Credentials{}, false, errors.New("keychain is locked")
	}
	return f.CredentialStore.Load()
}

func TestWorkerKeepsCredentialsWhenTheKeychainFails(t *testing.T) {
	clk := &fastClock{}
	var flaky *flakyCreds
	r := newRig(t, clk, func(c *Config) { flaky = &flakyCreds{CredentialStore: c.Creds}; c.Creds = flaky })
	r.run()
	r.pair(t)
	testwait.Until(t, "online", func() bool { return r.w.Status().State == "online" })
	flaky.setFail(true)
	r.w.Transport().SetSession("") // the next call must read the credentials
	r.mb.ExpireAccess()
	testwait.Until(t, "the failure to show", func() bool { return r.w.Status().State == "offline" })
	time.Sleep(100 * time.Millisecond)
	if s := r.w.Status(); !s.Paired || s.DeviceID == "" {
		t.Fatalf("a keychain error unpaired Hadron: %+v", s)
	}
	if _, ok, _ := flaky.CredentialStore.Load(); !ok {
		t.Fatal("a keychain error deleted the credentials")
	}
	flaky.setFail(false)
	testwait.Until(t, "recovery", func() bool { return r.w.Status().State == "online" })
}

func TestWorkerStopsOnInvalidToken(t *testing.T) {
	r := newRig(t, nil, nil)
	r.run()
	r.pair(t)
	testwait.Until(t, "online", func() bool { return r.w.Status().State == "online" })
	r.mb.FailNextOn("/inbox", 1000, 401, "invalid_token", 0)
	testwait.Until(t, "the stop", func() bool { return r.w.Status().LastError == "invalid_token" })
	s := r.w.Status()
	if s.State == "online" || !s.Paired {
		t.Fatalf("status = %+v", s)
	}
	time.Sleep(300 * time.Millisecond)
	p1 := r.mb.Polls()
	time.Sleep(400 * time.Millisecond)
	if p2 := r.mb.Polls(); p2 != p1 {
		t.Fatalf("polls went from %d to %d after the stop: a hot loop", p1, p2)
	}
	if r.mb.Failed() > 3 {
		t.Fatalf("failed = %d: one try plus one retry after a refresh, then stop", r.mb.Failed())
	}
	// pairing again brings it back
	r.mb.ClearFails()
	r.mb.AddCode("777777", "Personal")
	if _, err := r.w.Pair(r.ctx, "777777", r.ws.ID); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "online again", func() bool { return r.w.Status().State == "online" })
}

func TestWorkerStopsWithoutLeaks(t *testing.T) {
	r := newRig(t, nil, nil)
	runtime.GC()
	base := runtime.NumGoroutine()
	r.run()
	r.pair(t)
	r.mb.Enqueue("busy")
	testwait.Until(t, "an ack", func() bool { return len(r.mb.Acks()) == 1 })
	r.stop()
	select {
	case <-r.done:
	case <-testwait.After():
		t.Fatal("Run did not return after cancel")
	}
	testwait.Until(t, "goroutines to return to the baseline", func() bool { return runtime.NumGoroutine() <= base+1 })
}

func TestHeartbeatReportsThePlanner(t *testing.T) {
	var up atomic.Bool
	r := newRig(t, nil, func(c *Config) {
		c.HeartbeatEvery = 20 * time.Millisecond
		c.PlannerRunning = up.Load
	})
	r.run()
	r.pair(t)
	testwait.Until(t, "a heartbeat", func() bool { return r.mb.Heartbeats() > 0 })
	if r.mb.HeartbeatPlannerRunning() {
		t.Fatal("planner_running was true with no planner")
	}
	up.Store(true)
	testwait.Until(t, "planner_running true", func() bool { return r.mb.HeartbeatPlannerRunning() })
}
