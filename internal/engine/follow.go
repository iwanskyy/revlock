package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"revlock/internal/scan"
)

// follow is the way to a package in Python and Go. There the code itself says what brings in what: it starts with what the
// project imports, opens the installed code of each of those, and goes on until it meets the package with the hole.
func (w *web) follow(l []Danger, pk []scan.Package, uses map[string][]int) {
	by := map[string]scan.Package{}
	for _, p := range pk {
		by[p.String()] = p
	}
	var py *shelf
	var mods *shelf
	for i := range l {
		d := &l[i]
		p := by[d.Package]
		if d.Kind != "known" || d.Used != "no" || d.Dev || p.Eco != "Go" && p.Eco != "PyPI" {
			continue
		}
		var s *shelf
		if p.Eco == "Go" {
			if mods == nil {
				mods = goShelf(w.root, pk)
			}
			s = mods
		} else {
			if py == nil {
				py = pyShelf(w.root)
			}
			s = py
		}
		d.reached(w.walk(s, p, uses, d.funcs))
	}
}

// shelf is where the installed packages of one kind lie.
type shelf struct {
	eco  string
	find func(imported string) (name, dir string) // the package an import belongs to, and its folder or file
	has  func(p scan.Package) bool                // is it installed
}

// walk goes from import to import. It has the same answers as path: through what, whether it was read, where the function
// with the hole is called, and none when every way was read and ends before the package.
func (w *web) walk(s *shelf, target scan.Package, uses map[string][]int, funcs []string) (through []string, read bool, called string, none bool) {
	want := target.Name
	if s.eco == "PyPI" {
		want = pyDist(want)
	}
	if !s.has(target) {
		return
	}
	type at struct {
		imp, name string
		prev      *at
	}
	var l []*at
	for k := range uses {
		if eco, imp, _ := strings.Cut(k, " "); eco == s.eco {
			if name, _ := s.find(imp); name != "" && name != want {
				l = append(l, &at{imp: imp, name: name})
			}
		}
	}
	slices.SortFunc(l, func(a, b *at) int { return strings.Compare(a.imp, b.imp) })
	seen, sure, begun := map[string]bool{}, true, len(l) > 0
	for len(l) > 0 {
		x := l[0]
		l = l[1:]
		_, dir := s.find(x.imp)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		p := w.open(s.eco, dir)
		if p == nil {
			sure = false
			continue
		}
		sure = sure && p.all
		var next []string
		for k := range p.uses {
			if eco, imp, _ := strings.Cut(k, " "); eco == s.eco {
				next = append(next, imp)
			}
		}
		slices.Sort(next)
		for _, imp := range next {
			name, _ := s.find(imp)
			switch {
			case name == want:
				for y := x; y != nil; y = y.prev {
					if len(through) == 0 || through[0] != y.name {
						through = append([]string{y.name}, through...)
					}
				}
				for i, t := range p.text {
					if _, n := scan.Call(funcs, t); n > 0 {
						called = p.file[i]
						break
					}
				}
				return through, true, called, false
			case name != "":
				l = append(l, &at{imp, name, x})
			}
		}
	}
	return nil, false, "", begun && sure
}

