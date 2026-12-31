package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// The brain is a map of the project built from what is already on this machine: the files and how they
// refer to each other, the history, and the issues, changes and notes that name them. Nothing is sent
// anywhere and no model is asked, so the same project always gives the same map.

const (
	Notes         = "notes"
	brainMaxFiles = 5000
	brainMaxSize  = 1 << 20
)

type BrainFile struct {
	Path    string   `json:"path"`
	Area    string   `json:"area"`
	Lines   int      `json:"lines"`
	Test    bool     `json:"test,omitempty"`
	Changes int      `json:"changes"` // commits in the last year
	Recent  int      `json:"recent"`  // commits in the last 14 days
	Last    int64    `json:"last"`
	First   int64    `json:"first"`
	Uses    []string `json:"-"`
	UsedBy  []string `json:"-"`
	Symbols []Symbol `json:"-"`
	Remarks []Remark `json:"-"`

	authors map[string]int
	commits []LogEntry
	src     *parsed
	guess   map[string]bool // links inferred from a type name rather than an import
}

type Together struct {
	Path  string `json:"path"`
	Times int    `json:"times"`
	Of    int    `json:"of"`
}

type Brain struct {
	Files     map[string]*BrainFile
	Truncated bool
	pairs     map[[2]string]int
}

type cachedFile struct {
	size, mtime int64
	p           *parsed
}

type history struct {
	head   string
	files  map[string]*BrainFile
	pairs  map[[2]string]int
	recent [][]string // files of each commit of the last two weeks
	past   []change   // what each change was about and what it touched, newest first
}

type brainCache struct {
	mu    sync.Mutex
	files map[string]cachedFile // absolute path
	hist  map[string]*history   // repo id
}

func isTest(p string) bool {
	b := strings.ToLower(path.Base(p))
	return strings.Contains(b, "_test.") || strings.Contains(b, ".test.") || strings.Contains(b, ".spec.") || strings.HasPrefix(b, "test_") ||
		strings.Contains(p, "__tests__/") || strings.HasPrefix(p, "tests/") || strings.HasPrefix(p, "test/") || strings.Contains(b, "tests.")
}

// area groups files the way people talk about a project: by the folder that holds them, at most three deep.
func area(p string) string {
	d := path.Dir(p)
	if d == "." {
		return "root"
	}
	s := strings.Split(d, "/")
	if len(s) > 3 {
		s = s[:3]
	}
	return strings.Join(s, "/")
}

var generated = regexp.MustCompile(`(?i)(\.min\.(js|css)|\.d\.ts|\.lock|lock\.json|lock\.yaml|\.pb\.go|_generated\.\w+|\.d\.ts\.map|\.map)$|(^|/)(node_modules|vendor|dist|third_party)/`)

func (e *Engine) Brain(ctx context.Context, r *Repo) (*Brain, error) {
	out, err := r.G.Run(ctx, nil, nil, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	b := &Brain{Files: map[string]*BrainFile{}}
	var names []string
	for _, n := range strings.Split(string(out), "\x00") {
		if n == "" || generated.MatchString(n) || langs[strings.ToLower(path.Ext(n))] == "" || b.Files[n] != nil {
			continue
		}
		if len(names) == brainMaxFiles {
			b.Truncated = true
			break
		}
		names = append(names, n)
		b.Files[n] = &BrainFile{Path: n, Area: area(n), Test: isTest(n)}
	}
	var wg sync.WaitGroup
	ch := make(chan string)
	for range min(8, runtime.NumCPU()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range ch {
				b.Files[n].src = e.parseCached(filepath.Join(r.Path, filepath.FromSlash(n)), n)
			}
		}()
	}
	for _, n := range names {
		ch <- n
	}
	close(ch)
	wg.Wait()
	for n, f := range b.Files {
		if f.src == nil {
			delete(b.Files, n)
			continue
		}
		f.Lines, f.Symbols, f.Remarks = f.src.lines, f.src.symbols, f.src.remarks
	}
	b.connect(r.Path)
	h, err := e.history(ctx, r)
	if err != nil {
		return nil, err
	}
	for n, x := range h.files {
		if f := b.Files[n]; f != nil {
			f.Changes, f.Recent, f.Last, f.First, f.authors, f.commits = x.Changes, x.Recent, x.Last, x.First, x.authors, x.commits
		}
	}
	b.pairs = h.pairs
	return b, nil
}

