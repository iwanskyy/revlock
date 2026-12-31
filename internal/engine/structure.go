package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"path"
	"regexp"
	"revlock/internal/flaws"
	"sort"
	"strings"
	"sync"
)

// The structure of a project falls apart in small steps: a second version of a function that was there already, a file in
// the wrong folder, a layer that reaches into another. This looks for exactly that before work goes in. It compares code
// and asks no model, so it says the same thing every time.

type Problem struct {
	Kind string `json:"kind"` // twice, place, apart, packages or shape
	File string `json:"file"`
	Line int    `json:"line,omitempty"`
	Text string `json:"text"`
}

func readProblems(s string) (out []Problem) {
	if s != "" {
		unJSON(s, &out)
	}
	return
}

func problemsKey(uid string, l []Problem) string {
	var t []string
	for _, p := range l {
		t = append(t, p.Kind+"\x00"+p.File+"\x00"+p.Text)
	}
	sort.Strings(t)
	h := sha256.Sum256([]byte(uid + "\x00" + strings.Join(t, "\x01")))
	return hex.EncodeToString(h[:])
}

func problemsText(l []Problem) string {
	var b strings.Builder
	b.WriteString("This does not fit the structure of the project.\n")
	for _, p := range l {
		at := p.File
		if p.Line > 0 {
			at += fmt.Sprintf(":%d", p.Line)
		}
		b.WriteString("\n- " + at + "\n  " + p.Text)
	}
	b.WriteString("\n\nCorrect it and hand it in again. If it has to be like this, say why in your summary: the person can let it in.")
	return b.String()
}

