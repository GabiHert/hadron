package store

// HiddenIDs returns the ids of the hidden workspaces.
func (r *Workspaces) HiddenIDs() (map[string]bool, error) {
	rows, err := r.s.q.Query(`SELECT workspace_id FROM workspace_hidden`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// IsHidden says whether the workspace is hidden.
func (r *Workspaces) IsHidden(id string) (bool, error) {
	var n int
	err := r.s.q.QueryRow(`SELECT COUNT(*) FROM workspace_hidden WHERE workspace_id = ?`, id).Scan(&n)
	return n > 0, err
}

// SetHidden hides or shows a workspace. Hiding one that does not exist fails.
func (r *Workspaces) SetHidden(id string, hidden bool) error {
	if !hidden {
		_, err := r.s.q.Exec(`DELETE FROM workspace_hidden WHERE workspace_id = ?`, id)
		return err
	}
	_, err := r.s.q.Exec(`INSERT INTO workspace_hidden (workspace_id, created_at) VALUES (?, ?) ON CONFLICT(workspace_id) DO NOTHING`, id, ts(now()))
	return mapErr(err)
}
