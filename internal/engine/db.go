package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"revlock/internal/schema"
)

// The database of a project, read from the files that build it. A change to it is tried on a copy first. Nothing here
// connects to a server: a SQLite file on this computer is the only real database Revlock ever writes to, and only when a
// person says so.

// Database is one database of a project as the main code describes it.
type Database struct {
	Name    string          `json:"name"` // the folder or file that builds it
	Kind    string          `json:"kind"`
	Tried   bool            `json:"tried"` // built on a copy, not only read
	Note    string          `json:"note,omitempty"`
	Files   int             `json:"files"`
	Whole   bool            `json:"whole,omitempty"` // one file says how it all looks, there are no steps
	Tables  []*schema.Table `json:"tables"`
	Skipped int             `json:"skipped,omitempty"`
	Real    []*RealDB       `json:"real,omitempty"`
}

// DBChange is what a piece of work does to a database.
type DBChange struct {
	Name    string          `json:"name"`
	Kind    string          `json:"kind"`
	Files   []string        `json:"files"`
	Changes []schema.Change `json:"changes"`
	Tried   bool            `json:"tried"`
	Whole   bool            `json:"whole,omitempty"`
	Fails   string          `json:"fails,omitempty"`
	Edited  []string        `json:"edited,omitempty"` // steps that others may have taken already
	Back    string          `json:"back"`             // "steps" when statements take it back, "copy" when only a kept copy does, "" when unknown
	BackSQL string          `json:"back_sql,omitempty"`
	Loses   bool            `json:"loses,omitempty"`
}

// RealDB is a SQLite file in the folder of the project.
type RealDB struct {
	File   string    `json:"file"`
	Size   int64     `json:"size"`
	Rows   int64     `json:"rows"`
	Open   []string  `json:"open"`             // steps it has not taken yet
	Keeper string    `json:"keeper,omitempty"` // the tool that keeps its own list of steps
	Note   string    `json:"note,omitempty"`
	Copies []*DBCopy `json:"copies"`
}

type DBCopy struct {
	ID   string `json:"id"`
	At   int64  `json:"at"`
	Size int64  `json:"size"`
	Why  string `json:"why"`
}

type dbSource struct {
	name, kind string
	files      []schema.File // the way forward, in order
	back       map[string]string
	whole      bool
	prisma     string
	id         string // changes with every change to the files
}

const (
	dbMaxText = 6 << 20
	dbMaxFile = 1 << 30
	dbCopies  = 5
)

func natural(a, b string) int {
	for a != "" && b != "" {
		i, j := digits(a), digits(b)
		if i > 0 && j > 0 {
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return len(x) - len(y)
			}
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return int(a[0]) - int(b[0])
		}
		a, b = a[1:], b[1:]
	}
	return len(a) - len(b)
}

func digits(s string) (n int) {
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return
}

var (
	downFile = regexp.MustCompile(`(?i)([._-]down\.sql$|(^|/)down(\.sql$|/)|rollback)`)
	upMark   = regexp.MustCompile(`(?im)^--\s*(\+goose\s+up|migrate:up|\+migrate\s+up)\b.*$`)
	downMark = regexp.MustCompile(`(?im)^--\s*(\+goose\s+down|migrate:down|\+migrate\s+down)\b.*$`)
	pgWords  = regexp.MustCompile(`(?i)\b(bigserial|serial|jsonb|timestamptz|plpgsql|tsvector|gen_random_uuid|create\s+(extension|policy|schema)|create\s+type|row\s+level\s+security|generated\s+(always|by\s+default)\s+as\s+identity)\b|::\w`)
	myWords  = regexp.MustCompile(`(?i)\bauto_increment\b|\bengine\s*=`)
	d1Words  = regexp.MustCompile(`d1_databases`)
)

