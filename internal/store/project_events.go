package store

// allowProjectEvents lets the same gate record calls made before any project
// exists. A NULL scope is not a fake repository and keeps the foreign key for
// all calls that do belong to a project.
func (d *DB) allowProjectEvents() error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var required int
	if err := tx.QueryRow(`SELECT "notnull" FROM pragma_table_info('mcp_events') WHERE name='repo_id'`).Scan(&required); err != nil {
		return err
	}
	if required != 0 {
		// SQLite cannot drop NOT NULL in place. Rebuild transactionally, keeping
		// every event (including pending decisions) and its existing values.
		if _, err := tx.Exec(`
CREATE TABLE mcp_events_unscoped (
  id TEXT PRIMARY KEY, repo_id TEXT REFERENCES repos(id) ON DELETE CASCADE,
  client TEXT NOT NULL, tool TEXT NOT NULL, arguments TEXT NOT NULL, impact TEXT NOT NULL DEFAULT '',
  approval TEXT NOT NULL CHECK (approval IN ('auto','pending','approved','rejected','expired')),
  note TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '', is_error INTEGER NOT NULL DEFAULT 0,
  requested_at INTEGER NOT NULL, expires_at INTEGER NOT NULL DEFAULT 0, decided_at INTEGER, duration_ms INTEGER);
INSERT INTO mcp_events_unscoped
  (id,repo_id,client,tool,arguments,impact,approval,note,result,is_error,requested_at,expires_at,decided_at,duration_ms)
SELECT id,repo_id,client,tool,arguments,impact,approval,note,result,is_error,requested_at,expires_at,decided_at,duration_ms FROM mcp_events;
DROP TABLE mcp_events;
ALTER TABLE mcp_events_unscoped RENAME TO mcp_events;
CREATE INDEX idx_mcp ON mcp_events(repo_id, requested_at DESC);`); err != nil {
			return err
		}
	}
	return tx.Commit()
}
