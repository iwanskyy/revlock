package engine

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tidying looks for what piles up in a project: the same thing written twice, functions nobody calls, files that grew too
// long, work nobody goes on with. It reads and counts and asks no AI, so it costs nothing. It changes nothing by itself.

type Mess struct {
	Key    string   `json:"key"`
	Kind   string   `json:"kind"` // twice, unused, long, lanes, branches, issues
	Title  string   `json:"title"`
	Text   string   `json:"text"`
	Where  []string `json:"where"`
	Issue  string   `json:"issue,omitempty"` // when an agent is at it
	weight int
}

type Tidying struct {
	At   int64   `json:"at"` // of the last look, 0 for never
	Mess []*Mess `json:"mess"`
	Seen bool    `json:"seen"`
	Left int     `json:"left"` // that the person wants to leave as they are
}

const (
	tidyMost  = 12
	tidyWeek  = 7 * 24 * 3600
	longFile  = 1200
	staleWork = 14 * 24 * time.Hour
	staleTask = 90 * 24 * time.Hour
)

func messKey(kind string, l []string) string {
	l = slices.Clone(l)
	slices.Sort(l)
	return kind + fmt.Sprintf("-%x", sha256.Sum256([]byte(strings.Join(l, "\n"))))[:17]
}

// Tidy looks at the main code and keeps what it found.
func (e *Engine) Tidy(ctx context.Context, r *Repo) (*Tidying, error) {
	_, tip, err := r.target(ctx)
	if err != nil {
		return nil, fmt.Errorf("nothing is committed yet: %w", err)
	}
	all, err := r.allBodies(ctx, tip)
	if err != nil {
		return nil, err
	}
	out := twice(all)
	un, err := r.unused(ctx, tip, all)
	if err != nil {
		return nil, err
	}
	out = append(out, un...)
	long, err := r.long(ctx, tip)
	if err != nil {
		return nil, err
	}
	out = append(out, long...)
	lanes, err := e.List(ctx, r, Lanes, "", nil)
	if err != nil {
		return nil, err
	}
	var idleOnes []string
	for _, o := range lanes {
		if f := o.Fields; f["owner"] == owner() && f["state"] != laneLanded && f["state"] != laneDropped && time.Since(time.Unix(unix(o.UpdatedAt), 0)) > staleWork {
			idleOnes = append(idleOnes, f["title"])
		}
	}
	if n := len(idleOnes); n > 0 {
		out = append(out, &Mess{Key: messKey("lanes", idleOnes), Kind: "lanes", Title: howMany(n, "piece of work was", "pieces of work were") + " begun and left", Text: "Nobody touched them for two weeks. Go on with them, or put them away.", Where: idleOnes, weight: 30})
	}
	old, err := e.Leftovers(ctx, r)
	if err != nil {
		return nil, err
	}
	if n := len(old); n > 0 {
		out = append(out, &Mess{Key: messKey("branches", old), Kind: "branches", Title: howMany(n, "old branch is", "old branches are") + " still there", Text: "All their work is in the main code already, so nothing is lost without them.", Where: old, weight: 10})
	}
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, o := range iss {
		if s := o.Fields["state"]; s != "done" && s != "in_progress" && s != "in_review" && time.Since(time.Unix(unix(o.UpdatedAt), 0)) > staleTask {
			stale = append(stale, o.ID+" "+o.Fields["title"])
		}
	}
	if n := len(stale); n > 0 {
		out = append(out, &Mess{Key: messKey("issues", stale), Kind: "issues", Title: howMany(n, "task waits", "tasks wait") + " for more than three months", Text: "Do they still matter? Close what nobody needs any more, so the list shows what counts.", Where: stale, weight: 20})
	}
	slices.SortStableFunc(out, func(a, b *Mess) int { return cmp.Compare(b.weight, a.weight) })
	b, _ := json.Marshal(out[:min(len(out), 40)])
	if _, err := e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO tidy(repo_id,at,found,seen) VALUES(?,?,?,0)`, r.ID, time.Now().Unix(), string(b)); err != nil {
		return nil, err
	}
	e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": "tidy"})
	return e.Tidied(ctx, r)
}

// Tidied returns what the last look found, without what the person left as it is.
func (e *Engine) Tidied(ctx context.Context, r *Repo) (*Tidying, error) {
	t := &Tidying{Mess: []*Mess{}}
	var raw string
	if e.DB.QueryRowContext(ctx, `SELECT at,found,seen FROM tidy WHERE repo_id=?`, r.ID).Scan(&t.At, &raw, &t.Seen) != nil {
		return t, nil
	}
	var l []*Mess
	if err := unJSON(raw, &l); err != nil {
		return nil, err
	}
	left, err := e.settled(ctx, r, "tidy")
	if err != nil {
		return nil, err
	}
	at, err := e.DB.QueryContext(ctx, `SELECT key,issue FROM tidy_work WHERE repo_id=?`, r.ID)
	if err != nil {
		return nil, err
	}
	work := map[string]string{}
	for at.Next() {
		var k, i string
		at.Scan(&k, &i)
		work[k] = i
	}
	at.Close()
	for _, m := range l {
		if left[m.Key] != 0 {
			t.Left++
			continue
		}
		if m.Issue = work[m.Key]; m.Issue != "" {
			if o, err := e.Get(ctx, r, Issues, m.Issue); err != nil || o.Fields["state"] == "done" && unix(o.UpdatedAt) > t.At {
				continue // tidied since the last look
			}
		}
		if len(t.Mess) < tidyMost {
			t.Mess = append(t.Mess, m)
		}
	}
	return t, nil
}

// TidyLeave takes something off the list for good, as long as it stays as it is.
func (e *Engine) TidyLeave(ctx context.Context, r *Repo, key string) error {
	return e.settle(ctx, r, "tidy", key)
}

func (e *Engine) TidySeen(ctx context.Context, r *Repo) error {
	_, err := e.DB.ExecContext(ctx, `UPDATE tidy SET seen=1 WHERE repo_id=?`, r.ID)
	return err
}

// TidyDue says whether a week has passed since the last look.
func (e *Engine) TidyDue(ctx context.Context, r *Repo) bool {
	var at int64
	e.DB.QueryRowContext(ctx, `SELECT at FROM tidy WHERE repo_id=?`, r.ID).Scan(&at)
	return time.Now().Unix()-at >= tidyWeek
}

// TidyIssue writes one finding down as a task with points an agent has to meet.
func (e *Engine) TidyIssue(ctx context.Context, r *Repo, author, key string) (*Object, error) {
	t, err := e.Tidied(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, m := range t.Mess {
		if m.Key != key {
			continue
		}
		if m.Issue != "" {
			return e.Get(ctx, r, Issues, m.Issue)
		}
		at := "\n\nWhere:\n- " + strings.Join(m.Where, "\n- ")
		var body, points string
		switch m.Kind {
		case "twice":
			body, points = "The same thing is written more than once. Keep one version in the place where it fits best and let the others use it. If they differ on purpose, change nothing and say why in the summary."+at, "What is listed is written only once\nThe check passes, and no test was changed to get there"
		case "unused":
			body, points = "Nothing in the project mentions these functions. Look at each one: is it called in a way that a search does not show, by a framework, by its name in a text, or from outside? Take out only those that are really dead, with what only they needed."+at, "Every function that was taken out had no caller\nThe check passes, and no test was changed to get there"
		case "long":
			body, points = "This file grew too long to keep an overview of. Split it along what belongs together, into two to five files. Move code, do not rewrite it, and keep every name that others use."+at, "Nothing behaves differently\nThe check passes, and no test was changed to get there"
		default:
			return nil, fmt.Errorf("this is nothing for an agent")
		}
		o, err := e.IssueCreate(ctx, r, author, "Tidy up: "+m.Title, body, "low", "manual")
		if err != nil {
			return nil, err
		}
		if o, err = e.SetPoints(ctx, r, author, o.ID, points, true); err != nil {
			return nil, err
		}
		_, err = e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO tidy_work(repo_id,key,issue) VALUES(?,?,?)`, r.ID, key, o.ID)
		return o, err
	}
	return nil, fmt.Errorf("this is not on the list any more")
}

