-- An event can ask the phone to approve a step, and the approvals this Hadron asked for are kept
-- so a decision that comes back can be matched to its request.
ALTER TABLE remote_outbox ADD COLUMN approval TEXT NOT NULL DEFAULT '';
CREATE TABLE remote_approvals (
  approval_id TEXT PRIMARY KEY,
  item_id TEXT NOT NULL,
  local_message_id TEXT NOT NULL,
  created_at TEXT NOT NULL
);
