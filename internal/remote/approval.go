package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/GabiHert/hadron/internal/domain"
	"github.com/GabiHert/hadron/internal/store"
)

// approvalExpiresIn is how long the phone has to decide.
const approvalExpiresIn = 300

// RequestApproval asks the phone to approve a sensitive step of a remote request. inReplyTo is the
// local message id of a request that is still open; it returns at once, and the decision comes
// back later as an approval item.
func (w *Worker) RequestApproval(ctx context.Context, inReplyTo, operation string, params json.RawMessage, summary string) (string, error) {
	if !w.available() {
		return "", errors.New(unavailableReason)
	}
	row, err := w.cfg.Store.Remote.InboxByMessage(inReplyTo)
	if err == nil && row.Kind == domain.RemoteKindRequest {
		if serr := w.stillShared(row); serr != nil {
			return "", serr
		}
	}
	if err != nil || row.Kind != domain.RemoteKindRequest || row.State != domain.RemoteDelivered {
		return "", fmt.Errorf("not_a_remote_request: %q is not the message of a remote request that is still open", inReplyTo)
	}
	if len(params) == 0 {
		params = json.RawMessage(`{}`)
	}
	approvalID := uuid.NewString()
	ev := &domain.RemoteEvent{Kind: "approval_required", Text: summary, Approval: &domain.RemoteApproval{
		ApprovalID: approvalID, Operation: operation, Params: params, ExpiresInSeconds: approvalExpiresIn}}
	err = w.cfg.Store.Tx(func(tx *store.Store) error {
		if err := tx.Remote.AddApproval(approvalID, row.ItemID, row.LocalMessageID); err != nil {
			return err
		}
		return tx.Remote.EnqueueEvent(row.ItemID, ev)
	})
	if err != nil {
		return "", err
	}
	poke(w.emitWake)
	return approvalID, nil
}