// dbSources finds what builds a database in a commit.
func (e *Engine) dbSources(ctx context.Context, r *Repo, sha string) ([]*dbSource, error) {
	out, err := r.G.Out(ctx, "ls-tree", "-r", "-l", sha)
	if err != nil {
		return nil, err
	}
	type file struct{ name, blob string }
	roots, single := map[string][]file{}, []file{}
	var hints []file
	size := 0
	for _, s := range strings.Split(out, "\n") {
		meta, n, ok := strings.Cut(s, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 || f[0] == "120000" || f[1] != "blob" || strings.HasPrefix(n, `"`) || isTest(n) || vendored(n) || strings.Contains(n, "testdata/") {
			continue
		}
		b, dir := path.Base(n), path.Dir(n)
		x := file{n, f[2]}
		k, _ := strconv.Atoi(f[3])
		switch {
		case strings.HasSuffix(b, ".sql") && k > 2<<20: // data, not structure
		case strings.HasSuffix(b, ".sql"):
			if size += k; size > dbMaxText {
				return nil, nil
			}
			root := ""
			for d := dir; d != "." && d != "/"; d = path.Dir(d) {
				if c := path.Base(d); c == "migrations" || c == "migrate" || c == "drizzle" {
					root = d
				}
			}
			if root != "" {
				// Drizzle and others keep one folder for each kind of database.
				if strings.HasSuffix(dir, "/sqlite") || strings.HasSuffix(dir, "/pg") || strings.HasSuffix(dir, "/postgres") || strings.HasSuffix(dir, "/mysql") {
					root = dir
				}
				roots[root] = append(roots[root], x)
			} else if b == "schema.sql" || b == "structure.sql" {
				single = append(single, x)
			}
		case strings.HasSuffix(b, ".prisma"):
			single = append(single, x)
		case strings.HasPrefix(b, "wrangler.") || b == "migration_lock.toml":
			hints = append(hints, x)
		}
	}
	if len(roots)+len(single) == 0 {
		return nil, nil
	}
	text := map[string]string{}
	var ask []file
	for _, l := range roots {
		ask = append(ask, l...)
	}
	ask = append(append(ask, single...), hints...)
	var blobs []string
	for _, f := range ask {
		blobs = append(blobs, f.blob)
	}
	src, err := r.batch(ctx, blobs)
	if err != nil {
		return nil, err
	}
	for i, f := range ask {
		text[f.name] = string(src[i])
	}
	d1, lock := false, map[string]string{}
	for _, f := range hints {
		d1 = d1 || d1Words.MatchString(text[f.name])
		if m := regexp.MustCompile(`provider\s*=\s*"(\w+)"`).FindStringSubmatch(text[f.name]); m != nil {
			lock[path.Dir(f.name)] = m[1]
		}
	}
	kind := func(root, all string) string {
		switch p := lock[root]; {
		case strings.HasPrefix(p, "postgres") || strings.Contains(root, "supabase") || pgWords.MatchString(all):
			return "Postgres"
		case p == "mysql" || myWords.MatchString(all):
			return "MySQL"
		case d1:
			return "Cloudflare D1"
		case p == "sqlite":
			return "SQLite"
		}
		return "SQLite"
	}
	var res []*dbSource
	for root, l := range roots {
		s := &dbSource{name: root, back: map[string]string{}}
		var all strings.Builder
		downs := map[string]string{}
		for _, f := range l {
			n := strings.TrimPrefix(f.name, root+"/")
			s.id += f.name + f.blob
			if downFile.MatchString(n) {
				downs[regexp.MustCompile(`(?i)[._-]down\.sql$`).ReplaceAllString(n, "")] = text[f.name]
				continue
			}
			up := text[f.name]
			if m := downMark.FindStringIndex(up); m != nil {
				s.back[n] = up[m[1]:]
				up = up[:m[0]]
			}
			up = upMark.ReplaceAllString(up, "")
			all.WriteString(up)
			s.files = append(s.files, schema.File{Name: n, SQL: up})
		}
		if len(s.files) == 0 {
			continue
		}
		for _, f := range s.files {
			if b := downs[regexp.MustCompile(`(?i)([._-]up)?\.sql$`).ReplaceAllString(f.Name, "")]; b != "" {
				s.back[f.Name] = b
			}
		}
		slices.SortFunc(s.files, func(a, b schema.File) int { return natural(a.Name, b.Name) })
		s.kind = kind(root, all.String())
		res = append(res, s)
	}
	for _, f := range single {
		near := slices.ContainsFunc(res, func(s *dbSource) bool { return !s.whole && path.Dir(s.name) == path.Dir(f.name) })
		if near || strings.HasSuffix(f.name, ".prisma") && !strings.Contains(text[f.name], "model ") {
			continue // the steps say the same and more
		}
		s := &dbSource{name: f.name, whole: true, id: f.name + f.blob}
		if strings.HasSuffix(f.name, ".prisma") {
			s.kind, s.prisma = "Prisma", text[f.name]
		} else {
			s.kind, s.files = kind(path.Dir(f.name), text[f.name]), []schema.File{{Name: path.Base(f.name), SQL: text[f.name]}}
		}
		res = append(res, s)
	}
	slices.SortFunc(res, func(a, b *dbSource) int { return strings.Compare(a.name, b.name) })
	return res[:min(len(res), 6)], nil
}

func (s *dbSource) runs() bool { return s.kind == "SQLite" || s.kind == "Cloudflare D1" }

// build makes the database on a copy where that is possible, and reads the files where it is not.
func (s *dbSource) build(ctx context.Context) (*schema.Copy, *schema.Schema, string) {
	if s.prisma != "" {
		return nil, schema.Prisma(s.prisma), ""
	}
	if !s.runs() {
		return nil, schema.Read(s.files), ""
	}
	c, err := schema.OpenCopy(ctx, "")
	if err == nil {
		if err = c.Run(ctx, s.files); err == nil {
			var x *schema.Schema
			if x, err = c.Schema(ctx, false); err == nil {
				return c, x, ""
			}
		}
		c.Close()
	}
	return nil, schema.Read(s.files), err.Error()
}

const dbTime = 20 * time.Second

var dbMemo = struct {
	sync.Mutex
	m map[string]any
}{m: map[string]any{}}

func remember[T any](key string, f func() (T, error)) (T, error) {
	dbMemo.Lock()
	v, ok := dbMemo.m[key]
	dbMemo.Unlock()
	if ok {
		return v.(T), nil
	}
	x, err := f()
	if err == nil {
		dbMemo.Lock()
		if len(dbMemo.m) > 200 {
			dbMemo.m = map[string]any{}
		}
		dbMemo.m[key] = x
		dbMemo.Unlock()
	}
	return x, err
}

// Databases tells what the databases of a commit are made of. An empty commit means the main code.
func (e *Engine) Databases(ctx context.Context, r *Repo, sha string) ([]*Database, error) {
	if sha == "" {
		var err error
		if _, sha, err = r.target(ctx); err != nil {
			return []*Database{}, nil // nothing is committed yet
		}
	}
	return remember("dbs"+r.ID+sha, func() ([]*Database, error) {
		src, err := e.dbSources(ctx, r, sha)
		out := []*Database{}
		for _, s := range src {
			tx, stop := context.WithTimeout(ctx, dbTime)
			c, x, note := s.build(tx)
			stop()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if c != nil {
				c.Close()
			}
			d := &Database{Name: s.name, Kind: s.kind, Tried: c != nil, Note: clip(note, 1200), Files: len(s.files), Whole: s.whole, Tables: x.Tables, Skipped: x.Skipped}
			if d.Tables == nil {
				d.Tables = []*schema.Table{}
			}
			out = append(out, d)
		}
		return out, err
	})
}

// HasDatabase is cheap enough to be asked with every status.
func (e *Engine) HasDatabase(ctx context.Context, r *Repo) bool {
	l, err := e.Databases(ctx, r, "")
	return err == nil && len(l) > 0
}

// DatabaseText tells an agent what there is, so it does not make a second table for the same thing.
func (e *Engine) DatabaseText(ctx context.Context, r *Repo, sha string) (string, error) {
	l, err := e.Databases(ctx, r, sha)
	if err != nil {
		return "", err
	}
	if len(l) == 0 {
		return "This project has no database that Revlock can read (it looks for SQL migrations, schema.sql and Prisma).", nil
	}
	var b strings.Builder
	for _, d := range l {
		fmt.Fprintf(&b, "%s, built by %s\n", d.Kind, d.Name)
		if d.Note != "" {
			fmt.Fprintf(&b, "These files do not run one after another: %s\n", d.Note)
		}
		b.WriteString((&schema.Schema{Tables: d.Tables}).Text())
	}
	b.WriteString("Use what is there before you add a table or a field. A change goes into a new file after the last one. Never edit a file that is in the main code already.\n")
	return b.String(), nil
}

// dbChanges says what turns the databases of one commit into those of another.
func (e *Engine) dbChanges(ctx context.Context, r *Repo, from, to string) ([]*DBChange, error) {
	return remember("dbc"+r.ID+from+to, func() ([]*DBChange, error) {
		old, err := e.dbSources(ctx, r, from)
		if err != nil {
			return nil, err
		}
		now, err := e.dbSources(ctx, r, to)
		if err != nil {
			return nil, err
		}
		out := []*DBChange{}
		for _, n := range now {
			o := &dbSource{name: n.name, kind: n.kind, whole: n.whole}
			for _, x := range old {
				if x.name == n.name {
					o = x
				}
			}
			if o.id == n.id {
				continue
			}
			tx, stop := context.WithTimeout(ctx, dbTime)
			c := dbChange(tx, o, n)
			stop()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out = append(out, c)
		}
		for _, x := range old {
			if !slices.ContainsFunc(now, func(n *dbSource) bool { return n.name == x.name }) {
				out = append(out, &DBChange{Name: x.name, Kind: x.kind, Files: []string{}, Changes: []schema.Change{}, Edited: []string{x.name}})
			}
		}
		return out, nil
	})
}

func dbChange(ctx context.Context, o, n *dbSource) *DBChange {
	d := &DBChange{Name: n.name, Kind: n.kind, Whole: n.whole, Files: []string{}, Changes: []schema.Change{}}
	finish := func() *DBChange {
		if d.Changes == nil {
			d.Changes = []schema.Change{}
		}
		for _, c := range d.Changes {
			d.Loses = d.Loses || c.Loses
		}
		return d
	}
	if n.whole {
		if o.prisma == "" && n.prisma != "" {
			o.prisma = " "
		}
		d.Files = []string{path.Base(n.name)}
		c, a, _ := o.build(ctx)
		if c != nil {
			c.Close()
		}
		c, b, fails := n.build(ctx)
		if c != nil {
			d.Tried = true
			c.Close()
		}
		d.Fails, d.Changes = fails, schema.Diff(a, b, nil)
		return finish()
	}
	had := map[string]string{}
	for _, f := range o.files {
		had[f.Name] = f.SQL
	}
	var add []schema.File
	for _, f := range n.files {
		if s, ok := had[f.Name]; !ok {
			add = append(add, f)
			d.Files = append(d.Files, f.Name)
		} else if s != f.SQL {
			d.Edited = append(d.Edited, f.Name)
		}
		delete(had, f.Name)
	}
	for f := range had {
		d.Edited = append(d.Edited, f)
	}
	slices.Sort(d.Edited)
	c, a, _ := o.build(ctx)
	if c == nil {
		d.Changes = schema.Diff(a, schema.Read(append(slices.Clone(o.files), add...)), add)
		var back []string
		for i := len(add) - 1; i >= 0; i-- {
			if n.back[add[i].Name] == "" {
				return finish()
			}
			back = append(back, strings.TrimSpace(n.back[add[i].Name]))
		}
		d.BackSQL = strings.Join(back, "\n")
		return finish()
	}
	defer c.Close()
	c.Fill(ctx, a)
	if err := c.Run(ctx, add); err != nil {
		d.Fails = clip(err.Error(), 1200)
		d.Changes = schema.Diff(a, schema.Read(append(slices.Clone(o.files), add...)), add)
		return finish()
	}
	b, err := c.Schema(ctx, false)
	if err != nil {
		d.Fails = clip(err.Error(), 1200)
		return finish()
	}
	d.Tried, d.Changes = true, schema.Diff(a, b, add)
	finish()
	// There and back again must lead to where it started.
	back, own := []string{}, len(add) > 0
	for i := len(add) - 1; i >= 0; i-- {
		if own = own && n.back[add[i].Name] != ""; own {
			back = append(back, strings.TrimSpace(n.back[add[i].Name]))
		}
	}
	if !own {
		var ok bool
		if back, ok = schema.Back(a, b, d.Changes); !ok {
			d.Back = "copy"
			return d
		}
	}
	d.Back = "copy"
	text := strings.Join(back, ";\n")
	if err := c.Run(ctx, []schema.File{{Name: "back", SQL: text}}); err == nil {
		if x, err := c.Schema(ctx, false); err == nil && x.Text() == a.Text() {
			d.BackSQL = text
			if !d.Loses && !slices.ContainsFunc(d.Changes, func(c schema.Change) bool { return c.Kind == "update" }) {
				d.Back = "steps"
			}
		}
	}
	return d
}

// LaneDB says what a piece of work does to the databases.
func (e *Engine) LaneDB(ctx context.Context, r *Repo, l *Lane) ([]*DBChange, error) {
	from, to := "", l.fields["merge"]
	switch {
	case l.State == laneLanded || l.State == laneReady && to != "":
		var err error
		if from, to, err = e.sides(ctx, r, l.fields); err != nil {
			return []*DBChange{}, nil
		}
	default:
		_, tip, err := r.target(ctx)
		if err != nil {
			return []*DBChange{}, nil
		}
		if to = l.Head; to == "" {
			return []*DBChange{}, nil
		}
		if from, err = r.G.Out(ctx, "merge-base", tip, to); err != nil {
			return []*DBChange{}, nil
		}
	}
	return e.dbChanges(ctx, r, from, to)
}

// dbWords tells it in lines, for places with little room.
func dbWords(l []*DBChange) (out []string) {
	for _, d := range l {
		for _, c := range d.Changes {
			out = append(out, c.Text)
		}
		if len(d.Edited) > 0 {
			out = append(out, "An older step was changed: "+strings.Join(d.Edited, ", "))
		}
	}
	return
}

// dbStop says why a change to a database waits for the person, whatever else they allowed.
func dbStop(l []*DBChange) error {
	for _, d := range l {
		switch {
		case d.Loses:
			for _, c := range d.Changes {
				if c.Loses {
					return &ReviewError{Why: "it takes something out of the database: " + c.Text, Data: true}
				}
			}
		case d.Fails != "" && !d.Whole:
			return &ReviewError{Why: "its change to the database did not work on a copy", Data: true}
		case len(d.Edited) > 0:
			return &ReviewError{Why: "it changes a step that databases may have taken already: " + d.Edited[0], Data: true}
		}
	}
	return nil
}

// --- real SQLite files ---

func (e *Engine) realFiles(r *Repo) (out []string) {
	root := r.Main
	if root == "" {
		root = r.Path
	}
	seen := 0
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if seen++; err != nil || seen > 20000 || len(out) >= 8 {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			n := d.Name()
			local := rel == ".wrangler" || strings.HasPrefix(rel, ".wrangler/state") || strings.HasSuffix(rel, "/.wrangler") || strings.Contains(rel, "/.wrangler/state")
			if rel != "." && !local && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor" || n == "target" || n == "dist" || n == "build") || strings.Count(rel, "/") > 8 {
				return fs.SkipDir
			}
			return nil
		}
		if strings.Contains(rel, ".wrangler/") && (!strings.Contains(rel, "/d1/") || strings.HasPrefix(d.Name(), "metadata")) {
			return nil
		}
		if x := strings.ToLower(filepath.Ext(p)); !d.Type().IsRegular() || x != ".db" && x != ".sqlite" && x != ".sqlite3" {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		b := make([]byte, 16)
		if f.Read(b); bytes.Equal(b, []byte("SQLite format 3\x00")) {
			out = append(out, rel)
		}
		return nil
	})
	return
}

