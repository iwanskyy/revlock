// Package store is the local SQLite (WAL) index. Code, PRs and issues live in git;
// this database holds operational state: runs, logs, releases, approvals.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS repos (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, local_path TEXT NOT NULL UNIQUE,
  remote TEXT NOT NULL DEFAULT '', last_seq INTEGER NOT NULL DEFAULT 0,
  last_synced_at INTEGER, created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sync_bundles (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, sha256 TEXT NOT NULL,
  applied_at INTEGER NOT NULL, PRIMARY KEY (repo_id, sha256));
CREATE TABLE IF NOT EXISTS ci_runs (
  id TEXT PRIMARY KEY, repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  commit_sha TEXT NOT NULL, branch TEXT NOT NULL, dirty INTEGER NOT NULL DEFAULT 0,
  image TEXT NOT NULL, status TEXT NOT NULL CHECK (status IN ('running','passed','failed','canceled')),
  triggered_by TEXT NOT NULL CHECK (triggered_by IN ('cli','ui','mcp')),
  attestation_id TEXT, error TEXT NOT NULL DEFAULT '', pid INTEGER NOT NULL DEFAULT 0,
  started_at INTEGER NOT NULL, finished_at INTEGER, duration_ms INTEGER);
CREATE INDEX IF NOT EXISTS idx_runs ON ci_runs(repo_id, started_at DESC);
CREATE TABLE IF NOT EXISTS ci_steps (
  id TEXT PRIMARY KEY, run_id TEXT NOT NULL REFERENCES ci_runs(id) ON DELETE CASCADE,
  idx INTEGER NOT NULL, name TEXT NOT NULL, command TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending','running','passed','failed','skipped')),
  exit_code INTEGER, error_extract TEXT NOT NULL DEFAULT '', duration_ms INTEGER);
