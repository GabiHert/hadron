package remote_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/chat"
	"github.com/GabiHert/hadron/internal/dlog"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote"
	"github.com/GabiHert/hadron/internal/remote/remotetest"
	"github.com/GabiHert/hadron/internal/sessions"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/GabiHert/hadron/internal/testwait"
)

type gwRig struct {
	t    *testing.T
	st   *store.Store
	mb   *remotetest.FakeMailbox
	reg  *actions.Registry
	gw   *remote.Gateway
	w    *remote.Worker
	ws   domain.Workspace
	out  string
	home string
	logs string
	ctx  context.Context
	// planner records what the gateway asked of the real planner.
	planner_ *recordingPlanner
}

// recordingPlanner runs the real planner and notes every Ensure. before, when set, runs first and
// may answer in its place.
type recordingPlanner struct {
	real   remote.Planner
	mu     sync.Mutex
	asked  []string
	before func(ctx context.Context, workspaceID string) error
}

func (p *recordingPlanner) Ensure(ctx context.Context, ws string) error {
	p.mu.Lock()
	p.asked = append(p.asked, ws)
	before := p.before
	p.mu.Unlock()
	if before != nil {
		if err := before(ctx, ws); err != nil {
			return err
		}
	}
	return p.real.Ensure(ctx, ws)
}

func (p *recordingPlanner) ensured() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.asked...)
}

func (p *recordingPlanner) set(f func(context.Context, string) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.before = f
}

const replySuffix = " (answer with chat_post in_reply_to=%s and reply_status progress, question, blocked or done). Before any destructive or irreversible step, call remote_approval_request with in_reply_to=%s and wait for the decision."

// newGWRig wires a real session service whose PATH holds only a fake claude, a registry, a gateway
// and a paired worker that polls a fake mailbox.
func newGWRig(t *testing.T, silent bool, ready time.Duration, mod ...func(*remote.Config)) *gwRig {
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
	if err := os.MkdirAll(ws.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := st.Workspaces.Create(&ws); err != nil {
		t.Fatal(err)
	}

	script, err := os.ReadFile("testdata/fakeclaude.sh")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "rec")
	env := []string{"PATH=" + bin + ":/usr/bin:/bin", "HADRON_TEST_OUT=" + out, "HOME=" + t.TempDir()}
	if silent {
		env = append(env, "HADRON_TEST_SILENT=1")
	}
	svc := sessions.New(sessions.Config{
		Store: st, Home: home, Env: func() []string { return env },
		FirstPromptDelay: 200 * time.Millisecond, ReadyTimeout: ready,
		NudgeConfirm: testwait.Scaled(time.Second), Window: 150 * time.Millisecond,
	})
	t.Cleanup(svc.StopAll)

	logs := filepath.Join(home, "logs")
	r := &gwRig{t: t, st: st, mb: mb, ws: ws, out: out, home: home, logs: logs, ctx: context.Background()}
	r.gw = &remote.Gateway{Store: st, UndeliveredCheck: 50 * time.Millisecond}
	r.reg = actions.NewRegistry(actions.Deps{Store: st, Sessions: svc, Chat: chat.New(chat.SessionsPlanner{Sessions: svc}, st), Home: home, Version: "test", PlannerReplied: r.gw.OnPlannerReply})
	actions.RegisterAll(r.reg)
	invoke := func(ctx context.Context, name, args string) (string, error) {
		return r.reg.Invoke(ctx, actions.You, name, args)
	}
	r.gw.Invoke = invoke
	r.planner_ = &recordingPlanner{real: &remote.SessionsPlanner{Sessions: svc, Store: st, Invoke: invoke, ReadyTimeout: ready}}
	r.gw.Planner = r.planner_
	cfg := remote.Config{Store: st, Home: home, Server: remote.ServerURL(), Creds: remote.NewCredentialStore(home),
		Version: "1.0.0", DeviceName: "Studio Mac", HeartbeatEvery: time.Hour, Process: r.gw.Process, Log: dlog.New(logs)}
	for _, f := range mod {
		f(&cfg)
	}
	r.w = remote.New(cfg)
	r.gw.Worker = r.w

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.w.Run(ctx); close(done) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
	})
	mb.AddCode("123456", "Personal")
	if _, err := r.w.Pair(ctx, "123456", ws.ID); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *gwRig) typed() string { b, _ := os.ReadFile(r.out + ".in"); return string(b) }