func (e *Engine) copyDir(r *Repo, file string) string {
	return filepath.Join(e.Home, "dbcopies", r.ID, fmt.Sprintf("%x", sha256.Sum256([]byte(file)))[:16])
}

func (e *Engine) realPath(r *Repo, file string) (string, error) {
	if !slices.Contains(e.realFiles(r), file) {
		return "", errors.New("no such database in this project")
	}
	root := r.Main
	if root == "" {
		root = r.Path
	}
	return filepath.Join(root, filepath.FromSlash(file)), nil
}

func (e *Engine) copies(r *Repo, file string) []*DBCopy {
	out := []*DBCopy{}
	l, _ := os.ReadDir(e.copyDir(r, file))
	for _, x := range l {
		at, why, ok := strings.Cut(strings.TrimSuffix(x.Name(), ".db"), "-")
		n, err := strconv.ParseInt(at, 10, 64)
		if i, e2 := x.Info(); ok && err == nil && e2 == nil && strings.HasSuffix(x.Name(), ".db") {
			out = append(out, &DBCopy{ID: x.Name(), At: n / 1000, Size: i.Size(), Why: why})
		}
	}
	slices.SortFunc(out, func(a, b *DBCopy) int { return strings.Compare(b.ID, a.ID) })
	return out
}

