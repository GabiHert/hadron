package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
}

// sentMessage is the part of a chat_send result the gateway reads.
type sentMessage struct {
	ID        string `json:"id"`
	Delivered bool   `json:"delivered"`
	Reason    string `json:"reason"`
}

// setState re-reads the row and sets its state; from, when given, limits it to rows in those states.
func (g *Gateway) setState(itemID, state string, edit func(*domain.RemoteInboxItem), from ...string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	it, err := g.Store.Remote.InboxItem(itemID)
	if err != nil {
		return
	}
	if len(from) > 0 {
		ok := false
		for _, s := range from {
			ok = ok || it.State == s
		}
		if !ok {
			return
		}
	}
	it.State = state
	if edit != nil {
		edit(&it)
	}
	_ = g.Store.Remote.UpdateInbox(&it)
}

func (g *Gateway) emit(itemID, kind, text string) {
	_ = g.Worker.Emit(itemID, kind, text, nil)
}

func (g *Gateway) block(itemID, text string) {
	g.setState(itemID, domain.RemoteBlocked, func(it *domain.RemoteInboxItem) { it.LastError = text })
	g.emit(itemID, "blocked", text)
}

// Process handles one received item.
func (g *Gateway) Process(ctx context.Context, item domain.RemoteInboxItem) {
	switch item.Kind {
	case domain.RemoteKindRequest:
		g.request(ctx, item)
	case domain.RemoteKindCancel:
		g.cancel(ctx, item)
	default:
		g.setState(item.ItemID, domain.RemoteIgnored, nil)
	}
}

func (g *Gateway) request(ctx context.Context, item domain.RemoteInboxItem) {
	g.setState(item.ItemID, domain.RemoteDelivering, nil)
	ws := item.LocalWorkspaceID
	if _, err := g.Store.Workspaces.Get(ws); err != nil {
		g.block(item.ItemID, "The workspace this Hadron was paired with no longer exists.")
		return
	}
	if err := g.Planner.Ensure(ctx, ws); err != nil {
		g.block(item.ItemID, "The planner did not start: "+err.Error())
		return
	}
	msg, err := g.send(ctx, ws, item.Text, true)
	if err != nil {
		g.block(item.ItemID, "The planner is not running.")
		return
	}
	if !msg.Delivered {
		g.setState(item.ItemID, domain.RemoteBlocked, func(it *domain.RemoteInboxItem) { it.LocalMessageID = msg.ID })
		g.emit(item.ItemID, "blocked", "The planner is not running.")
		return
	}
	g.setState(item.ItemID, domain.RemoteDelivered, func(it *domain.RemoteInboxItem) { it.LocalMessageID = msg.ID }, domain.RemoteDelivering)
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
	row, err := g.Store.Remote.InboxByMessage(m.InReplyTo)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			g.Worker.logErr("remote reply lookup", err)
		}
		return
	}
	switch m.ReplyStatus {
	case "done":
		g.setState(row.ItemID, domain.RemoteDone, nil)
	case "blocked":
		g.setState(row.ItemID, domain.RemoteBlocked, nil)
	}
	_ = g.Worker.Emit(row.ItemID, m.ReplyStatus, m.Text, nil)
}
