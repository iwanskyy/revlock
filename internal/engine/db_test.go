package engine

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDatabase(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	os.MkdirAll(filepath.Join(r.Path, "migrations"), 0o755)
	os.WriteFile(filepath.Join(r.Path, "migrations/1_first.sql"), []byte("CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL);"), 0o644)
	os.WriteFile(filepath.Join(r.Path, "migrations/2_orders.sql"), []byte("CREATE TABLE orders(id INTEGER PRIMARY KEY, user_id INTEGER REFERENCES users(id));"), 0o644)
	os.WriteFile(filepath.Join(r.Path, ".gitignore"), []byte(".env\n*.db\n"), 0o644)
	sh(t, r.Path, "git add . && git commit -qm db")
	l := must[[]*Database](t)(e.Databases(ctx, r, ""))
	if len(l) != 1 || !l[0].Tried || len(l[0].Tables) != 2 || l[0].Kind != "SQLite" || !e.HasDatabase(ctx, r) {
		t.Fatalf("%+v", l)
	}

	work := func(title, file, text string) *Lane {
		t.Helper()
		x := begin(t, e, r, "claude-code", title, "")
		os.MkdirAll(filepath.Join(x.Path, "migrations"), 0o755)
		put(t, x, file, text)
		return must[*Lane](t)(e.WorkFinish(ctx, r, must[*Lane](t)(e.Lane(ctx, r, x.ID)), "x", "ui"))
	}
	add := work("names", "migrations/10_name.sql", "ALTER TABLE users ADD COLUMN name TEXT;")
	c := must[[]*DBChange](t)(e.LaneDB(ctx, r, add))
	if len(c) != 1 || !c[0].Tried || c[0].Back != "steps" || c[0].Loses || len(c[0].Changes) != 1 || add.fields["db"] != "“users” gets a new field “name”: text" {
		t.Fatalf("%+v %q", c[0], add.fields["db"])
	}
	bad := work("cleaner", "migrations/11_drop.sql", "DROP TABLE orders;")
	edit := work("edit", "migrations/1_first.sql", "CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL, age INTEGER);")
	if c := must[[]*DBChange](t)(e.LaneDB(ctx, r, edit)); len(c) != 1 || len(c[0].Edited) != 1 {
		t.Fatalf("%+v", c)
	}
	must[*Lane](t)(e.Land(ctx, r, "", add.ID, "mcp"))
	for _, x := range []*Lane{bad, edit} {
		v := (*ReviewError)(nil)
		if _, err := e.Land(ctx, r, "", x.ID, "ui"); !errors.As(err, &v) || !v.Data {
			t.Fatal("it went in without a question:", err)
		}
	}

	// A real file that has taken the first step only.
	f := filepath.Join(r.Main, "app.db")
	db, _ := sql.Open("sqlite", f)
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE users(id INTEGER PRIMARY KEY, email TEXT NOT NULL); INSERT INTO users VALUES(1,'a@b')"); err != nil {
		t.Fatal(err)
	}
	real := must[[]*Database](t)(e.RealDBs(ctx, r))
	x := real[0].Real
	if len(x) != 1 || x[0].Rows != 1 || strings.Join(x[0].Open, " ") != "2_orders.sql 10_name.sql" {
		t.Fatalf("%+v", x)
	}
	if _, err := e.ApplyDB(ctx, r, "../elsewhere.db"); err == nil {
		t.Fatal("another file was touched")
	}
	must[[]string](t)(e.ApplyDB(ctx, r, "app.db"))
	if _, err := db.Exec("UPDATE users SET name='Ann'"); err != nil {
		t.Fatal(err)
	}
	x = must[[]*Database](t)(e.RealDBs(ctx, r))[0].Real
	if len(x[0].Open) != 0 || len(x[0].Copies) != 1 {
		t.Fatalf("%+v", x[0])
	}
	if err := e.PutBackDB(ctx, r, "app.db", x[0].Copies[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE users SET name='Ann'"); err == nil {
		t.Fatal("it was not put back")
	}
	if n := len(must[[]*Database](t)(e.RealDBs(ctx, r))[0].Real[0].Copies); n != 2 {
		t.Fatal("what was there last was not kept:", n)
	}
}
