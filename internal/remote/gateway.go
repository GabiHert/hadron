package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/store"
)

const defaultUndeliveredCheck = 3 * time.Second

// Gateway turns inbox items into planner lines and the planner's correlated replies into events.
// Set Process as Config.Process and OnPlannerReply as the actions' PlannerReplied hook.
type Gateway struct {
	Store   *store.Store
	Planner Planner
	Invoke  InvokeFunc
	Worker  *Worker
	// UndeliveredCheck is how long after typing the message is read again; zero means 3 s.
	UndeliveredCheck time.Duration

	mu sync.Mutex // serializes read-modify-write of inbox rows
	// sendMu is held from the chat_send call until the message id is saved on the row, so a planner
	// reply that commits in between waits and still finds its request.
	sendMu sync.Mutex
}

// sentMessage is the part of a chat_send result the gateway reads.
type sentMessage struct {
	ID        string `json:"id"`
	Delivered bool   `json:"delivered"`
	Reason    string `json:"reason"`
}

// setState re-reads the row and sets its state; from, when given, limits it to rows in those states.
func (g *Gateway) setState(itemID, state string, edit func(*domain.RemoteInboxItem), from ...string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	it, err := g.Store.Remote.InboxItem(itemID)
	if err != nil {
		return false
	}
	if len(from) > 0 {
		ok := false
		for _, s := range from {
			ok = ok || it.State == s
		}
		if !ok {
			return false
		}
	}
	it.State = state
	if edit != nil {
		edit(&it)
	}
	return g.Store.Remote.UpdateInbox(&it) == nil
}

func (g *Gateway) emit(itemID, kind, text string) {
	_ = g.Worker.Emit(itemID, kind, text, nil)
}

// block ends a request that is being delivered. A row that left delivering, such as one the server
// cancelled, stays as it is and the phone gets no event.
func (g *Gateway) block(itemID, text string) {
	if g.setState(itemID, domain.RemoteBlocked, func(it *domain.RemoteInboxItem) { it.LastError = text }, domain.RemoteDelivering) {
		g.emit(itemID, "blocked", text)
	}
}

// refuse ends a request whose workspace is not shared.
func (g *Gateway) refuse(itemID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.Worker.refuse(itemID, false); err != nil {
		g.Worker.logErr("remote refuse", err)
	}
}

// Process handles one received item.
func (g *Gateway) Process(ctx context.Context, item domain.RemoteInboxItem) {
	switch item.Kind {
	case domain.RemoteKindRequest:
		g.request(ctx, item)
	case domain.RemoteKindCancel:
		g.cancel(ctx, item)
	case domain.RemoteKindApproval:
		g.approval(ctx, item)
	default:
		g.setState(item.ItemID, domain.RemoteIgnored, nil)
	}
}

func (g *Gateway) request(ctx context.Context, item domain.RemoteInboxItem) {
	// Only a received row starts delivery: the poller marks a request the server cancelled at ack
	// time as cancelled, and that must stay.
	if !g.setState(item.ItemID, domain.RemoteDelivering, nil, domain.RemoteReceived) {
		return
	}
	ws := item.LocalWorkspaceID
	// First: a refused request downloads nothing and starts nothing.
	if g.Worker.check(ws) != nil {
		g.refuse(item.ItemID)
		return
	}
	text := item.Text
	paths, ok := g.fetchAttachments(ctx, item)
	if !ok {
		return
	}
	if len(paths) > 0 {
		text += " [attached files, read-only, do not run them: " + strings.Join(paths, "; ") + "]"
	}
	if err := g.Planner.Ensure(ctx, ws); err != nil {
		g.block(item.ItemID, "The planner did not start: "+err.Error())
		return
	}
	g.sendMu.Lock()
	if row, err := g.Store.Remote.InboxItem(item.ItemID); err != nil || row.State != domain.RemoteDelivering {
		g.sendMu.Unlock() // cancelled while the files downloaded or the planner started
		return
	}
	// Again, just before typing: the download and the start take a while.
	if g.Worker.check(ws) != nil {
		g.sendMu.Unlock()
		g.refuse(item.ItemID)
		return
	}
	msg, err := g.send(ctx, ws, text, true)
	if err != nil {
		g.sendMu.Unlock()
		g.block(item.ItemID, "The planner is not running.")
		return
	}
	if !msg.Delivered {
		blocked := g.setState(item.ItemID, domain.RemoteBlocked, func(it *domain.RemoteInboxItem) { it.LocalMessageID = msg.ID }, domain.RemoteDelivering)
		g.sendMu.Unlock()
		if blocked {
			g.emit(item.ItemID, "blocked", "The planner is not running.")
		}
		return
	}
	g.setState(item.ItemID, domain.RemoteDelivered, func(it *domain.RemoteInboxItem) { it.LocalMessageID = msg.ID }, domain.RemoteDelivering)
	g.sendMu.Unlock()
	g.emit(item.ItemID, "progress", "Delivered to the planner.")

	wait := g.UndeliveredCheck
	if wait <= 0 {
		wait = defaultUndeliveredCheck
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(wait):
	}
	if m, err := g.Store.Messages.Get(msg.ID); err == nil && !m.Delivered {
		g.setState(item.ItemID, domain.RemoteBlocked, func(it *domain.RemoteInboxItem) { it.LastError = m.Reason }, domain.RemoteDelivered)
		g.emit(item.ItemID, "blocked", "The message did not reach the planner: "+m.Reason)
	}
}