// structure compares what a merge brings with what was there.
func (e *Engine) structure(ctx context.Context, r *Repo, tip, merge string, twice bool) ([]Problem, error) {
	rules, err := e.Rules(ctx, r)
	if err != nil {
		return nil, err
	}
	if !twice {
		n := 0
		for _, o := range rules {
			if o.Fields["rule"] != "said" {
				n++
			}
		}
		if n == 0 {
			return nil, nil
		}
	}
	out, err := r.G.Out(ctx, "diff", "--name-status", "-M", tip, merge)
	if err != nil {
		return nil, err
	}
	type change struct {
		name     string
		added    bool
		was, now []byte
	}
	var l []*change
	var ask []string
	for _, s := range strings.Split(out, "\n") {
		f := strings.Split(s, "\t")
		if len(f) < 2 || f[0] == "D" || strings.HasPrefix(f[1], `"`) {
			continue
		}
		n := f[len(f)-1]
		l = append(l, &change{name: n, added: f[0] == "A" || f[0][0] == 'R' || f[0][0] == 'C'})
		ask = append(ask, tip+":"+f[1], merge+":"+n)
		if len(l) == 400 {
			break
		}
	}
	if len(l) == 0 {
		return nil, nil
	}
	src, err := r.batch(ctx, ask)
	if err != nil {
		return nil, err
	}
	for i, c := range l {
		c.was, c.now = src[2*i], src[2*i+1]
		if len(c.now) > brainMaxSize {
			c.now = nil
		}
	}
	var ps []Problem
	for _, o := range rules {
		a, b := o.Fields["a"], o.Fields["b"]
		var find func(string, []byte) []flaws.Seen
		if o.Fields["rule"] == "shape" {
			if find, err = ruleShape(a, b); err != nil {
				continue // written by a newer Revlock
			}
		}
		for _, c := range l {
			switch o.Fields["rule"] {
			case "shape":
				if c.now == nil || vendored(c.name) {
					continue
				}
				old := map[string]int{} // what was there may stay, also when it moved
				for _, s := range find(c.name, c.was) {
					old[lineAt(c.was, s.Line)]++
				}
				for _, s := range find(c.name, c.now) {
					t := lineAt(c.now, s.Line)
					if old[t]--; old[t] < 0 {
						ps = append(ps, Problem{"shape", c.name, s.Line, o.Fields["title"] + ". It says: " + t})
					}
				}
			case "place":
				if c.added && fits(a, c.name) && !covers([]string{b}, c.name) {
					ps = append(ps, Problem{"place", c.name, 0, o.Fields["title"] + "."})
				}
			case "apart":
				if c.now == nil || !covers([]string{a}, c.name) {
					continue
				}
				had := map[string]bool{}
				if c.was != nil {
					for _, i := range parseFile(c.name, c.was).imports {
						had[i] = true
					}
				}
				for _, i := range parseFile(c.name, c.now).imports {
					if !had[i] && reachesInto(c.name, i, b) {
						ps = append(ps, Problem{"apart", c.name, lineOf(c.now, i), o.Fields["title"] + ". It now uses " + i + "."})
					}
				}
			case "packages":
				had := packages(c.name, c.was)
				var more []string
				for n := range packages(c.name, c.now) {
					if !had[n] {
						more = append(more, n)
					}
				}
				if len(more) > 0 {
					sort.Strings(more)
					ps = append(ps, Problem{"packages", c.name, 0, o.Fields["title"] + ". New here: " + strings.Join(more[:min(len(more), 8)], ", ") + "."})
				}
			}
		}
	}
	if twice {
		var fresh []body
		for _, c := range l {
			if c.now == nil || isTest(c.name) {
				continue
			}
			had := map[string]bool{}
			for _, f := range bodies(c.name, c.was) {
				had[f.name] = true
			}
			for _, f := range bodies(c.name, c.now) {
				if !had[f.name] {
					fresh = append(fresh, f)
				}
			}
		}
		if len(fresh) > 0 {
			all, err := r.allBodies(ctx, merge)
			if err != nil {
				return nil, err
			}
			brandNew := map[string]bool{}
			for _, f := range fresh {
				brandNew[f.file+"\x00"+f.name] = true
			}
			said := map[string]bool{}
			for _, f := range fresh {
				var best *body
				score := 0.0
				for i := range all {
					g := &all[i]
					if g.file == f.file && g.name == f.name {
						continue
					}
					// Of two new ones only the later is a repetition.
					if brandNew[g.file+"\x00"+g.name] && g.file+"\x00"+g.name > f.file+"\x00"+f.name {
						continue
					}
					if s := alike(f, *g); s > score {
						best, score = g, s
					}
				}
				if best != nil && !said[f.file+f.name] {
					said[f.file+f.name] = true
					ps = append(ps, Problem{"twice", f.file, f.line, fmt.Sprintf("%s does the same as %s in %s:%d. Use that one, or change it so that it serves both.", f.name, best.name, best.file, best.line)})
				}
			}
		}
	}
	if len(ps) > 30 {
		ps = ps[:30]
	}
	return ps, nil
}

// fits says whether a path matches what a person wrote: a name with stars, or a folder.
func fits(pattern, name string) bool {
	if !strings.ContainsAny(pattern, "*?") {
		return pattern == path.Base(name) || covers([]string{pattern}, name)
	}
	t := name
	if !strings.Contains(pattern, "/") {
		t = path.Base(name)
	}
	q := regexp.QuoteMeta(pattern)
	q = strings.ReplaceAll(q, `\*\*/`, `(.*/)?`)
	q = strings.ReplaceAll(q, `\*\*`, `.*`)
	q = strings.ReplaceAll(q, `\*`, `[^/]*`)
	q = strings.ReplaceAll(q, `\?`, `[^/]`)
	re, err := regexp.Compile("^" + q + "$")
	return err == nil && re.MatchString(t)
}

// reachesInto says whether an import written in file leads into folder dir.
func reachesInto(file, imp, dir string) bool {
	var p string
	switch langs[strings.ToLower(path.Ext(file))] {
	case "js", "types":
		if strings.HasPrefix(imp, ".") {
			p = path.Join(path.Dir(file), imp)
		} else {
			p = strings.TrimPrefix(strings.TrimPrefix(imp, "@/"), "~/")
			if p != imp && covers([]string{dir}, "src/"+p) {
				return true
			}
		}
	case "py":
		t := strings.TrimLeft(imp, ".")
		p = strings.ReplaceAll(t, ".", "/")
		if n := len(imp) - len(t); n > 0 {
			d := path.Dir(file)
			for range n - 1 {
				d = path.Dir(d)
			}
			p = path.Join(d, p)
		}
	case "rs":
		p = "src/" + strings.ReplaceAll(strings.TrimPrefix(imp, "crate::"), "::", "/")
	default: // Go and others name the folder at the end of the path
		return imp == dir || strings.HasSuffix(imp, "/"+dir) || strings.Contains(imp, "/"+dir+"/")
	}
	return covers([]string{dir}, p)
}

