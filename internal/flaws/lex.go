// Package flaws finds holes in code. It reads the code like a program that runs it, follows what a stranger can send, and
// reports where that reaches a place in which it does harm.
package flaws

import (
	"path"
	"strings"
)

type lang uint8

const (
	java lang = iota + 1 // also C# and Kotlin as far as they look like it
	js
	py
	php
	golang
)

// langOf names the language of a file, and whether it carries types or markup.
func langOf(p string) (l lang, ts, jsx bool) {
	switch strings.ToLower(path.Ext(p)) {
	case ".java", ".cs":
		return java, false, false
	case ".js", ".mjs", ".cjs", ".jsx":
		return js, false, true
	case ".ts", ".mts", ".cts":
		return js, true, false
	case ".tsx":
		return js, true, true
	case ".html", ".htm", ".vue", ".svelte":
		return js, true, false
	case ".py":
		return py, false, false
	case ".php", ".phtml":
		return php, false, false
	case ".go":
		return golang, false, false
	}
	return 0, false, false
}

type kind uint8

const (
	tEnd kind = iota
	tName
	tNum
	tStr
	tParts // a string with expressions in it
	tMark  // JSX
	tOp
	tLine
	tIn
	tOut
)

// A part is a piece of text, or the source of an expression that stands between two pieces.
type part struct {
	text, src string
	line      int
}

type token struct {
	k     kind
	s     string
	line  int
	nl    bool // the first one on its line
	parts []part
	match int // the bracket that belongs to this one
}

type lexer struct {
	s       string
	i, line int
	l       lang
	ts, jsx bool
	out     []token
	nl      bool
}

