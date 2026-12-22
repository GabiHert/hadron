package store

import (
	"strings"
	"time"

	"github.com/GabiHert/hadron/internal/domain"
)

// Remote is the repo for the remote-request inbox, outbox and pairing state.
type Remote struct{ s *Store }

// State returns the single pairing row.
func (r *Remote) State() (domain.RemoteState, error) {
	var st domain.RemoteState
	var en int
	var paired, lastOK, pub string
	err := r.s.q.QueryRow(`SELECT enabled, device_id, remote_workspace_id, remote_workspace_name, local_workspace_id, paired_at, last_ok_at, last_error, manifest_hash, manifest_published_at FROM remote_state WHERE id = 1`).
		Scan(&en, &st.DeviceID, &st.RemoteWorkspaceID, &st.RemoteWorkspaceName, &st.LocalWorkspaceID, &paired, &lastOK, &st.LastError, &st.ManifestHash, &pub)
	st.Enabled = en == 1
	st.PairedAt, st.LastOKAt, st.ManifestPublishedAt = parseTS(paired), parseTS(lastOK), parseTS(pub)
	return st, mapErr(err)
}

func tsOrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

// SaveState replaces the pairing row.
func (r *Remote) SaveState(st domain.RemoteState) error {
	_, err := r.s.q.Exec(`UPDATE remote_state SET enabled=?, device_id=?, remote_workspace_id=?, remote_workspace_name=?, local_workspace_id=?, paired_at=?, last_ok_at=?, last_error=?, manifest_hash=?, manifest_published_at=? WHERE id = 1`,
		b2i(st.Enabled), st.DeviceID, st.RemoteWorkspaceID, st.RemoteWorkspaceName, st.LocalWorkspaceID, tsOrEmpty(st.PairedAt), tsOrEmpty(st.LastOKAt), st.LastError, st.ManifestHash, tsOrEmpty(st.ManifestPublishedAt))
	return mapErr(err)
}

const inboxCols = `item_id, kind, remote_request_id, lease_id, local_workspace_id, text, attachments, state, local_message_id, acked_at, next_seq, last_error, created_at, updated_at`

func scanInbox(r scanner) (domain.RemoteInboxItem, error) {
	var it domain.RemoteInboxItem
	var att, acked, cr, up string
	err := r.Scan(&it.ItemID, &it.Kind, &it.RemoteRequestID, &it.LeaseID, &it.LocalWorkspaceID, &it.Text, &att, &it.State, &it.LocalMessageID, &acked, &it.NextSeq, &it.LastError, &cr, &up)
	it.Attachments = []domain.RemoteAttachment{}
	fromJSON(att, &it.Attachments)
	it.AckedAt, it.CreatedAt, it.UpdatedAt = parseTS(acked), parseTS(cr), parseTS(up)
	return it, err
}

