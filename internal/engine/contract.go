package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"path"
	"regexp"
	"sort"
	"strings"
)

// A contract is how the rest of the code calls something: its name, what goes in and what comes out. Git merges two pieces
// of work without a word when one changes a contract and the other still relies on the old one. This compares contracts
// while both are being worked on. It reads the code and asks no model.

type Contract struct {
	File string `json:"file"`
	Name string `json:"name"`
	Was  string `json:"was"`
	Now  string `json:"now,omitempty"` // empty when it is gone
}

func unJSON(s string, v any) error { return json.Unmarshal([]byte(s), v) }

var spaces = regexp.MustCompile(`\s+`)

func flat(s string) string { return strings.TrimSpace(spaces.ReplaceAllString(s, " ")) }

// signatures maps every name a file declares to how it is used. Names without a form of their own map to "".
func signatures(name string, src []byte) map[string]string {
	lang := langs[strings.ToLower(path.Ext(name))]
	switch lang {
	case "go":
		return goSignatures(src)
	case "js", "py", "rs", "types":
	default:
		return nil
	}
	out := map[string]string{}
	p := parseFile(name, src)
	ls := strings.Split(string(src), "\n")
	for _, s := range p.symbols {
		if _, twice := out[s.Name]; twice {
			out[s.Name] = "" // overloads: which one is meant cannot be told apart here
			continue
		}
		switch s.Kind {
		case "function", "def", "fn", "func", "fun", "const", "let":
			out[s.Name] = callable(ls[s.Line-1:], s.Name, lang)
		default:
			out[s.Name] = ""
		}
	}
	return out
}

// callable cuts the head of a function out: from its name up to where the body begins.
func callable(ls []string, name, lang string) string {
	t := strings.Join(ls[:min(len(ls), 40)], "\n")
	i := strings.Index(t, name)
	if i < 0 {
		return ""
	}
	t = t[i:]
	open := strings.IndexByte(t, '(')
	eq := strings.IndexByte(t, '=')
	nl := strings.IndexByte(t, '\n')
	if open < 0 || nl >= 0 && nl < open && !strings.Contains(t[:open], "=") {
		return ""
	}
	depth, end := 0, -1
	var quote byte
	for j := open; j < len(t); j++ {
		c := t[j]
		if quote != 0 {
			if c == '\\' {
				j++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			if c == '\'' && lang == "rs" { // a lifetime
				continue
			}
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth == 0 {
				end = j + 1
			}
		}
		if end > 0 {
			break
		}
	}
	if end < 0 {
		return ""
	}
	rest := t[end:]
	stop := len(rest)
	for _, m := range []string{"{", "=>", "\n", ";"} {
		if k := strings.Index(rest, m); k >= 0 && k < stop {
			stop = k
		}
	}
	if eq >= 0 && eq < open { // const f = (a) => …, and not const x = f(a)
		if between := flat(t[eq+1 : open]); between != "" && between != "async" && !strings.HasPrefix(between, "function") && !strings.HasPrefix(between, "async function") {
			return ""
		}
		if !strings.HasPrefix(strings.TrimSpace(rest[stop:]), "=>") && !strings.Contains(t[eq:open], "function") {
			return ""
		}
	}
	r := flat(strings.TrimRight(strings.TrimSpace(rest[:stop]), ":"))
	if r != "" && !strings.HasPrefix(r, ":") && !strings.HasPrefix(r, "->") {
		r = " " + r
	}
	return flat(name + spaces.ReplaceAllString(t[open:end], " ") + r)
}

func goSignatures(src []byte) map[string]string {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", src, parser.SkipObjectResolution)
	if f == nil || err != nil {
		return nil // half-typed code says nothing about what is meant
	}
	show := func(n any) string {
		var b bytes.Buffer
		printer.Fprint(&b, fs, n)
		return flat(b.String())
	}
	// Names of parameters do not matter to a caller.
	list := func(l *ast.FieldList) string {
		var out []string
		if l != nil {
			for _, x := range l.List {
				for range max(1, len(x.Names)) {
					out = append(out, show(x.Type))
				}
			}
		}
		return strings.Join(out, ", ")
	}
	out := map[string]string{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			n := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) == 1 {
				n = strings.TrimLeft(show(d.Recv.List[0].Type), "*") + "." + n
			}
			s := d.Name.Name + "(" + list(d.Type.Params) + ")"
			if r := list(d.Type.Results); r != "" {
				s += " (" + r + ")"
			}
			out[n] = s
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					out[s.Name.Name] = ""
					if st, ok := s.Type.(*ast.StructType); ok {
						for _, x := range st.Fields.List {
							for _, y := range x.Names {
								out[s.Name.Name+"."+y.Name] = y.Name + " " + show(x.Type)
							}
						}
					}
				case *ast.ValueSpec:
					for _, y := range s.Names {
						if y.Name != "_" {
							out[y.Name] = ""
						}
					}
				}
			}
		}
	}
	return out
}

// params splits what is between the outermost brackets.
func params(s string) (out []string) {
	i, j := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if i < 0 || j < i {
		return nil
	}
	depth, from := 0, i+1
	for k := i + 1; k < j; k++ {
		switch s[k] {
		case '(', '[', '{', '<':
			depth++
		case ')', ']', '}':
			depth--
		case '>':
			if s[k-1] != '=' && s[k-1] != '-' {
				depth--
			}
		case ',':
			if depth == 0 {
				out, from = append(out, strings.TrimSpace(s[from:k])), k+1
			}
		}
	}
	if t := strings.TrimSpace(s[from:j]); t != "" {
		out = append(out, t)
	}
	return out
}