// RealDBs looks at the SQLite files in the project folder and says which steps each has not taken yet.
func (e *Engine) RealDBs(ctx context.Context, r *Repo) ([]*Database, error) {
	_, sha, err := r.target(ctx)
	if err != nil {
		return []*Database{}, nil
	}
	all, err := e.Databases(ctx, r, sha)
	if err != nil {
		return nil, err
	}
	src, err := e.dbSources(ctx, r, sha)
	if err != nil {
		return nil, err
	}
	out := []*Database{}
	for _, d := range all { // the kept answer stays as it is
		x := *d
		x.Real = nil
		out = append(out, &x)
	}
	for _, f := range e.realFiles(r) {
		best, at := &RealDB{File: f, Copies: e.copies(r, f), Open: []string{}}, -1
		p, err := e.realPath(r, f)
		if err != nil {
			continue
		}
		i, err := os.Stat(p)
		if err != nil {
			continue
		}
		best.Size = i.Size()
		tx, stop := context.WithTimeout(ctx, dbTime)
		have, keeper, rows, err := e.peek(tx, p, i.Size())
		if err != nil {
			best.Note = clip(err.Error(), 300)
		} else {
			best.Keeper, best.Rows = keeper, rows
			for k, s := range src {
				if s.whole || !s.runs() {
					continue
				}
				if open, note, ok := steps(tx, s, have); ok {
					best.Open, best.Note, at = open, note, k
					break
				}
			}
			if at < 0 {
				// It belongs to the database it shares most tables with.
				most := 0
				for k, d := range out {
					n := 0
					for _, t := range d.Tables {
						if have.Table(t.Name) != nil {
							n++
						}
					}
					if n > most {
						most, at = n, k
					}
				}
				if at >= 0 && !out[at].Whole {
					best.Note = "It is built differently from what the steps describe, so Revlock does not change it."
				}
			}
		}
		stop()
		if at < 0 {
			if len(out) == 0 || err != nil || len(have.Tables) > 0 {
				d := &Database{Name: f, Kind: "SQLite", Tried: true, Tables: []*schema.Table{}, Real: []*RealDB{best}}
				if err == nil {
					d.Tables = have.Tables
				}
				out = append(out, d)
			}
			continue
		}
		out[at].Real = append(out[at].Real, best)
	}
	return out, nil
}

