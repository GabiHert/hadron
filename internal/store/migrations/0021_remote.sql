-- Remote requests: what the mailbox server delivered, and the events owed back to it.
CREATE TABLE remote_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  enabled INTEGER NOT NULL DEFAULT 0,
  device_id TEXT NOT NULL DEFAULT '',
  remote_workspace_id TEXT NOT NULL DEFAULT '',
  remote_workspace_name TEXT NOT NULL DEFAULT '',
  local_workspace_id TEXT NOT NULL DEFAULT '',
  paired_at TEXT NOT NULL DEFAULT '',
  last_ok_at TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  manifest_hash TEXT NOT NULL DEFAULT '',
  manifest_published_at TEXT NOT NULL DEFAULT ''
);
INSERT INTO remote_state (id) VALUES (1);
CREATE TABLE remote_inbox (
  item_id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,                 -- request | cancel | approval
  remote_request_id TEXT NOT NULL,
  lease_id TEXT NOT NULL,
  local_workspace_id TEXT NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  attachments TEXT NOT NULL DEFAULT '[]',
  state TEXT NOT NULL,                -- received | delivering | delivered | done | blocked | failed | cancelled | ignored
  local_message_id TEXT NOT NULL DEFAULT '',
  acked_at TEXT NOT NULL DEFAULT '',
  next_seq INTEGER NOT NULL DEFAULT 1,
  last_error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX remote_inbox_state ON remote_inbox(state, created_at);
CREATE INDEX remote_inbox_request ON remote_inbox(remote_request_id);
CREATE UNIQUE INDEX remote_inbox_message ON remote_inbox(local_message_id) WHERE local_message_id <> '';
CREATE TABLE remote_outbox (
  event_id TEXT PRIMARY KEY,
  remote_request_id TEXT NOT NULL,
  sequence INTEGER NOT NULL,
  kind TEXT NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  file_ids TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at TEXT NOT NULL,
  last_error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX remote_outbox_due ON remote_outbox(next_attempt_at);
