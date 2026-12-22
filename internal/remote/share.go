package remote

import (
	"errors"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/share"
	"github.com/GabiHert/hadron/internal/store"
)

// notSharedText is all that is said about a workspace that is not shared: no id and no name.
const notSharedText = "This workspace is not available for remote requests."

// check returns share.ErrNotShared unless the workspace is shared at this moment.
func (w *Worker) check(workspaceID string) error {
	return (&share.Service{Store: w.cfg.Store}).Check(workspaceID)
}

// refuse ends a request whose workspace is not shared: the row is blocked and one blocked event is
// queued, once. A row the server cancelled stays as it is, and so does one already answered with
// done, unless unsent says that answer never left this Mac.
func (w *Worker) refuse(itemID string, unsent bool) error {
	queued := false
	err := w.cfg.Store.Tx(func(tx *store.Store) error {
		it, err := tx.Remote.InboxItem(itemID)
		if err != nil {
			return err
		}
		if it.State == domain.RemoteCancelled || it.LastError == notSharedText || (it.State == domain.RemoteDone && !unsent) {
			return nil
		}
		it.State, it.LastError = domain.RemoteBlocked, notSharedText
		if err := tx.Remote.UpdateInbox(&it); err != nil {
			return err
		}
		queued = true
		return tx.Remote.EnqueueEvent(itemID, &domain.RemoteEvent{Kind: "blocked", Text: notSharedText})
	})
	if err == nil && queued {
		poke(w.emitWake)
	}
	return err
}

// mayLeave says whether a queued event may still go to the server: its workspace is shared, or it
// says nothing about it.
func mayLeave(e domain.RemoteEvent, row domain.RemoteInboxItem, shared map[string]bool) bool {
	return shared[row.LocalWorkspaceID] || e.Kind == "cancelled" || (e.Kind == "blocked" && e.Text == notSharedText)
}

// holdBack removes the due events of workspaces that stopped being shared since they were queued,
// and ends their requests. It returns the events to send and whether any was removed. When the
// store cannot be read it sends nothing and keeps everything for later.
func (w *Worker) holdBack(due []domain.RemoteEvent) ([]domain.RemoteEvent, bool, error) {
	list, err := (&share.Service{Store: w.cfg.Store}).Shared()
	if err != nil {
		return nil, false, err
	}
	shared := map[string]bool{}
	for _, ws := range list {
		shared[ws.ID] = true
	}
	var out []domain.RemoteEvent
	removed := false
	for _, e := range due {
		row, err := w.cfg.Store.Remote.RequestItem(e.RemoteRequestID)
		// With no request row the workspace is unknown, so the event is not sent.
		orphan := errors.Is(err, store.ErrNotFound)
		if err != nil && !orphan {
			return nil, removed, err
		}
		if !orphan && mayLeave(e, row, shared) {
			out = append(out, e)
			continue
		}
		if err := w.cfg.Store.Remote.DeleteEvents(e.EventID); err != nil {
			return nil, removed, err
		}
		removed = true
		if orphan {
			continue
		}
		if err := w.refuse(row.ItemID, true); err != nil {
			return nil, removed, err
		}
	}
	return out, removed, nil
}

// stillShared returns share.ErrNotShared, and ends the request, when its workspace is not shared.
func (w *Worker) stillShared(row domain.RemoteInboxItem) error {
	err := w.check(row.LocalWorkspaceID)
	if err != nil {
		if rerr := w.refuse(row.ItemID, false); rerr != nil {
			w.logErr("remote refuse", rerr)
		}
	}
	return err
}
