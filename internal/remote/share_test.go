package remote_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/actions"
	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote/remotetest"
	"github.com/GabiHert/hadron/internal/share"
	"github.com/GabiHert/hadron/internal/testwait"
)

const notShared = "This workspace is not available for remote requests."

func (r *gwRig) workspace(name string) domain.Workspace {
	r.t.Helper()
	w := domain.Workspace{Name: name, Color: "#24408e", Root: filepath.Join(r.home, strings.ToLower(name))}
	if err := os.MkdirAll(w.Root, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := r.st.Workspaces.Create(&w); err != nil {
		r.t.Fatal(err)
	}
	return w
}

// typedIn is what was typed into the planner of one workspace.
func (r *gwRig) typedIn(w domain.Workspace) string {
	b, _ := os.ReadFile(r.out + ".in." + filepath.Base(w.Root))
	return string(b)
}

func (r *gwRig) hide(w domain.Workspace) {
	r.t.Helper()
	if err := (&share.Service{Store: r.st}).SetHidden(w.ID, true); err != nil {
		r.t.Fatal(err)
	}
}

func (r *gwRig) post(w domain.Workspace, inReplyTo, text, status string) {
	r.t.Helper()
	b, _ := json.Marshal(map[string]any{"channel": "planner", "text": text, "in_reply_to": inReplyTo, "reply_status": status})
	if _, err := r.reg.Invoke(r.ctx, actions.Actor{Kind: actions.KindPlanner, WorkspaceID: w.ID}, "chat_post", string(b)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *gwRig) noEventsOwed() {
	r.t.Helper()
	testwait.Until(r.t, "no events owed", func() bool { return r.pendingEvents() == 0 })
}

func (r *gwRig) assertOnlyNotice(requestID string, before ...string) {
	r.t.Helper()
	r.waitKinds(requestID, append(append([]string{}, before...), "blocked")...)
	r.noEventsOwed()
	evs := r.mb.Events(requestID)
	if got := evs[len(evs)-1].Text; got != notShared {
		r.t.Fatalf("blocked text = %q", got)
	}
}

func TestRequestsGoToTheirTargetWorkspace(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	bravo, charlie := r.workspace("Bravo"), r.workspace("Charlie")

	sent := r.mb.EnqueueTo(bravo.ID, "status of bravo?")
	id := r.waitDelivered(sent.ItemID)
	if got := r.item(sent.ItemID).LocalWorkspaceID; got != bravo.ID {
		t.Fatalf("the row is for %s, want Bravo", got)
	}
	testwait.Until(t, "the line in Bravo's planner", func() bool { return strings.Contains(r.typedIn(bravo), "status of bravo?") })
	if r.typedIn(r.ws) != "" || r.typedIn(charlie) != "" {
		t.Fatalf("typed elsewhere: %q %q", r.typedIn(r.ws), r.typedIn(charlie))
	}
	r.post(bravo, id, "Bravo is fine.", "done")
	r.waitKinds(sent.RequestID, "progress", "done")

	// An old server sends no target: the workspace chosen at pairing takes it.
	old := r.mb.Enqueue("no target")
	r.waitDelivered(old.ItemID)
	if got := r.item(old.ItemID).LocalWorkspaceID; got != r.ws.ID {
		t.Fatalf("the row is for %s, want the default", got)
	}
	testwait.Until(t, "the line in the default planner", func() bool { return strings.Contains(r.typedIn(r.ws), "no target") })

	for _, q := range r.mb.PollQueries() {
		if !strings.Contains(q, "wait=30") || !strings.Contains(q, "targets=1") {
			t.Fatalf("poll query = %q", q)
		}
	}
}

func TestConcurrentRequestsToTwoWorkspaces(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	bravo := r.workspace("Bravo")
	a := r.mb.EnqueueTo(r.ws.ID, "for alpha")
	b := r.mb.EnqueueTo(bravo.ID, "for bravo")
	idA, idB := r.waitDelivered(a.ItemID), r.waitDelivered(b.ItemID)
	r.post(bravo, idB, "bravo answer", "done")
	r.post(r.ws, idA, "alpha answer", "done")
	r.waitKinds(a.RequestID, "progress", "done")
	r.waitKinds(b.RequestID, "progress", "done")
	if x, y := r.mb.Events(a.RequestID)[1].Text, r.mb.Events(b.RequestID)[1].Text; x != "alpha answer" || y != "bravo answer" {
		t.Fatalf("answers = %q, %q", x, y)
	}
	if strings.Contains(r.typedIn(r.ws), "for bravo") || strings.Contains(r.typedIn(bravo), "for alpha") {
		t.Fatal("a line reached the wrong planner")
	}
}

// A slow planner holds up its own workspace only, and the order inside it holds.
func TestASlowWorkspaceDoesNotHoldUpAnother(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	bravo := r.workspace("Bravo")
	release := make(chan struct{})
	r.planner_.set(func(ctx context.Context, ws string) error {
		if ws == r.ws.ID {
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return nil
	})
	first := r.mb.Enqueue("first for alpha")
	second := r.mb.Enqueue("second for alpha")
	cancelled := r.mb.Enqueue("third for alpha")
	r.mb.EnqueueCancel(cancelled.RequestID)
	b := r.mb.EnqueueTo(bravo.ID, "for bravo")
	r.waitDelivered(b.ItemID)
	if got := r.item(second.ItemID).State; got != domain.RemoteReceived {
		t.Fatalf("the second request of a busy workspace is %s", got)
	}
	close(release)
	r.waitDelivered(first.ItemID)
	r.waitDelivered(second.ItemID)
	// The cancel is still handled after its request, so it sees the message it became.
	id := r.waitDelivered(cancelled.ItemID)
	testwait.Until(t, "the cancel line", func() bool { return strings.Contains(r.typedIn(r.ws), "Cancel the remote request "+id) })
	typed := r.typedIn(r.ws)
	order := []int{strings.Index(typed, "first for alpha"), strings.Index(typed, "second for alpha"), strings.Index(typed, "third for alpha"), strings.Index(typed, "Cancel the remote request")}
	if !slices.IsSorted(order) || order[0] < 0 {
		t.Fatalf("lines out of order %v: %q", order, typed)
	}
}

func TestRefusedWorkspaces(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	hidden, archived, gone := r.workspace("Bravo"), r.workspace("Charlie"), r.workspace("Delta")
	r.hide(hidden)
	archived.Archived = true
	if err := r.st.Workspaces.Update(&archived); err != nil {
		t.Fatal(err)
	}
	if err := r.st.Workspaces.Delete(gone.ID); err != nil {
		t.Fatal(err)
	}
	data := []byte("x")
	sum := sha256.Sum256(data)
	att := remotetest.Attachment{FileID: r.mb.AddFile("a.txt", data), Name: "a.txt", Size: 1, SHA256: hex.EncodeToString(sum[:])}

	targets := []string{hidden.ID, archived.ID, gone.ID, "no-such-workspace"}
	var sent []remotetest.Item
	for _, target := range targets {
		sent = append(sent, r.mb.EnqueueTo(target, "do something", att))
	}
	for i, it := range sent {
		r.assertOnlyNotice(it.RequestID)
		row := r.item(it.ItemID)
		if row.State != domain.RemoteBlocked || row.LocalMessageID != "" || row.LocalWorkspaceID != targets[i] {
			t.Fatalf("row %d = %+v", i, row)
		}
		if _, err := os.Stat(filepath.Join(r.home, "remote", "files", it.RequestID)); !os.IsNotExist(err) {
			t.Fatalf("files were downloaded for a refused request: %v", err)
		}
	}
	// The default hidden: a request without a target is refused too, not sent elsewhere.
	r.hide(r.ws)
	old := r.mb.Enqueue("no target")
	r.assertOnlyNotice(old.RequestID)

	if got := r.planner_.ensured(); len(got) != 0 {
		t.Fatalf("a planner was asked for: %v", got)
	}
	if got := r.typed(); got != "" {
		t.Fatalf("something was typed: %q", got)
	}
	var logged strings.Builder
	files, _ := filepath.Glob(filepath.Join(r.logs, "*"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		logged.Write(b)
	}
	for _, secret := range []string{"Bravo", "Charlie", "Delta", hidden.ID, archived.ID, gone.ID, "no-such-workspace"} {
		if strings.Contains(logged.String(), secret) {
			t.Errorf("the log names %q", secret)
		}
	}
}

// The check runs again just before the line is typed.
func TestHiddenWhileThePlannerStarts(t *testing.T) {
	for name, fail := range map[string]error{"and it starts": nil, "and it fails": errors.New("cannot run in /secret/bravo")} {
		t.Run(name, func(t *testing.T) {
			r := newGWRig(t, false, 5*time.Second)
			bravo := r.workspace("Bravo")
			r.planner_.set(func(context.Context, string) error { r.hide(bravo); return fail })
			sent := r.mb.EnqueueTo(bravo.ID, "go")
			r.assertOnlyNotice(sent.RequestID)
			if got := r.typed(); got != "" {
				t.Fatalf("something was typed: %q", got)
			}
		})
	}
}

func TestNothingLeavesAWorkspaceHiddenAfterDelivery(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	bravo := r.workspace("Bravo")
	sent := r.mb.EnqueueTo(bravo.ID, "long job")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")
	approvalID, err := r.w.RequestApproval(r.ctx, id, "deploy", nil, "Deploy?")
	if err != nil {
		t.Fatal(err)
	}
	r.waitKinds(sent.RequestID, "progress", "approval_required")

	r.hide(bravo)
	path := filepath.Join(bravo.Root, "report.txt")
	if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	filesBefore := len(r.mb.Files())
	if _, err := r.w.SendFile(r.ctx, id, path); !errors.Is(err, share.ErrNotShared) {
		t.Fatalf("SendFile = %v", err)
	}
	if _, err := r.w.RequestApproval(r.ctx, id, "push", nil, "Push?"); !errors.Is(err, share.ErrNotShared) {
		t.Fatalf("RequestApproval = %v", err)
	}
	r.post(bravo, id, "Bravo secrets", "progress")
	r.post(bravo, id, "Bravo done", "done")
	r.assertOnlyNotice(sent.RequestID, "progress", "approval_required")
	if n := len(r.mb.Files()); n != filesBefore {
		t.Fatal("a file was uploaded")
	}

	// A decision must not start a step there.
	before, asked := r.typedIn(bravo), len(r.planner_.ensured())
	dec := r.mb.EnqueueApproval(sent.RequestID, approvalID, "approve")
	testwait.Until(t, "the decision to be ignored", func() bool {
		it, err := r.st.Remote.InboxItem(dec.ItemID)
		return err == nil && it.State == domain.RemoteIgnored
	})
	if r.typedIn(bravo) != before || len(r.planner_.ensured()) != asked {
		t.Fatalf("an approval reached a hidden workspace: %q", strings.TrimPrefix(r.typedIn(bravo), before))
	}

	// A cancel still stops the work; the answer to it is dropped, and the notice is not repeated.
	r.mb.EnqueueCancel(sent.RequestID)
	testwait.Until(t, "the cancel line", func() bool { return strings.Contains(r.typedIn(bravo), "Cancel the remote request "+id) })
	r.post(bravo, id, "stopped", "done")
	time.Sleep(200 * time.Millisecond)
	r.assertOnlyNotice(sent.RequestID, "progress", "approval_required")
}

func TestWorkspaceDeletedBetweenRequestAndReply(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	bravo := r.workspace("Bravo")
	sent := r.mb.EnqueueTo(bravo.ID, "go")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")
	if err := r.st.Workspaces.Delete(bravo.ID); err != nil {
		t.Fatal(err)
	}
	r.gw.OnPlannerReply(domain.Message{InReplyTo: id, ReplyStatus: "done", Text: "late"})
	r.assertOnlyNotice(sent.RequestID, "progress")
}

// An update queued before the workspace was hidden, and not sent yet, stays here.
func TestQueuedUpdatesOfAHiddenWorkspaceAreNotSent(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	bravo := r.workspace("Bravo")
	sent := r.mb.EnqueueTo(bravo.ID, "go")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")
	r.mb.FailNextOn("/events", 1000, 503, "unavailable", 0)
	r.post(bravo, id, "Bravo is done", "done")
	testwait.Until(t, "a failed attempt", func() bool { return r.mb.Failed() > 0 })
	r.hide(bravo)
	r.mb.ClearFails()
	testwait.Until(t, "the notice", func() bool { return strings.Join(r.kinds(sent.RequestID), ",") == "progress,blocked" })
	r.noEventsOwed()
	r.assertOnlyNotice(sent.RequestID, "progress")
}

// When the hide setting cannot be read, a request is refused and nothing is sent until it can.
func TestUnreadableHideSettingRefuses(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	db, err := sql.Open("sqlite3", filepath.Join(r.home, "hadron.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE workspace_hidden RENAME TO workspace_hidden_away`)
	sent := r.mb.Enqueue("go")
	testwait.Until(t, "the refusal", func() bool {
		it, err := r.st.Remote.InboxItem(sent.ItemID)
		return err == nil && it.State == domain.RemoteBlocked
	})
	time.Sleep(200 * time.Millisecond)
	if len(r.planner_.ensured()) != 0 || r.typed() != "" || len(r.mb.Events(sent.RequestID)) != 0 {
		t.Fatalf("something happened: %v %q %v", r.planner_.ensured(), r.typed(), r.kinds(sent.RequestID))
	}
	exec(`ALTER TABLE workspace_hidden_away RENAME TO workspace_hidden`)
	r.w.Emit(sent.ItemID, "blocked", "wake", nil) // a new event wakes the sender
	testwait.Until(t, "what was held", func() bool { return len(r.mb.Events(sent.RequestID)) > 0 })
}

// An event that belongs to no request is dropped; the others still go.
func TestAnOrphanEventDoesNotStallTheOutbox(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	orphan := domain.RemoteInboxItem{ItemID: "item-o", Kind: domain.RemoteKindCancel, RemoteRequestID: "a-orphan", LeaseID: "l", LocalWorkspaceID: r.ws.ID, State: domain.RemoteIgnored, AckedAt: time.Now()}
	if _, err := r.st.Remote.InsertInbox(&orphan); err != nil {
		t.Fatal(err)
	}
	if err := r.w.Emit(orphan.ItemID, "progress", "x", nil); err != nil {
		t.Fatal(err)
	}
	sent := r.mb.Enqueue("go")
	r.waitKinds(sent.RequestID, "progress")
	r.noEventsOwed()
	if got := r.mb.Events("a-orphan"); len(got) != 0 {
		t.Fatalf("sent %v", got)
	}
}