// peek reads a real file through a copy, so the program that uses it is never in the way.
func (e *Engine) peek(ctx context.Context, p string, size int64) (*schema.Schema, string, int64, error) {
	if size > dbMaxFile {
		return nil, "", 0, errors.New("it is larger than 1 GB, so Revlock leaves it alone")
	}
	d, err := os.MkdirTemp(e.Home, "peek-")
	if err != nil {
		return nil, "", 0, err
	}
	defer os.RemoveAll(d)
	to := filepath.Join(d, "copy.db")
	if err := schema.Save(ctx, p, to); err != nil {
		return nil, "", 0, err
	}
	c, err := schema.OpenCopy(ctx, to)
	if err != nil {
		return nil, "", 0, err
	}
	defer c.Close()
	s, err := c.Schema(ctx, true)
	if err != nil {
		return nil, "", 0, err
	}
	var rows int64
	for _, t := range s.Tables {
		rows += t.Rows
	}
	return s, c.Keeper(ctx), rows, nil
}

// steps finds how far a real database has come: after which step does a new one look exactly like it?
func steps(ctx context.Context, s *dbSource, have *schema.Schema) (open []string, note string, ok bool) {
	c, err := schema.OpenCopy(ctx, "")
	if err != nil {
		return nil, "", false
	}
	defer c.Close()
	bare := func(x *schema.Schema) string {
		y := &schema.Schema{}
		for _, t := range x.Tables {
			z := *t
			z.Rows = -1
			y.Tables = append(y.Tables, &z)
		}
		return y.Text()
	}
	want, first, last := bare(have), -1, -1
	for i := 0; i <= len(s.files); i++ {
		if i > 0 {
			if err := c.Run(ctx, s.files[i-1:i]); err != nil {
				return nil, "", false
			}
		}
		x, err := c.Schema(ctx, false)
		if err != nil {
			return nil, "", false
		}
		if bare(x) == want {
			if last = i; first < 0 {
				first = i
			}
		}
	}
	if last < 0 {
		return nil, "", false
	}
	open = []string{}
	for _, f := range s.files[last:] {
		open = append(open, f.Name)
	}
	if first < last {
		var l []string
		for _, f := range s.files[first:last] {
			l = append(l, f.Name)
		}
		note = "Revlock cannot see whether this ran here already, because it adds no table and no field: " + strings.Join(l, ", ")
	}
	return open, note, true
}

