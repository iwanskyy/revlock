package scan

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Needs tells which package brings in which other one, as the lock file says it: "npm express 4.17.1" needs "npm qs 6.7.0".
// For npm, lies also tells in which folder each one is installed, because there can be two versions of the same one.
func Needs(p string, b []byte, note func(from, to string), lies func(node, dir string)) {
	switch base := path.Base(p); base {
	case "package-lock.json", "npm-shrinkwrap.json":
		var l struct {
			Packages map[string]struct {
				Name, Version                                        string
				Dependencies, OptionalDependencies, PeerDependencies map[string]string
			}
		}
		if json.Unmarshal(b, &l) != nil {
			return
		}
		for k, d := range l.Packages {
			node := func(k string) string {
				_, n, _ := cutLast(k, "node_modules/")
				if x := l.Packages[k]; x.Name != "" {
					n = x.Name
				}
				return Node(Package{Eco: "npm", Name: n, Version: l.Packages[k].Version})
			}
			if !strings.Contains(k, "node_modules/") || d.Version == "" {
				continue
			}
			lies(node(k), k)
			for _, m := range []map[string]string{d.Dependencies, d.OptionalDependencies, d.PeerDependencies} {
				for to := range m { // the nearest folder above wins, as in Node.js
					for at := k; ; {
						c := strings.TrimPrefix(at+"/node_modules/"+to, "/")
						if x, ok := l.Packages[c]; ok && x.Version != "" {
							note(node(k), node(c))
							break
						}
						if at == "" {
							break
						}
						up, _, ok := cutLast(at, "node_modules/")
						if at = strings.TrimSuffix(up, "/"); !ok {
							at = ""
						}
					}
				}
			}
		}
	case "Cargo.lock":
		var l struct {
			Package []struct {
				Name         string
				Dependencies []string
			}
		}
		if toml.Unmarshal(b, &l) != nil {
			return
		}
		for _, d := range l.Package {
			for _, to := range d.Dependencies {
				to, _, _ = strings.Cut(to, " ")
				note("crates.io "+d.Name, "crates.io "+to)
			}
		}
	case "poetry.lock":
		var l struct {
			Package []struct {
				Name         string
				Dependencies map[string]any
			}
		}
		if toml.Unmarshal(b, &l) != nil {
			return
		}
		for _, d := range l.Package {
			for to := range d.Dependencies {
				note("PyPI "+pyName(d.Name), "PyPI "+pyName(to))
			}
		}
	case "uv.lock":
		var l struct {
			Package []struct {
				Name         string
				Dependencies []struct{ Name string }
			}
		}
		if toml.Unmarshal(b, &l) != nil {
			return
		}
		for _, d := range l.Package {
			for _, to := range d.Dependencies {
				note("PyPI "+pyName(d.Name), "PyPI "+pyName(to.Name))
			}
		}
	}
}

func pyName(s string) string {
	return strings.ToLower(strings.NewReplacer("_", "-", ".", "-").Replace(s))
}

// Node is the name of a package in the web of Needs.
func Node(p Package) string {
	switch p.Eco {
	case "PyPI":
		return "PyPI " + pyName(p.Name)
	case "npm":
		return "npm " + p.Name + " " + p.Version
	}
	return p.Eco + " " + p.Name
}

// --- which parts of a package the project uses ---

var (
	jsBind = regexp.MustCompile(`(?:\bimport\s+(?:type\s+)?([\w$]+)?\s*,?\s*(?:\*\s*as\s+([\w$]+))?\s*(?:\{([^}]*)\})?\s*from\s*|\b(?:const|let|var)\s+(?:([\w$]+)|\{([^}]*)\})\s*=\s*(?:await\s+)?(?:require|import)\s*\(\s*)["']([^"']+)["']`)
	pyFrom = regexp.MustCompile(`(?m)^\s*from\s+([\w.]+)\s+import\s+(?:\(([^)]*)\)|([^\n#]+))`)
	pyImp  = regexp.MustCompile(`(?m)^\s*import\s+([\w.]+)(?:\s+as\s+(\w+))?\s*$`)
	wordRe = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
)

