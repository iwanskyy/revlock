package engine

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"revlock/internal/scan"
)

// web is what brings in what. It finds the way from the project's own code to a package it never names itself.
type web struct {
	to, from map[string][]string
	root     string            // of the project
	dir      map[string]string // where a package is installed
	top      map[string]bool   // what the project gets when it names a package
	code     map[string]*part
	until    time.Time
	left     int // bytes that may still be read
}

type part struct {
	uses map[string]bool
	file []string
	text [][]byte
	all  bool // all of it was read
}

func newWeb(root string) *web {
	return &web{to: map[string][]string{}, from: map[string][]string{}, dir: map[string]string{}, top: map[string]bool{}, root: root, code: map[string]*part{}, left: 48 << 20}
}

func (w *web) add(lock string, b []byte) {
	scan.Needs(lock, b, func(a, b string) {
		if !slices.Contains(w.to[a], b) {
			w.to[a] = append(w.to[a], b)
			w.from[b] = append(w.from[b], a)
		}
	}, func(node, dir string) {
		if strings.Count(dir, "node_modules/") == 1 {
			w.top[node] = true
		}
		if w.dir[node] == "" && !strings.Contains(dir, "..") {
			w.dir[node] = path.Join(path.Dir(lock), dir)
		}
	})
}

// read opens the code of an installed package, when it lies in the project.
func (w *web) read(node string) *part {
	if p, ok := w.code[node]; ok {
		return p
	}
	w.code[node] = nil
	at := w.dir[node]
	if at == "" {
		return nil
	}
	if w.until.IsZero() {
		w.until = time.Now().Add(2 * time.Second)
	}
	if dir := filepath.Join(w.root, filepath.FromSlash(at)); isDir(dir) {
		p := &part{uses: map[string]bool{}, all: true}
		filepath.WalkDir(dir, func(f string, x fs.DirEntry, err error) error {
			if err != nil {
				p.all = false
				return nil
			}
			if x.IsDir() {
				if f != dir && slices.Contains([]string{"node_modules", "test", "tests", "__tests__", "example", "examples", "docs"}, x.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if e := path.Ext(x.Name()); e != ".js" && e != ".cjs" && e != ".mjs" || !x.Type().IsRegular() || strings.HasSuffix(x.Name(), ".min.js") {
				return nil
			}
			st, err := x.Info()
			if err != nil || st.Size() > 2<<20 || int(st.Size()) > w.left || time.Now().After(w.until) {
				p.all = false
				return nil
			}
			b, err := os.ReadFile(f)
			if err != nil {
				p.all = false
				return nil
			}
			w.left -= len(b)
			scan.Uses(f, b, func(s string) { p.uses[s] = true })
			rel, _ := filepath.Rel(w.root, f)
			p.file, p.text = append(p.file, filepath.ToSlash(rel)), append(p.text, b)
			return nil
		})
		w.code[node] = p
		return p
	}
	return nil
}

func isDir(p string) bool { st, err := os.Lstat(p); return err == nil && st.IsDir() }

// bare is the name the way Uses notes it, without the version.
func bare(node string) string {
	f := strings.Fields(node)
	return strings.Join(f[:min(2, len(f))], " ")
}

// path is the way from the project's code to a package: through what, whether it was read in the code, and where the
// function with the hole is called. none means that every way was read and ends before it.
func (w *web) path(start map[string]bool, target string, funcs []string) (through []string, read bool, called string, none bool) {
	near := map[string]bool{target: true} // everything that can lead there
	for l := []string{target}; len(l) > 0; {
		x := l[0]
		l = l[1:]
		for _, p := range w.from[x] {
			if !near[p] {
				near[p] = true
				l = append(l, p)
			}
		}
	}
	type at struct {
		node string
		read bool
		prev *at
	}
	var l []*at
	for s := range start {
		if near[s] && s != target {
			l = append(l, &at{node: s, read: true})
		}
	}
	slices.SortFunc(l, func(a, b *at) int { return strings.Compare(a.node, b.node) })
	seen := map[string]bool{}
	sure, begun := true, len(l) > 0
	for len(l) > 0 {
		x := l[0]
		l = l[1:]
		if seen[x.node] {
			continue
		}
		seen[x.node] = true
		p := w.read(x.node)
		for _, to := range w.to[x.node] {
			if !near[to] || seen[to] {
				continue
			}
			if p != nil && !p.uses[bare(to)] {
				if !p.all {
					sure = false
				}
				if p.all {
					continue // the lock file says it needs it, but its code never brings it in
				}
			}
			ok := x.read && p != nil && p.uses[bare(to)]
			if to != target {
				l = append(l, &at{to, ok, x})
				continue
			}
			for y := x; y != nil; y = y.prev {
				through = append([]string{strings.Fields(y.node)[1]}, through...)
			}
			if ok && len(funcs) > 0 {
				for i, t := range p.text {
					if _, n := scan.Call(funcs, t); n > 0 {
						called = p.file[i]
						break
					}
				}
			}
			return through, ok, called, false
		}
	}
	return nil, false, "", begun && sure
}

// reach looks at the holes in packages that the project does not name itself, and tells whether its code gets there.
func (w *web) reach(l []Danger, pk []scan.Package, uses map[string][]int) {
	w.follow(l, pk, uses)
	if len(w.to) == 0 {
		return
	}
	by, start := map[string]scan.Package{}, map[string]bool{}
	for _, p := range pk {
		by[p.String()] = p
		if scan.Used(p, scan.Advice{}, uses) == "yes" {
			if n := scan.Node(p); p.Eco != "npm" || w.top[n] {
				start[n] = true
			}
		}
	}
	for i := range l {
		d := &l[i]
		if d.Kind != "known" || d.Used != "no" || d.Dev || by[d.Package].Eco == "Go" || d.Through != nil {
			continue
		}
		through, read, called, none := w.path(start, scan.Node(by[d.Package]), d.funcs)
		d.reached(through, read, called, none)
	}
}

// reached says how serious a hole is, now that the way to it is known.
func (d *Danger) reached(through []string, read bool, called string, none bool) {
	switch {
	case none:
		d.Level, d.Called = "note", "no"
	case len(through) == 0:
	default:
		d.Through, d.Read = through, read
		heavy := d.Weight == "critical" || d.Weight == "high"
		if called != "" {
			d.Called, d.Funcs = called, d.funcs
			if d.Weight == "critical" {
				d.Level = "sure"
			} else if heavy {
				d.Level = "look"
			}
		} else if read && heavy {
			d.Level = "look"
		}
	}
}