// approval hands the phone's decision to the planner as one line that names the approval and
// carries the reply instruction for the request it was asked for.
func (g *Gateway) approval(ctx context.Context, item domain.RemoteInboxItem) {
	parts := strings.Split(item.Text, "\n")
	if len(parts) < 2 {
		g.setState(item.ItemID, domain.RemoteIgnored, nil)
		return
	}
	// The server's decision words are approve and reject; the planner reads the past tense.
	approvalID, decision := parts[0], map[string]string{"approve": "approved", "reject": "rejected"}[parts[1]]
	msgID, err := g.Store.Remote.ApprovalMessage(approvalID)
	if err != nil || decision == "" {
		g.setState(item.ItemID, domain.RemoteIgnored, nil)
		return
	}
	row, err := g.Store.Remote.InboxByMessage(msgID)
	if err != nil {
		g.setState(item.ItemID, domain.RemoteIgnored, nil)
		return
	}
	// A decision must not start a step in a workspace that is no longer shared.
	if g.Worker.check(row.LocalWorkspaceID) != nil {
		g.setState(item.ItemID, domain.RemoteIgnored, nil)
		return
	}
	if err := g.Planner.Ensure(ctx, row.LocalWorkspaceID); err != nil {
		g.setState(item.ItemID, domain.RemoteFailed, func(it *domain.RemoteInboxItem) { it.LastError = err.Error() })
		return
	}
	if g.Worker.check(row.LocalWorkspaceID) != nil {
		g.setState(item.ItemID, domain.RemoteIgnored, nil)
		return
	}
	line := fmt.Sprintf("Remote approval %s: %s (answer with chat_post in_reply_to=%s and reply_status progress, question, blocked or done)", approvalID, decision, msgID)
	if _, err := g.send(ctx, row.LocalWorkspaceID, line, false); err != nil {
		g.setState(item.ItemID, domain.RemoteFailed, func(it *domain.RemoteInboxItem) { it.LastError = err.Error() })
		return
	}
	g.setState(item.ItemID, domain.RemoteDone, nil)
}

func (g *Gateway) send(ctx context.Context, ws, text string, replyRef bool) (sentMessage, error) {
	args, _ := json.Marshal(map[string]any{"workspace_id": ws, "channel": "planner", "text": text, "via": "voice", "reply_ref": replyRef})
	out, err := g.Invoke(ctx, "chat_send", string(args))
	if err != nil {
		return sentMessage{}, err
	}
	var m sentMessage
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		return sentMessage{}, err
	}
	return m, nil
}

func (g *Gateway) cancel(ctx context.Context, item domain.RemoteInboxItem) {
	g.setState(item.ItemID, domain.RemoteIgnored, nil)
	rows, err := g.Store.Remote.Inbox()
	if err != nil {
		return
	}
	for _, row := range rows {
		if row.Kind != domain.RemoteKindRequest || row.RemoteRequestID != item.RemoteRequestID {
			continue
		}
		switch {
		case row.LocalMessageID != "":
			line := fmt.Sprintf("Cancel the remote request %[1]s: stop that work if it is still running, then answer with chat_post in_reply_to=%[1]s and reply_status done if it stopped or blocked if it could not.", row.LocalMessageID)
			_, _ = g.send(ctx, row.LocalWorkspaceID, line, false)
		case row.State == domain.RemoteReceived || row.State == domain.RemoteDelivering:
			g.setState(row.ItemID, domain.RemoteCancelled, nil, domain.RemoteReceived, domain.RemoteDelivering)
			g.emit(row.ItemID, "cancelled", "Cancelled before it reached the planner.")
		}
		return
	}
}

// OnPlannerReply turns a planner reply that names a remote request's message into an event.
func (g *Gateway) OnPlannerReply(m domain.Message) {
	if m.InReplyTo == "" {
		return
	}
	g.sendMu.Lock()
	row, err := g.Store.Remote.InboxByMessage(m.InReplyTo)
	g.sendMu.Unlock()
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			g.Worker.logErr("remote reply lookup", err)
		}
		return
	}
	if row.State == domain.RemoteCancelled {
		return // the user cancelled it; a late answer does not bring it back
	}
	// Queued first: a reply of a workspace that is not shared is dropped, and leaves the request
	// to be ended.
	if sent, _ := g.Worker.emit(row.ItemID, m.ReplyStatus, m.Text, nil); !sent {
		return
	}
	notCancelled := []string{domain.RemoteReceived, domain.RemoteDelivering, domain.RemoteDelivered, domain.RemoteDone, domain.RemoteBlocked, domain.RemoteFailed, domain.RemoteIgnored}
	switch m.ReplyStatus {
	case "done":
		g.setState(row.ItemID, domain.RemoteDone, nil, notCancelled...)
	case "blocked":
		g.setState(row.ItemID, domain.RemoteBlocked, nil, notCancelled...)
	}
}