// Members lists what a source file takes out of a package, and the line where it first does.
func Members(file string, b []byte, p Package, note func(name string, line int)) {
	s := string(b)
	line := func(at int) int { return 1 + strings.Count(s[:at], "\n") }
	var dots func(name string, made bool)
	dots = func(name string, made bool) {
		if name == "" {
			return
		}
		if !made { // const app = express(): what is done with app belongs to it too
			r := regexp.MustCompile(`\b([A-Za-z_$][\w$]*)\s*=\s*(?:await\s+)?(?:new\s+)?` + regexp.QuoteMeta(name) + `(?:\.[\w$]+)*\(`)
			for _, m := range r.FindAllStringSubmatch(s, 50) {
				if m[1] != name {
					dots(m[1], true)
				}
			}
		}
		r := regexp.MustCompile(`(?:^|[^\w$.])` + regexp.QuoteMeta(name) + `\.([A-Za-z_$][\w$]*)`)
		for _, m := range r.FindAllStringSubmatchIndex(s, 2000) {
			note(s[m[2]:m[3]], line(m[2]))
		}
	}
	list := func(l string, at int) {
		for _, x := range strings.Split(l, ",") {
			x = strings.TrimPrefix(strings.TrimSpace(x), "type ")
			if n := wordRe.FindString(x); n != "" && n != "default" {
				note(n, line(at))
				l := wordRe.FindAllString(x, -1)
				dots(l[len(l)-1], false)
			}
		}
	}
	switch strings.ToLower(path.Ext(file)) {
	case ".py":
		if p.Eco != "PyPI" {
			return
		}
		mod := strings.ToLower(strings.NewReplacer("-", "_", ".", "_").Replace(p.Name))
		if x := pyNames[mod]; x != "" {
			mod = x
		}
		ours := func(m string) bool {
			m = strings.ToLower(m)
			return m == mod || strings.HasPrefix(m, mod+".")
		}
		for _, m := range pyFrom.FindAllStringSubmatchIndex(s, -1) {
			if ours(s[m[2]:m[3]]) {
				l := ""
				if m[4] >= 0 {
					l = s[m[4]:m[5]]
				} else {
					l = s[m[6]:m[7]]
				}
				list(l, m[0]+1)
			}
		}
		for _, m := range pyImp.FindAllStringSubmatch(s, -1) {
			if ours(m[1]) {
				if m[2] != "" {
					dots(m[2], false)
				} else {
					dots(m[1], false)
				}
			}
		}
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".mts", ".cts", ".vue", ".svelte", ".astro":
		if p.Eco != "npm" {
			return
		}
		for _, m := range jsBind.FindAllStringSubmatchIndex(s, -1) {
			at := func(i int) string {
				if m[2*i] < 0 {
					return ""
				}
				return s[m[2*i]:m[2*i+1]]
			}
			if x := at(6); x != p.Name && !strings.HasPrefix(x, p.Name+"/") {
				continue
			}
			dots(at(1), false)
			dots(at(2), false)
			list(at(3), m[0])
			dots(at(4), false)
			list(at(5), m[0])
		}
	}
}

// Words are all names that occur in the code of a package.
type Words struct {
	has map[string]bool
	All bool // every file could be read
}

func (w *Words) Has(n string) bool { return w.has[n] }

func wordsOf(l []packed) *Words {
	w := &Words{has: map[string]bool{}, All: true}
	for _, f := range l {
		if !slices.Contains([]string{".js", ".cjs", ".mjs", ".ts", ".mts", ".cts", ".py", ".pyi"}, strings.ToLower(path.Ext(f.path))) {
			continue
		}
		if f.cut {
			w.All = false
			continue
		}
		for _, n := range wordRe.FindAll(f.text, -1) {
			if !w.has[string(n)] {
				w.has[string(n)] = true
			}
		}
	}
	return w
}

// LookText judges files that are already here, by name.
func LookText(p Package, files map[string]string) (*Inside, *Words) {
	var l []packed
	for n, s := range files {
		l = append(l, packed{path: n, mode: 0o644, text: []byte(s)})
	}
	slices.SortFunc(l, func(a, b packed) int { return strings.Compare(a.path, b.path) })
	return Look(p, l), wordsOf(l)
}
