package schema

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func migrationDB(t *testing.T) (string, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.db")
	db, err := sql.Open("sqlite", uri(path, ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);
		INSERT INTO users VALUES(1,'a@b'),(2,'c@d');`); err != nil {
		t.Fatal(err)
	}
	return path, db
}

func TestApplySavepointRollback(t *testing.T) {
	for _, rollback := range []string{"ROLLBACK TO probe", `rollback transaction to savepoint "probe"`} {
		t.Run(rollback, func(t *testing.T) {
			path, db := migrationDB(t)
			err := Apply(context.Background(), path, []File{{"002.sql", `
				BEGIN;
				ALTER TABLE users ADD COLUMN note TEXT;
				SAVEPOINT "probe";
				DELETE FROM users;
				` + rollback + `;
				RELEASE SAVEPOINT probe;
				UPDATE users SET note='kept';
				COMMIT;`}})
			if err != nil {
				t.Fatal(err)
			}
			var rows int
			if err := db.QueryRow(`SELECT count(*) FROM users WHERE note='kept'`).Scan(&rows); err != nil || rows != 2 {
				t.Fatalf("ROLLBACK TO must retain both rows, got %d: %v", rows, err)
			}
		})
	}
}

func TestApplyFullRollbackRefusedBeforeChanges(t *testing.T) {
	for _, rollback := range []string{"ROLLBACK", "ROLLBACK TRANSACTION", "/* comment */ rollback /* end */"} {
		t.Run(rollback, func(t *testing.T) {
			path, db := migrationDB(t)
			err := Apply(context.Background(), path, []File{
				{"002.sql", `ALTER TABLE users ADD COLUMN note TEXT; UPDATE users SET email='changed';`},
				{"003.sql", `BEGIN; DELETE FROM users; ` + rollback + `; CREATE TABLE later(id);`},
			})
			if err == nil || !strings.Contains(err.Error(), "003.sql") || !strings.Contains(err.Error(), "ROLLBACK") {
				t.Fatalf("expected a named refusal for whole-transaction ROLLBACK, got %v", err)
			}
			var rows int
			if err := db.QueryRow(`SELECT count(*) FROM users WHERE email IN ('a@b','c@d')`).Scan(&rows); err != nil || rows != 2 {
				t.Fatalf("refusal changed original rows: %d, %v", rows, err)
			}
			if _, err := db.Exec(`SELECT note FROM users`); err == nil {
				t.Fatal("an earlier file changed the schema despite refusal")
			}
			if _, err := db.Exec(`SELECT * FROM later`); err == nil {
				t.Fatal("statements after ROLLBACK were applied")
			}
		})
	}
}

func TestApplySavepointFailureIsAtomic(t *testing.T) {
	for _, tail := range []string{
		`ROLLBACK TO missing`,
		`RELEASE probe; INSERT INTO missing VALUES(1)`,
		`SAVEPOINT nested; DELETE FROM users; ROLLBACK TO probe; RELEASE probe; INSERT INTO missing VALUES(1)`,
	} {
		t.Run(tail, func(t *testing.T) {
			path, db := migrationDB(t)
			err := Apply(context.Background(), path, []File{{"002.sql", `
				ALTER TABLE users ADD COLUMN note TEXT;
				SAVEPOINT probe;
				DELETE FROM users WHERE id=1;
				` + tail}})
			if err == nil {
				t.Fatal("invalid migration was accepted")
			}
			var rows int
			if err := db.QueryRow(`SELECT count(*) FROM users`).Scan(&rows); err != nil || rows != 2 {
				t.Fatalf("failed migration changed rows: %d, %v", rows, err)
			}
			if _, err := db.Exec(`SELECT note FROM users`); err == nil {
				t.Fatal("failed migration changed schema")
			}
		})
	}
}

func TestApplySavepointCannotCrossTransactionBoundary(t *testing.T) {
	for _, boundary := range []string{"COMMIT", "END TRANSACTION", "BEGIN"} {
		t.Run(boundary, func(t *testing.T) {
			path, db := migrationDB(t)
			err := Apply(context.Background(), path, []File{{"002.sql", `
				SAVEPOINT probe; DELETE FROM users; ` + boundary + `; ROLLBACK TO probe;`}})
			if err == nil {
				t.Fatal("stripping a transaction boundary changed the meaning of ROLLBACK TO")
			}
			var rows int
			if err := db.QueryRow(`SELECT count(*) FROM users`).Scan(&rows); err != nil || rows != 2 {
				t.Fatalf("refused migration changed rows: %d, %v", rows, err)
			}
		})
	}
}

func TestApplyNestedSavepoints(t *testing.T) {
	path, db := migrationDB(t)
	if err := Apply(context.Background(), path, []File{
		{"002.sql", `BEGIN; SAVEPOINT probe; UPDATE users SET email='outer'; SAVEPOINT probe; DELETE FROM users;`},
		{"003.sql", `ROLLBACK TO probe; RELEASE probe; ROLLBACK TO probe; RELEASE probe; COMMIT;`},
	}); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM users WHERE email IN ('a@b','c@d')`).Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("nested rollback did not restore original values: %d, %v", rows, err)
	}
}