func (e *Engine) parseCached(abs, name string) *parsed {
	st, err := os.Lstat(abs)
	if err != nil || !st.Mode().IsRegular() || st.Size() > brainMaxSize {
		return nil
	}
	c := &e.brain
	c.mu.Lock()
	x, ok := c.files[abs]
	c.mu.Unlock()
	if ok && x.size == st.Size() && x.mtime == st.ModTime().UnixNano() {
		return x.p
	}
	src, err := os.ReadFile(abs)
	if err != nil || strings.ContainsRune(string(src[:min(len(src), 800)]), 0) {
		return nil
	}
	p := parseFile(name, src)
	c.mu.Lock()
	if c.files == nil || len(c.files) > 40000 {
		c.files = map[string]cachedFile{}
	}
	c.files[abs] = cachedFile{st.Size(), st.ModTime().UnixNano(), p}
	c.mu.Unlock()
	return p
}

func (b *Brain) connect(root string) {
	mods := map[string]string{} // Go module path -> directory
	pkg := map[string][]*BrainFile{}
	owns := map[string][]string{} // type name -> files that declare it
	bySuffix := map[string][]string{}
	for n, f := range b.Files {
		d := path.Dir(n)
		switch langs[path.Ext(n)] {
		case "go":
			pkg[d] = append(pkg[d], f)
		case "types":
			for _, s := range f.Symbols {
				if s.Name[0] >= 'A' && s.Name[0] <= 'Z' {
					owns[s.Name] = append(owns[s.Name], n)
				}
			}
		case "py":
			m := strings.TrimSuffix(strings.TrimSuffix(n, ".py"), "/__init__")
			for {
				bySuffix[m] = append(bySuffix[m], n)
				_, rest, ok := strings.Cut(m, "/")
				if !ok {
					break
				}
				m = rest
			}
		}
	}
	for d := range pkg {
		for dir := d; ; dir = path.Dir(dir) {
			if raw, err := os.ReadFile(filepath.Join(root, dir, "go.mod")); err == nil {
				for _, l := range strings.Split(string(raw), "\n") {
					if m, ok := strings.CutPrefix(l, "module "); ok {
						mods[strings.TrimSpace(m)] = dir
					}
				}
				break
			}
			if dir == "." || dir == "/" {
				break
			}
		}
	}
	decl := map[string]map[string]string{} // Go package directory -> name -> file
	for d, l := range pkg {
		m := map[string]string{}
		seen := map[string]int{}
		for _, f := range l {
			for _, s := range f.Symbols {
				k := s.Name
				if s.Kind == "method" {
					k = "." + k
				}
				if m[k] != f.Path {
					seen[k]++
				}
				m[k] = f.Path
			}
		}
		for k, n := range seen {
			if n > 1 { // several types share this method name: no way to tell which one is meant
				delete(m, k)
			}
		}
		for _, f := range l {
			for k := range f.src.fields {
				delete(m, "."+k)
			}
		}
		decl[d] = m
	}
	link := func(f *BrainFile, to string, guess bool) {
		t := b.Files[to]
		if t == nil || t == f {
			return
		}
		for _, x := range f.Uses {
			if x == to {
				return
			}
		}
		f.Uses, t.UsedBy = append(f.Uses, to), append(t.UsedBy, f.Path)
		if guess {
			if f.guess == nil {
				f.guess = map[string]bool{}
			}
			f.guess[to] = true
		}
	}
	first := func(c ...string) string {
		for _, x := range c {
			if x = path.Clean(x); b.Files[x] != nil {
				return x
			}
		}
		return ""
	}
	js := func(p string) string {
		c := []string{p}
		base := strings.TrimSuffix(strings.TrimSuffix(p, ".js"), ".jsx")
		for _, x := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".mts", ".vue", ".svelte"} {
			c = append(c, p+x, base+x, p+"/index"+x)
		}
		return first(c...)
	}
	names := make([]string, 0, len(b.Files))
	for n := range b.Files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		f, d := b.Files[n], path.Dir(n)
		switch langs[path.Ext(n)] {
		case "go":
			for ref := range f.src.refs {
				if a, name, ok := strings.Cut(ref, "."); ok && a != "" {
					imp := f.src.alias[a]
					for m, dir := range mods {
						if rest, ok := strings.CutPrefix(imp, m); ok && (rest == "" || rest[0] == '/') {
							link(f, decl[path.Join(dir, rest)][name], false)
						}
					}
				} else {
					link(f, decl[d][ref], false)
				}
			}
		case "js":
			for _, i := range f.src.imports {
				if strings.HasPrefix(i, ".") {
					link(f, js(path.Join(d, i)), false)
				} else if rest, ok := strings.CutPrefix(i, "@/"); ok {
					for _, base := range []string{"src", ".", "app"} {
						if t := js(path.Join(base, rest)); t != "" {
							link(f, t, false)
							break
						}
					}
				}
			}
		case "py":
			for _, i := range f.src.imports {
				if strings.HasPrefix(i, ".") {
					rest := strings.TrimLeft(i, ".")
					base := d
					for range len(i) - len(rest) - 1 {
						base = path.Dir(base)
					}
					p := path.Join(base, strings.ReplaceAll(rest, ".", "/"))
					link(f, first(p+".py", p+"/__init__.py"), false)
				} else if l := bySuffix[strings.ReplaceAll(i, ".", "/")]; len(l) == 1 {
					link(f, l[0], false)
				}
			}
		case "rs":
			stem := strings.TrimSuffix(path.Base(n), ".rs")
			own := path.Join(d, stem)
			if stem == "mod" || stem == "lib" || stem == "main" {
				own = d
			}
			for _, i := range f.src.imports {
				head, rest, _ := strings.Cut(i, "::")
				s := strings.Split(strings.Trim(rest, ":"), "::")
				base := own
				switch head {
				case "crate":
					base = d
					for base != "." && path.Base(base) != "src" {
						base = path.Dir(base)
					}
				case "super":
					base = path.Dir(own)
				}
				for k := len(s); k > 0; k-- {
					p := path.Join(append([]string{base}, s[:k]...)...)
					if t := first(p+".rs", p+"/mod.rs"); t != "" {
						link(f, t, false)
						break
					}
				}
			}
		case "c":
			for _, i := range f.src.imports {
				link(f, first(path.Join(d, i), i, path.Join("include", i), path.Join("src", i)), false)
			}
		case "types":
			for w := range f.src.refs {
				if l := owns[w]; len(l) == 1 {
					link(f, l[0], true)
				}
			}
		case "other":
			for _, i := range f.src.imports {
				i = strings.TrimPrefix(i, "./")
				dots := strings.ReplaceAll(i, ".", "/") // Lua and Haskell write a.b.c
				x := path.Ext(n)
				link(f, first(path.Join(d, i), i, path.Join(d, i)+x, i+x, path.Join(d, dots)+x, dots+x, path.Join("src", dots)+x), false)
			}
		case "web", "doc":
			for _, i := range f.src.imports {
				if !strings.Contains(i, ":") {
					link(f, first(path.Join(d, i), strings.TrimPrefix(i, "/")), false)
				}
			}
		}
	}
	for _, f := range b.Files {
		sort.Strings(f.Uses)
		sort.Strings(f.UsedBy)
	}
}