CREATE INDEX IF NOT EXISTS idx_steps ON ci_steps(run_id, idx);
CREATE TABLE IF NOT EXISTS ci_step_logs (
  step_id TEXT NOT NULL REFERENCES ci_steps(id) ON DELETE CASCADE, seq INTEGER NOT NULL,
  content TEXT NOT NULL, PRIMARY KEY (step_id, seq)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS attestations (
  id TEXT PRIMARY KEY, repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  commit_sha TEXT NOT NULL, signer TEXT NOT NULL, envelope TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS idx_att ON attestations(repo_id, commit_sha, signer);
CREATE TABLE IF NOT EXISTS trusted_keys (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, key_id TEXT NOT NULL,
  owner TEXT NOT NULL, pubkey TEXT NOT NULL, role TEXT NOT NULL, added_at TEXT NOT NULL,
  revoked_at TEXT NOT NULL DEFAULT '', PRIMARY KEY (repo_id, key_id));
CREATE TABLE IF NOT EXISTS releases (
  id TEXT PRIMARY KEY, repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
  version TEXT NOT NULL, env TEXT NOT NULL, action TEXT NOT NULL CHECK (action IN ('ship','rollback')),
  commit_sha TEXT NOT NULL, status TEXT NOT NULL CHECK (status IN ('deploying','healthy','failed','rolled_back')),
  healthcheck_code INTEGER NOT NULL DEFAULT 0, notes TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
  log TEXT NOT NULL DEFAULT '', pid INTEGER NOT NULL DEFAULT 0, started_at INTEGER NOT NULL, finished_at INTEGER);
CREATE INDEX IF NOT EXISTS idx_rel ON releases(repo_id, env, started_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_rel_lock ON releases(repo_id, env) WHERE status='deploying';
CREATE TABLE IF NOT EXISTS versions (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, version TEXT NOT NULL,
  commit_sha TEXT NOT NULL, notes TEXT NOT NULL, artifacts TEXT NOT NULL, created_at TEXT NOT NULL,
  created_by TEXT NOT NULL, PRIMARY KEY (repo_id, version));
CREATE TABLE IF NOT EXISTS environments (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, name TEXT NOT NULL,
  active TEXT NOT NULL, previous TEXT NOT NULL, commit_sha TEXT NOT NULL, deployed_at TEXT NOT NULL,
  deployed_by TEXT NOT NULL, watch_until INTEGER NOT NULL DEFAULT 0, dirty INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, name));
CREATE TABLE IF NOT EXISTS mcp_events (
  id TEXT PRIMARY KEY, repo_id TEXT REFERENCES repos(id) ON DELETE CASCADE,
  client TEXT NOT NULL, tool TEXT NOT NULL, arguments TEXT NOT NULL, impact TEXT NOT NULL DEFAULT '',
  approval TEXT NOT NULL CHECK (approval IN ('auto','pending','approved','rejected','expired')),
  note TEXT NOT NULL DEFAULT '', result TEXT NOT NULL DEFAULT '', is_error INTEGER NOT NULL DEFAULT 0,
  requested_at INTEGER NOT NULL, expires_at INTEGER NOT NULL DEFAULT 0, decided_at INTEGER, duration_ms INTEGER);
CREATE INDEX IF NOT EXISTS idx_mcp ON mcp_events(repo_id, requested_at DESC);
CREATE TABLE IF NOT EXISTS audit (
  seq INTEGER PRIMARY KEY, at INTEGER NOT NULL, repo_id TEXT NOT NULL, who TEXT NOT NULL, kind TEXT NOT NULL,
  what TEXT NOT NULL, mac TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS agent_runs (
  id TEXT PRIMARY KEY, repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, issue TEXT NOT NULL, title TEXT NOT NULL,
  lane TEXT NOT NULL, branch TEXT NOT NULL, agent TEXT NOT NULL, by_whom TEXT NOT NULL, state TEXT NOT NULL, summary TEXT NOT NULL,
  commits TEXT NOT NULL, cost_usd REAL NOT NULL, tokens_in INTEGER NOT NULL, tokens_out INTEGER NOT NULL,
  started_at INTEGER NOT NULL, finished_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_agent_runs ON agent_runs(repo_id, started_at DESC);
CREATE TABLE IF NOT EXISTS agent_lines (
  id INTEGER PRIMARY KEY, run_id TEXT NOT NULL, at INTEGER NOT NULL, kind TEXT NOT NULL, text TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_agent_lines ON agent_lines(run_id, id);
CREATE TABLE IF NOT EXISTS scanned (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, sha TEXT NOT NULL, rules TEXT NOT NULL,
  PRIMARY KEY (repo_id, sha)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS objects (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, kind TEXT NOT NULL, id TEXT NOT NULL,
  sha TEXT NOT NULL, data TEXT NOT NULL, PRIMARY KEY (repo_id, kind, id));
CREATE TABLE IF NOT EXISTS lanes (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, uid TEXT NOT NULL, path TEXT NOT NULL,
  session TEXT NOT NULL DEFAULT '', seen_at INTEGER NOT NULL, read_id TEXT NOT NULL DEFAULT '', PRIMARY KEY (repo_id, uid));
CREATE TABLE IF NOT EXISTS repo_prefs (
  repo_id TEXT PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE, autoland INTEGER NOT NULL DEFAULT 0, live INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS moves (
  repo_id TEXT PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE, github TEXT NOT NULL, seen_at TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS chat_projects (
  repo_id TEXT PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE, draft TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS hidden (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, path TEXT NOT NULL, PRIMARY KEY (repo_id, path));
CREATE TABLE IF NOT EXISTS settled (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, what TEXT NOT NULL, key TEXT NOT NULL, at INTEGER NOT NULL,
  PRIMARY KEY (repo_id, what, key));
CREATE TABLE IF NOT EXISTS job_state (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, id TEXT NOT NULL, last_at INTEGER NOT NULL, issue TEXT NOT NULL,
  note TEXT NOT NULL, PRIMARY KEY (repo_id, id));
CREATE TABLE IF NOT EXISTS answers (
  id TEXT PRIMARY KEY, repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, at INTEGER NOT NULL, text TEXT NOT NULL,
  refs TEXT NOT NULL, outdated TEXT NOT NULL, commit_sha TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS settings (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS later (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, key TEXT NOT NULL, kind TEXT NOT NULL, id TEXT NOT NULL,
  title TEXT NOT NULL, until INTEGER NOT NULL, at INTEGER NOT NULL, PRIMARY KEY (repo_id, key));
CREATE TABLE IF NOT EXISTS thoughts (
  id TEXT PRIMARY KEY, at INTEGER NOT NULL, text TEXT NOT NULL, repo_id TEXT NOT NULL DEFAULT '', issue TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS visits (
  repo_id TEXT PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE, seen INTEGER NOT NULL, since INTEGER NOT NULL,
  view TEXT NOT NULL DEFAULT '', id TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS bundled (
  id INTEGER PRIMARY KEY, at INTEGER NOT NULL, title TEXT NOT NULL, text TEXT NOT NULL, screen TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS github_sent (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, local TEXT NOT NULL, remote INTEGER NOT NULL,
  mark TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY (repo_id, local));
CREATE TABLE IF NOT EXISTS watched (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, lane TEXT NOT NULL, head TEXT NOT NULL,
  state TEXT NOT NULL, note TEXT NOT NULL, title TEXT NOT NULL, at INTEGER NOT NULL, told INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, lane));
CREATE TABLE IF NOT EXISTS tidy (
  repo_id TEXT PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE, at INTEGER NOT NULL, found TEXT NOT NULL, seen INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS tidy_work (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, key TEXT NOT NULL, issue TEXT NOT NULL, PRIMARY KEY (repo_id, key));
CREATE TABLE IF NOT EXISTS effects (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, lane TEXT NOT NULL, head TEXT NOT NULL, at INTEGER NOT NULL,
  state TEXT NOT NULL, note TEXT NOT NULL, pairs TEXT NOT NULL, PRIMARY KEY (repo_id, lane));
CREATE TABLE IF NOT EXISTS let_go (repo_id TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS memory (
  repo_id TEXT PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE, at INTEGER NOT NULL, head TEXT NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS packs (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, lane TEXT NOT NULL, at INTEGER NOT NULL, task TEXT NOT NULL,
  files TEXT NOT NULL, hit INTEGER);
CREATE INDEX IF NOT EXISTS idx_packs ON packs(repo_id, lane);
CREATE TABLE IF NOT EXISTS saved (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, day TEXT NOT NULL, what TEXT NOT NULL, times INTEGER NOT NULL,
  given INTEGER NOT NULL, whole INTEGER NOT NULL, PRIMARY KEY (repo_id, day, what));
CREATE TABLE IF NOT EXISTS guarded (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, what TEXT NOT NULL, thing TEXT NOT NULL, first INTEGER NOT NULL,
  last INTEGER NOT NULL, times INTEGER NOT NULL, note TEXT NOT NULL, PRIMARY KEY (repo_id, what, thing));
CREATE TABLE IF NOT EXISTS advice (id TEXT PRIMARY KEY, at INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS checkup (
  repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, part TEXT NOT NULL, hash TEXT NOT NULL, run TEXT NOT NULL,
  lane TEXT NOT NULL, model TEXT NOT NULL, state TEXT NOT NULL, at INTEGER NOT NULL, PRIMARY KEY (repo_id, part));
CREATE TABLE IF NOT EXISTS rest (
  id TEXT PRIMARY KEY, repo_id TEXT NOT NULL REFERENCES repos(id) ON DELETE CASCADE, lane TEXT NOT NULL, at INTEGER NOT NULL,
  text TEXT NOT NULL, state TEXT NOT NULL);
CREATE VIRTUAL TABLE IF NOT EXISTS objects_fts USING fts5(repo_id UNINDEXED, kind UNINDEXED, id, title, body);
`

type DB struct {
	*sql.DB
}

func Open(path string) (*DB, error) {
	dsn := "file:" + strings.ReplaceAll(strings.ReplaceAll(path, "%", "%25"), "?", "%3F") +
		"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=temp_store(MEMORY)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	d := &DB{db}
	if err := d.allowProjectEvents(); err != nil {
		db.Close()
		return nil, err
	}
	// Columns that came after 0.8.
	for _, col := range [][2]string{{"role", "TEXT NOT NULL DEFAULT ''"}, {"prev", "TEXT NOT NULL DEFAULT ''"}, {"head", "TEXT NOT NULL DEFAULT ''"}, {"merge_sha", "TEXT NOT NULL DEFAULT ''"}, {"goal", "TEXT NOT NULL DEFAULT ''"}, {"budget", "REAL NOT NULL DEFAULT 0"}, {"model", "TEXT NOT NULL DEFAULT ''"}} {
		c := col[0]
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('agent_runs') WHERE name=?`, c).Scan(&n); err != nil {
			db.Close()
			return nil, err
		}
		if n == 0 {
			if _, err := db.Exec(`ALTER TABLE agent_runs ADD COLUMN ` + c + ` ` + col[1]); err != nil && !strings.Contains(err.Error(), "duplicate column") {
				db.Close()
				return nil, err
			}
		}
	}
	return d, nil
}

// Rows runs a query and returns each row as a JSON-friendly map.
func (d *DB) Rows(ctx context.Context, q string, args ...any) ([]map[string]any, error) {
	rows, err := d.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []map[string]any{}
	for rows.Next() {
		vals, ptrs := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := map[string]any{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				vals[i] = string(b)
			}
			m[c] = vals[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

var (
	idMu   sync.Mutex
	lastMS uint64
	idSeq  uint16
	enc    = base32.NewEncoding("0123456789abcdefghjkmnpqrstvwxyz").WithPadding(base32.NoPadding)
)

// IDAt returns the same sortable id for the same moment and seed, so importing something twice adds nothing.
func IDAt(t time.Time, seed string) string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(t.UnixMilli())<<16)
	h := sha256.Sum256([]byte(seed))
	copy(b[8:], h[:])
	return enc.EncodeToString(b[:])
}

// NewID returns a time-sortable unique id: 48-bit ms, 16-bit sequence, 64 random bits.
func NewID() string {
	idMu.Lock()
	ms := uint64(time.Now().UnixMilli())
	if ms <= lastMS {
		ms = lastMS
		idSeq++
	} else {
		lastMS, idSeq = ms, 0
	}
	seq := idSeq
	idMu.Unlock()
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], ms<<16|uint64(seq))
	rand.Read(b[8:])
	return enc.EncodeToString(b[:])
}