// InsertInbox stores a delivered item once per item_id. A repeat only refreshes the lease and
// reports inserted=false.
func (r *Remote) InsertInbox(it *domain.RemoteInboxItem) (bool, error) {
	now := time.Now().UTC()
	if it.CreatedAt.IsZero() {
		it.CreatedAt = now
	}
	it.UpdatedAt = now
	if it.State == "" {
		it.State = domain.RemoteReceived
	}
	if it.NextSeq == 0 {
		it.NextSeq = 1
	}
	if it.Attachments == nil {
		it.Attachments = []domain.RemoteAttachment{}
	}
	res, err := r.s.q.Exec(`INSERT INTO remote_inbox (`+inboxCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(item_id) DO NOTHING`,
		it.ItemID, it.Kind, it.RemoteRequestID, it.LeaseID, it.LocalWorkspaceID, it.Text, toJSON(it.Attachments), it.State, it.LocalMessageID, tsOrEmpty(it.AckedAt), it.NextSeq, it.LastError, ts(it.CreatedAt), ts(it.UpdatedAt))
	if err != nil {
		return false, mapErr(err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return true, nil
	}
	_, err = r.s.q.Exec(`UPDATE remote_inbox SET lease_id = ? WHERE item_id = ?`, it.LeaseID, it.ItemID)
	return false, mapErr(err)
}

// Inbox lists items in arrival order, only those in the given states when any are named.
func (r *Remote) Inbox(states ...string) ([]domain.RemoteInboxItem, error) {
	q := `SELECT ` + inboxCols + ` FROM remote_inbox`
	args := []any{}
	if len(states) > 0 {
		q += ` WHERE state IN (?` + strings.Repeat(",?", len(states)-1) + `)`
		for _, s := range states {
			args = append(args, s)
		}
	}
	rows, err := r.s.q.Query(q+` ORDER BY created_at, rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RemoteInboxItem{}
	for rows.Next() {
		it, err := scanInbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// InboxItem returns one item.
func (r *Remote) InboxItem(itemID string) (domain.RemoteInboxItem, error) {
	it, err := scanInbox(r.s.q.QueryRow(`SELECT `+inboxCols+` FROM remote_inbox WHERE item_id = ?`, itemID))
	return it, mapErr(err)
}

// InboxByMessage finds the item that became a local chat message.
func (r *Remote) InboxByMessage(localMessageID string) (domain.RemoteInboxItem, error) {
	if localMessageID == "" {
		return domain.RemoteInboxItem{}, ErrNotFound
	}
	it, err := scanInbox(r.s.q.QueryRow(`SELECT `+inboxCols+` FROM remote_inbox WHERE local_message_id = ?`, localMessageID))
	return it, mapErr(err)
}

// RequestItem returns the request row of a remote request.
func (r *Remote) RequestItem(remoteRequestID string) (domain.RemoteInboxItem, error) {
	it, err := scanInbox(r.s.q.QueryRow(`SELECT `+inboxCols+` FROM remote_inbox WHERE remote_request_id = ? AND kind = ? ORDER BY created_at, rowid LIMIT 1`, remoteRequestID, domain.RemoteKindRequest))
	return it, mapErr(err)
}

// UpdateInbox writes the mutable columns of an item.
func (r *Remote) UpdateInbox(it *domain.RemoteInboxItem) error {
	it.UpdatedAt = time.Now().UTC()
	res, err := r.s.q.Exec(`UPDATE remote_inbox SET lease_id=?, local_workspace_id=?, text=?, attachments=?, state=?, local_message_id=?, acked_at=?, next_seq=?, last_error=?, updated_at=? WHERE item_id=?`,
		it.LeaseID, it.LocalWorkspaceID, it.Text, toJSON(it.Attachments), it.State, it.LocalMessageID, tsOrEmpty(it.AckedAt), it.NextSeq, it.LastError, ts(it.UpdatedAt), it.ItemID)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// EnqueueEvent queues an event for the item's request, taking the next per-request sequence from
// the item. Call it inside Tx.
func (r *Remote) EnqueueEvent(itemID string, ev *domain.RemoteEvent) error {
	var reqID string
	var seq int
	if err := r.s.q.QueryRow(`SELECT remote_request_id, next_seq FROM remote_inbox WHERE item_id = ?`, itemID).Scan(&reqID, &seq); err != nil {
		return mapErr(err)
	}
	if _, err := r.s.q.Exec(`UPDATE remote_inbox SET next_seq = next_seq + 1 WHERE item_id = ?`, itemID); err != nil {
		return err
	}
	now := time.Now().UTC()
	if ev.EventID == "" {
		ev.EventID = newID()
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = now
	}
	ev.RemoteRequestID, ev.Sequence = reqID, seq
	if ev.NextAttemptAt.IsZero() {
		ev.NextAttemptAt = now
	}
	if ev.FileIDs == nil {
		ev.FileIDs = []string{}
	}
	approval := ""
	if ev.Approval != nil {
		approval = toJSON(ev.Approval)
	}
	_, err := r.s.q.Exec(`INSERT INTO remote_outbox (event_id, remote_request_id, sequence, kind, text, file_ids, created_at, attempts, next_attempt_at, last_error, approval) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		ev.EventID, ev.RemoteRequestID, ev.Sequence, ev.Kind, ev.Text, toJSON(ev.FileIDs), ts(ev.CreatedAt), ev.Attempts, ts(ev.NextAttemptAt), ev.LastError, approval)
	return mapErr(err)
}

// DueEvents lists events whose next attempt is at or before now, oldest first.
func (r *Remote) DueEvents(now time.Time, limit int) ([]domain.RemoteEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.s.q.Query(`SELECT event_id, remote_request_id, sequence, kind, text, file_ids, created_at, attempts, next_attempt_at, last_error, approval FROM remote_outbox WHERE next_attempt_at <= ? ORDER BY remote_request_id, sequence LIMIT ?`, ts(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.RemoteEvent{}
	for rows.Next() {
		var e domain.RemoteEvent
		var files, cr, na, approval string
		if err := rows.Scan(&e.EventID, &e.RemoteRequestID, &e.Sequence, &e.Kind, &e.Text, &files, &cr, &e.Attempts, &na, &e.LastError, &approval); err != nil {
			return nil, err
		}
		if approval != "" {
			e.Approval = &domain.RemoteApproval{}
			fromJSON(approval, e.Approval)
		}
		e.FileIDs = []string{}
		fromJSON(files, &e.FileIDs)
		e.CreatedAt, e.NextAttemptAt = parseTS(cr), parseTS(na)
		out = append(out, e)
	}
	return out, rows.Err()
}

// RetryEvent records a failed attempt and when to try again.
func (r *Remote) RetryEvent(eventID string, attempts int, next time.Time, lastErr string) error {
	_, err := r.s.q.Exec(`UPDATE remote_outbox SET attempts=?, next_attempt_at=?, last_error=? WHERE event_id=?`, attempts, ts(next), lastErr, eventID)
	return mapErr(err)
}

// DeleteEvents removes events the server accepted.
func (r *Remote) DeleteEvents(ids ...string) error {
	for _, id := range ids {
		if _, err := r.s.q.Exec(`DELETE FROM remote_outbox WHERE event_id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

// AddApproval records an approval this Hadron asked the phone for. Call it inside Tx.
func (r *Remote) AddApproval(approvalID, itemID, localMessageID string) error {
	_, err := r.s.q.Exec(`INSERT INTO remote_approvals (approval_id, item_id, local_message_id, created_at) VALUES (?,?,?,?)`,
		approvalID, itemID, localMessageID, ts(time.Now().UTC()))
	return mapErr(err)
}

// ApprovalMessage returns the local message id of the request an approval was asked for, or
// ErrNotFound when this Hadron never asked for it.
func (r *Remote) ApprovalMessage(approvalID string) (string, error) {
	var id string
	err := r.s.q.QueryRow(`SELECT local_message_id FROM remote_approvals WHERE approval_id = ?`, approvalID).Scan(&id)
	return id, mapErr(err)
}