// breaks says whether callers written for was can fail with now. More parameters that may be left out are fine.
func breaks(was, now string) bool {
	if was == now || was == "" || now == "" {
		return false
	}
	a, b := params(was), params(now)
	if len(b) > len(a) && strings.Join(a, ",") == strings.Join(b[:len(a)], ",") {
		for _, x := range b[len(a):] {
			if !strings.Contains(x, "=") && !strings.Contains(x, "?") && !strings.HasPrefix(x, "...") && !strings.HasPrefix(x, "*") {
				return true
			}
		}
		return was[strings.LastIndexByte(was, ')'):] != now[strings.LastIndexByte(now, ')'):]
	}
	return true
}

// changedContracts compares what files declared with what they declare now.
func (r *Repo) changedContracts(ctx context.Context, from, to string, files []string) ([]Contract, error) {
	var names, ask []string
	for _, f := range files {
		switch langs[strings.ToLower(path.Ext(f))] {
		case "go", "js", "py", "rs", "types":
			if !isTest(f) && len(names) < 120 && !strings.Contains(f, "\n") {
				names, ask = append(names, f), append(ask, from+":"+f, to+":"+f)
			}
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	b, err := r.batch(ctx, ask)
	if err != nil {
		return nil, err
	}
	var out []Contract
	kept := map[string]bool{} // declared somewhere now, so what is missing in one file was only moved
	was, now := make([]map[string]string, len(names)), make([]map[string]string, len(names))
	for i, f := range names {
		if b[2*i] != nil && len(b[2*i]) < brainMaxSize {
			was[i] = signatures(f, b[2*i])
		}
		if b[2*i+1] != nil && len(b[2*i+1]) < brainMaxSize {
			if now[i] = signatures(f, b[2*i+1]); now[i] == nil {
				was[i] = nil
			}
			for n := range now[i] {
				kept[n] = true
			}
		}
	}
	for i, f := range names {
		for n, a := range was[i] {
			x, ok := now[i][n]
			switch {
			case !ok && !kept[n]:
				if a == "" {
					a = n
				}
				out = append(out, Contract{f, n, a, ""})
			case ok && breaks(a, x):
				out = append(out, Contract{f, n, a, x})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File+"\x00"+out[i].Name < out[j].File+"\x00"+out[j].Name })
	if len(out) > 60 {
		out = out[:60]
	}
	return out, nil
}

// Use is a place that relies on a contract somebody else is changing.
type Use struct {
	Contract
	At []string `json:"at"` // file:line in the work of the one who is warned
}

// uses finds where the work in snap relies on the contracts in l. b knows which file builds on which.
func (r *Repo) uses(ctx context.Context, b *Brain, snap string, files []string, l []Contract) ([]Use, error) {
	var names, ask []string
	for _, f := range files {
		switch langs[strings.ToLower(path.Ext(f))] {
		case "go", "js", "py", "rs", "types":
			if len(names) < 120 {
				names, ask = append(names, f), append(ask, snap+":"+f)
			}
		}
	}
	if len(names) == 0 || len(l) == 0 {
		return nil, nil
	}
	src, err := r.batch(ctx, ask)
	if err != nil {
		return nil, err
	}
	var out []Use
	for _, c := range l {
		n := c.Name
		if i := strings.LastIndexByte(n, '.'); i >= 0 {
			n = n[i+1:]
		}
		re, err := regexp.Compile(`(^|[^\w$])` + regexp.QuoteMeta(n) + `($|[^\w$])`)
		if err != nil {
			continue
		}
		u := Use{Contract: c}
		for i, f := range names {
			if src[i] == nil || f == c.File || !builds(b, f, c.File, src[i]) {
				continue
			}
			for k, line := range strings.Split(string(src[i]), "\n") {
				t := strings.TrimSpace(line)
				if len(u.At) < 6 && len(line) < 2000 && !strings.HasPrefix(t, "//") && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "*") && !isImport(t) && re.MatchString(line) {
					u.At = append(u.At, fmt.Sprintf("%s:%d", f, k+1))
				}
			}
		}
		if len(u.At) > 0 {
			out = append(out, u)
		}
	}
	return out, nil
}

func isImport(t string) bool {
	return strings.HasPrefix(t, "import ") || strings.HasPrefix(t, "from ") || strings.HasPrefix(t, "use ")
}

// builds says whether f uses file. A file that is new in a lane is not on the map yet, so its imports are read.
func builds(b *Brain, f, file string, src []byte) bool {
	if n := b.Files[f]; n != nil && has(n.Uses, file) {
		return true
	}
	if path.Ext(f) == ".go" && path.Ext(file) == ".go" && path.Dir(f) == path.Dir(file) {
		return true
	}
	base := strings.TrimSuffix(path.Base(file), path.Ext(file))
	if base == "index" || base == "mod" || path.Ext(file) == ".go" {
		base = path.Base(path.Dir(file))
	}
	for _, i := range parseFile(f, src).imports {
		i = strings.TrimSuffix(i, path.Ext(file))
		if last := i[strings.LastIndexAny(i, "/.:")+1:]; last == base && base != "." {
			return true
		}
	}
	return false
}

// News says whether something is told for the first time.
func (e *Engine) News(to, text string) bool {
	_, old := e.told.LoadOrStore(to+"\x00"+text, true)
	return !old
}