const rebuildUsers = `CREATE TABLE new_users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);
	INSERT INTO new_users(id,email) SELECT id,email FROM users;
	DROP TABLE users;
	ALTER TABLE new_users RENAME TO users;`

func TestApplyTableRebuildCopiesRows(t *testing.T) {
	path, db := migrationDB(t)
	if err := Apply(context.Background(), path, []File{{"002.sql", "PRAGMA foreign_keys=OFF; BEGIN TRANSACTION;" + rebuildUsers + "COMMIT; PRAGMA foreign_keys=ON;"}}); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM users WHERE (id=1 AND email='a@b') OR (id=2 AND email='c@d')`).Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("rebuild lost rows or values: %d, %v", rows, err)
	}
}

func TestDiffDropRecreate(t *testing.T) {
	first := File{"001.sql", `CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);`}
	for _, tc := range []struct {
		name, sql string
		loses     bool
	}{
		{"drop recreate", `DROP TABLE users; CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);`, true},
		{"quoted drop", `DROP TABLE IF EXISTS main."USERS"; CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);`, true},
		{"renamed original dropped", `ALTER TABLE users RENAME TO old_users; DROP TABLE old_users; CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);`, true},
		{"renamed table recreated", `ALTER TABLE users RENAME TO old_users; DROP TABLE old_users; CREATE TABLE old_users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);`, true},
		{"if not exists does not hide drop", `CREATE TABLE IF NOT EXISTS users(id INTEGER PRIMARY KEY, email TEXT NOT NULL); DROP TABLE users; CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);`, true},
		{"rebuild explicit columns still needs approval", rebuildUsers, true},
		{"rebuild star still needs approval", strings.ReplaceAll(rebuildUsers, `(id,email) SELECT id,email`, ` SELECT *`), true},
		{"partial rows", strings.ReplaceAll(rebuildUsers, `FROM users;`, `FROM users WHERE id=1;`), true},
		{"partial columns", strings.ReplaceAll(rebuildUsers, `(id,email) SELECT id,email`, `(email) SELECT email`), true},
		{"swapped values", strings.ReplaceAll(rebuildUsers, `SELECT id,email`, `SELECT email,id`), true},
		{"changed values", strings.ReplaceAll(rebuildUsers, `SELECT id,email`, `SELECT id,upper(email)`), true},
		{"ignore conflicts", strings.ReplaceAll(rebuildUsers, `INSERT INTO`, `INSERT OR IGNORE INTO`), true},
		{"cleared replacement", strings.ReplaceAll(rebuildUsers, `DROP TABLE users;`, `DELETE FROM new_users; DROP TABLE users;`), true},
		{"new table lifecycle", `CREATE TABLE scratch(id); DROP TABLE scratch;`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, a := made(t, first)
			add := File{"002.sql", tc.sql}
			_, b := made(t, first, add)
			changes := Diff(a, b, []File{add})
			loses := false
			for _, c := range changes {
				loses = loses || c.Loses
			}
			if loses != tc.loses {
				t.Fatalf("loses=%v, want %v: %+v", loses, tc.loses, changes)
			}
			if loses {
				if _, ok := Back(a, b, changes); ok {
					t.Fatal("lost rows incorrectly have a SQL-only rollback")
				}
			}
		})
	}
}