func (r *gwRig) kinds(requestID string) []string {
	var k []string
	for _, e := range r.mb.Events(requestID) {
		k = append(k, e.Kind)
	}
	return k
}

func (r *gwRig) waitKinds(requestID string, want ...string) {
	r.t.Helper()
	testwait.Until(r.t, "events "+strings.Join(want, ","), func() bool { return strings.Join(r.kinds(requestID), ",") == strings.Join(want, ",") })
}

func (r *gwRig) item(id string) domain.RemoteInboxItem {
	r.t.Helper()
	it, err := r.st.Remote.InboxItem(id)
	if err != nil {
		r.t.Fatal(err)
	}
	return it
}

func (r *gwRig) waitDelivered(itemID string) string {
	r.t.Helper()
	testwait.Until(r.t, "delivered", func() bool {
		it, err := r.st.Remote.InboxItem(itemID)
		return err == nil && it.LocalMessageID != "" && it.State == domain.RemoteDelivered
	})
	return r.item(itemID).LocalMessageID
}

func (r *gwRig) planner(name string, args map[string]any) error {
	b, _ := json.Marshal(args)
	_, err := r.reg.Invoke(r.ctx, actions.Actor{Kind: actions.KindPlanner, WorkspaceID: r.ws.ID}, name, string(b))
	return err
}

func (r *gwRig) pendingEvents() int {
	evs, _ := r.st.Remote.DueEvents(time.Now().Add(time.Hour), 100)
	return len(evs)
}

func TestT05StartsPlannerAndCorrelatesReply(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	sent := r.mb.Enqueue("what needs me right now?")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")
	if ev := r.mb.Events(sent.RequestID)[0]; ev.Text != "Delivered to the planner." {
		t.Fatalf("progress text = %q", ev.Text)
	}
	want := "[planner · spoken] what needs me right now?" + strings.ReplaceAll(replySuffix, "%s", id)
	testwait.Until(t, "the line in the planner", func() bool { return strings.Contains(r.typed(), want) })

	if err := r.planner("chat_post", map[string]any{"channel": "planner", "text": "Two cards need you.", "in_reply_to": id}); err != nil {
		t.Fatal(err)
	}
	r.waitKinds(sent.RequestID, "progress", "done")
	if ev := r.mb.Events(sent.RequestID)[1]; ev.Text != "Two cards need you." {
		t.Fatalf("done text = %q", ev.Text)
	}
	testwait.Until(t, "state done", func() bool { return r.item(sent.ItemID).State == domain.RemoteDone })
}

func TestPlannerStartFailureReportsBlocked(t *testing.T) {
	r := newGWRig(t, true, time.Second)
	sent := r.mb.Enqueue("hello")
	r.waitKinds(sent.RequestID, "blocked")
	if ev := r.mb.Events(sent.RequestID)[0]; !strings.HasPrefix(ev.Text, "The planner did not start: ") {
		t.Fatalf("blocked text = %q", ev.Text)
	}
	if got := r.typed(); got != "" {
		t.Fatalf("something was typed: %q", got)
	}
	if it := r.item(sent.ItemID); it.State != domain.RemoteBlocked || it.LocalMessageID != "" {
		t.Fatalf("row = %+v", it)
	}
}

func TestUncorrelatedReplyIgnored(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	// A local message with a reply, a reply naming nothing, and a reply to an unknown message.
	var local domain.Message
	out, err := r.reg.Invoke(r.ctx, actions.You, "chat_send", `{"workspace_id":"`+r.ws.ID+`","channel":"planner","text":"local"}`)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(out), &local)
	if err := r.planner("chat_post", map[string]any{"channel": "planner", "text": "answer", "in_reply_to": local.ID}); err != nil {
		t.Fatal(err)
	}
	if err := r.planner("chat_post", map[string]any{"channel": "planner", "text": "no ref"}); err != nil {
		t.Fatal(err)
	}
	r.gw.OnPlannerReply(domain.Message{InReplyTo: "no-such-message", ReplyStatus: "done", Text: "x"})
	time.Sleep(200 * time.Millisecond)
	if n := r.pendingEvents(); n != 0 {
		t.Fatalf("%d events were queued", n)
	}
}

