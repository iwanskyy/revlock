package flaws

import (
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

type Place struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Flaw is one hole: where it is, what can happen, and from where the harm comes.
type Flaw struct {
	Kind  string `json:"kind"`
	CWE   int    `json:"cwe"`
	Name  string `json:"name"`
	Fix   string `json:"fix"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Text  string `json:"text"`
	Level string `json:"level"` // sure, look, note
	From  *Place `json:"from,omitempty"`
}

type File struct {
	Path string
	Text []byte
}

func itoa(n int) string { return strconv.Itoa(n) }

const most = 1 << 20 // larger files are made by programs

var (
	rawIn    = regexp.MustCompile(`\{\{-?\s*\$?([\w.]+)[^{}]*\|\s*(?:safe|raw)\b|<%-\s*([\w.]+)|\{\{\{\s*([\w.]+)|\{\{&\s*([\w.]+)|\{!!\s*\$?([\w]+)|!=\s*([\w.]+)\s*$|v-html="([\w.]+)"|\{@html\s+([\w.]+)|th:utext="\$\{([\w.]+)`)
	noEsc    = regexp.MustCompile(`(?s)\{%-?\s*autoescape\s+(?:false|off)\s*-?%\}(.*?)\{%-?\s*endautoescape`)
	plainV   = regexp.MustCompile(`\{\{-?\s*([\w.]+)`)
	script   = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	testRe   = regexp.MustCompile(`(?i)(?:^|/)(?:__tests__|tests?|testdata|specs?|fixtures?|mocks?|e2e|[\w-]+-tests?)/|(?:_test|\.test|\.spec|_spec|\.stories)\.\w+$|(?:^|/)(?:test_[^/]*|conftest)\.py$|\.d\.ts$`)
	asideRe  = regexp.MustCompile(`(?i)(?:^|/)(?:examples?|samples?|demos?|docs?|docs_src|playgrounds?|tutorials?)/`)
	serverRe = regexp.MustCompile(`flask|django|fastapi|starlette|bottle|tornado|aiohttp|sanic|pyramid|falcon|werkzeug|cherrypy|quart|litestar|http\.server|lambda_handler|\bcgi\b|webapp2|web\.py`)
	propRe   = regexp.MustCompile(`(?m)^\s*([\w.-]+)\s*[=:]\s*(\S.*?)\s*$`)
)

func isPage(p string) bool {
	return contains(strings.ToLower(path.Ext(p)), ".html .htm .jinja .jinja2 .j2 .ejs .hbs .handlebars .mustache .twig .tpl .pug .vue .svelte .njk .tmpl .ftl .xhtml") || strings.HasSuffix(p, ".blade.php")
}

// Wanted says whether a file can hold a hole that this package knows.
func Wanted(p string) bool {
	l, _, _ := langOf(p)
	return l != 0 || light(p) != nil || isPage(p) || strings.HasSuffix(p, ".properties")
}

// Find looks through the code of a project.
func Find(l []File) []Flaw {
	p := &project{funcs: map[string][]*function{}, classes: map[string][]*class{}, heirs: map[string][]*class{}, props: map[string]string{}, raw: map[string][]string{}, names: map[string][]*file{}}
	files := make([]*file, len(l))
	each(len(l), func(_, i int) {
		f := l[i]
		if g, ts, jsx := langOf(f.Path); g != 0 && len(f.Text) < most && !testRe.MatchString(f.Path) && !made(f.Path, f.Text) {
			s, page := string(f.Text), ""
			if ext := strings.ToLower(path.Ext(f.Path)); g == js && contains(ext, ".html .htm .vue .svelte") {
				if contains(ext, ".vue .svelte") {
					page = s
				}
				if s = scripts(s); s == "" {
					return
				}
			}
			x := &file{path: f.Path, l: g, src: s, page: page, top: parse(s, g, ts, jsx, 1)}
			x.web = g == py && (strings.Contains(s, "flask") || strings.Contains(s, "bottle") || strings.Contains(s, "sanic") || strings.Contains(s, "@app.route"))
			x.server = g != py || serverRe.MatchString(s)
			x.aside = asideRe.MatchString(f.Path)
			files[i] = x
		}
	})
	for i, f := range l {
		if x := files[i]; x != nil {
			p.files = append(p.files, x)
			p.index(x, x.top.N, nil)
			b := strings.TrimSuffix(path.Base(x.path), path.Ext(x.path))
			p.names[b] = append(p.names[b], x)
			if b == "index" || b == "__init__" {
				b = path.Base(path.Dir(x.path))
				p.names[b] = append(p.names[b], x)
			}
		}
		if strings.HasSuffix(f.Path, ".properties") {
			for _, m := range propRe.FindAllStringSubmatch(string(f.Text), -1) {
				p.props[m[1]] = m[2]
			}
		}
		if isPage(f.Path) {
			p.page(f)
		}
	}
	for _, c := range p.classes {
		for _, x := range c {
			for _, b := range x.bases {
				if i := strings.LastIndexByte(b, '.'); i >= 0 {
					b = b[i+1:]
				}
				p.heirs[b] = append(p.heirs[b], x)
			}
		}
	}
	var mu sync.Mutex
	all := map[string]*Flaw{}
	n := workers(len(p.files))
	var at atomic.Int64
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			w := &walker{p: p, out: map[string]*Flaw{}}
			w.reset()
			for {
				i := int(at.Add(1)) - 1
				if i >= len(p.files) {
					break
				}
				w.file(p.files[i])
				if len(w.past) > 20000 || len(w.mods) > 300 {
					w.reset()
				}
			}
			mu.Lock()
			for k, x := range w.out {
				if old := all[k]; old == nil || rank[x.Level] < rank[old.Level] || rank[x.Level] == rank[old.Level] && before(x, old) {
					all[k] = x
				}
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	src := map[string]*file{}
	for _, f := range p.files {
		src[f.path] = f
	}
	out := make([]Flaw, 0, len(all))
	for _, x := range all {
		a := kinds[x.Kind]
		x.CWE, x.Name, x.Fix = a.cwe, a.name, a.fix
		x.Text = src[x.Path].at(x.Line)
		if x.From != nil {
			x.From.Text = src[x.From.Path].at(x.From.Line)
		}
		out = append(out, *x)
	}
	out = append(out, lightly(l)...)
	slices.SortFunc(out, func(a, b Flaw) int {
		if rank[a.Level] != rank[b.Level] {
			return rank[a.Level] - rank[b.Level]
		}
		if a.Path != b.Path {
			return strings.Compare(a.Path, b.Path)
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	return out
}

func before(a, b *Flaw) bool {
	return a.From != nil && (b.From == nil || a.From.Path+itoa(a.From.Line+1e6) < b.From.Path+itoa(b.From.Line+1e6))
}

func workers(n int) int { return max(1, min(n, runtime.NumCPU()-1)) }

func each(n int, f func(w, i int)) {
	var at atomic.Int64
	var wg sync.WaitGroup
	for k := range workers(n) {
		wg.Go(func() {
			for {
				i := int(at.Add(1)) - 1
				if i >= n {
					return
				}
				f(k, i)
			}
		})
	}
	wg.Wait()
}

func (f *file) at(line int) string {
	if f == nil {
		return ""
	}
	s := f.src
	for i := 1; i < line; i++ {
		_, r, ok := strings.Cut(s, "\n")
		if !ok {
			return ""
		}
		s = r
	}
	s, _, _ = strings.Cut(s, "\n")
	if s = strings.TrimSpace(s); len(s) > 200 {
		s = strings.ToValidUTF8(s[:200], "") + "…"
	}
	return s
}

// made says whether a program wrote the file, such as a bundle.
func made(p string, b []byte) bool {
	if strings.Contains(p, ".min.") || strings.Contains(p, "node_modules/") || strings.Contains(p, "vendor/") || strings.Contains(p, "bower_components/") {
		return true
	}
	lines := 1 + strings.Count(string(b[:min(len(b), 60000)]), "\n")
	return len(b) > 20000 && min(len(b), 60000)/lines > 400
}

// scripts keeps the scripts of a page on their lines.
func scripts(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range script.FindAllStringSubmatchIndex(s, -1) {
		if strings.Contains(s[m[2]:m[3]], "json") || strings.Contains(s[m[2]:m[3]], "template") {
			continue
		}
		b.WriteString(strings.Repeat("\n", strings.Count(s[last:m[4]], "\n")))
		b.WriteString(s[m[4]:m[5]])
		b.WriteString(";")
		last = m[5]
	}
	return b.String()
}

// page notes which values a template writes as they are.
func (p *project) page(f File) {
	s := string(f.Text)
	base := path.Base(f.Path)
	base = strings.TrimSuffix(strings.TrimSuffix(base, path.Ext(base)), ".blade")
	add := func(n string) {
		if n != "" {
			n, _, _ = strings.Cut(n, ".")
			p.raw[base] = append(p.raw[base], n)
		}
	}
	for _, m := range rawIn.FindAllStringSubmatch(s, -1) {
		if m[6] != "" && !strings.HasSuffix(f.Path, ".pug") {
			continue
		}
		for _, x := range m[1:] {
			add(x)
		}
	}
	for _, m := range noEsc.FindAllStringSubmatch(s, -1) {
		for _, x := range plainV.FindAllStringSubmatch(m[1], -1) {
			add(x[1])
		}
	}
}

func (p *project) index(f *file, l []*node, c *class) {
	for _, n := range l {
		if n == nil {
			continue
		}
		switch n.K {
		case kFunc:
			if n.S != "" && n.S != "new" {
				p.funcs[n.S] = append(p.funcs[n.S], &function{n, f, c})
			}
		case kClass:
			x := &class{n: n, f: f, name: n.S, bases: strings.Fields(n.T), method: map[string]*node{}}
			if n.S != "" {
				p.classes[n.S] = append(p.classes[n.S], x)
			}
			for _, m := range n.N {
				if m.K == kFunc && (x.method[m.S] == nil || len(m.N) > len(x.method[m.S].N)) {
					x.method[m.S] = m
				}
			}
			p.index(f, n.N, x)
		case kBlock:
			p.index(f, n.N, c)
		case kSet:
			if n.B != nil && n.B.K == kFunc && n.A.K == kMember && c == nil && strings.Contains(dotted(n.A), "exports.") { // exports.x = () => ...
				p.funcs[n.A.S] = append(p.funcs[n.A.S], &function{n.B, f, nil})
			}
			if n.B != nil && n.B.K == kFunc && n.A.K == kName && c == nil {
				n.B.S = n.A.S
				p.funcs[n.A.S] = append(p.funcs[n.A.S], &function{n.B, f, nil})
			}
		}
	}
}

var odd func(path string, r any) // for tests

func (w *walker) reset() {
	w.mods, w.past, w.seen, w.fresh = map[*file]*env{}, map[string]*val{}, map[*node]bool{}, map[string]bool{}
	w.found, w.runs, w.last = map[string]*file{}, map[*node]int{}, map[*node]*val{}
}

// file goes through everything in one file that can be started from outside.
func (w *walker) file(f *file) {
	defer func() {
		if r := recover(); r != nil { // one odd file must not stop the rest
			if odd != nil {
				odd(f.path, r)
			}
			w.calls, w.wait, w.level = nil, nil, 0
		}
	}()
	w.calls, w.wait, w.exits, w.level = nil, nil, nil, 0
	delete(w.mods, f)
	w.spare, w.now = 400000, f
	w.markup(f, w.module(f))
	for i := 0; i < len(w.wait) && i < 5000; i++ {
		c := w.wait[i]
		if w.seen[c.n] && !entry(c) {
			continue
		}
		clear := len(w.fresh) > 0
		if clear {
			w.fresh = map[string]bool{}
		}
		w.level = 0
		w.run(c, nil, nil, true)
		w.spare -= min(60000, max(3000, w.spare)) - max(0, w.left)
	}
	w.wait = nil
}

var rawJS = regexp.MustCompile(`\bv-html="([^"]+)"|\{@html\s+([^}]+)\}`)

// markup looks at what the template of a Vue or Svelte file writes as it is.
func (w *walker) markup(f *file, e *env) {
	if f.page == "" {
		return
	}
	for _, m := range rawJS.FindAllStringSubmatchIndex(f.page, 60) {
		a, z := m[2], m[3]
		if a < 0 {
			a, z = m[4], m[5]
		}
		line := 1 + strings.Count(f.page[:m[0]], "\n")
		w.left = 20000
		w.calls = append(w.calls, &frame{n: f.top, f: f})
		var v *val
		for _, x := range parse(f.page[a:z], js, true, false, line).N {
			v = w.eval(x, e)
		}
		if x := v.dirty(kindBit["xss"]); x != nil {
			w.report("xss", line, x.t, false)
		}
		w.calls = w.calls[:len(w.calls)-1]
	}
}

// entry says whether a function answers visitors, and so has to be gone through as one even if it was called before.
func entry(c *closure) bool {
	if c.f.l == py && len(c.n.D) > 0 {
		return true
	}
	for _, p := range c.n.N {
		if len(p.D) > 0 {
			return true
		}
	}
	return false
}
