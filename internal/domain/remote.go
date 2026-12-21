package domain

import (
	"encoding/json"
	"time"
)

// Inbox item kinds.
const (
	RemoteKindRequest  = "request"
	RemoteKindCancel   = "cancel"
	RemoteKindApproval = "approval"
)

// Inbox item states.
const (
	RemoteReceived   = "received"
	RemoteDelivering = "delivering"
	RemoteDelivered  = "delivered"
	RemoteDone       = "done"
	RemoteBlocked    = "blocked"
	RemoteFailed     = "failed"
	RemoteCancelled  = "cancelled"
	RemoteIgnored    = "ignored"
)

// RemoteState is the single row that says whether this Hadron is paired with a mailbox.
type RemoteState struct {
	Enabled             bool      `json:"enabled"`
	DeviceID            string    `json:"device_id"`
	RemoteWorkspaceID   string    `json:"remote_workspace_id"`
	RemoteWorkspaceName string    `json:"remote_workspace_name"`
	LocalWorkspaceID    string    `json:"local_workspace_id"`
	PairedAt            time.Time `json:"paired_at"`
	LastOKAt            time.Time `json:"last_ok_at"`
	LastError           string    `json:"last_error"`
	ManifestHash        string    `json:"manifest_hash"`
	ManifestPublishedAt time.Time `json:"manifest_published_at"`
}

// RemoteAttachment is a file the phone sent with a request.
type RemoteAttachment struct {
	FileID string `json:"file_id"`
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// RemoteInboxItem is one thing the mailbox delivered.
type RemoteInboxItem struct {
	ItemID           string             `json:"item_id"`
	Kind             string             `json:"kind"`
	RemoteRequestID  string             `json:"remote_request_id"`
	LeaseID          string             `json:"lease_id"`
	LocalWorkspaceID string             `json:"local_workspace_id"`
	Text             string             `json:"text"`
	Attachments      []RemoteAttachment `json:"attachments"`
	State            string             `json:"state"`
	LocalMessageID   string             `json:"local_message_id"`
	AckedAt          time.Time          `json:"acked_at"`
	NextSeq          int                `json:"next_seq"`
	LastError        string             `json:"last_error"`
	CreatedAt        time.Time          `json:"created_at"`
	UpdatedAt        time.Time          `json:"updated_at"`
}

// RemoteEvent is an update owed back to the mailbox.
type RemoteEvent struct {
	EventID         string   `json:"event_id"`
	RemoteRequestID string   `json:"remote_request_id"`
	Sequence        int      `json:"sequence"`
	Kind            string   `json:"kind"`
	Text            string   `json:"text"`
	FileIDs         []string `json:"file_ids"`
	// Approval is set on an approval_required event.
	Approval      *RemoteApproval `json:"approval,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	Attempts      int             `json:"attempts"`
	NextAttemptAt time.Time       `json:"next_attempt_at"`
	LastError     string          `json:"last_error"`
}

// RemoteApproval is what an approval_required event asks the phone to approve.
type RemoteApproval struct {
	ApprovalID       string          `json:"approval_id"`
	Operation        string          `json:"operation"`
	Params           json.RawMessage `json:"params"`
	ExpiresInSeconds int             `json:"expires_in_seconds"`
}