func TestT09ConcurrentRequestsAndLocalChat(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	a := r.mb.Enqueue("first")
	idA := r.waitDelivered(a.ItemID)
	b := r.mb.Enqueue("second")
	idB := r.waitDelivered(b.ItemID)
	if idA == idB {
		t.Fatal("two requests share a message")
	}
	r.waitKinds(a.RequestID, "progress")
	r.waitKinds(b.RequestID, "progress")

	out, err := r.reg.Invoke(r.ctx, actions.You, "chat_send", `{"workspace_id":"`+r.ws.ID+`","channel":"planner","text":"typed by hand"}`)
	if err != nil {
		t.Fatal(err)
	}
	var local domain.Message
	_ = json.Unmarshal([]byte(out), &local)

	post := func(id, text, status string) {
		if err := r.planner("chat_post", map[string]any{"channel": "planner", "text": text, "in_reply_to": id, "reply_status": status}); err != nil {
			t.Fatal(err)
		}
	}
	post(local.ID, "answer to the local message", "done")
	post(idB, "second is done", "done")
	r.waitKinds(b.RequestID, "progress", "done")
	post(idA, "first needs a choice", "question")
	r.waitKinds(a.RequestID, "progress", "question")
	post(idA, "first is done", "done")
	r.waitKinds(a.RequestID, "progress", "question", "done")

	if got := r.mb.Events(a.RequestID); got[1].Text != "first needs a choice" || got[2].Text != "first is done" {
		t.Fatalf("events of the first request: %+v", got)
	}
	if got := r.mb.Events(b.RequestID); got[1].Text != "second is done" {
		t.Fatalf("events of the second request: %+v", got)
	}
	testwait.Until(t, "no events owed", func() bool { return r.pendingEvents() == 0 })
	if st := r.item(a.ItemID).State; st != domain.RemoteDone {
		t.Fatalf("first state = %s", st)
	}
}

func TestCancelItems(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	// A delivered request: the cancel types the fixed line.
	a := r.mb.Enqueue("long job")
	idA := r.waitDelivered(a.ItemID)
	r.waitKinds(a.RequestID, "progress")
	r.mb.EnqueueCancel(a.RequestID)
	want := "[planner · spoken] Cancel the remote request " + idA + ": stop that work if it is still running, then answer with chat_post in_reply_to=" + idA + " and reply_status done if it stopped or blocked if it could not."
	testwait.Until(t, "the cancel line", func() bool { return strings.Contains(r.typed(), want) })
	if strings.Contains(r.typed(), want+" (answer") {
		t.Fatal("the cancel line carries a reply instruction")
	}

	// A request that was never delivered: the cancel emits cancelled and types nothing.
	before := r.typed()
	pending := domain.RemoteInboxItem{ItemID: "item-x", Kind: domain.RemoteKindRequest, RemoteRequestID: "req-x", LeaseID: "l", LocalWorkspaceID: r.ws.ID, Text: "never sent", State: domain.RemoteReceived}
	if _, err := r.st.Remote.InsertInbox(&pending); err != nil {
		t.Fatal(err)
	}
	r.gw.Process(r.ctx, domain.RemoteInboxItem{ItemID: "item-c", Kind: domain.RemoteKindCancel, RemoteRequestID: "req-x", LocalWorkspaceID: r.ws.ID, State: domain.RemoteReceived})
	if got := r.item("item-x").State; got != domain.RemoteCancelled {
		t.Fatalf("state = %s", got)
	}
	if r.typed() != before {
		t.Fatalf("a cancel before delivery typed %q", strings.TrimPrefix(r.typed(), before))
	}
	evs, _ := r.st.Remote.DueEvents(time.Now().Add(time.Hour), 100)
	found := false
	for _, e := range evs {
		found = found || (e.RemoteRequestID == "req-x" && e.Kind == "cancelled")
	}
	if !found {
		// The sender may already have posted it to the mailbox.
		found = strings.Join(r.kinds("req-x"), ",") == "cancelled"
	}
	if !found {
		t.Fatal("no cancelled event for the undelivered request")
	}
}
