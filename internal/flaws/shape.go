package flaws

import (
	"errors"
	"path"
	"strings"
)

// A Shape is code that a person writes down the way it looks, for example exec($CMD + ...). $NAME stands for any one
// expression, and the same name for the same one. Three dots stand for anything, also nothing. "..." is any text.
// Spaces, line breaks and the kind of quotation marks do not count.
type Shape struct{ toks []bit }

type bit struct {
	s    string
	line int
	k    byte // n name, d number, s text, o the rest
}

func hashes(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".py", ".rb", ".sh", ".yaml", ".yml", ".toml", ".tf", ".r", ".ex", ".exs", ".jl", ".pl", ".php", ".ps1", ".nim":
		return true
	}
	return path.Base(p) == "Dockerfile"
}

func dashes(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".sql", ".lua", ".hs":
		return true
	}
	return false
}

// bits splits code of any language. It needs to know only what a comment is.
func bits(p, s string) (out []bit) {
	hash, dash := hashes(p), dashes(p)
	slash := !dash && (!hash || strings.HasSuffix(p, ".php"))
	line := 1
	name := func(c byte) bool { return c == '_' || c >= 0x80 || letter(c) || digit(c) }
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case hash && c == '#' && !(i+1 < len(s) && s[i+1] == '['), slash && strings.HasPrefix(s[i:], "//"), dash && strings.HasPrefix(s[i:], "--"):
			if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
				i += j
			} else {
				i = len(s)
			}
		case slash && strings.HasPrefix(s[i:], "/*"):
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				return
			}
			line += strings.Count(s[i:i+j+4], "\n")
			i += j + 4
		case c == '"' || c == '\'' || c == '`':
			q, at := string(c), line
			if c != '`' && strings.HasPrefix(s[i:], strings.Repeat(q, 3)) {
				q = strings.Repeat(q, 3)
			}
			j := i + len(q)
			for j < len(s) && !strings.HasPrefix(s[j:], q) {
				if s[j] == '\n' {
					if len(q) == 1 && c != '`' { // an apostrophe, for example of a Rust lifetime
						break
					}
					line++
				}
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) || s[j] == '\n' {
				out = append(out, bit{q, at, 'o'})
				i, line = i+len(q), at
				continue
			}
			out = append(out, bit{s[min(i+len(q), j):j], at, 's'})
			i = j + len(q)
		case strings.HasPrefix(s[i:], "..."):
			out = append(out, bit{"...", line, 'o'})
			i += 3
		case digit(c):
			j := i
			for j < len(s) && (name(s[j]) || s[j] == '.' && j+1 < len(s) && digit(s[j+1])) {
				j++
			}
			out = append(out, bit{s[i:j], line, 'd'})
			i = j
		case name(c) || c == '$' && i+1 < len(s) && name(s[i+1]):
			j := i + 1
			for j < len(s) && name(s[j]) {
				j++
			}
			out = append(out, bit{s[i:j], line, 'n'})
			i = j
		default:
			n := 1
			for _, o := range []string{"===", "!==", "**=", "=>", "->", "::", "==", "!=", "<=", ">=", "&&", "||", ":=", "+=", "-=", "?.", "??", "<<", ">>"} {
				if strings.HasPrefix(s[i:], o) {
					n = len(o)
					break
				}
			}
			out = append(out, bit{s[i : i+n], line, 'o'})
			i += n
		}
	}
	return
}

func hole(b bit) bool {
	if b.k != 'n' || len(b.s) < 2 || b.s[0] != '$' {
		return false
	}
	return b.s == strings.ToUpper(b.s)
}

// NewShape reads what the person wrote.
func NewShape(s string) (*Shape, error) {
	t := bits("x.shape", strings.TrimSpace(s))
	for len(t) > 0 && t[len(t)-1].s == ";" {
		t = t[:len(t)-1]
	}
	for len(t) > 0 && t[0].s == "..." && t[0].k == 'o' {
		t = t[1:]
	}
	solid, twice := 0, map[string]int{}
	var open []string
	for _, b := range t {
		if b.k == 'n' && !hole(b) || b.k == 's' && b.s != "..." {
			solid++
		}
		if hole(b) {
			if twice[b.s]++; twice[b.s] > 1 { // $X == $X says enough
				solid++
			}
		}
		if b.k != 'o' {
			continue
		}
		switch b.s {
		case "(", "[", "{":
			open = append(open, map[string]string{"(": ")", "[": "]", "{": "}"}[b.s])
		case ")", "]", "}":
			if len(open) == 0 || open[len(open)-1] != b.s {
				return nil, errors.New("a bracket is closed that was not opened")
			}
			open = open[:len(open)-1]
		}
	}
	if solid == 0 {
		return nil, errors.New("write at least one real name, for example exec(...)")
	}
	if len(open) > 0 {
		return nil, errors.New("a bracket is open: close it with " + open[len(open)-1])
	}
	if len(t) > 80 {
		return nil, errors.New("that is too long. One line of code is enough")
	}
	return &Shape{t}, nil
}

