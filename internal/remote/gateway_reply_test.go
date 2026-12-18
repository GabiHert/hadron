package remote_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/remote"
	"github.com/GabiHert/hadron/internal/store"
	"github.com/GabiHert/hadron/internal/testwait"
)

type noPlanner struct{}

func (noPlanner) Ensure(context.Context, string) error { return nil }

// replyRig is a gateway whose chat_send is a fake, over a real store and an unstarted worker.
func replyRig(t *testing.T, invoke remote.InvokeFunc) (*remote.Gateway, *store.Store, domain.Workspace) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HADRON_HOME", home)
	st, err := store.Open(filepath.Join(home, "hadron.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ws := domain.Workspace{Name: "Acme", Color: "#24408e", Root: filepath.Join(home, "acme")}
	if err := st.Workspaces.Create(&ws); err != nil {
		t.Fatal(err)
	}
	w := remote.New(remote.Config{Store: st, Home: home})
	return &remote.Gateway{Store: st, Planner: noPlanner{}, Invoke: invoke, Worker: w, UndeliveredCheck: time.Millisecond}, st, ws
}

func TestReplyBeforeTheMessageIdIsSavedStillCorrelates(t *testing.T) {
	var gw *remote.Gateway
	var wg sync.WaitGroup
	invoke := func(ctx context.Context, name, args string) (string, error) {
		// The planner answers before chat_send returns: the reply runs while the gateway has not
		// saved the message id yet.
		wg.Add(1)
		go func() {
			defer wg.Done()
			gw.OnPlannerReply(domain.Message{InReplyTo: "msg-1", ReplyStatus: "done", Text: "fast answer"})
		}()
		time.Sleep(150 * time.Millisecond)
		b, _ := json.Marshal(map[string]any{"id": "msg-1", "delivered": true})
		return string(b), nil
	}
	gw, st, ws := replyRig(t, invoke)
	it := domain.RemoteInboxItem{ItemID: "item-r", Kind: domain.RemoteKindRequest, RemoteRequestID: "req-r", LeaseID: "l", LocalWorkspaceID: ws.ID, Text: "hi", State: domain.RemoteReceived}
	if _, err := st.Remote.InsertInbox(&it); err != nil {
		t.Fatal(err)
	}
	gw.Process(context.Background(), it)
	wg.Wait()
	testwait.Until(t, "the reply to correlate", func() bool {
		row, err := st.Remote.InboxItem("item-r")
		return err == nil && row.State == domain.RemoteDone && row.LocalMessageID == "msg-1"
	})
	evs, _ := st.Remote.DueEvents(time.Now().Add(time.Hour), 10)
	var done bool
	for _, e := range evs {
		done = done || (e.Kind == "done" && e.Text == "fast answer")
	}
	if !done {
		t.Fatalf("no done event queued: %+v", evs)
	}
}

func TestReplyDoesNotMoveACancelledRow(t *testing.T) {
	gw, st, ws := replyRig(t, nil)
	it := domain.RemoteInboxItem{ItemID: "item-c", Kind: domain.RemoteKindRequest, RemoteRequestID: "req-c", LeaseID: "l", LocalWorkspaceID: ws.ID, Text: "hi",
		State: domain.RemoteCancelled, LocalMessageID: "msg-c"}
	if _, err := st.Remote.InsertInbox(&it); err != nil {
		t.Fatal(err)
	}
	gw.OnPlannerReply(domain.Message{InReplyTo: "msg-c", ReplyStatus: "done", Text: "late"})
	row, _ := st.Remote.InboxItem("item-c")
	if row.State != domain.RemoteCancelled {
		t.Fatalf("state = %s, want cancelled", row.State)
	}
	if evs, _ := st.Remote.DueEvents(time.Now().Add(time.Hour), 10); len(evs) != 0 {
		t.Fatalf("events queued for a cancelled request: %+v", evs)
	}
}