func lineOf(src []byte, s string) int {
	for i, l := range strings.Split(string(src), "\n") {
		if strings.Contains(l, s) {
			return i + 1
		}
	}
	return 0
}

var (
	goNeeds = regexp.MustCompile(`(?m)^(?:require\s+|\t)([\w.\-/]+\.[\w.\-/]+)\s+v\d`)
	pyNeeds = regexp.MustCompile(`(?m)^([A-Za-z0-9][\w.\-]*)\s*(?:\[[^\]]*\])?\s*(?:[=<>~!;].*)?$`)
	tomlDep = regexp.MustCompile(`(?m)^([A-Za-z0-9][\w\-]*)\s*=`)
)

// packages lists the outside packages a project file asks for.
func packages(file string, src []byte) map[string]bool {
	out := map[string]bool{}
	if src == nil {
		return out
	}
	switch b := path.Base(file); {
	case b == "package.json":
		m := map[string]json.RawMessage{}
		json.Unmarshal(src, &m)
		for _, k := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"} {
			d := map[string]any{}
			json.Unmarshal(m[k], &d)
			for n := range d {
				out[n] = true
			}
		}
	case b == "go.mod":
		for _, l := range strings.Split(string(src), "\n") {
			if m := goNeeds.FindStringSubmatch(l); m != nil && !strings.Contains(l, "// indirect") {
				out[m[1]] = true
			}
		}
	case strings.HasPrefix(b, "requirements") && strings.HasSuffix(b, ".txt"):
		for _, m := range pyNeeds.FindAllStringSubmatch(string(src), -1) {
			out[strings.ToLower(m[1])] = true
		}
	case b == "Cargo.toml":
		in := false
		for _, l := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(l, "[") {
				in = strings.HasSuffix(strings.TrimSpace(l), "dependencies]")
			} else if m := tomlDep.FindStringSubmatch(l); in && m != nil {
				out[m[1]] = true
			}
		}
	}
	return out
}

// --- the same thing twice ---

type body struct {
	file, name string
	line, n    int
	set        map[uint64]bool // short runs of what it does, with its own variable names taken out
}

var (
	piece    = regexp.MustCompile("\"(?:[^\"\\\\\\n]|\\\\.)*\"|'(?:[^'\\\\\\n]|\\\\.)*'|`[^`]*`|[A-Za-z_$][\\w$]*|\\d[\\w.]*|[^\\s\\w]")
	remarks  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	isWord   = regexp.MustCompile(`^[A-Za-z_$]`)
	keywords = map[string]bool{}
	bodyMemo = struct {
		sync.Mutex
		m map[string][]body
	}{m: map[string][]body{}}
)

func init() {
	for _, k := range strings.Fields("if else for while do return break continue switch case default func function def fn let const var in of not and or is None nil null undefined true false True False new try catch except finally throw raise range async await yield match loop mut self this lambda with import from as typeof instanceof len append") {
		keywords[k] = true
	}
}