func (b body) at() string { return fmt.Sprintf("%s in %s:%d", b.name, b.file, b.line) }

// twice groups functions that do nearly the same.
func twice(all []body) (out []*Mess) {
	by := map[uint64][]int{}
	for i, b := range all {
		if b.n < 24 { // too short to be worth the trouble
			continue
		}
		for h := range b.set {
			by[h] = append(by[h], i)
		}
	}
	up := make([]int, len(all))
	for i := range up {
		up[i] = i
	}
	var top func(int) int
	top = func(i int) int {
		if up[i] != i {
			up[i] = top(up[i])
		}
		return up[i]
	}
	met := map[[2]int]int{}
	for _, l := range by {
		if len(l) > 30 { // too common to mean anything
			continue
		}
		for i, a := range l {
			for _, b := range l[i+1:] {
				met[[2]int{a, b}]++
			}
		}
	}
	for k, n := range met {
		if a, b := all[k[0]], all[k[1]]; n*3 >= min(len(a.set), len(b.set)) && alike(a, b) > 0 {
			up[top(k[0])] = top(k[1])
		}
	}
	groups := map[int][]body{}
	for i, b := range all {
		groups[top(i)] = append(groups[top(i)], b)
	}
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		slices.SortFunc(g, func(a, b body) int { return cmp.Or(strings.Compare(a.file, b.file), a.line-b.line) })
		var where, id []string
		for _, b := range g {
			where, id = append(where, b.at()), append(id, b.file+" "+b.name)
		}
		title := fmt.Sprintf("“%s” is written %d times", g[0].name, len(g))
		if o := slices.IndexFunc(g, func(b body) bool { return b.name != g[0].name }); o > 0 {
			title = fmt.Sprintf("“%s” and “%s” do nearly the same", g[0].name, g[o].name)
		}
		out = append(out, &Mess{Key: messKey("twice", id), Kind: "twice", Title: title, Text: "These functions do nearly the same. Whoever changes one of them forgets the others.", Where: where[:min(len(where), 12)], weight: 40 + len(g)*g[0].n/10})
	}
	slices.SortFunc(out, func(a, b *Mess) int { return cmp.Or(b.weight-a.weight, strings.Compare(a.Key, b.Key)) })
	return out[:min(len(out), 8)]
}

