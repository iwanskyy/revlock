package engine

import (
	"context"
	"errors"
	"testing"

	"revlock/internal/schema"
)

func TestDatabaseDropRecreateNeedsApproval(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		loses     bool
	}{
		{"drop recreate", `DROP TABLE users; CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);`, true},
		{"copy rows still requires approval", `CREATE TABLE new_users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);
			INSERT INTO new_users(id,email) SELECT id,email FROM users;
			DROP TABLE users; ALTER TABLE new_users RENAME TO users;`, true},
		{"copy only some rows", `CREATE TABLE new_users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);
			INSERT INTO new_users(id,email) SELECT id,email FROM users WHERE id=1;
			DROP TABLE users; ALTER TABLE new_users RENAME TO users;`, true},
		{"new table lifecycle", `CREATE TABLE scratch(id); DROP TABLE scratch;`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := schema.File{Name: "001.sql", SQL: `CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);`}
			o := &dbSource{name: "db", kind: "SQLite", files: []schema.File{first}}
			n := &dbSource{name: "db", kind: "SQLite", files: []schema.File{first, {Name: "002.sql", SQL: tc.sql}}}
			d := dbChange(context.Background(), o, n)
			t.Logf("loses=%v tried=%v fails=%q back=%q changes=%+v", d.Loses, d.Tried, d.Fails, d.Back, d.Changes)
			if !d.Tried || d.Fails != "" || d.Loses != tc.loses {
				t.Fatalf("wrong migration classification: %+v", d)
			}
			err := dbStop([]*DBChange{d})
			var review *ReviewError
			if tc.loses {
				if !errors.As(err, &review) || !review.Data || d.Back != "copy" {
					t.Fatalf("data loss bypassed the approval/backup gate: %v, back=%q", err, d.Back)
				}
			} else if err != nil {
				t.Fatalf("non-destructive migration blocked: %v", err)
			}
		})
	}
}