// bodies cuts the functions out of a file.
func bodies(name string, src []byte) []body {
	lang := langs[strings.ToLower(path.Ext(name))]
	if src == nil || lang != "go" && lang != "js" && lang != "py" && lang != "rs" {
		return nil
	}
	p := parseFile(name, src)
	ls := strings.Split(string(src), "\n")
	var out []body
	for _, s := range p.symbols {
		switch s.Kind {
		case "function", "def", "fn", "func", "const", "let", "method":
		default:
			continue
		}
		if s.Line < 1 || s.Line > len(ls) {
			continue
		}
		t := ""
		if lang == "py" {
			t = indented(ls[s.Line-1:])
		} else if (s.Kind == "const" || s.Kind == "let") && callable(ls[s.Line-1:], s.Name, lang) == "" {
			continue
		} else {
			t = braced(strings.Join(ls[s.Line-1:min(len(ls), s.Line+400)], "\n"), lang)
		}
		if t == "" {
			continue
		}
		b := body{file: name, name: s.Name, line: s.Line}
		b.n, b.set = shape(t, lang)
		out = append(out, b)
	}
	return out
}

func indented(ls []string) string {
	depth := func(s string) int { return len(s) - len(strings.TrimLeft(s, " \t")) }
	at, i := depth(ls[0]), 1
	for i < len(ls) && !strings.HasSuffix(strings.TrimSpace(ls[i-1]), ":") {
		i++
	}
	var out []string
	for ; i < len(ls); i++ {
		if strings.TrimSpace(ls[i]) != "" && depth(ls[i]) <= at {
			break
		}
		out = append(out, ls[i])
	}
	return strings.Join(out, "\n")
}