// Seen is one place, from its first to its last token.
type Seen struct{ Line, End int }

// In says where the code looks like the shape.
func (h *Shape) In(p, src string) (out []Seen) {
	if len(src) > 2<<20 {
		return nil
	}
	for _, b := range h.toks { // most files do not even hold the words
		if (b.k == 'n' && !hole(b) || b.k == 's' && b.s != "...") && !strings.Contains(src, b.s) {
			return nil
		}
	}
	code := bits(p, src)
	left := 4_000_000 // a shape may come from a teammate, and no shape may keep the computer busy
	for i := 0; i < len(code) && left > 0; i++ {
		if first := h.toks[0]; first.k == 'n' && !hole(first) {
			if code[i].s != first.s || code[i].k != 'n' {
				continue
			}
			if i > 0 && code[i-1].k == 'o' && (code[i-1].s == "." || code[i-1].s == "->" || code[i-1].s == "::" || code[i-1].s == "?.") {
				continue // that is another one of the same name
			}
		}
		m := match{code: code, budget: min(20000, left), got: map[string][2]int{}}
		end := m.run(h.toks, i)
		left -= min(20000, left) - max(0, m.budget)
		if end > i {
			out = append(out, Seen{code[i].line, code[end-1].line})
			i = end - 1
		}
	}
	return
}

type match struct {
	code   []bit
	got    map[string][2]int
	budget int
}

// run says where the match ends, or -1.
func (m *match) run(p []bit, i int) int {
	if m.budget--; m.budget < 0 {
		return -1
	}
	if len(p) == 0 {
		return i
	}
	b := p[0]
	switch {
	case b.k == 'o' && b.s == ",": // f(a, ...) also means f(a)
		if len(p) > 2 && p[1].k == 'o' && p[1].s == "..." && turn(p[2]) < 0 {
			if e := m.run(p[2:], i); e >= 0 {
				return e
			}
		}
	case b.k == 'o' && b.s == "...":
		if len(p) > 1 && p[1].k == 'o' && p[1].s == "," { // f(..., a) also means f(a)
			if e := m.run(p[2:], i); e >= 0 {
				return e
			}
		}
		depth := 0
		for j := i; j <= len(m.code) && j < i+600 && m.budget > 0; j++ {
			m.budget-- // looking on costs as much as trying
			if depth == 0 {
				if e := m.run(p[1:], j); e >= 0 {
					return e
				}
			}
			if j == len(m.code) {
				break
			}
			if depth += turn(m.code[j]); depth < 0 {
				break
			}
		}
		return -1
	case hole(b):
		if had, ok := m.got[b.s]; ok {
			n := had[1] - had[0]
			if i+n > len(m.code) {
				return -1
			}
			for k := range n {
				if x, y := m.code[had[0]+k], m.code[i+k]; x.s != y.s || x.k != y.k {
					return -1
				}
			}
			return m.run(p[1:], i+n)
		}
		if i >= len(m.code) || m.code[i].k == 'o' && !strings.Contains("([{!-&*@", m.code[i].s) {
			return -1
		}
		depth := 0
		for j := i; j < len(m.code) && j < i+200 && m.budget > 0; j++ {
			m.budget--
			c := m.code[j]
			if depth == 0 && j > i && (c.k == 'o' && (c.s == "," || c.s == ";") || c.line != m.code[j-1].line && !(c.k == 'o' && c.s == ".")) {
				break
			}
			if depth += turn(c); depth < 0 {
				break
			}
			if depth == 0 {
				m.got[b.s] = [2]int{i, j + 1}
				if e := m.run(p[1:], j+1); e >= 0 {
					return e
				}
				delete(m.got, b.s)
			}
		}
		return -1
	}
	if i >= len(m.code) || m.code[i].k != b.k || m.code[i].s != b.s && !(b.k == 's' && b.s == "...") {
		return -1
	}
	return m.run(p[1:], i+1)
}

func turn(b bit) int {
	if b.k == 'o' {
		switch b.s {
		case "(", "[", "{":
			return 1
		case ")", "]", "}":
			return -1
		}
	}
	return 0
}