// Names that a framework, a runtime or a language calls without anybody writing the call down.
var called = regexp.MustCompile(`^(main|init|Test\w*|Benchmark\w*|Example\w*|Fuzz\w*|setup|teardown|setUp|tearDown|__\w+__|GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|default|fetch|scheduled|queue|email|handler|handle|loader|action|middleware|config|metadata|generate\w+|getServerSideProps|getStaticProps|getStaticPaths|render|constructor|toString|toJSON|valueOf|connectedCallback|disconnectedCallback|attributeChangedCallback|on[A-Z]\w*|componentDid\w+|componentWill\w+|shouldComponentUpdate|ngOn\w+)$`)

// unused finds functions whose name appears once in the whole project: where they are written.
func (r *Repo) unused(ctx context.Context, tip string, all []body) ([]*Mess, error) {
	times := map[string]int{}
	for _, b := range all {
		times[b.name]++
	}
	seen := map[string]int{}
	for _, b := range all {
		if times[b.name] == 1 && len(b.name) > 2 && !called.MatchString(b.name) {
			seen[b.name] = 0
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	if err := r.mentions(ctx, tip, seen); err != nil {
		return nil, err
	}
	files := map[string][]string{}
	var l []body
	for _, b := range all {
		if times[b.name] != 1 || seen[b.name] != 1 || called.MatchString(b.name) {
			continue
		}
		ls, ok := files[b.file]
		if !ok {
			src, err := r.G.Run(ctx, nil, nil, "show", tip+":"+b.file)
			if err != nil {
				return nil, err
			}
			ls = strings.Split(string(src), "\n")
			files[b.file] = ls
		}
		if b.line < 1 || b.line > len(ls) || !dead(b, ls) {
			continue
		}
		l = append(l, b)
	}
	if len(l) == 0 {
		return nil, nil
	}
	// By file, so that one task stays small.
	by := map[string][]body{}
	for _, b := range l {
		by[b.file] = append(by[b.file], b)
	}
	var res []*Mess
	for n, g := range by {
		var where, id []string
		size := 0
		for _, b := range g {
			where, id, size = append(where, b.at()), append(id, b.file+" "+b.name), size+b.n
		}
		title := fmt.Sprintf("Nothing uses “%s”", g[0].name)
		if len(g) > 1 {
			title = fmt.Sprintf("%d functions in %s are not used", len(g), path.Base(n))
		}
		res = append(res, &Mess{Key: messKey("unused", id), Kind: "unused", Title: title, Text: "Nothing else in the project mentions them. They look dead, but only a closer look can tell.", Where: where[:min(len(where), 12)], weight: 30 + size/10})
	}
	slices.SortFunc(res, func(a, b *Mess) int { return cmp.Or(b.weight-a.weight, strings.Compare(a.Key, b.Key)) })
	return res[:min(len(res), 6)], nil
}

// mentions counts how often each name stands in the text of a commit.
func (r *Repo) mentions(ctx context.Context, tip string, n map[string]int) error {
	out, err := r.G.Out(ctx, "ls-tree", "-r", "-l", tip)
	if err != nil {
		return err
	}
	var blobs []string
	for _, s := range strings.Split(out, "\n") {
		meta, _, _ := strings.Cut(s, "\t")
		if f := strings.Fields(meta); len(f) == 4 && f[1] == "blob" {
			if size, _ := strconv.Atoi(f[3]); size < 4<<20 {
				blobs = append(blobs, f[2])
			}
		}
	}
	word := func(c byte) bool {
		return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
	}
	for len(blobs) > 0 {
		k := min(len(blobs), 300)
		src, err := r.batch(ctx, blobs[:k])
		if err != nil {
			return err
		}
		blobs = blobs[k:]
		for _, b := range src {
			if bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 {
				continue
			}
			for i := 0; i < len(b); i++ {
				if !word(b[i]) {
					continue
				}
				j := i
				for i < len(b) && word(b[i]) {
					i++
				}
				if c, ok := n[string(b[j:i])]; ok {
					n[string(b[j:i])] = c + 1
				}
			}
		}
	}
	return nil
}

// dead leaves out what others may call from outside of the project or without a name.
func dead(b body, ls []string) bool {
	at, before := strings.TrimSpace(ls[b.line-1]), ""
	if b.line > 1 {
		before = strings.TrimSpace(ls[b.line-2])
	}
	if strings.HasPrefix(before, "@") || strings.HasPrefix(before, "#[") || strings.HasPrefix(before, "//export") || strings.HasPrefix(before, "//go:") {
		return false
	}
	switch langs[strings.ToLower(path.Ext(b.file))] {
	case "go":
		upper := b.name[0] >= 'A' && b.name[0] <= 'Z'
		return strings.HasPrefix(at, "func ") && !(upper && (strings.HasPrefix(at, "func (") || !inFolder(b.file, "internal", "cmd")))
	case "js":
		if strings.HasPrefix(at, "export") {
			return !inFolder(b.file, "app", "pages", "routes", "api", "functions", "plugins", "hooks") && path.Dir(b.file) != "."
		}
		return strings.HasPrefix(at, "function ") || strings.HasPrefix(at, "async function ") || strings.HasPrefix(at, "const ") || strings.HasPrefix(at, "let ")
	case "py":
		return ls[b.line-1] == strings.TrimLeft(ls[b.line-1], " \t") // methods may belong to a class of somebody else
	case "rs":
		return !strings.HasPrefix(at, "pub")
	}
	return false
}

// long finds files that grew out of hand.
func (r *Repo) long(ctx context.Context, tip string) (out []*Mess, err error) {
	b, err := r.G.Out(ctx, "-c", "core.quotePath=false", "grep", "-I", "-c", "", tip, "--")
	if err != nil {
		return nil, err
	}
	for _, s := range strings.Split(b, "\n") {
		s = strings.TrimPrefix(s, tip+":")
		i := strings.LastIndexByte(s, ':')
		if i < 0 {
			continue
		}
		f, lang := s[:i], ""
		n, _ := strconv.Atoi(s[i+1:])
		if lang = langs[strings.ToLower(path.Ext(f))]; n < longFile || isTest(f) || vendored(f) || !slices.Contains([]string{"go", "js", "py", "rs", "c", "types"}, lang) || strings.Contains(f, "generated") || strings.Contains(f, ".gen.") || strings.HasSuffix(f, ".d.ts") || strings.HasSuffix(f, ".pb.go") {
			continue
		}
		out = append(out, &Mess{Key: messKey("long", []string{f}), Kind: "long", Title: fmt.Sprintf("“%s” has %d lines", path.Base(f), n), Text: "A file this long is hard to keep an overview of, for people and for AI tools.", Where: []string{f}, weight: 15 + n/200})
	}
	slices.SortFunc(out, func(a, b *Mess) int { return cmp.Or(b.weight-a.weight, strings.Compare(a.Key, b.Key)) })
	return out[:min(len(out), 3)], nil
}
