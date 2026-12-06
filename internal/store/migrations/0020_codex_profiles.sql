-- Give existing workspaces the same Codex launch profile as new workspaces.
INSERT INTO launch_profiles (id, created_at, updated_at, workspace_id, name, command)
SELECT lower(hex(randomblob(16))), strftime('%Y-%m-%dT%H:%M:%fZ', 'now'),
       strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), w.id, 'codex', 'codex'
FROM workspaces w
WHERE (EXISTS (SELECT 1 FROM settings WHERE key = 'launch_profiles_seeded')
       OR EXISTS (SELECT 1 FROM launch_profiles p WHERE p.workspace_id = w.id))
AND NOT EXISTS (SELECT 1 FROM launch_profiles p
                  WHERE p.workspace_id = w.id AND lower(p.name) = 'codex');

ALTER TABLE sessions ADD COLUMN codex_thread_id TEXT NOT NULL DEFAULT '';
