-- Workspaces the user hid from other surfaces. A row means hidden; no row means shared, so a new
-- workspace is shared.
CREATE TABLE workspace_hidden (
  workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
  created_at TEXT NOT NULL
);