// open reads the code in one folder or file of an installed package.
func (w *web) open(eco, at string) *part {
	if p, ok := w.code[at]; ok {
		return p
	}
	w.code[at] = nil
	if _, err := os.Stat(at); err != nil {
		return nil
	}
	if w.until.IsZero() {
		w.until = time.Now().Add(2 * time.Second)
	}
	p := &part{uses: map[string]bool{}, all: true}
	ext := map[string]string{"Go": ".go", "PyPI": ".py"}[eco]
	filepath.WalkDir(at, func(f string, x fs.DirEntry, err error) error {
		if err != nil {
			p.all = false
			return nil
		}
		if x.IsDir() {
			// A Go package is one folder. A Python package is the folder and everything under it.
			if f != at && (eco == "Go" || x.Name() == "tests" || x.Name() == "test" || x.Name() == "__pycache__") {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(x.Name()) != ext || !x.Type().IsRegular() || strings.HasSuffix(x.Name(), "_test.go") {
			return nil
		}
		in, err := x.Info()
		if err != nil || in.Size() > 2<<20 || int(in.Size()) > w.left || time.Now().After(w.until) {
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
		if eco == "PyPI" && (strings.Contains(string(b), "importlib.import_module") || strings.Contains(string(b), "__import__(")) {
			p.all = false // what it brings in is decided while it runs
		}
		name, _ := filepath.Rel(w.root, f)
		if strings.HasPrefix(name, "..") {
			name = filepath.Join(filepath.Base(filepath.Dir(f)), x.Name()) // outside the project: no path of this computer
		}
		p.file, p.text = append(p.file, filepath.ToSlash(name)), append(p.text, b)
		return nil
	})
	w.code[at] = p
	return p
}

func pyDist(s string) string {
	return strings.ToLower(strings.NewReplacer("_", "-", ".", "-").Replace(s))
}

// pyShelf knows the packages in the project's own virtual environment. Each one lists its files, so the name of an import
// leads to the name it is published under, which is often another one.
func pyShelf(root string) *shelf {
	top, dist := map[string]string{}, map[string]string{} // import name -> folder, and -> published name
	have := map[string]bool{}
	for _, env := range []string{".venv", "venv", "env"} {
		l, _ := filepath.Glob(filepath.Join(root, env, "lib", "python*", "site-packages"))
		w, _ := filepath.Glob(filepath.Join(root, env, "Lib", "site-packages"))
		for _, site := range append(l, w...) {
			info, _ := filepath.Glob(filepath.Join(site, "*.dist-info"))
			for _, d := range info {
				name, _, _ := strings.Cut(strings.TrimSuffix(filepath.Base(d), ".dist-info"), "-")
				name = pyDist(name)
				have[name] = true
				b, err := os.ReadFile(filepath.Join(d, "RECORD"))
				if err != nil || len(b) > 4<<20 {
					continue
				}
				for _, line := range strings.Split(string(b), "\n") {
					f, _, _ := strings.Cut(line, ",")
					first, rest, sub := strings.Cut(f, "/")
					if !strings.HasSuffix(f, ".py") || first == ".." || strings.HasSuffix(first, ".dist-info") {
						continue
					}
					if m := strings.TrimSuffix(first, ".py"); !strings.Contains(m, ".") && dist[m] == "" && (!sub || rest != "") {
						dist[m], top[m] = name, filepath.Join(site, first)
					}
				}
			}
		}
	}
	low := map[string]string{}
	for m := range dist {
		low[strings.ToLower(m)] = m
	}
	return &shelf{eco: "PyPI", find: func(imp string) (string, string) {
		m, _, _ := strings.Cut(imp, ".")
		m = low[strings.ToLower(m)]
		return dist[m], top[m]
	}, has: func(p scan.Package) bool { return have[pyDist(p.Name)] }}
}

// goShelf knows the modules in the Go module cache, or in the project's vendor folder.
func goShelf(root string, pk []scan.Package) *shelf {
	cache := os.Getenv("GOMODCACHE")
	if cache == "" {
		gp := os.Getenv("GOPATH")
		if gp == "" {
			home, _ := os.UserHomeDir()
			gp = filepath.Join(home, "go")
		}
		cache = filepath.Join(filepath.SplitList(gp)[0], "pkg", "mod")
	}
	version := map[string]string{}
	for _, p := range pk {
		if p.Eco == "Go" && !strings.Contains(p.Name+p.Version, "..") && (version[p.Name] == "" || scan.Older(version[p.Name], p.Version)) {
			version[p.Name] = p.Version
		}
	}
	lies := func(mod string) string {
		if v := filepath.Join(root, "vendor", filepath.FromSlash(mod)); isDir(v) {
			return v
		}
		var b strings.Builder
		for _, c := range mod + "@v" + strings.TrimPrefix(version[mod], "v") {
			if unicode.IsUpper(c) {
				b.WriteByte('!')
				c = unicode.ToLower(c)
			}
			b.WriteRune(c)
		}
		return filepath.Join(cache, filepath.FromSlash(b.String()))
	}
	return &shelf{eco: "Go", find: func(imp string) (string, string) {
		if strings.Contains(imp, "..") {
			return "", ""
		}
		for m := imp; m != "." && m != "/" && m != ""; {
			if version[m] != "" {
				return m, filepath.Join(lies(m), filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(imp, m), "/")))
			}
			i := strings.LastIndexByte(m, '/')
			if i < 0 {
				break
			}
			m = m[:i]
		}
		return "", ""
	}, has: func(p scan.Package) bool { return version[p.Name] != "" && isDir(lies(p.Name)) }}
}