func letter(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
func digit(c byte) bool { return c >= '0' && c <= '9' }

func (x *lexer) put(k kind, s string, line int, p ...part) {
	x.out = append(x.out, token{k: k, s: s, line: line, nl: x.nl, parts: p, match: -1})
	x.nl = false
}

func (x *lexer) at(s string) bool { return strings.HasPrefix(x.s[x.i:], s) }

// to moves on and counts the lines it passes.
func (x *lexer) to(j int) {
	j = min(max(j, x.i), len(x.s))
	x.line += strings.Count(x.s[x.i:j], "\n")
	x.i = j
}

var ops = map[lang][]string{
	java:   {">>>=", ">>>", "...", "<<=", "??=", "->", "=>", "::", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<"},
	js:     {">>>=", "===", "!==", "...", "**=", "<<=", ">>=", ">>>", "&&=", "||=", "??=", "=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<", "**"},
	php:    {"===", "!==", "<=>", "...", "**=", "<<=", ">>=", "??=", "?->", "=>", "->", "::", "==", "!=", "<=", ">=", "&&", "||", "??", "++", "--", "+=", "-=", "*=", "/=", ".=", "%=", "&=", "|=", "^=", "<<", ">>", "**"},
	golang: {"<<=", ">>=", "&^=", "...", ":=", "<-", "==", "!=", "<=", ">=", "&&", "||", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<", ">>", "&^"},
	py:     {"**=", "//=", ">>=", "<<=", "...", ":=", "->", "==", "!=", "<=", ">=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "@=", "<<", ">>", "**", "//"},
}

// operand says whether the last token ends a value, so that a slash divides and a smaller-than compares.
func (x *lexer) operand() bool {
	if len(x.out) == 0 {
		return false
	}
	t := x.out[len(x.out)-1]
	switch t.k {
	case tName:
		switch t.s {
		case "return", "typeof", "case", "in", "of", "delete", "void", "throw", "new", "else", "do", "await", "yield", "default", "extends":
			return false
		}
		return true
	case tNum, tStr, tParts, tMark:
		return true
	case tOp:
		return t.s == ")" || t.s == "]" || t.s == "}"
	}
	return false
}

func lex(s string, l lang, ts, jsx bool, line int) []token {
	x := &lexer{s: s, line: line, l: l, ts: ts, jsx: jsx, nl: true}
	if l == py {
		x.python()
	} else {
		if l == php && line == 1 {
			x.page()
		}
		x.braces()
	}
	x.put(tEnd, "", x.line)
	var open []int
	for i, t := range x.out {
		if t.k != tOp || len(t.s) != 1 {
			continue
		}
		switch t.s[0] {
		case '(', '[', '{':
			open = append(open, i)
		case ')', ']', '}':
			want := map[byte]string{')': "(", ']': "[", '}': "{"}[t.s[0]]
			for n := len(open) - 1; n >= 0 && n > len(open)-6; n-- { // a stray bracket must not spoil the rest
				if x.out[open[n]].s == want {
					x.out[open[n]].match, x.out[i].match = i, open[n]
					open = open[:n]
					break
				}
			}
		}
	}
	return x.out
}

// page passes the text around PHP. A short echo becomes a statement.
func (x *lexer) page() {
	j := strings.Index(x.s[x.i:], "<?")
	if j < 0 {
		x.to(len(x.s))
		return
	}
	x.to(x.i + j + 2)
	switch {
	case x.at("="):
		x.to(x.i + 1)
		x.put(tName, "echo", x.line)
	case x.at("php"):
		x.to(x.i + 3)
	case x.at("xml"):
		x.page()
	}
}

func (x *lexer) braces() {
	for x.i < len(x.s) {
		c := x.s[x.i]
		switch {
		case c == '\n':
			x.nl = true
			if x.l == golang && len(x.out) > 0 {
				if t := x.out[len(x.out)-1]; t.k == tName && !contains(t.s, "return break continue fallthrough") && goWords[t.s] || t.k == tOp && t.s != ")" && t.s != "]" && t.s != "}" && t.s != "++" && t.s != "--" {
				} else {
					x.put(tOp, ";", x.line)
					x.nl = true
				}
			}
			x.to(x.i + 1)
		case c == ' ' || c == '\t' || c == '\r':
			x.i++
		case x.at("//") || c == '#' && x.l == php && !x.at("#["):
			j := strings.IndexByte(x.s[x.i:], '\n')
			if j < 0 {
				j = len(x.s) - x.i
			}
			if k := strings.Index(x.s[x.i:x.i+j], "?>"); k >= 0 && x.l == php {
				j = k
			}
			x.to(x.i + j)
		case x.at("/*"):
			j := strings.Index(x.s[x.i+2:], "*/")
			if j < 0 {
				j = len(x.s)
			}
			x.to(x.i + j + 4)
		case x.l == php && x.at("?>"):
			x.put(tOp, ";", x.line)
			x.to(x.i + 2)
			x.page()
		case x.l == php && x.at("<<<"):
			x.heredoc()
		case c == '"' || c == '\'' || c == '`':
			x.quoted(c)
		case x.l == java && (c == '$' || c == '@') && x.i+2 < len(x.s) && (x.s[x.i+1] == '"' || (x.s[x.i+1] == '@' || x.s[x.i+1] == '$') && x.s[x.i+2] == '"'):
			for x.s[x.i] != '"' {
				x.i++
			}
			x.format('"', c == '$' || x.s[x.i-1] == '$')
		case letter(c) || c == '#' && x.l == js || c == '\\' && x.l == php:
			j := x.i + 1
			for j < len(x.s) && (letter(x.s[j]) || digit(x.s[j]) || x.s[j] == '\\' && x.l == php) {
				j++
			}
			x.put(tName, strings.ReplaceAll(strings.TrimPrefix(x.s[x.i:j], `\`), `\`, "."), x.line)
			x.i = j
		case digit(c) || c == '.' && x.i+1 < len(x.s) && digit(x.s[x.i+1]):
			x.number()
		case c == '/' && x.l == js && !x.operand():
			x.regex()
		case c == '<' && x.jsx && !x.operand() && x.i+1 < len(x.s) && (letter(x.s[x.i+1]) || x.s[x.i+1] == '>') && x.markup():
		default:
			x.op()
		}
	}
}

func (x *lexer) op() {
	for _, o := range ops[x.l] {
		if x.at(o) && !(o == "?." && x.i+2 < len(x.s) && digit(x.s[x.i+2])) {
			x.put(tOp, o, x.line)
			x.i += len(o)
			return
		}
	}
	x.put(tOp, x.s[x.i:x.i+1], x.line)
	x.i++
}

func (x *lexer) number() {
	j := x.i
	for j < len(x.s) && (digit(x.s[j]) || letter(x.s[j]) || x.s[j] == '.' && !(j+1 < len(x.s) && (x.s[j+1] == '.' || letter(x.s[j+1])))) {
		j++
	}
	x.put(tNum, strings.ReplaceAll(x.s[x.i:j], "_", ""), x.line)
	x.i = j
}

func (x *lexer) regex() {
	j, set := x.i+1, false
	for j < len(x.s) && x.s[j] != '\n' && (x.s[j] != '/' || set) {
		switch x.s[j] {
		case '\\':
			j++
		case '[':
			set = true
		case ']':
			set = false
		}
		j++
	}
	if j >= len(x.s) || x.s[j] != '/' {
		x.op()
		return
	}
	k := j + 1
	for k < len(x.s) && letter(x.s[k]) {
		k++
	}
	x.put(tStr, x.s[x.i+1:j], x.line)
	x.out[len(x.out)-1].match = -2 // a pattern
	x.i = k
}

// end finds the end of a string that begins at i with the quote q.
func end(s string, i int, q string, raw bool) int {
	for i < len(s) {
		if s[i] == '\\' && !raw {
			i += 2
			continue
		}
		if strings.HasPrefix(s[i:], q) {
			return i
		}
		if len(q) == 1 && q != "`" && s[i] == '\n' && !raw {
			return i
		}
		i++
	}
	return len(s)
}

func plain(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	return strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\"`, `"`, `\'`, "'", "\\`", "`", `\\`, `\`, `\/`, "/", `\r`, "\r").Replace(s)
}

func (x *lexer) quoted(q byte) {
	line := x.line
	if x.l == java && x.at(`"""`) {
		j := end(x.s, x.i+3, `"""`, false)
		x.put(tStr, plain(x.s[x.i+3:j]), line)
		x.to(j + 3)
		return
	}
	if q == '`' && x.l == js || q == '"' && x.l == php {
		x.format(q, true)
		return
	}
	j := end(x.s, x.i+1, string(q), x.l == golang && q == '`')
	if x.l == php && q == '\'' { // may go over several lines
		for j = x.i + 1; j < len(x.s) && x.s[j] != q; j++ {
			if x.s[j] == '\\' {
				j++
			}
		}
		j = min(j, len(x.s))
	}
	x.put(tStr, plain(x.s[x.i+1:j]), line)
	x.to(j + 1)
}

// format reads a string with expressions in it: `a${b}`, "a$b", $"a{b}".
func (x *lexer) format(q byte, on bool) {
	line, j, from := x.line, x.i+1, x.i+1
	var l []part
	text := func(to int) {
		if to > from {
			l = append(l, part{text: plain(x.s[from:to]), line: line})
		}
	}
	for j < len(x.s) && x.s[j] != q {
		c := x.s[j]
		next := byte(0)
		if j+1 < len(x.s) {
			next = x.s[j+1]
		}
		switch {
		case c == '\\':
			j += 2
			continue
		case on && (x.l == js && c == '$' && next == '{' || x.l == php && (c == '{' && next == '$' || c == '$' && next == '{') || x.l == java && c == '{' && next != '{'):
			text(j)
			k := j + 1
			if x.l != java && c == '$' {
				k++
			}
			e := closing(x.s, k)
			src := x.s[k:e]
			if x.l == php && c == '$' {
				src = "$" + src
			}
			l = append(l, part{src: src, line: line + strings.Count(x.s[x.i:k], "\n")})
			j, from = e+1, e+1
			continue
		case on && x.l == java && c == '{':
			j++
		case on && x.l == php && c == '$' && letter(next):
			text(j)
			k := j + 1
			for k < len(x.s) && (letter(x.s[k]) && x.s[k] != '$' || digit(x.s[k])) {
				k++
			}
			src := x.s[j:k]
			if strings.HasPrefix(x.s[k:], "->") && k+2 < len(x.s) && letter(x.s[k+2]) {
				e := k + 2
				for e < len(x.s) && (letter(x.s[e]) || digit(x.s[e])) {
					e++
				}
				src, k = x.s[j:e], e
			} else if k < len(x.s) && x.s[k] == '[' {
				if e := strings.IndexByte(x.s[k:], ']'); e > 0 && e < 60 {
					key := x.s[k+1 : k+e]
					if key != "" && key[0] != '$' && key[0] != '\'' && !digit(key[0]) {
						key = "'" + key + "'"
					}
					src, k = src+"["+key+"]", k+e+1
				}
			}
			l = append(l, part{src: src, line: line + strings.Count(x.s[x.i:j], "\n")})
			j, from = k, k
			continue
		}
		j++
	}
	j = min(j, len(x.s))
	text(j)
	x.strung(l, line)
	x.to(j + 1)
}

func (x *lexer) strung(l []part, line int) {
	switch {
	case len(l) == 0:
		x.put(tStr, "", line)
	case len(l) == 1 && l[0].src == "":
		x.put(tStr, l[0].text, line)
	default:
		x.put(tParts, "", line, l...)
	}
}

func (x *lexer) heredoc() {
	e := strings.IndexByte(x.s[x.i:], '\n')
	if e < 0 {
		x.to(len(x.s))
		return
	}
	name := strings.TrimSpace(x.s[x.i+3 : x.i+e])
	raw := strings.HasPrefix(name, "'")
	name = strings.Trim(name, `'"`)
	from, line := x.i+e+1, x.line
	j := from
	for j < len(x.s) {
		n := strings.IndexByte(x.s[j:], '\n')
		if n < 0 {
			n = len(x.s) - j
		}
		if name != "" && strings.HasPrefix(strings.TrimSpace(x.s[j:j+n]), name) {
			break
		}
		j += n + 1
	}
	j = min(j, len(x.s))
	if raw {
		x.put(tStr, x.s[from:j], line)
	} else {
		y := &lexer{s: "\"" + strings.ReplaceAll(x.s[from:j], `"`, "'") + "\"", l: php, line: line + 1, nl: x.nl}
		y.format('"', true)
		x.out = append(x.out, y.out...)
		x.nl = false
	}
	x.to(j + strings.Index(x.s[j:], name) + len(name))
}

// closing finds the brace that ends an expression inside a string.
func closing(s string, i int) int {
	depth := 0
	for i < len(s) {
		switch c := s[i]; c {
		case '{', '(', '[':
			depth++
		case ')', ']':
			depth--
		case '}':
			if depth <= 0 {
				return i
			}
			depth--
		case '"', '\'':
			i = end(s, i+1, string(c), false)
		case '`':
			for i++; i < len(s) && s[i] != '`'; i++ {
				if s[i] == '\\' {
					i++
				} else if strings.HasPrefix(s[i:], "${") {
					i = closing(s, i+2)
				}
			}
		}
		i++
	}
	return len(s)
}

// markup reads one JSX element with all it holds. Its parts are the expressions, those of attributes with their name.
func (x *lexer) markup() bool {
	var l []part
	line := x.line
	at := func(i int) int { return line + strings.Count(x.s[x.i:i], "\n") }
	i, depth := x.i, 0
	for i < len(x.s) {
		c := x.s[i]
		switch {
		case strings.HasPrefix(x.s[i:], "{/*"):
			j := strings.Index(x.s[i:], "*/}")
			if j < 0 {
				return false
			}
			i += j + 3
		case c == '{':
			j := closing(x.s, i+1)
			l = append(l, part{src: x.s[i+1 : min(j, len(x.s))], line: at(i)})
			i = j + 1
		case strings.HasPrefix(x.s[i:], "</"):
			j := strings.IndexByte(x.s[i:], '>')
			if j < 0 {
				return false
			}
			i += j + 1
			if depth--; depth == 0 {
				x.put(tMark, "", line, l...)
				x.to(i)
				return true
			}
		case c == '<' && i+1 < len(x.s) && (letter(x.s[i+1]) || x.s[i+1] == '>'):
			i++
			for i < len(x.s) && (letter(x.s[i]) || digit(x.s[i]) || x.s[i] == '.' || x.s[i] == '-' || x.s[i] == ':') {
				i++
			}
			if depth == 0 && i < len(x.s) && (x.s[i] == ',' || strings.HasPrefix(x.s[i:], " extends ")) {
				return false // a type
			}
			depth++
			name := ""
		attrs:
			for i < len(x.s) {
				switch c := x.s[i]; {
				case c == '>':
					i++
					break attrs
				case strings.HasPrefix(x.s[i:], "/>"):
					i += 2
					if depth--; depth == 0 {
						x.put(tMark, "", line, l...)
						x.to(i)
						return true
					}
					break attrs
				case c == '"' || c == '\'':
					j := strings.IndexByte(x.s[i+1:], c)
					if j < 0 {
						return false
					}
					i += j + 2
				case c == '{':
					j := closing(x.s, i+1)
					l = append(l, part{text: name, src: x.s[i+1 : min(j, len(x.s))], line: at(i)})
					i, name = j+1, ""
				case letter(c):
					j := i
					for j < len(x.s) && (letter(x.s[j]) || digit(x.s[j]) || x.s[j] == '-' || x.s[j] == ':') {
						j++
					}
					name, i = x.s[i:j], j
				case c == '(' || c == ';':
					return false
				default:
					i++
				}
			}
		default:
			i++
		}
	}
	return false
}

func (x *lexer) python() {
	in, deep := []int{0}, 0
	for x.i < len(x.s) {
		if x.nl && deep == 0 { // the start of a line
			j, w := x.i, 0
			for j < len(x.s) && (x.s[j] == ' ' || x.s[j] == '\t' || x.s[j] == '\f') {
				if w++; x.s[j] == '\t' {
					w += 7 - (w-1)%8
				}
				j++
			}
			if j >= len(x.s) {
				break
			}
			if x.s[j] == '\n' || x.s[j] == '\r' || x.s[j] == '#' {
				if n := strings.IndexByte(x.s[j:], '\n'); n < 0 {
					x.to(len(x.s))
				} else {
					x.to(j + n + 1)
				}
				continue
			}
			x.i = j
			if w > in[len(in)-1] {
				in = append(in, w)
				x.put(tIn, "", x.line)
			}
			for w < in[len(in)-1] {
				in = in[:len(in)-1]
				x.put(tOut, "", x.line)
			}
			x.nl = false
		}
		c := x.s[x.i]
		switch {
		case c == '\n':
			if deep == 0 {
				x.put(tLine, "", x.line)
				x.nl = true
			}
			x.to(x.i + 1)
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			x.i++
		case c == '\\':
			x.to(x.i + 1)
			if n := strings.IndexByte(x.s[x.i:], '\n'); n >= 0 && n < 3 {
				x.to(x.i + n + 1)
			}
		case c == '#':
			j := strings.IndexByte(x.s[x.i:], '\n')
			if j < 0 {
				j = len(x.s) - x.i
			}
			x.i += j
		case c == '"' || c == '\'':
			x.pyString("")
		case letter(c):
			j := x.i + 1
			for j < len(x.s) && (letter(x.s[j]) || digit(x.s[j])) {
				j++
			}
			w := x.s[x.i:j]
			if len(w) < 3 && j < len(x.s) && (x.s[j] == '"' || x.s[j] == '\'') && strings.Trim(strings.ToLower(w), "rbfut") == "" {
				x.i = j
				x.pyString(strings.ToLower(w))
				continue
			}
			x.put(tName, w, x.line)
			x.i = j
		case digit(c) || c == '.' && x.i+1 < len(x.s) && digit(x.s[x.i+1]):
			x.number()
		default:
			switch c {
			case '(', '[', '{':
				deep++
			case ')', ']', '}':
				deep = max(0, deep-1)
			}
			x.op()
		}
	}
	x.put(tLine, "", x.line)
	for range in[1:] {
		x.put(tOut, "", x.line)
	}
}

func (x *lexer) pyString(pre string) {
	q, line := x.s[x.i:x.i+1], x.line
	if strings.HasPrefix(x.s[x.i:], strings.Repeat(q, 3)) {
		q = strings.Repeat(q, 3)
	}
	from, raw := x.i+len(q), strings.Contains(pre, "r")
	if !strings.Contains(pre, "f") {
		j := end(x.s, from, q, false)
		s := x.s[from:min(j, len(x.s))]
		if !raw {
			s = plain(s)
		}
		x.put(tStr, s, line)
		x.to(j + len(q))
		return
	}
	var l []part
	j := from
	text := func(to int) {
		if to > from {
			l = append(l, part{text: plain(x.s[from:to]), line: line})
		}
	}
	for j < len(x.s) && !strings.HasPrefix(x.s[j:], q) {
		switch {
		case x.s[j] == '\\':
			j += 2
			continue
		case strings.HasPrefix(x.s[j:], "{{") || strings.HasPrefix(x.s[j:], "}}"):
			j += 2
			continue
		case x.s[j] == '{':
			text(j)
			e := closing(x.s, j+1)
			src := x.s[j+1 : min(e, len(x.s))]
			l = append(l, part{src: bare(src), line: line + strings.Count(x.s[x.i:j], "\n")})
			j, from = e+1, e+1
			continue
		}
		j++
	}
	j = min(j, len(x.s))
	text(j)
	x.strung(l, line)
	x.to(j + len(q))
}

// bare takes the format off an expression in an f-string.
func bare(s string) string {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '"', '\'':
			i = end(s, i+1, string(c), false)
		case '!', ':':
			if depth == 0 && !(c == '!' && i+1 < len(s) && s[i+1] == '=') {
				return s[:i]
			}
		}
	}
	return strings.TrimSuffix(strings.TrimSpace(s), "=")
}

func contains(w, l string) bool {
	for from := 0; w != ""; {
		i := strings.Index(l[from:], w)
		if i < 0 {
			return false
		}
		i += from
		if (i == 0 || l[i-1] == ' ') && (i+len(w) == len(l) || l[i+len(w)] == ' ') {
			return true
		}
		from = i + 1
	}
	return false
}

var goWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("case chan const default defer else for func go goto if import interface map package range select struct switch type var") {
		goWords[w] = true
	}
}
