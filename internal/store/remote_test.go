package store

import (
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
)

func TestRemoteRepos(t *testing.T) {
	s := open(t)
	ws := mustWS(t, s, "acme")

	st, err := s.Remote.State()
	if err != nil || st.Enabled || st.DeviceID != "" {
		t.Fatalf("fresh state = %+v, %v", st, err)
	}
	st.Enabled, st.DeviceID, st.RemoteWorkspaceName, st.LocalWorkspaceID = true, "dev-1", "Personal", ws.ID
	st.PairedAt = time.Now()
	if err := s.Remote.SaveState(st); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Remote.State()
	if !got.Enabled || got.DeviceID != "dev-1" || got.RemoteWorkspaceName != "Personal" || got.PairedAt.IsZero() {
		t.Fatalf("state = %+v", got)
	}

	a := &domain.RemoteInboxItem{ItemID: "i1", Kind: "request", RemoteRequestID: "r1", LeaseID: "l1", LocalWorkspaceID: ws.ID, Text: "first",
		Attachments: []domain.RemoteAttachment{{FileID: "f1", Name: "a.png", MIME: "image/png", Size: 3, SHA256: "abc"}}}
	if ins, err := s.Remote.InsertInbox(a); err != nil || !ins {
		t.Fatalf("insert = %v, %v", ins, err)
	}
	b := &domain.RemoteInboxItem{ItemID: "i2", Kind: "request", RemoteRequestID: "r2", LeaseID: "l2", LocalWorkspaceID: ws.ID, Text: "second"}
	if ins, _ := s.Remote.InsertInbox(b); !ins {
		t.Fatal("second not inserted")
	}
	again := &domain.RemoteInboxItem{ItemID: "i1", Kind: "request", RemoteRequestID: "r1", LeaseID: "l9", LocalWorkspaceID: ws.ID, Text: "changed"}
	if ins, err := s.Remote.InsertInbox(again); err != nil || ins {
		t.Fatalf("repeat insert = %v, %v", ins, err)
	}
	it, err := s.Remote.InboxItem("i1")
	if err != nil || it.LeaseID != "l9" || it.Text != "first" || len(it.Attachments) != 1 || it.Attachments[0].Name != "a.png" || it.State != domain.RemoteReceived {
		t.Fatalf("item = %+v, %v", it, err)
	}

	all, _ := s.Remote.Inbox()
	if len(all) != 2 || all[0].ItemID != "i1" || all[1].ItemID != "i2" {
		t.Fatalf("order = %+v", all)
	}
	it.State, it.LocalMessageID = domain.RemoteDelivered, "m1"
	if err := s.Remote.UpdateInbox(&it); err != nil {
		t.Fatal(err)
	}
	if rec, _ := s.Remote.Inbox(domain.RemoteReceived); len(rec) != 1 || rec[0].ItemID != "i2" {
		t.Fatalf("received = %+v", rec)
	}
	if rec, _ := s.Remote.Inbox(domain.RemoteReceived, domain.RemoteDelivered); len(rec) != 2 {
		t.Fatalf("two states = %+v", rec)
	}
	by, err := s.Remote.InboxByMessage("m1")
	if err != nil || by.ItemID != "i1" {
		t.Fatalf("by message = %+v, %v", by, err)
	}
	if _, err := s.Remote.InboxByMessage("none"); err != ErrNotFound {
		t.Fatalf("missing message err = %v", err)
	}

	// Outbox: per-request sequence, due list, retry, delete.
	for _, kind := range []string{"progress", "done"} {
		if err := s.Tx(func(tx *Store) error {
			return tx.Remote.EnqueueEvent("i1", &domain.RemoteEvent{Kind: kind, Text: kind})
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Remote.EnqueueEvent("i2", &domain.RemoteEvent{Kind: "progress"}); err != nil {
		t.Fatal(err)
	}
	due, err := s.Remote.DueEvents(time.Now().Add(time.Second), 10)
	if err != nil || len(due) != 3 {
		t.Fatalf("due = %+v, %v", due, err)
	}
	seq := map[string][]int{}
	for _, e := range due {
		seq[e.RemoteRequestID] = append(seq[e.RemoteRequestID], e.Sequence)
	}
	if len(seq["r1"]) != 2 || seq["r1"][0] != 1 || seq["r1"][1] != 2 || len(seq["r2"]) != 1 || seq["r2"][0] != 1 {
		t.Fatalf("sequences = %v", seq)
	}
	if n, _ := s.Remote.DueEvents(time.Now().Add(time.Second), 2); len(n) != 2 {
		t.Fatalf("limit = %d", len(n))
	}
	later := time.Now().Add(time.Hour)
	if err := s.Remote.RetryEvent(due[0].EventID, 1, later, "boom"); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Remote.DueEvents(time.Now().Add(time.Second), 10); len(d) != 2 {
		t.Fatalf("after retry due = %d", len(d))
	}
	if d, _ := s.Remote.DueEvents(later.Add(time.Second), 10); len(d) != 3 || d[0].Attempts+d[1].Attempts+d[2].Attempts != 1 {
		t.Fatalf("later due = %+v", d)
	}
	if err := s.Remote.DeleteEvents(due[0].EventID, due[1].EventID); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.Remote.DueEvents(later.Add(time.Second), 10); len(d) != 1 {
		t.Fatalf("after delete = %d", len(d))
	}
}
