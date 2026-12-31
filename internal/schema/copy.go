package schema

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"modernc.org/sqlite"
)

type File struct {
	Name string
	SQL  string
}

// Copy is a SQLite database that nobody else uses. Statements from a project are only ever run in one of these.
type Copy struct {
	db   *sql.DB
	conn *sql.Conn
}

func uri(path, q string) string {
	return "file:" + strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(path) + "?" + q
}

// OpenCopy opens a file that belongs to the copy, or a new database in memory when path is empty.
func OpenCopy(ctx context.Context, path string) (*Copy, error) {
	dsn := ":memory:"
	if path != "" {
		dsn = uri(path, "_pragma=busy_timeout(5000)")
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	c := &Copy{db, conn}
	if path == "" {
		if _, err := conn.ExecContext(ctx, "PRAGMA max_page_count=32768"); err != nil { // 128 MB
			c.Close()
			return nil, err
		}
	}
	return c, nil
}

func (c *Copy) Close() { c.conn.Close(); c.db.Close() }

// Foreign keeps statements out that would reach beyond the copy.
func Foreign(s string) error {
	l := tokens(s)
	for i, t := range l {
		if t.is("ATTACH", "DETACH", "LOAD_EXTENSION") || t.is("VACUUM") || t.is("PRAGMA") && i+1 < len(l) && l[i+1].is("temp_store_directory", "data_store_directory", "writable_schema", "max_page_count") {
			return fmt.Errorf("it uses %s, which is not run on a copy", strings.ToUpper(t.text))
		}
	}
	return nil
}

// Run applies files in their order. Each statement counts on its own, so the message says which one failed.
func (c *Copy) Run(ctx context.Context, files []File) error {
	for _, f := range files {
		if err := Foreign(f.SQL); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		for _, s := range Split(f.SQL) {
			if _, err := c.conn.ExecContext(ctx, s.Text); err != nil {
				return fmt.Errorf("%s: %s\n%s", f.Name, clean(err), clip(s.Text, 300))
			}
		}
	}
	return nil
}

func clean(err error) string {
	s := strings.TrimPrefix(err.Error(), "SQL logic error: ")
	if i := strings.LastIndex(s, " ("); i > 0 {
		s = s[:i]
	}
	return s
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") + "…"
	}
	return s
}

var books = map[string]string{"d1_migrations": "wrangler", "_prisma_migrations": "Prisma", "__drizzle_migrations": "Drizzle", "schema_migrations": "a migration tool", "knex_migrations": "Knex", "knex_migrations_lock": "Knex",
	"goose_db_version": "goose", "flyway_schema_history": "Flyway", "sequelizemeta": "Sequelize", "django_migrations": "Django", "alembic_version": "Alembic"}

// Keeper names the tool that keeps its own list of changes in a database.
func (c *Copy) Keeper(ctx context.Context) string {
	rows, err := c.conn.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		rows.Scan(&n)
		if b := books[strings.ToLower(n)]; b != "" {
			return b
		}
	}
	return ""
}

func hidden(n string) bool {
	n = strings.ToLower(n)
	return books[n] != "" || strings.HasPrefix(n, "sqlite_") || strings.HasPrefix(n, "_cf_") || strings.HasPrefix(n, "_litestream")
}