// KeepDB puts a copy of a real database aside. Only the newest few stay.
func (e *Engine) KeepDB(ctx context.Context, r *Repo, file, why string) (*DBCopy, error) {
	p, err := e.realPath(r, file)
	if err != nil {
		return nil, err
	}
	dir := e.copyDir(r, file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	id := fmt.Sprintf("%d-%s.db", time.Now().UnixMilli(), why)
	if err := schema.Save(ctx, p, filepath.Join(dir, id)); err != nil {
		os.Remove(filepath.Join(dir, id))
		return nil, err
	}
	l := e.copies(r, file)
	for _, c := range l[min(len(l), dbCopies):] {
		os.Remove(filepath.Join(dir, c.ID))
	}
	return l[0], nil
}

// ApplyDB takes the open steps on a real SQLite file: first on a copy of it, then a copy is kept, then for real.
func (e *Engine) ApplyDB(ctx context.Context, r *Repo, file string) ([]string, error) {
	unlock, err := e.lock(ctx, r, "db")
	if err != nil {
		return nil, err
	}
	defer unlock()
	l, err := e.RealDBs(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, d := range l {
		for _, x := range d.Real {
			if x.File != file {
				continue
			}
			if x.Keeper != "" {
				return nil, fmt.Errorf("%s keeps its own list of steps for this database, so let %s take them", x.Keeper, x.Keeper)
			}
			if len(x.Open) == 0 {
				return nil, errors.New("this database has taken every step already")
			}
			_, sha, err := r.target(ctx)
			if err != nil {
				return nil, err
			}
			src, err := e.dbSources(ctx, r, sha)
			if err != nil {
				return nil, err
			}
			var todo []schema.File
			for _, s := range src {
				if s.name == d.Name {
					for _, f := range s.files {
						if slices.Contains(x.Open, f.Name) {
							todo = append(todo, f)
						}
					}
				}
			}
			if len(todo) != len(x.Open) {
				return nil, errors.New("the steps changed meanwhile. Look at them again")
			}
			p, err := e.realPath(r, file)
			if err != nil {
				return nil, err
			}
			tmp, err := os.MkdirTemp(e.Home, "peek-")
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(tmp)
			try := filepath.Join(tmp, "copy.db")
			if err := schema.Save(ctx, p, try); err != nil {
				return nil, err
			}
			if err := schema.Apply(ctx, try, todo); err != nil {
				return nil, fmt.Errorf("it did not work on a copy, so your database was not touched: %w", err)
			}
			if _, err := e.KeepDB(ctx, r, file, "before"); err != nil {
				return nil, err
			}
			if err := schema.Apply(ctx, p, todo); err != nil {
				return nil, fmt.Errorf("nothing was changed: %w", err)
			}
			return x.Open, nil
		}
	}
	return nil, errors.New("no such database in this project")
}

// PutBackDB brings a kept copy back. What is there now is kept first.
func (e *Engine) PutBackDB(ctx context.Context, r *Repo, file, id string) error {
	unlock, err := e.lock(ctx, r, "db")
	if err != nil {
		return err
	}
	defer unlock()
	p, err := e.realPath(r, file)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(e.copies(r, file), func(c *DBCopy) bool { return c.ID == id }) {
		return errors.New("this copy is gone")
	}
	// Taken aside first: keeping the present state may push the oldest copy out.
	tmp, err := os.MkdirTemp(e.Home, "peek-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	from := filepath.Join(tmp, "copy.db")
	if err := schema.Save(ctx, filepath.Join(e.copyDir(r, file), id), from); err != nil {
		return err
	}
	if _, err := e.KeepDB(ctx, r, file, "putback"); err != nil {
		return err
	}
	return schema.PutBack(ctx, from, p)
}
