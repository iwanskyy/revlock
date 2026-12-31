package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"revlock/internal/gitx"
	"revlock/internal/store"
)

// Issues and PRs are event logs stored in git: refs/revlock/<kind>/<id> points at a commit whose
// tree holds one file per event. Two people editing at once merge by taking the union of files,
// so metadata never conflicts.

const (
	Issues = "issues"
	PRs    = "pr"
)

// kinds are the ones this version understands. Others may come from a newer version and are left alone.
var kinds = map[string]bool{Issues: true, PRs: true, Lanes: true, Notes: true, Features: true, Asks: true, Goals_: true, Recipes: true, Docs: true}

type Event struct {
	ID      string            `json:"id"`
	TS      string            `json:"ts"`
	Author  string            `json:"author"`
	Set     map[string]string `json:"set,omitempty"`
	Comment *Comment          `json:"comment,omitempty"`
}

type Comment struct {
	ID        string `json:"id,omitempty"`
	Author    string `json:"author,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	Body      string `json:"body"`
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Commit    string `json:"commit,omitempty"`
}

type Object struct {
	ID        string            `json:"id"`
	Fields    map[string]string `json:"fields"`
	Comments  []Comment         `json:"comments"`
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
	Author    string            `json:"author"`
}

func (o *Object) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	for k, v := range o.Fields {
		if k != "uid" && k != "github" && k != "github_uid" {
			m[k] = v
		}
	}
	m["id"], m["comments"], m["created_at"], m["updated_at"], m["author"] = o.ID, o.Comments, o.CreatedAt, o.UpdatedAt, o.Author
	return json.Marshal(m)
}

func fold(id string, evs []Event) *Object {
	sort.Slice(evs, func(i, j int) bool { return evs[i].ID < evs[j].ID })
	o := &Object{ID: id, Fields: map[string]string{}, Comments: []Comment{}}
	for i, ev := range evs {
		if i == 0 {
			o.CreatedAt, o.Author = ev.TS, ev.Author
		}
		o.UpdatedAt = ev.TS
		for k, v := range ev.Set {
			if k == "uid" && o.Fields["uid"] != "" {
				continue
			}
			o.Fields[k] = v
			if k == "state" && v != "done" {
				delete(o.Fields, "done_at")
			} else if k == "state" && o.Fields["done_at"] == "" {
				o.Fields["done_at"] = ev.TS
			}
		}
		if ev.Comment != nil {
			c := *ev.Comment
			c.ID, c.Author, c.CreatedAt = ev.ID, ev.Author, ev.TS
			o.Comments = append(o.Comments, c)
		}
	}
	return o
}

func ref(kind, id string) string { return "refs/revlock/" + kind + "/" + id }

var idRe = regexp.MustCompile(`^([A-Z][A-Z0-9]{0,7}-)?[1-9][0-9]{0,8}$`)

func cleanID(kind, id string) (string, error) {
	id = strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(id), "#"))
	if !idRe.MatchString(id) {
		return "", fmt.Errorf("invalid id %q", id)
	}
	return id, nil
}

// tree lists event files of a commit: file name -> blob sha.
func (r *Repo) tree(ctx context.Context, sha string) (map[string]string, error) {
	out, err := r.G.Out(ctx, "ls-tree", sha)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		meta, name, ok := strings.Cut(l, "\t")
		f := strings.Fields(meta)
		if ok && len(f) == 3 && f[1] == "blob" {
			m[name] = f[2]
		}
	}
	return m, nil
}

func (r *Repo) blobs(ctx context.Context, shas []string) (map[string][]byte, error) {
	l, err := r.batch(ctx, shas)
	m := map[string][]byte{}
	for i, b := range l {
		if b == nil {
			return nil, fmt.Errorf("missing object %s", shas[i])
		}
		m[shas[i]] = b
	}
	return m, err
}

// batch reads many objects with one git process, in the order asked for. What is missing comes back as nil.
func (r *Repo) batch(ctx context.Context, names []string) ([][]byte, error) {
	out, err := r.G.Run(ctx, strings.NewReader(strings.Join(names, "\n")+"\n"), nil, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	br := bufio.NewReader(bytes.NewReader(out))
	l := make([][]byte, len(names))
	for i := range names {
		h, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		f := strings.Fields(h)
		if len(f) != 3 {
			continue
		}
		n, _ := strconv.Atoi(f[2])
		l[i] = make([]byte, n)
		if _, err := io.ReadFull(br, l[i]); err != nil {
			return nil, err
		}
		br.ReadByte()
	}
	return l, nil
}

// loadMany reads many objects at once: two git processes in all instead of two for each.
func (r *Repo) loadMany(ctx context.Context, shas map[string]string) (map[string]*Object, error) {
	ids, specs := []string{}, []string{}
	for id, sha := range shas {
		ids, specs = append(ids, id), append(specs, sha+"^{tree}")
	}
	trees, err := r.batch(ctx, specs)
	if err != nil {
		return nil, err
	}
	type file struct{ id, name string }
	files, blobs := []file{}, []string{}
	for i, t := range trees {
		w := len(shas[ids[i]]) / 2 // bytes in a hash
		for len(t) > 0 {
			z := bytes.IndexByte(t, 0)
			if z < 0 || len(t) < z+1+w {
				break
			}
			if _, name, ok := strings.Cut(string(t[:z]), " "); ok {
				files, blobs = append(files, file{ids[i], name}), append(blobs, hex.EncodeToString(t[z+1:z+1+w]))
			}
			t = t[z+1+w:]
		}
	}
	if len(files) == 0 {
		return nil, nil
	}
	data, err := r.batch(ctx, blobs)
	if err != nil {
		return nil, err
	}
	evs := map[string][]Event{}
	for i, f := range files {
		var ev Event
		if json.Unmarshal(data[i], &ev) == nil && ev.ID+".json" == f.name {
			evs[f.id] = append(evs[f.id], ev)
		}
	}
	out := map[string]*Object{}
	for id, l := range evs {
		out[id] = fold(id, l)
	}
	return out, nil
}

func (r *Repo) load(ctx context.Context, id, sha string) (*Object, error) {
	t, err := r.tree(ctx, sha)
	if err != nil {
		return nil, err
	}
	if len(t) == 0 {
		return nil, errors.New("empty object")
	}
	var shas []string
	for _, s := range t {
		shas = append(shas, s)
	}
	bs, err := r.blobs(ctx, shas)
	if err != nil {
		return nil, err
	}
	var evs []Event
	for name, s := range t {
		var ev Event
		if json.Unmarshal(bs[s], &ev) == nil && ev.ID+".json" == name {
			evs = append(evs, ev)
		}
	}
	if len(evs) == 0 {
		return nil, errors.New("no readable events")
	}
	return fold(id, evs), nil
}

func (r *Repo) commitTree(ctx context.Context, files map[string]string, msg string, parents ...string) (string, error) {
	var b strings.Builder
	for n, s := range files {
		fmt.Fprintf(&b, "100644 blob %s\t%s\n", s, n)
	}
	t, err := r.G.Run(ctx, strings.NewReader(b.String()), nil, "mktree")
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", strings.TrimSpace(string(t)), "-m", msg}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	c, err := r.G.Run(ctx, nil, r.G.Identity(ctx), args...)
	return strings.TrimSpace(string(c)), err
}

func (r *Repo) writeEvent(ctx context.Context, ev Event) (name, blob string, err error) {
	b, _ := json.Marshal(ev)
	s, err := r.G.Run(ctx, bytes.NewReader(b), nil, "hash-object", "-w", "--stdin")
	return ev.ID + ".json", strings.TrimSpace(string(s)), err
}

func (e *Engine) event(author string) Event {
	if author == "" {
		author = owner()
	}
	return Event{ID: store.NewID(), TS: nowISO(), Author: author}
}

func (e *Engine) nextID(ctx context.Context, r *Repo, kind string, refs map[string]string) string {
	max := 0
	for name := range refs {
		s := name[strings.LastIndexAny(name, "/-")+1:]
		if n, err := strconv.Atoi(s); err == nil && n > max {
			max = n
		}
	}
	if kind == Issues {
		key := "REV"
		if r.Cfg != nil {
			key = r.Cfg.Project.Key
		}
		return fmt.Sprintf("%s-%d", key, max+1)
	}
	return strconv.Itoa(max + 1)
}

// Create stores a new object. uid identifies it across machines ("" = random).
func (e *Engine) Create(ctx context.Context, r *Repo, kind, author, uid string, set map[string]string) (*Object, error) {
	ev := e.event(author)
	if uid == "" {
		uid = ev.ID
	}
	set["uid"] = uid
	ev.Set = set
	name, blob, err := r.writeEvent(ctx, ev)
	if err != nil {
		return nil, err
	}
	c, err := r.commitTree(ctx, map[string]string{name: blob}, "revlock: "+kind)
	if err != nil {
		return nil, err
	}
	for try := 0; try < 20; try++ {
		refs, err := r.G.Refs(ctx, "refs/revlock/"+kind)
		if err != nil {
			return nil, err
		}
		id := e.nextID(ctx, r, kind, refs)
		if err = r.G.UpdateRef(ctx, ref(kind, id), c, gitx.Zero); err == nil {
			return e.Get(ctx, r, kind, id)
		}
	}
	return nil, errors.New("could not allocate an id")
}

func (e *Engine) Append(ctx context.Context, r *Repo, kind, id, author string, set map[string]string, cm *Comment) (*Object, error) {
	id, err := cleanID(kind, id)
	if err != nil {
		return nil, err
	}
	ev := e.event(author)
	ev.Set, ev.Comment = set, cm
	name, blob, err := r.writeEvent(ctx, ev)
	if err != nil {
		return nil, err
	}
	var last error
	for try := 0; try < 10; try++ {
		old, err := r.G.Commit(ctx, ref(kind, id))
		if err != nil {
			return nil, fmt.Errorf("%s not found", id)
		}
		t, err := r.tree(ctx, old)
		if err != nil {
			return nil, err
		}
		t[name] = blob
		c, err := r.commitTree(ctx, t, "revlock: "+kind+" "+id, old)
		if err != nil {
			return nil, err
		}
		if last = r.G.UpdateRef(ctx, ref(kind, id), c, old); last == nil {
			return e.Get(ctx, r, kind, id)
		}
	}
	return nil, last
}

// reindex brings the SQLite copy in line with git refs; only changed objects are read.
func (e *Engine) reindex(ctx context.Context, r *Repo, kind string) error {
	refs, err := r.G.Refs(ctx, "refs/revlock/"+kind)
	if err != nil {
		return err
	}
	have := map[string]string{}
	rows, err := e.DB.QueryContext(ctx, `SELECT id, sha FROM objects WHERE repo_id=? AND kind=?`, r.ID, kind)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, sha string
		rows.Scan(&id, &sha)
		have[id] = sha
	}
	rows.Close()
	type upd struct {
		sha string
		o   *Object
	}
	changed, want := map[string]upd{}, map[string]string{}
	for name, sha := range refs {
		id := name[strings.LastIndex(name, "/")+1:]
		if have[id] != sha {
			want[id] = sha
		}
		delete(have, id)
	}
	if len(want) > 0 {
		l, err := r.loadMany(ctx, want)
		if err != nil {
			return err
		}
		for id, o := range l { // an unreadable object must not hide the others
			changed[id] = upd{want[id], o}
		}
	}
	if len(changed) == 0 && len(have) == 0 {
		return nil
	}
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id := range have {
		tx.Exec(`DELETE FROM objects WHERE repo_id=? AND kind=? AND id=?`, r.ID, kind, id)
		tx.Exec(`DELETE FROM objects_fts WHERE repo_id=? AND kind=? AND id=?`, r.ID, kind, id)
	}
	type plain Object
	for id, u := range changed {
		b, _ := json.Marshal((*plain)(u.o))
		if _, err := tx.Exec(`INSERT INTO objects(repo_id,kind,id,sha,data) VALUES(?,?,?,?,?)
			ON CONFLICT(repo_id,kind,id) DO UPDATE SET sha=excluded.sha, data=excluded.data`, r.ID, kind, id, u.sha, string(b)); err != nil {
			return err
		}
		tx.Exec(`DELETE FROM objects_fts WHERE repo_id=? AND kind=? AND id=?`, r.ID, kind, id)
		body := u.o.Fields["body"] + u.o.Fields["summary"]
		for _, c := range u.o.Comments {
			body += "\n" + c.Body
		}
		if _, err := tx.Exec(`INSERT INTO objects_fts(repo_id,kind,id,title,body) VALUES(?,?,?,?,?)`, r.ID, kind, id, u.o.Fields["title"], body); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanObject(raw string) (*Object, error) {
	type plain Object
	var p plain
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	o := Object(p)
	return &o, nil
}

func (e *Engine) Get(ctx context.Context, r *Repo, kind, id string) (*Object, error) {
	id, err := cleanID(kind, id)
	if err != nil {
		return nil, err
	}
	if err := e.reindex(ctx, r, kind); err != nil {
		return nil, err
	}
	var raw string
	if err := e.DB.QueryRowContext(ctx, `SELECT data FROM objects WHERE repo_id=? AND kind=? AND id=?`, r.ID, kind, id).Scan(&raw); err != nil {
		return nil, fmt.Errorf("%s not found", id)
	}
	return scanObject(raw)
}

var ftsWord = regexp.MustCompile(`[\p{L}\p{N}_]+`)

// List returns objects, newest first. want filters by exact field value; q is a full-text query.
func (e *Engine) List(ctx context.Context, r *Repo, kind, q string, want map[string]string) ([]*Object, error) {
	if err := e.reindex(ctx, r, kind); err != nil {
		return nil, err
	}
	sq, args := `SELECT data FROM objects WHERE repo_id=? AND kind=?`, []any{r.ID, kind}
	if words := ftsWord.FindAllString(q, -1); len(words) > 0 {
		for i := range words {
			words[i] = `"` + words[i] + `"*`
		}
		sq += ` AND id IN (SELECT id FROM objects_fts WHERE objects_fts MATCH ? AND repo_id=? AND kind=?)`
		args = append(args, strings.Join(words, " "), r.ID, kind)
	}
	rows, err := e.DB.QueryContext(ctx, sq, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Object{}
next:
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		o, err := scanObject(raw)
		if err != nil {
			continue
		}
		for k, v := range want {
			if v != "" && o.Fields[k] != v {
				continue next
			}
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID > out[j].ID
	})
	return out, rows.Err()
}

// mergeObject folds a remote object into the local refs.
func (e *Engine) mergeObject(ctx context.Context, r *Repo, kind, id, rsha string) error {
	name := ref(kind, id)
	remoteObj, err := r.load(ctx, id, rsha)
	if err != nil {
		return nil // written by a newer version or damaged; leave local state alone
	}
	uid := remoteObj.Fields["uid"]
	refs, err := r.G.Refs(ctx, "refs/revlock/"+kind)
	if err != nil {
		return err
	}
	// The same thing (for example one crash) may have been filed here under another number.
	if err := e.reindex(ctx, r, kind); err != nil {
		return err
	}
	all, err := e.List(ctx, r, kind, "", map[string]string{"uid": uid})
	if err != nil {
		return err
	}
	for _, o := range all {
		if o.ID == id {
			continue
		}
		osha := refs[ref(kind, o.ID)]
		m, err := r.union(ctx, kind, rsha, osha)
		if err != nil {
			return err
		}
		rsha = m
		if err := r.G.UpdateRef(ctx, ref(kind, o.ID), gitx.Zero, osha); err != nil {
			return err
		}
	}
	lsha, exists := refs[name]
	switch {
	case !exists:
		return r.G.UpdateRef(ctx, name, rsha, gitx.Zero)
	case lsha == rsha || r.G.IsAncestor(ctx, rsha, lsha):
		return nil
	case r.G.IsAncestor(ctx, lsha, rsha):
		return r.G.UpdateRef(ctx, name, rsha, lsha)
	}
	local, err := r.load(ctx, id, lsha)
	if err == nil && local.Fields["uid"] != uid {
		// Two different objects were given the same number offline: the unsynced local one moves.
		if err := r.G.UpdateRef(ctx, ref(kind, e.nextID(ctx, r, kind, refs)), lsha, gitx.Zero); err != nil {
			return err
		}
		return r.G.UpdateRef(ctx, name, rsha, lsha)
	}
	m, err := r.union(ctx, kind, lsha, rsha)
	if err != nil {
		return err
	}
	return r.G.UpdateRef(ctx, name, m, lsha)
}

func (r *Repo) union(ctx context.Context, kind, a, b string) (string, error) {
	ta, err := r.tree(ctx, a)
	if err != nil {
		return "", err
	}
	tb, err := r.tree(ctx, b)
	if err != nil {
		return "", err
	}
	for n, s := range tb {
		ta[n] = s
	}
	return r.commitTree(ctx, ta, "revlock: merge "+kind, a, b)
}