func (e *Engine) history(ctx context.Context, r *Repo) (*history, error) {
	h := &history{files: map[string]*BrainFile{}, pairs: map[[2]string]int{}}
	head, err := r.G.Commit(ctx, "HEAD")
	if err != nil {
		return h, nil // no commits yet
	}
	k := r.ID + " " + r.Path
	c := &e.brain
	c.mu.Lock()
	old := c.hist[k]
	c.mu.Unlock()
	if old != nil && old.head == head {
		return old, nil
	}
	h.head = head
	// Git waits for as long as the disk does, and a synced folder may have to download its objects first.
	// The map is still useful without history, so it goes on and asks again next time.
	lim, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := r.G.Run(lim, nil, nil, "-c", "core.quotePath=false", "log", "--no-merges", "-n", "3000", "--since=1.year", "--format=%x01%H%x1f%an%x1f%ct%x1f%s", "--name-only", head, "--")
	if err != nil && lim.Err() != nil && ctx.Err() == nil {
		h.head = ""
		return h, nil
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	for _, rec := range strings.Split(string(out), "\x01") {
		l := strings.Split(strings.TrimSpace(rec), "\n")
		f := strings.SplitN(l[0], "\x1f", 4)
		if len(f) != 4 {
			continue
		}
		c := LogEntry{SHA: f[0], Author: f[1], Subject: f[3]}
		fmt.Sscan(f[2], &c.Time)
		var files []string
		for _, n := range l[1:] {
			if n = strings.TrimSpace(n); n != "" {
				files = append(files, n)
			}
		}
		for _, n := range files {
			x := h.files[n]
			if x == nil {
				x = &BrainFile{Last: c.Time, authors: map[string]int{}}
				h.files[n] = x
			}
			x.Changes++
			x.authors[c.Author]++
			x.First = c.Time // the log runs from new to old
			if now-c.Time < int64(recentWork.Seconds()) {
				x.Recent++
			}
			if len(x.commits) < 6 {
				x.commits = append(x.commits, c)
			}
		}
		if now-c.Time < int64(recentWork.Seconds()) {
			h.recent = append(h.recent, files)
		}
		if w := wordsIn(c.Subject); len(files) > 0 && len(files) <= 30 && len(w) > 0 {
			h.past = append(h.past, change{c.SHA, c.Subject, w, append([]string{}, files...), c.Time})
		}
		if len(files) > 1 && len(files) <= 15 { // a sweeping commit says nothing about any pair
			sort.Strings(files)
			for i, a := range files {
				for _, b := range files[i+1:] {
					h.pairs[[2]string{a, b}]++
				}
			}
		}
	}
	c.mu.Lock()
	if c.hist == nil || len(c.hist) > 40 {
		c.hist = map[string]*history{}
	}
	c.hist[k] = h
	c.mu.Unlock()
	return h, nil
}

// together lists files that usually change in the same commit although nothing in the code links them.
func (b *Brain) together(p string) []Together {
	f, out := b.Files[p], []Together{}
	for k, n := range b.pairs {
		o := k[0]
		if o == p {
			o = k[1]
		} else if k[1] != p {
			continue
		}
		g := b.Files[o]
		if f == nil || g == nil || n < 3 || n*2 < min(f.Changes, g.Changes) || has(f.Uses, o) || has(f.UsedBy, o) {
			continue
		}
		out = append(out, Together{o, n, f.Changes})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Times != out[j].Times {
			return out[i].Times > out[j].Times
		}
		return out[i].Path < out[j].Path
	})
	return out[:min(len(out), 6)]
}