// Schema reads what the database is made of now.
func (c *Copy) Schema(ctx context.Context, count bool) (*Schema, error) {
	s := &Schema{enums: map[string][]string{}}
	rows, err := c.conn.QueryContext(ctx, `SELECT l.name, l.type, coalesce((SELECT sql FROM sqlite_master m WHERE m.type='table' AND m.name=l.name),'') FROM pragma_table_list l WHERE l.schema='main' AND l.type IN ('table','virtual')`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		t := &Table{Rows: -1, Columns: []*Column{}, indexes: map[string]string{}}
		var kind string
		if err := rows.Scan(&t.Name, &kind, &t.made); err != nil {
			rows.Close()
			return nil, err
		}
		if !hidden(t.Name) {
			s.Tables = append(s.Tables, t)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, t := range s.Tables {
		if err := c.table(ctx, s, t, count); err != nil {
			return nil, err
		}
	}
	s.guess()
	s.sort()
	return s, nil
}

func (c *Copy) table(ctx context.Context, s *Schema, t *Table, count bool) error {
	each := func(q string, arg any, f func(*sql.Rows) error) error {
		rows, err := c.conn.QueryContext(ctx, q, arg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := f(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	if err := each(`SELECT name,type,"notnull",dflt_value,pk FROM pragma_table_xinfo(?) WHERE hidden IN (0,2,3)`, t.Name, func(r *sql.Rows) error {
		x := &Column{}
		var d sql.NullString
		var pk int
		if err := r.Scan(&x.Name, &x.Type, &x.Need, &d, &pk); err != nil {
			return err
		}
		x.Type, x.Default, x.Key = strings.ToLower(x.Type), d.String, pk > 0
		x.Kind = s.kind(x)
		t.Columns = append(t.Columns, x)
		return nil
	}); err != nil {
		return err
	}
	if err := each(`SELECT "from","table",coalesce("to",'') FROM pragma_foreign_key_list(?)`, t.Name, func(r *sql.Rows) error {
		var from string
		f := &Ref{}
		if err := r.Scan(&from, &f.Table, &f.Column); err != nil {
			return err
		}
		if x := t.Column(from); x != nil {
			x.To = f
		}
		return nil
	}); err != nil {
		return err
	}
	if err := each(`SELECT l.name,l."unique",l.origin,l.partial,group_concat(i.name,',') FROM pragma_index_list(?) l, pragma_index_info(l.name) i GROUP BY l.name`, t.Name, func(r *sql.Rows) error {
		var n, origin string
		var cols sql.NullString
		var unique, partial bool
		if err := r.Scan(&n, &unique, &origin, &partial, &cols); err != nil {
			return err
		}
		if x := t.Column(cols.String); x != nil && unique && !partial && !x.Key {
			x.Unique = true
		}
		if origin == "c" {
			t.indexes[n] = cols.String
		}
		return nil
	}); err != nil {
		return err
	}
	if count {
		return c.conn.QueryRowContext(ctx, "SELECT count(*) FROM "+quote(t.Name)).Scan(&t.Rows)
	}
	return nil
}

// Fill puts a few made-up rows into every table, so that a change meets rows as it would in real life. A table with rules
// that made-up values do not meet stays empty.
func (c *Copy) Fill(ctx context.Context, s *Schema) {
	c.conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF")
	for _, t := range s.Tables {
		for i := 1; i <= 3; i++ {
			var cols, vals []string
			for _, x := range t.Columns {
				if !x.Need && !x.Key || x.Default != "" && !x.Key {
					continue
				}
				v := fmt.Sprint(i)
				if k := x.Kind; k == "text" || k == "id" || k == "anything" || strings.Contains(x.Type, "text") {
					v = fmt.Sprintf("'%s %d'", strings.ReplaceAll(x.Name, "'", ""), i)
				} else if k == "structured data" {
					v = "'{}'"
				}
				cols, vals = append(cols, quote(x.Name)), append(vals, v)
			}
			q := "INSERT INTO " + quote(t.Name) + " DEFAULT VALUES"
			if len(cols) > 0 {
				q = "INSERT INTO " + quote(t.Name) + "(" + strings.Join(cols, ",") + ") VALUES(" + strings.Join(vals, ",") + ")"
			}
			if _, err := c.conn.ExecContext(ctx, q); err != nil {
				break
			}
		}
	}
	c.conn.ExecContext(ctx, "PRAGMA foreign_keys=ON")
}

// Broken counts rows that point to something that is not there.
func (c *Copy) Broken(ctx context.Context) (n int) {
	rows, err := c.conn.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return 0
	}
	defer rows.Close()
	for rows.Next() {
		n++
	}
	return
}

type backuper interface {
	NewBackup(string) (*sqlite.Backup, error)
	NewRestore(string) (*sqlite.Backup, error)
}

// Save writes a whole copy of a SQLite file to a new place. It is right even while a program writes to the file.
func Save(ctx context.Context, from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return errors.New("there is a file already")
	}
	db, err := sql.Open("sqlite", uri(from, "mode=ro&_pragma=busy_timeout(10000)"))
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", to); err != nil {
		return fmt.Errorf("the copy could not be made: %s", clean(err))
	}
	return os.Chmod(to, 0o600)
}

// PutBack fills a SQLite file with what a copy holds, page by page and under the lock of the file, so a program that has
// it open sees either the old state or the new one.
func PutBack(ctx context.Context, copy, into string) error {
	db, err := sql.Open("sqlite", uri(into, "_pragma=busy_timeout(10000)"))
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(d any) error {
		b, err := d.(backuper).NewRestore(uri(copy, "mode=ro"))
		if err != nil {
			return err
		}
		for more := true; more; {
			if more, err = b.Step(-1); err != nil {
				b.Finish()
				return fmt.Errorf("it could not be put back, another program may be using it: %s", clean(err))
			}
		}
		return b.Finish()
	})
}

// Apply runs files on a real database, all or nothing.
func Apply(ctx context.Context, path string, files []File) (err error) {
	// The outer transaction belongs to Apply. Savepoints are local to it, but a
	// full ROLLBACK would end it and let later statements run in autocommit.
	// Refuse that in the entire batch before opening the database or running SQL.
	var todo []File
	var savepoints []string
	for _, f := range files {
		var keep []string
		for _, s := range Split(f.SQL) {
			c := &cursor{l: s.tok}
			if c.take("ROLLBACK") {
				c.take("TRANSACTION")
				if !c.take("TO") {
					return fmt.Errorf("%s: ROLLBACK without TO cannot run inside an all-or-nothing apply", f.Name)
				}
			}
			if s.tok[0].is("ROLLBACK", "RELEASE") {
				if s.tok[0].is("RELEASE") {
					c.take("RELEASE")
				}
				c.take("SAVEPOINT")
				name := c.next().text
				at := len(savepoints) - 1
				for at >= 0 && !strings.EqualFold(savepoints[at], name) {
					at--
				}
				if at < 0 {
					return fmt.Errorf("%s: no such savepoint: %s", f.Name, name)
				}
				end := at + 1 // ROLLBACK TO keeps the named savepoint
				if s.tok[0].is("RELEASE") {
					end = at
				}
				savepoints = savepoints[:end]
			} else if c.take("SAVEPOINT") {
				savepoints = append(savepoints, c.next().text)
			}
			if s.tok[0].is("BEGIN", "COMMIT", "END") {
				if len(savepoints) > 0 {
					return fmt.Errorf("%s: %s with an open savepoint cannot run inside an all-or-nothing apply", f.Name, s.tok[0].text)
				}
				continue // transaction wrappers are replaced by our single outer transaction
			}
			if s.tok[0].is("PRAGMA") {
				continue // Apply owns the connection's foreign-key and transaction settings
			}
			keep = append(keep, s.Text)
		}
		todo = append(todo, File{f.Name, strings.Join(keep, ";\n")})
	}

	db, err := sql.Open("sqlite", uri(path, "mode=rw&_pragma=busy_timeout(10000)&_pragma=foreign_keys(OFF)"))
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	c := &Copy{db, conn}
	before := c.Broken(ctx)
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("another program is writing to it: %s", clean(err))
	}
	defer func() {
		if err != nil {
			conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
		}
	}()
	if err := c.Run(ctx, todo); err != nil {
		return err
	}
	if n := c.Broken(ctx); n > before {
		return fmt.Errorf("%d rows would point to something that is not there", n-before)
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return err
}