// braced returns what is between the braces that open after the parameters. For an arrow without braces, its expression.
func braced(t, lang string) string {
	depth, from, round, seen := 0, -1, 0, false
	var quote byte
	for i := 0; i < len(t); i++ {
		c := t[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch {
		case c == '"' || c == '`' || c == '\'' && lang != "rs":
			quote = c
		case c == '/' && i+1 < len(t) && t[i+1] == '/':
			for i < len(t) && t[i] != '\n' {
				i++
			}
		case c == '(' && from < 0:
			round++
		case c == ')' && from < 0:
			round--
			seen = true
		case c == '=' && from < 0 && round == 0 && seen && i+1 < len(t) && t[i+1] == '>':
			if rest := strings.TrimLeft(t[i+2:], " \t\n"); !strings.HasPrefix(rest, "{") {
				if j := strings.IndexAny(rest, ";\n"); j > 0 {
					return rest[:j]
				}
				return rest
			}
		case c == '{' && round == 0 && seen:
			if depth++; from < 0 {
				from = i + 1
			}
		case c == '}' && from >= 0:
			if depth--; depth == 0 {
				return t[from:i]
			}
		}
	}
	return ""
}

// shape turns code into runs of four tokens. Names of variables and texts do not count, what is called does.
func shape(t, lang string) (int, map[uint64]bool) {
	t = remarks.ReplaceAllString(t, " ")
	var clean []string
	for _, l := range strings.Split(t, "\n") {
		s := strings.TrimSpace(l)
		if strings.HasPrefix(s, "//") || lang == "py" && strings.HasPrefix(s, "#") {
			continue
		}
		clean = append(clean, l)
	}
	raw := piece.FindAllString(strings.Join(clean, "\n"), -1)
	ts := make([]string, 0, len(raw))
	for i, w := range raw {
		switch {
		case w == ";" || w == ",":
			continue
		case strings.ContainsAny(w[:1], "\"'`"):
			w = "s"
		case isWord.MatchString(w) && !keywords[w]:
			if !(i+1 < len(raw) && raw[i+1] == "(") && !(i > 0 && raw[i-1] == ".") {
				w = "v"
			}
		}
		ts = append(ts, w)
	}
	set := map[uint64]bool{}
	for i := 0; i+4 <= len(ts); i++ {
		h := fnv.New64a()
		h.Write([]byte(strings.Join(ts[i:i+4], "\x00")))
		set[h.Sum64()] = true
	}
	return len(ts), set
}

var plainName = strings.NewReplacer("_", "", "-", "", "$", "")

// alike returns how much two functions have in common, or 0 when that is too little to speak of a repetition.
func alike(a, b body) float64 {
	if len(a.set) == 0 || len(b.set) == 0 || a.n < 12 || b.n < 12 {
		return 0
	}
	if langs[strings.ToLower(path.Ext(a.file))] != langs[strings.ToLower(path.Ext(b.file))] {
		return 0
	}
	same := 0
	for h := range a.set {
		if b.set[h] {
			same++
		}
	}
	s := float64(same) / float64(len(a.set)+len(b.set)-same)
	an, bn := strings.ToLower(plainName.Replace(a.name)), strings.ToLower(plainName.Replace(b.name))
	if a.n >= 28 && b.n >= 28 && s >= 0.8 || an == bn && len(an) >= 5 && s >= 0.55 {
		return s
	}
	return 0
}

// allBodies reads every function of a commit. Files that did not change are read once.
func (r *Repo) allBodies(ctx context.Context, sha string) ([]body, error) {
	out, err := r.G.Out(ctx, "ls-tree", "-r", sha)
	if err != nil {
		return nil, err
	}
	type file struct{ name, blob string }
	var l []file
	for _, s := range strings.Split(out, "\n") {
		meta, n, ok := strings.Cut(s, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 || f[1] != "blob" || strings.HasPrefix(n, `"`) || isTest(n) || vendored(n) {
			continue
		}
		switch langs[strings.ToLower(path.Ext(n))] {
		case "go", "js", "py", "rs":
			l = append(l, file{n, f[2]})
		}
		if len(l) == 6000 {
			break
		}
	}
	bodyMemo.Lock()
	defer bodyMemo.Unlock()
	if len(bodyMemo.m) > 20000 {
		bodyMemo.m = map[string][]body{}
	}
	var miss []file
	var ask []string
	for _, f := range l {
		if _, ok := bodyMemo.m[f.name+f.blob]; !ok {
			miss, ask = append(miss, f), append(ask, f.blob)
		}
	}
	for i := 0; i < len(miss); i += 300 { // in parts, so the text of a large project is never held at once
		k := min(len(miss), i+300)
		src, err := r.batch(ctx, ask[i:k])
		if err != nil {
			return nil, err
		}
		for j, f := range miss[i:k] {
			var b []body
			if len(src[j]) <= brainMaxSize {
				b = bodies(f.name, src[j])
			}
			bodyMemo.m[f.name+f.blob] = b
		}
	}
	var all []body
	for _, f := range l {
		all = append(all, bodyMemo.m[f.name+f.blob]...)
	}
	return all, nil
}

func vendored(n string) bool {
	for _, d := range []string{"node_modules/", "vendor/", "dist/", "build/", "third_party/", ".min."} {
		if strings.HasPrefix(n, d) || strings.Contains(n, "/"+d) || d == ".min." && strings.Contains(n, d) {
			return true
		}
	}
	return false
}

// LetIn is a person's word that work may go in although it does not fit. It counts for exactly these problems.
func (e *Engine) LetIn(ctx context.Context, r *Repo, id string) (*Lane, error) {
	l, err := e.Lane(ctx, r, id)
	if err != nil {
		return nil, err
	}
	if len(l.Structure) == 0 || !l.Active() {
		return nil, fmt.Errorf("nothing about the structure holds lane %s back", l.ID)
	}
	if err := e.EditTrust(func(t *Trust) error {
		if t.LetIn == nil {
			t.LetIn = map[string]bool{}
		}
		t.LetIn[problemsKey(l.fields["uid"], l.Structure)] = true
		return nil
	}); err != nil {
		return nil, err
	}
	_, err = e.setLane(ctx, r, l, map[string]string{"state": laneQueued, "message": ""})
	return l, err
}

// fitsIn is called with every merge that is about to be checked.
func (e *Engine) fitsIn(ctx context.Context, r *Repo, l *Lane, tip, merge string) ([]Problem, error) {
	twice := e.Prefs(ctx, r).Structure
	if !twice && l.Issue != "" {
		o, err := e.Get(ctx, r, Issues, l.Issue)
		twice = err == nil && o.Fields["goal"] != ""
	}
	ps, err := e.structure(ctx, r, tip, merge, twice)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	t, err := e.Trust()
	if err != nil {
		return nil, err
	}
	if t.LetIn[problemsKey(l.fields["uid"], ps)] {
		return nil, nil
	}
	return ps, nil
}