func has(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// reach follows "used by" links outwards: everything that could notice a change to these files.
func (b *Brain) reach(from ...string) map[string]int {
	seen := map[string]int{}
	q := append([]string{}, from...)
	for _, x := range from {
		seen[x] = 0
	}
	for len(q) > 0 {
		x := q[0]
		q = q[1:]
		if f := b.Files[x]; f != nil && seen[x] < 6 {
			for _, u := range f.UsedBy {
				if _, ok := seen[u]; !ok {
					seen[u] = seen[x] + 1
					q = append(q, u)
				}
			}
		}
	}
	for _, x := range from {
		delete(seen, x)
	}
	return seen
}

// testsOf lists the tests that reach a file.
func (b *Brain) testsOf(p string) (out []string) {
	for n := range b.reach(p) {
		if b.Files[n].Test {
			out = append(out, n)
		}
	}
	return
}

type BrainMap struct {
	Files     []*BrainFile        `json:"files"`
	Links     [][2]int            `json:"links"`
	Together  [][3]int            `json:"together"`
	Notes     []*Object           `json:"notes"`
	Named     map[string][]string `json:"named"` // file -> ids of open issues that name it
	Truncated bool                `json:"truncated,omitempty"`
}

func (e *Engine) BrainMap(ctx context.Context, r *Repo) (*BrainMap, error) {
	b, err := e.shown(ctx, r)
	if err != nil {
		return nil, err
	}
	m := &BrainMap{Files: []*BrainFile{}, Links: [][2]int{}, Together: [][3]int{}, Named: map[string][]string{}, Truncated: b.Truncated}
	at := map[string]int{}
	for _, f := range b.Files {
		m.Files = append(m.Files, f)
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	for i, f := range m.Files {
		at[f.Path] = i
	}
	for i, f := range m.Files {
		for _, u := range f.Uses {
			m.Links = append(m.Links, [2]int{i, at[u]})
		}
		for _, t := range b.together(f.Path) {
			if j := at[t.Path]; j > i {
				m.Together = append(m.Together, [3]int{i, j, t.Times})
			}
		}
	}
	if m.Notes, err = e.List(ctx, r, Notes, "", map[string]string{"state": "kept"}); err != nil {
		return nil, err
	}
	e.Doubt(ctx, r, m.Notes)
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	for _, o := range iss {
		if o.Fields["state"] == "done" {
			continue
		}
		for _, f := range b.mentions(o) {
			m.Named[f] = append(m.Named[f], o.ID)
		}
	}
	return m, nil
}

var fileWord = regexp.MustCompile(`[\w@.\-/]+\.\w{1,6}`)

// mentions finds the files an issue names, in its text or in a stack trace.
func (b *Brain) mentions(o *Object) []string {
	t := o.Fields["title"] + "\n" + o.Fields["body"]
	for _, c := range o.Comments {
		t += "\n" + c.File + "\n" + c.Body
	}
	var out []string
	for _, w := range fileWord.FindAllString(t, 400) {
		if w = strings.TrimPrefix(w, "./"); b.Files[w] != nil && !has(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// --- notes: what the code cannot say ---

var noteKinds = map[string]string{"decision": "Decided", "tried": "Tried, did not work", "fact": "Good to know"}

func kindName(k string) string {
	if k == Rule {
		return "Rule of the person"
	}
	return noteKinds[k]
}

func (e *Engine) Remember(ctx context.Context, r *Repo, author, kind, title, body string, files []string) (*Object, error) {
	title = clip(strings.ReplaceAll(title, "\n", " "), 200)
	if title == "" {
		return nil, errors.New("title is required")
	}
	if kind == "" {
		kind = "fact"
	}
	if noteKinds[kind] == "" {
		return nil, errors.New("kind must be decision, tried or fact")
	}
	for i, f := range files {
		files[i] = path.Clean(filepath.ToSlash(strings.TrimPrefix(f, r.Path+"/")))
	}
	same, err := e.List(ctx, r, Notes, "", map[string]string{"title": title, "state": "kept"})
	if err != nil {
		return nil, err
	}
	if len(same) > 0 {
		return same[0], nil
	}
	head, _ := r.G.Commit(ctx, "HEAD")
	o, err := e.Create(ctx, r, Notes, author, "", map[string]string{"title": title, "body": clip(body, 8000), "kind": kind, "files": strings.Join(files, "\n"), "commit": head, "state": "kept"})
	if err == nil {
		e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	}
	return o, err
}

func (e *Engine) Forget(ctx context.Context, r *Repo, author, id string) error {
	_, err := e.Append(ctx, r, Notes, id, author, map[string]string{"state": "dropped"}, nil)
	if err == nil {
		e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": id})
	}
	return err
}

type Knows struct {
	Name  string `json:"name"`
	Times int    `json:"times"`
}

type Reach struct {
	Path string `json:"path"`
	Far  int    `json:"far"`
}

type FileView struct {
	*BrainFile
	Uses      []string   `json:"uses"`
	UsedBy    []string   `json:"used_by"`
	Guessed   []string   `json:"guessed,omitempty"`
	Reaches   int        `json:"reaches"`
	Tests     []string   `json:"tests"`
	Together  []Together `json:"together"`
	Symbols   []Symbol   `json:"symbols"`
	Remarks   []Remark   `json:"remarks"`
	Knows     []Knows    `json:"knows"`
	Commits   []LogEntry `json:"commits"`
	Notes     []*Object  `json:"notes"`
	Issues    []*Object  `json:"issues"`
	WorkingOn []*Lane    `json:"lanes"`
	Feature   *Feature   `json:"feature,omitempty"`
}

func (b *Brain) knows(files ...string) []Knows {
	n := map[string]int{}
	for _, f := range files {
		if x := b.Files[f]; x != nil {
			for a, c := range x.authors {
				n[a] += c
			}
		}
	}
	out := []Knows{}
	for a, c := range n {
		out = append(out, Knows{a, c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Times != out[j].Times {
			return out[i].Times > out[j].Times
		}
		return out[i].Name < out[j].Name
	})
	return out[:min(len(out), 4)]
}

// find accepts a path, the end of a path, or the name of something declared in one file.
func (b *Brain) find(q string) (*BrainFile, error) {
	q = strings.TrimPrefix(strings.TrimSpace(q), "./")
	if f := b.Files[q]; f != nil {
		return f, nil
	}
	var hit []string
	for n := range b.Files {
		if strings.HasSuffix(n, "/"+q) {
			hit = append(hit, n)
		}
	}
	if len(hit) == 0 {
		for n, f := range b.Files {
			for _, s := range f.Symbols {
				if s.Name == q {
					hit = append(hit, n)
					break
				}
			}
		}
	}
	sort.Strings(hit)
	switch len(hit) {
	case 0:
		return nil, fmt.Errorf("no file or name %q in this project", q)
	case 1:
		return b.Files[hit[0]], nil
	}
	return nil, fmt.Errorf("%q could be %s", q, strings.Join(hit[:min(len(hit), 8)], ", "))
}

func (e *Engine) BrainFile(ctx context.Context, r *Repo, q string) (*FileView, error) {
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil, err
	}
	f, err := b.find(strings.TrimPrefix(q, r.Path+"/"))
	if err != nil {
		return nil, err
	}
	near := b.reach(f.Path)
	v := &FileView{BrainFile: f, Uses: nn(f.Uses), UsedBy: nn(f.UsedBy), Reaches: len(near), Tests: []string{}, Together: b.together(f.Path), Symbols: nn(f.Symbols),
		Remarks: nn(f.Remarks), Knows: b.knows(f.Path), Commits: nn(f.commits), Notes: []*Object{}, Issues: []*Object{}, WorkingOn: []*Lane{}}
	for g := range f.guess {
		v.Guessed = append(v.Guessed, g)
	}
	for n := range near {
		if b.Files[n].Test {
			v.Tests = append(v.Tests, n)
		}
	}
	sort.Slice(v.Tests, func(i, j int) bool {
		a, b := v.Tests[i], v.Tests[j]
		if near[a] != near[b] {
			return near[a] < near[b]
		}
		return a < b
	})
	notes, err := e.List(ctx, r, Notes, "", map[string]string{"state": "kept"})
	if err != nil {
		return nil, err
	}
	for _, o := range notes {
		if covers(lines(o.Fields["files"]), f.Path) {
			v.Notes = append(v.Notes, o)
		}
	}
	e.Doubt(ctx, r, v.Notes)
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	for _, o := range iss {
		if has(b.mentions(o), f.Path) {
			v.Issues = append(v.Issues, o)
		}
	}
	if t, err := e.Tree(ctx, r); err == nil && !t.Guessed {
		v.Feature = t.owner(f.Path)
	}
	lanes, err := e.Lanes(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, l := range lanes {
		if l.Active() && (has(l.Files, f.Path) || covers(l.Areas, f.Path)) {
			v.WorkingOn = append(v.WorkingOn, l)
		}
	}
	return v, nil
}

func nn[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func lines(s string) []string {
	out := []string{}
	for _, x := range strings.Split(s, "\n") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// covers tells whether p is one of the paths or lies inside one of them.
func covers(l []string, p string) bool {
	for _, x := range l {
		x = strings.TrimSuffix(strings.TrimSuffix(x, "**"), "/")
		if x != "" && x != "." && (x == p || strings.HasPrefix(p, x+"/")) {
			return true
		}
	}
	return false
}

// Text is the same view for an agent: short, and with the things it would otherwise get wrong first.
func (v *FileView) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %d lines, changed %d times in a year\n", v.Path, v.Lines, v.Changes)
	if x := v.Feature; x != nil {
		fmt.Fprintf(&b, "Part of %s (%s)", x.Title, x.Role)
		if n := len(x.Carries); n > 0 {
			fmt.Fprintf(&b, ", which %d other features build on", n)
		}
		b.WriteString("\n")
	}
	for _, l := range v.WorkingOn {
		fmt.Fprintf(&b, "BEING CHANGED NOW by %s in lane %s: %s\n", l.Who(), l.ID, l.Title)
	}
	for _, o := range v.Notes {
		fmt.Fprintf(&b, "%s: %s\n", kindName(o.Fields["kind"]), o.Fields["title"])
		if t := o.Fields["body"]; t != "" {
			fmt.Fprintf(&b, "  %s\n", strings.ReplaceAll(clip(t, 600), "\n", "\n  "))
		}
		if t := o.Fields["doubt"]; t != "" {
			fmt.Fprintf(&b, "  %s\n", t)
		}
	}
	for _, x := range v.Remarks {
		fmt.Fprintf(&b, "%s line %d: %s\n", x.Tag, x.Line, x.Text)
	}
	some := func(label string, l []string) {
		if len(l) == 0 {
			return
		}
		more := ""
		if len(l) > 12 {
			more = fmt.Sprintf(" and %d more", len(l)-12)
			l = l[:12]
		}
		fmt.Fprintf(&b, "%s: %s%s\n", label, strings.Join(l, ", "), more)
	}
	some("Uses", v.Uses)
	some("Used by", v.UsedBy)
	fmt.Fprintf(&b, "A change here can reach %d files.\n", v.Reaches)
	if len(v.Tests) == 0 {
		b.WriteString("No test reaches this file.\n")
	}
	some("Tests that reach it", v.Tests)
	for _, t := range v.Together {
		fmt.Fprintf(&b, "Usually changes together with %s (%d of %d times), although no import links them.\n", t.Path, t.Times, t.Of)
	}
	var s []string
	for _, x := range v.Symbols {
		s = append(s, fmt.Sprintf("%s:%d", x.Name, x.Line))
	}
	if len(s) > 60 {
		s = append(s[:60], "…")
	}
	some2 := strings.Join(s, " ")
	if some2 != "" {
		fmt.Fprintf(&b, "Declares: %s\n", some2)
	}
	for _, o := range v.Issues[:min(len(v.Issues), 6)] {
		fmt.Fprintf(&b, "%s [%s] %s\n", o.ID, o.Fields["state"], o.Fields["title"])
	}
	for _, c := range v.Commits {
		fmt.Fprintf(&b, "%s %s (%s)\n", c.SHA[:8], c.Subject, c.Author)
	}
	return b.String()
}

var stop = map[string]bool{}

func init() {
	for _, w := range strings.Fields("the a an is are was were do does did how what where which who why when in on of to for from with and or not this that it its be can could should would i we you our my me there their about into by at as if then than work works working file files code function") {
		stop[w] = true
	}
}

type Hit struct {
	Path    string   `json:"path"`
	Score   int      `json:"score"`
	Symbols []Symbol `json:"symbols"`
	UsedBy  int      `json:"used_by"`
}

type Answer struct {
	Files   []Hit      `json:"files"`
	Notes   []*Object  `json:"notes"`
	Issues  []*Object  `json:"issues"`
	Changes []*Object  `json:"changes"`
	Commits []LogEntry `json:"commits"`
	Docs    []*Doc     `json:"docs"`
}

// Ask finds what the project knows about a question. It matches words, so the answer is a place to look, not a guess.
func (e *Engine) Ask(ctx context.Context, r *Repo, q string) (*Answer, error) {
	var ws []string
	for _, w := range ftsWord.FindAllString(strings.ToLower(q), 40) {
		if len(w) > 1 && !stop[w] && !has(ws, w) {
			ws = append(ws, w)
		}
	}
	a := &Answer{Files: []Hit{}, Notes: []*Object{}, Issues: []*Object{}, Changes: []*Object{}, Commits: []LogEntry{}, Docs: []*Doc{}}
	if len(ws) == 0 {
		return a, errors.New("ask with at least one word that names something")
	}
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, f := range b.Files {
		h, matched := Hit{Path: f.Path, UsedBy: len(f.UsedBy), Symbols: []Symbol{}}, 0
		lp := strings.ToLower(f.Path)
		base := strings.TrimSuffix(path.Base(lp), path.Ext(lp))
		for _, w := range ws {
			best := 0
			stem := w
			if len(w) > 4 {
				stem = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(w, "ing"), "es"), "s")
			}
			if base == w {
				best = 14
			} else if strings.Contains(base, stem) {
				best = 9
			} else if strings.Contains(lp, stem) {
				best = 5
			}
			for _, s := range f.Symbols {
				n, k := strings.ToLower(s.Name), 0
				if n == w {
					k = 14
				} else if strings.Contains(n, stem) {
					k = 6
				}
				if k > 0 && len(h.Symbols) < 8 {
					h.Symbols = append(h.Symbols, s)
				}
				best = max(best, k)
			}
			if best > 0 {
				matched++
			}
			h.Score += best
		}
		if matched == 0 {
			continue
		}
		h.Score = h.Score*matched + min(len(f.UsedBy), 10)
		if f.Test {
			h.Score /= 2
		}
		a.Files = append(a.Files, h)
	}
	sort.Slice(a.Files, func(i, j int) bool {
		if a.Files[i].Score != a.Files[j].Score {
			return a.Files[i].Score > a.Files[j].Score
		}
		return a.Files[i].Path < a.Files[j].Path
	})
	a.Files = a.Files[:min(len(a.Files), 10)]
	for _, x := range []struct {
		kind string
		to   *[]*Object
	}{{Notes, &a.Notes}, {Issues, &a.Issues}, {PRs, &a.Changes}} {
		if *x.to, err = e.searchAny(ctx, r, x.kind, ws, 6); err != nil {
			return nil, err
		}
	}
	ds, err := e.searchAny(ctx, r, Docs, ws, 5)
	if err != nil {
		return nil, err
	}
	for _, o := range ds {
		a.Docs = append(a.Docs, docOf(o, false))
	}
	e.Doubt(ctx, r, a.Notes)
	h, err := e.history(ctx, r)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, f := range h.files {
		for _, c := range f.commits {
			n, s := 0, strings.ToLower(c.Subject)
			for _, w := range ws {
				if strings.Contains(s, w) {
					n++
				}
			}
			if n*2 > len(ws) && !seen[c.SHA] {
				seen[c.SHA] = true
				a.Commits = append(a.Commits, c)
			}
		}
	}
	sort.Slice(a.Commits, func(i, j int) bool { return a.Commits[i].Time > a.Commits[j].Time })
	a.Commits = a.Commits[:min(len(a.Commits), 6)]
	return a, nil
}

func (e *Engine) searchAny(ctx context.Context, r *Repo, kind string, ws []string, limit int) ([]*Object, error) {
	if err := e.reindex(ctx, r, kind); err != nil {
		return nil, err
	}
	q := make([]string, len(ws))
	for i, w := range ws {
		q[i] = `"` + w + `"*`
	}
	rows, err := e.DB.QueryContext(ctx, `SELECT o.data FROM objects_fts f JOIN objects o ON o.repo_id=f.repo_id AND o.kind=f.kind AND o.id=f.id
		WHERE objects_fts MATCH ? AND f.repo_id=? AND f.kind=? ORDER BY bm25(objects_fts, 0, 0, 4, 5, 1) LIMIT ?`, strings.Join(q, " OR "), r.ID, kind, limit*2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Object{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if o, err := scanObject(raw); err == nil && o.Fields["state"] != "dropped" && len(out) < limit {
			out = append(out, o)
		}
	}
	return out, rows.Err()
}

func (a *Answer) Text() string {
	var b strings.Builder
	for _, o := range a.Notes {
		fmt.Fprintf(&b, "%s: %s (note %s)\n", kindName(o.Fields["kind"]), o.Fields["title"], o.ID)
		if t := o.Fields["body"]; t != "" {
			fmt.Fprintf(&b, "  %s\n", strings.ReplaceAll(clip(t, 500), "\n", "\n  "))
		}
		if t := o.Fields["doubt"]; t != "" {
			fmt.Fprintf(&b, "  %s\n", t)
		}
	}
	for _, d := range a.Docs {
		fmt.Fprintf(&b, "Document %s: %s. Read it with brain_doc\n", d.ID, d.Title)
	}
	for _, h := range a.Files {
		fmt.Fprintf(&b, "%s", h.Path)
		for i, s := range h.Symbols {
			if i == 0 {
				b.WriteString("  ")
			}
			fmt.Fprintf(&b, " %s:%d", s.Name, s.Line)
		}
		if h.UsedBy > 0 {
			fmt.Fprintf(&b, "  (used by %d)", h.UsedBy)
		}
		b.WriteString("\n")
	}
	for _, o := range a.Issues {
		fmt.Fprintf(&b, "%s [%s] %s\n", o.ID, o.Fields["state"], o.Fields["title"])
	}
	for _, o := range a.Changes {
		fmt.Fprintf(&b, "#%s [%s] %s\n", o.ID, o.Fields["state"], o.Fields["title"])
	}
	for _, c := range a.Commits {
		fmt.Fprintf(&b, "%s %s\n", c.SHA[:8], c.Subject)
	}
	if b.Len() == 0 {
		return "Nothing in this project matches. Try the name of a function, a file or an error."
	}
	return b.String()
}
