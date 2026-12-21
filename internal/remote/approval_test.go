package remote_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/testwait"
)

func (r *gwRig) itemState(id string) string {
	it, err := r.st.Remote.InboxItem(id)
	if err != nil {
		return ""
	}
	return it.State
}

func (r *gwRig) approvalEvent(requestID string) (domainEvent struct {
	ID, Operation, Text string
	Params              string
	Expires             int
}, ok bool) {
	for _, e := range r.mb.Events(requestID) {
		if e.Kind == "approval_required" && e.Approval != nil {
			domainEvent.ID, domainEvent.Operation, domainEvent.Text = e.Approval.ApprovalID, e.Approval.Operation, e.Text
			domainEvent.Params, domainEvent.Expires = string(e.Approval.Params), e.Approval.ExpiresInSeconds
			return domainEvent, true
		}
	}
	return domainEvent, false
}

func TestApprovalRequestQueuesTheEvent(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	sent := r.mb.Enqueue("deploy the site")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")

	params := json.RawMessage(`{"env":"prod"}`)
	aid, err := r.w.RequestApproval(r.ctx, id, "deploy", params, "Deploy to prod?")
	if err != nil || aid == "" {
		t.Fatalf("RequestApproval = %q, %v", aid, err)
	}
	testwait.Until(t, "approval_required event", func() bool { _, ok := r.approvalEvent(sent.RequestID); return ok })
	ev, _ := r.approvalEvent(sent.RequestID)
	if ev.ID != aid || ev.Operation != "deploy" || ev.Text != "Deploy to prod?" || ev.Params != `{"env":"prod"}` || ev.Expires != 300 {
		t.Fatalf("event = %+v, approval id %q", ev, aid)
	}

	// An id that is not a remote request, and a request that is finished, are refused.
	if _, err := r.w.RequestApproval(r.ctx, "no-such-message", "deploy", params, "x"); err == nil || !strings.Contains(err.Error(), "not_a_remote_request") {
		t.Fatalf("unknown id: err = %v", err)
	}
	it := r.item(sent.ItemID)
	it.State = domain.RemoteDone
	if err := r.st.Remote.UpdateInbox(&it); err != nil {
		t.Fatal(err)
	}
	if _, err := r.w.RequestApproval(r.ctx, id, "deploy", params, "x"); err == nil || !strings.Contains(err.Error(), "not_a_remote_request") {
		t.Fatalf("finished request: err = %v", err)
	}
}

func TestApprovalDecisionReachesPlanner(t *testing.T) {
	r := newGWRig(t, false, 5*time.Second)
	sent := r.mb.Enqueue("deploy the site")
	id := r.waitDelivered(sent.ItemID)
	r.waitKinds(sent.RequestID, "progress")

	for _, word := range [][2]string{{"approve", "approved"}, {"reject", "rejected"}} {
		serverWord, decision := word[0], word[1]
		aid, err := r.w.RequestApproval(r.ctx, id, "deploy", json.RawMessage(`{}`), "Deploy?")
		if err != nil {
			t.Fatal(err)
		}
		dec := r.mb.EnqueueApproval(sent.RequestID, aid, serverWord)
		want := "[planner · spoken] Remote approval " + aid + ": " + decision + " (answer with chat_post in_reply_to=" + id + " and reply_status progress, question, blocked or done)"
		testwait.Until(t, "the "+decision+" line", func() bool { return strings.Contains(r.typed(), want) })
		testwait.Until(t, "decision item handled", func() bool { return r.itemState(dec.ItemID) == domain.RemoteDone })
	}

	// A decision for an id this Hadron never issued is acked and ignored.
	before := r.typed()
	stray := r.mb.EnqueueApproval(sent.RequestID, "not-issued-here", "approve")
	testwait.Until(t, "stray decision ignored", func() bool { return r.itemState(stray.ItemID) == domain.RemoteIgnored })
	if r.typed() != before {
		t.Fatalf("an unknown approval typed %q", strings.TrimPrefix(r.typed(), before))
	}
	acked := false
	for _, a := range r.mb.Acks() {
		acked = acked || a.ItemID == stray.ItemID
	}
	if !acked {
		t.Fatal("the unknown decision was not acked")
	}
}
