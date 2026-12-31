package schema

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const shop = `
CREATE TABLE users (id TEXT PRIMARY KEY, email TEXT NOT NULL UNIQUE, created_at INTEGER NOT NULL DEFAULT 0); -- people; all of them
/* orders; */ CREATE TABLE orders (id INTEGER PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id), note TEXT DEFAULT 'a;b', total REAL NOT NULL);
CREATE TABLE parts (id INTEGER PRIMARY KEY, order_id INTEGER);
CREATE TRIGGER keep BEFORE DELETE ON orders BEGIN SELECT CASE WHEN 1 THEN RAISE(ABORT,'no; never') END; END;`

func made(t *testing.T, files ...File) (*Copy, *Schema) {
	t.Helper()
	c, err := OpenCopy(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	if err := c.Run(context.Background(), files); err != nil {
		t.Fatal(err)
	}
	s, err := c.Schema(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func texts(l []Change) string {
	var b []string
	for _, c := range l {
		b = append(b, c.Text)
	}
	return strings.Join(b, "\n")
}

func TestSplit(t *testing.T) {
	if l := Split(shop); len(l) != 4 || !strings.HasSuffix(l[3].Text, "END") {
		t.Fatal(len(l), l)
	}
	if l := Split("CREATE FUNCTION f() RETURNS int AS $x$ BEGIN; RETURN 1; END; $x$ LANGUAGE plpgsql; SELECT 1"); len(l) != 2 {
		t.Fatal(l)
	}
}

// Reading statements and running them must give the same picture.
func TestReadIsLikeRunning(t *testing.T) {
	_, ran := made(t, File{"1", shop})
	read := Read([]File{{"1", shop}})
	if ran.Text() != read.Text() {
		t.Fatalf("ran:\n%s\nread:\n%s", ran.Text(), read.Text())
	}
	o := ran.Table("orders")
	if o.Column("user_id").To.Table != "users" || !ran.Table("parts").Column("order_id").To.Guess || ran.Table("users").Column("created_at").Kind != "date and time" {
		t.Fatal(ran.Text())
	}
}

func TestDiffAndBack(t *testing.T) {
	ctx := context.Background()
	c, a := made(t, File{"1", shop})
	c.Fill(ctx, a)
	add := []File{{"2", `CREATE TABLE coupons(id INTEGER PRIMARY KEY, code TEXT); ALTER TABLE orders ADD COLUMN coupon_id INTEGER; CREATE INDEX byc ON orders(coupon_id); ALTER TABLE parts RENAME TO items; ALTER TABLE users RENAME COLUMN email TO mail;`}}
	if err := c.Run(ctx, add); err != nil {
		t.Fatal(err)
	}
	b, _ := c.Schema(ctx, true)
	l := Diff(a, b, add)
	want := []string{"New table “coupons” with 2 fields", "“orders” gets a new field “coupon_id”: number", "Table “parts” is called “items” from now on", "In “users” the field “email” is called “mail” from now on"}
	for _, w := range want {
		if !strings.Contains(texts(l), w) {
			t.Fatalf("no %q in\n%s", w, texts(l))
		}
	}
	if len(l) != 4 || slices.ContainsFunc(l, func(c Change) bool { return c.Loses }) {
		t.Fatalf("%+v", l)
	}
	back, ok := Back(a, b, l)
	if !ok {
		t.Fatal(back)
	}
	if err := c.Run(ctx, []File{{"back", strings.Join(back, ";\n")}}); err != nil {
		t.Fatal(err)
	}
	if n, _ := c.Schema(ctx, false); n.Text() != a.Text() {
		t.Fatal("the way back leads somewhere else:\n" + n.Text())
	}
	_, x := made(t, File{"1", shop}, File{"2", "DROP TRIGGER keep; DROP TABLE parts; ALTER TABLE orders DROP COLUMN note; DELETE FROM users;"})
	l = Diff(a, x, []File{{"2", "DROP TABLE parts; ALTER TABLE orders DROP COLUMN note; DELETE FROM users;"}})
	if n := 0; true {
		for _, c := range l {
			if c.Loses {
				n++
			}
		}
		if n != 3 {
			t.Fatalf("%+v", l)
		}
	}
	if _, ok := Back(a, x, l); ok {
		t.Fatal("lost rows do not come back by statements")
	}
}

func TestPostgresIsRead(t *testing.T) {
	s := Read([]File{{"1", `create type public.role as enum ('owner','guest');
create table if not exists public.profiles (id uuid primary key references auth.users on delete cascade, "fullName" varchar(80) not null, role role default 'guest', tags text[] default '{}', at timestamp with time zone default now(), price numeric(10, 2) check (price > 0));
alter table only public.profiles enable row level security;
create table public.posts (id bigint generated always as identity, author uuid, constraint pk primary key (id), foreign key (author) references public.profiles(id));
alter table posts add column body text not null default '', add column old int; alter table posts drop column old; alter table posts alter column body type varchar(200);
create unique index concurrently one on posts using btree (author);`}})
	p, o := s.Table("profiles"), s.Table("posts")
	if p == nil || o == nil || !p.Guarded || p.Column("role").Kind != "one of: owner, guest" || p.Column("tags").Kind != "list" || p.Column("at").Kind != "date and time" || p.Column("price").Type != "numeric(10,2)" ||
		p.Column("id").To.Table != "auth.users" || !o.Column("id").Key || o.Column("author").To.Table != "profiles" || !o.Column("author").Unique || o.Column("old") != nil || o.Column("body").Type != "varchar(200)" {
		t.Fatal(s.Text())
	}
}

func TestNothingLeavesTheCopy(t *testing.T) {
	ctx := context.Background()
	c, _ := made(t)
	out := filepath.Join(t.TempDir(), "out.db")
	for _, q := range []string{"ATTACH '" + out + "' AS x", "VACUUM INTO '" + out + "'", "/**/ attach/**/database '" + out + "' as x", "PRAGMA writable_schema=ON"} {
		if err := c.Run(ctx, []File{{"x", q}}); err == nil {
			t.Fatal("ran:", q)
		}
		if _, err := os.Stat(out); err == nil {
			t.Fatal("wrote a file:", q)
		}
	}
}

func TestRealFile(t *testing.T) {
	ctx, d := context.Background(), t.TempDir()
	f, kept := filepath.Join(d, "app 100%.db"), filepath.Join(d, "kept.db")
	db, _ := sql.Open("sqlite", uri(f, "_pragma=journal_mode(WAL)"))
	defer db.Close()
	if _, err := db.Exec(shop + `INSERT INTO users(id,email) VALUES('a','a@b'); INSERT INTO orders VALUES(1,'a','x',2);`); err != nil {
		t.Fatal(err)
	}
	if err := Save(ctx, f, kept); err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, f, []File{{"2", "ALTER TABLE users ADD COLUMN name TEXT; UPDATE users SET email='gone'; INSERT INTO nowhere VALUES(1);"}}); err == nil {
		t.Fatal("a broken change went in")
	}
	var mail string
	if db.QueryRow("SELECT email FROM users").Scan(&mail); mail != "a@b" {
		t.Fatal("half of it stayed:", mail)
	}
	if err := Apply(ctx, f, []File{{"2", "BEGIN; ALTER TABLE users ADD COLUMN name TEXT; UPDATE users SET email='gone'; COMMIT;"}}); err != nil {
		t.Fatal(err)
	}
	if db.QueryRow("SELECT email FROM users").Scan(&mail); mail != "gone" {
		t.Fatal(mail)
	}
	if err := PutBack(ctx, kept, f); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT email FROM users").Scan(&mail); err != nil || mail != "a@b" {
		t.Fatal("not put back:", mail, err)
	}
	if err := db.QueryRow("SELECT name FROM users").Scan(&mail); err == nil {
		t.Fatal("the new field is still there")
	}
}

// Migrations of real projects, when somebody names their folders.
func TestRealMigrations(t *testing.T) {
	ctx := context.Background()
	for _, d := range filepath.SplitList(os.Getenv("REVLOCK_MIGRATIONS")) {
		l, _ := filepath.Glob(filepath.Join(d, "*.sql"))
		var files []File
		for _, n := range l {
			b, _ := os.ReadFile(n)
			files = append(files, File{filepath.Base(n), string(b)})
		}
		c, ran := made(t, files...)
		read := Read(files)
		for _, a := range ran.Tables {
			b := read.Table(a.Name)
			if b == nil {
				t.Errorf("%s: %s was not read", d, a.Name)
				continue
			}
			x, y := (&Schema{Tables: []*Table{a}}).Text(), (&Schema{Tables: []*Table{b}}).Text()
			if x != y {
				t.Errorf("%s\nran:\n%s\nread:\n%s", d, x, y)
			}
		}
		c.Fill(ctx, ran)
		n, _ := c.Schema(ctx, true)
		full := 0
		for _, x := range n.Tables {
			if x.Rows > 0 {
				full++
			}
		}
		t.Logf("%s: %d files, %d tables, %d filled", filepath.Base(filepath.Dir(d)), len(files), len(ran.Tables), full)
	}
}
