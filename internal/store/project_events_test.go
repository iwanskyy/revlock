package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
)

func TestProjectEventsUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// The previous schema requires every event to have a repository.
	if _, err := db.Exec(`
CREATE TABLE repos (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, local_path TEXT NOT NULL UNIQUE,
  remote TEXT NOT NULL DEFAULT '', last_seq INTEGER NOT NULL DEFAULT 0,
  last_synced_at INTEGER, created_at INTEGER NOT NULL);
CREATE TABLE mcp_events (
  id TEXT PRIMARY KEY, repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  client TEXT NOT NULL, tool TEXT NOT NULL, arguments TEXT NOT NULL, impact TEXT NOT NULL DEFAULT '',
  approval TEXT NOT NULL CHECK (approval IN ('auto','pending','approved','rejected','expired')),
  note TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '', is_error INTEGER NOT NULL DEFAULT 0,
  requested_at INTEGER NOT NULL, expires_at INTEGER NOT NULL DEFAULT 0, decided_at INTEGER, duration_ms INTEGER);
CREATE INDEX idx_mcp ON mcp_events(repo_id, requested_at DESC);
INSERT INTO repos(id,name,local_path,created_at) VALUES('r','fixture','/fixture',1);
INSERT INTO mcp_events VALUES('pending','r','agent','work_start','{}','request','pending','note','',0,11,22,NULL,NULL);
INSERT INTO mcp_events VALUES('finished','r','agent','work_say','{"message":"fixture"}','impact','approved','decision','result',1,1,2,3,4);`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	old := &DB{db}
	want, err := old.Rows(context.Background(), `SELECT * FROM mcp_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	for range 2 { // reopening must be idempotent too
		d, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.Rows(context.Background(), `SELECT * FROM mcp_events ORDER BY id`)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("events changed during upgrade: got %+v, want %+v, err %v", got, want, err)
		}
		var count int
		if err := d.QueryRow(`SELECT COUNT(*) FROM pragma_index_list('mcp_events') WHERE name='idx_mcp'`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("missing event index: %d, %v", count, err)
		}
		d.Close()
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO mcp_events(id,repo_id,client,tool,arguments,approval,requested_at) VALUES('bootstrap',NULL,'agent','project_add','{}','pending',33)`); err != nil {
		t.Fatal("outside-project event was not accepted:", err)
	}
	if _, err := d.Exec(`INSERT INTO mcp_events(id,repo_id,client,tool,arguments,approval,requested_at) VALUES('bad','missing','agent','project_add','{}','auto',33)`); err == nil {
		t.Fatal("repository foreign key no longer enforced")
	}
	if _, err := d.Exec(`DELETE FROM repos WHERE id='r'`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := d.QueryRow(`SELECT COUNT(*) FROM mcp_events`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("cascade removed the unscoped event or kept scoped events: %d, %v", count, err)
	}
}
