package flaws

import (
	"strings"
)

type what uint8

const (
	kNone   what = iota
	kName        // S
	kStr         // S
	kPat         // S, a regular expression
	kNum         // S
	kConst       // S: true, false, null
	kParts       // N, joined
	kBin         // A S B
	kUn          // S A
	kCall        // A(N)
	kNew         // S(N), B the body
	kMember      // A.S
	kIndex       // A[B]
	kSet         // A S B, T the type
	kCond        // A ? B : C
	kList        // N
	kDict        // N of kPair and kSpread
	kPair        // S or A: B
	kSpread      // A
	kFunc        // S(N) B, D the annotations
	kParam       // S T, A the default, B a pattern
	kBlock       // N
	kIf          // A B C
	kLoop        // N first, A, B, C after
	kEach        // A in B, C
	kSwitch      // A, N of kCase
	kCase        // N the values, B, S = "->" when it does not fall through
	kReturn      // A
	kThrow       // A
	kTry         // B, N, C
	kClass       // S, N the members, T the bases
	kBreak
	kNext
	kCast   // (T) A
	kMark   // N of kPair and expressions
	kImport // S the module, N of kPair S: name here, T: name there
)

type node struct {
	K       what
	S, T    string
	L       int
	A, B, C *node
	N, D    []*node
}

type parser struct {
	t      []token
	i      int
	l      lang
	ts     bool
	jsx    bool
	head   int // in the head of a Go statement, where a brace opens the body
	depth  int
	noIn   bool
	module bool
}

func parse(s string, l lang, ts, jsx bool, line int) *node {
	p := &parser{t: lex(s, l, ts, jsx, line), l: l, ts: ts, jsx: jsx}
	out := &node{K: kBlock, L: line}
	for !p.end() {
		at := p.i
		if n := p.stmt(); n != nil {
			out.N = append(out.N, n)
		}
		if p.i == at {
			p.i++
		}
	}
	return out
}

// inner reads the expression of a part.
func (p *parser) inner(x part) *node {
	if p.depth > 60 {
		return &node{K: kNone, L: x.line}
	}
	q := &parser{t: lex(x.src, p.l, p.ts, p.jsx, max(x.line, 2)), l: p.l, ts: p.ts, jsx: p.jsx, depth: p.depth + 1}
	for k := range q.t {
		if x.line == 1 {
			q.t[k].line--
		}
	}
	return q.exprs()
}

func (p *parser) tok() *token { return &p.t[min(p.i, len(p.t)-1)] }
func (p *parser) peek(n int) *token {
	return &p.t[max(0, min(p.i+n, len(p.t)-1))]
}
func (p *parser) end() bool        { return p.i >= len(p.t)-1 }
func (p *parser) op(s string) bool { t := p.tok(); return t.k == tOp && t.s == s }
func (p *parser) word(s string) bool {
	t := p.tok()
	return t.k == tName && t.s == s
}
func (p *parser) eat(s string) bool {
	if t := p.tok(); (t.k == tOp || t.k == tName) && t.s == s {
		p.i++
		return true
	}
	return false
}
func (p *parser) skip() { // passes a bracket with what it holds
	if m := p.tok().match; m > p.i {
		p.i = m
	}
	p.i++
}
func (p *parser) after() *token { // the token after the bracket here
	if m := p.tok().match; m > p.i {
		return &p.t[min(m+1, len(p.t)-1)]
	}
	return p.peek(1)
}
func (p *parser) isOp(t *token, l string) bool { return t.k == tOp && contains(t.s, l) }

// --- expressions ---

func (p *parser) exprs() *node { // a, b, c
	n := p.expr()
	if p.op(",") && (p.l == js || p.l == py || p.l == golang) {
		l := []*node{n}
		for p.eat(",") {
			if p.end() || p.tok().k == tLine || p.isOp(p.tok(), ") ] } = ; :") {
				break
			}
			l = append(l, p.expr())
		}
		if p.l == js {
			return l[len(l)-1]
		}
		return &node{K: kList, S: ",", L: n.L, N: l}
	}
	return n
}

var setters = "= += -= *= /= %= &= |= ^= <<= >>= >>>= &&= ||= ??= **= .= := //= @= &^="

func (p *parser) expr() *node {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 200 {
		p.i = len(p.t) - 1
		return &node{}
	}
	t := p.tok()
	if p.l == py && p.word("lambda") {
		p.i++
		f := &node{K: kFunc, L: t.line, N: p.params(":")}
		p.eat(":")
		f.B = &node{K: kReturn, L: t.line, A: p.expr()}
		return f
	}
	if f := p.arrow(); f != nil {
		return f
	}
	if p.l == js && t.k == tName && (t.s == "yield" || t.s == "await") && !p.isOp(p.peek(1), ") ] } ; , = . :") {
		p.i++
		p.eat("*")
		if t.s == "yield" {
			return p.expr()
		}
		n := p.unary()
		return p.rest(n, 0)
	}
	return p.rest(p.unary(), 0)
}

func (p *parser) rest(n *node, min int) *node {
	n = p.binary(n, min)
	t := p.tok()
	if t.k == tOp {
		switch {
		case t.s == "?" && p.l != py && p.l != golang:
			p.i++
			c := &node{K: kCond, L: t.line, A: n}
			if p.eat(":") { // a ?: b
				c.B, c.C = n, p.expr()
				return c
			}
			c.B = p.expr()
			p.eat(":")
			c.C = p.expr()
			return c
		case contains(t.s, setters) && !(p.l == py && t.s == "="):
			p.i++
			op := t.s
			if op == ":=" {
				op = "="
			}
			return &node{K: kSet, L: n.L, A: n, S: op, B: p.expr()}
		}
	}
	if p.l == py && p.word("if") {
		p.i++
		c := &node{K: kCond, L: t.line, B: n, A: p.rest(p.unary(), 1)}
		if p.eat("else") {
			c.C = p.expr()
		}
		return c
	}
	return n
}

var level = map[string]int{"or": 1, "xor": 1, "and": 2, "??": 3, "||": 4, "&&": 5, "|": 6, "^": 7, "&": 8, "==": 9, "!=": 9, "===": 9, "!==": 9, "<=>": 9,
	"<": 10, ">": 10, "<=": 10, ">=": 10, "instanceof": 10, "in": 10, "is": 10, "not": 10, "as": 10, "satisfies": 10, "<<": 11, ">>": 11, ">>>": 11, "+": 12, "-": 12, ".": 12, "*": 13, "/": 13, "%": 13, "//": 13, "&^": 13, "@": 13, "**": 14}

func (p *parser) binary(a *node, min int) *node {
	for {
		t := p.tok()
		if t.k != tOp && t.k != tName {
			return a
		}
		op, lv := t.s, level[t.s]
		if t.k == tName {
			switch {
			case p.l == py && contains(op, "and or in is not") && !(op == "in" && p.noIn):
			case p.l == php && contains(op, "and or xor instanceof"):
			case p.l == js && (op == "instanceof" || op == "in" && !p.noIn):
			case p.l == js && p.ts && (op == "as" || op == "satisfies") && !t.nl:
				p.i++
				p.skipType(false)
				continue
			case p.l == java && contains(op, "instanceof is as"):
				p.i++
				p.eat("final")
				ty, _ := p.typ()
				if op == "as" {
					a = &node{K: kCast, T: ty, A: a, L: t.line}
					continue
				}
				a = &node{K: kBin, S: "instanceof", L: t.line, A: a, B: &node{K: kName, S: ty, L: t.line}}
				if p.tok().k == tName && !contains(p.tok().s, "and or when") {
					p.i++
				}
				continue
			default:
				return a
			}
		}
		if lv == 0 || lv < min || op == "." && p.l != php || op == "@" && p.l != py {
			return a
		}
		p.i++
		if op == "not" {
			if !p.eat("in") {
				p.i--
				return a
			}
			op = "not in"
		}
		if op == "is" && p.eat("not") {
			op = "is not"
		}
		if op == ">" && p.op(">") && p.l == java { // the lexer keeps them apart because of List<List<X>>
			p.i++
			p.eat(">")
			op, lv = ">>", 11
		}
		b := p.binary(p.unary(), lv+1)
		if op == "." {
			op = "+"
		}
		a = &node{K: kBin, S: op, L: t.line, A: a, B: b}
	}
}

func (p *parser) unary() *node {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 200 {
		p.i = len(p.t) - 1
		return &node{}
	}
	t := p.tok()
	if t.k == tOp && (contains(t.s, "! - + ~ ++ -- & * <- @") || t.s == "..." || t.s == "**") {
		p.i++
		if t.s == "..." || (t.s == "*" || t.s == "**") && p.l == py {
			return &node{K: kSpread, L: t.line, A: p.expr()}
		}
		if t.s == "@" && p.l == php { // hides the warning
			return p.unary()
		}
		if t.s == "&" || t.s == "*" || t.s == "<-" {
			return p.unary()
		}
		return &node{K: kUn, S: t.s, L: t.line, A: p.unary()}
	}
	if t.k == tName {
		switch {
		case t.s == "not" && p.l == py:
			p.i++
			return &node{K: kUn, S: "!", L: t.line, A: p.binary(p.unary(), 9)}
		case p.l == js && contains(t.s, "typeof void delete") || p.l == php && contains(t.s, "clone print"):
			p.i++
			if t.s == "print" {
				return &node{K: kCall, L: t.line, A: &node{K: kName, S: "echo", L: t.line}, N: []*node{p.expr()}}
			}
			return &node{K: kUn, S: t.s, L: t.line, A: p.unary()}
		case p.l == php && contains(t.s, "include include_once require require_once"):
			p.i++
			return &node{K: kCall, L: t.line, A: &node{K: kName, S: "include", L: t.line}, N: []*node{p.expr()}}
		case (p.l == py || p.l == js || p.l == java) && t.s == "await" && !p.isOp(p.peek(1), ") ] } ; , = . :"):
			p.i++
			return p.unary()
		}
	}
	if p.l == java || p.l == php {
		if c := p.cast(); c != nil {
			return c
		}
	}
	return p.postfix(p.primary())
}

// cast reads (Type) value.
func (p *parser) cast() *node {
	if !p.op("(") || p.tok().match < p.i+2 {
		return nil
	}
	line, m, from := p.tok().line, p.tok().match, p.i
	if p.l == php {
		if m == p.i+2 && p.peek(1).k == tName && contains(strings.ToLower(p.peek(1).s), "int integer float double string bool boolean array object binary") {
			ty := p.peek(1).s
			p.i = m + 1
			return &node{K: kCast, T: ty, L: line, A: p.unary()}
		}
		return nil
	}
	p.i++
	ty, ok := p.typ()
	for ok && p.eat("&") {
		_, ok = p.typ()
	}
	if ok && p.i == m {
		n := p.t[min(m+1, len(p.t)-1)]
		simple := contains(ty, "int long short byte char float double boolean")
		if n.k == tName && !contains(n.s, "instanceof is as") || n.k == tNum || n.k == tStr || n.k == tParts || n.k == tOp && (n.s == "(" || n.s == "!" || n.s == "~" || simple && (n.s == "-" || n.s == "+")) {
			p.i = m + 1
			if f := p.arrow(); f != nil {
				return f
			}
			return &node{K: kCast, T: ty, L: line, A: p.unary()}
		}
	}
	p.i = from
	return nil
}

// typ reads a type of Java or C#. It says false when there is none.
func (p *parser) typ() (string, bool) {
	t := p.tok()
	for p.op("@") && p.peek(1).k == tName {
		p.i += 2
		if p.op("(") {
			p.skip()
		}
		t = p.tok()
	}
	if p.op("?") {
		p.i++
		if p.eat("extends") || p.eat("super") {
			return p.typ()
		}
		return "?", true
	}
	if t.k != tName || contains(t.s, "return new throw else if while for case super this null true false instanceof switch try do break continue await out ref in yield assert") && !p.isOp(p.peek(1), "<") {
		if !(contains(t.s, "out ref in") && p.peek(1).k == tName) {
			return "", false
		}
		p.i++
		t = p.tok()
	}
	s := t.s
	p.i++
	for {
		if p.op("<") {
			at, deep := p.i, 0
			for !p.end() {
				t := p.tok()
				if t.k == tOp && t.s == "<" {
					deep++
				} else if t.k == tOp && t.s == ">" {
					if deep--; deep == 0 {
						p.i++
						break
					}
				} else if !(t.k == tName || t.k == tOp && contains(t.s, ", . ? [ ] & @ ( )")) {
					p.i = at
					return s, true
				}
				p.i++
			}
		}
		if p.op(".") && p.peek(1).k == tName {
			s += "." + p.peek(1).s
			p.i += 2
			continue
		}
		break
	}
	for p.op("[") && p.peek(1).k == tOp && p.peek(1).s == "]" {
		p.i += 2
		s += "[]"
	}
	if p.op("?") && p.peek(1).k == tName && p.isOp(p.peek(2), "= ; ) ,") { // string? name
		p.i++
	}
	if p.eat("...") {
		s += "[]"
	}
	return s, true
}

// skipType passes a type of TypeScript.
func (p *parser) skipType(ret bool) string {
	from, open, deep := p.i, true, 0
	first := ""
	for !p.end() {
		t := p.tok()
		if t.nl && p.i > from && !open && deep == 0 && !p.isOp(t, "| & .") {
			break
		}
		if t.k != tOp {
			if !open && deep == 0 && t.k == tName && !contains(t.s, "is extends keyof typeof infer readonly") && !contains(p.peek(-1).s, "is extends keyof typeof infer readonly asserts") {
				break
			}
			if first == "" {
				first = t.s
			}
			p.i++
			open = t.k == tName && contains(t.s, "is extends keyof typeof infer readonly unique asserts")
			continue
		}
		switch t.s {
		case "<":
			deep++
			open = true
		case ">", ">>", ">>>":
			if deep -= len(t.s); deep < 0 {
				return first
			}
			open = false
		case "(", "[", "{":
			if t.s == "{" && !open && deep == 0 {
				return first
			}
			p.skip()
			open = false
			if t.s == "(" && p.op("=>") && !(ret && deep == 0 && false) {
				p.i++
				open = true
			}
			continue
		case "|", "&", ".", "?", ":", "-", "+":
			if (t.s == "?" || t.s == ":") && deep == 0 && !p.conditional(from) {
				return first
			}
			open = true
		case ",", "=", ";":
			if deep == 0 {
				return first
			}
			open = true
		default:
			return first
		}
		p.i++
	}
	return first
}

func (p *parser) conditional(from int) bool { // T extends U ? X : Y
	for k := from; k < p.i; k++ {
		if p.t[k].k == tName && p.t[k].s == "extends" {
			return true
		}
	}
	return false
}

// arrow reads (a, b) => c, a => c, fn($a) => c and a -> c.
func (p *parser) arrow() *node {
	t, at := p.tok(), p.i
	sign := map[lang]string{js: "=>", java: "->"}[p.l]
	if sign == "" {
		return nil
	}
	is := func(x *token) bool { return x.k == tOp && (x.s == sign || p.l == java && x.s == "=>") }
	if t.k == tName && t.s == "async" && !p.peek(1).nl && (p.peek(1).k == tName && !p.word("function") || p.isOp(p.peek(1), "( <")) {
		p.i++
		t = p.tok()
	}
	f := &node{K: kFunc, L: t.line}
	switch {
	case t.k == tName && is(p.peek(1)):
		f.N = []*node{{K: kParam, S: t.s, L: t.line}}
		p.i++
	case t.k == tOp && t.s == "<" && p.ts:
		p.skipType(false)
		if !p.op("(") {
			p.i = at
			return nil
		}
		fallthrough
	case p.op("(") && p.tok().match > 0:
		n := p.after()
		if !is(n) {
			if !(p.ts && n.k == tOp && n.s == ":") {
				p.i = at
				return nil
			}
			from := p.i
			p.i = p.tok().match + 2
			p.skipType(true)
			ok := is(p.tok())
			p.i = from
			if !ok {
				p.i = at
				return nil
			}
		}
		p.i++
		f.N = p.params(")")
		p.eat(")")
		if p.ts && p.eat(":") {
			p.skipType(true)
		}
	default:
		p.i = at
		return nil
	}
	if !is(p.tok()) {
		p.i = at
		return nil
	}
	p.i++
	if p.op("{") {
		f.B = p.block()
	} else {
		e := p.expr()
		f.B = &node{K: kReturn, L: e.L, A: e}
	}
	return f
}

func (p *parser) args(close string) (l []*node) {
	noIn, head := p.noIn, p.head
	p.noIn, p.head = false, 0
	defer func() { p.noIn, p.head = noIn, head }()
	for !p.end() && !p.op(close) {
		at := p.i
		t := p.tok()
		switch {
		case t.k == tName && (p.l == py && p.isOp(p.peek(1), "=") || (p.l == php || p.l == java) && p.isOp(p.peek(1), ":")):
			p.i += 2
			l = append(l, &node{K: kPair, S: t.s, L: t.line, B: p.expr()})
		case p.l == java && t.k == tName && contains(t.s, "out ref") && p.peek(1).k == tName:
			p.i++
			if p.peek(1).k == tName {
				p.i++
			}
			continue
		default:
			e := p.expr()
			if p.l == py && (p.word("for") || p.word("async")) {
				e = p.comprehend(e)
			}
			l = append(l, e)
		}
		if p.l == golang && p.op("...") {
			p.i++
		}
		if !p.eat(",") && !p.op(close) {
			if p.i == at || p.tok().k == tLine || true {
				p.i = max(p.i, at+1)
				if p.isOp(p.tok(), "; }") {
					break
				}
			}
		}
	}
	return l
}

func (p *parser) comprehend(e *node) *node {
	out := &node{K: kList, S: "for", L: e.L, N: []*node{e}}
	for p.word("for") || p.word("async") {
		p.eat("async")
		p.i++
		p.noIn = true
		a := p.exprs()
		p.noIn = false
		p.eat("in")
		it := p.rest(p.unary(), 1)
		_ = it
		out.D = append(out.D, &node{K: kEach, L: e.L, A: a, B: it})
		for p.eat("if") {
			c := p.binary(p.unary(), 1)
			out.D = append(out.D, &node{K: kIf, L: e.L, A: c})
		}
	}
	return out
}

func (p *parser) primary() *node {
	t := p.tok()
	line := t.line
	switch t.k {
	case tNum:
		p.i++
		return &node{K: kNum, S: t.s, L: line}
	case tStr:
		p.i++
		n := &node{K: kStr, S: t.s, L: line}
		if t.match == -2 {
			n.K = kPat
			return n
		}
		if p.l == py { // "a" "b"
			for p.tok().k == tStr || p.tok().k == tParts {
				n = &node{K: kBin, S: "+", L: line, A: n, B: p.one()}
			}
		}
		return n
	case tParts:
		n := p.one()
		if p.l == py {
			for p.tok().k == tStr || p.tok().k == tParts {
				n = &node{K: kBin, S: "+", L: line, A: n, B: p.one()}
			}
		}
		return n
	case tMark:
		p.i++
		n := &node{K: kMark, L: line}
		for _, x := range t.parts {
			e := p.inner(x)
			if x.text != "" {
				e = &node{K: kPair, S: x.text, L: x.line, B: e}
			}
			n.N = append(n.N, e)
		}
		return n
	case tOp:
		switch t.s {
		case "(":
			p.i++
			head, noIn := p.head, p.noIn
			p.head, p.noIn = 0, false
			defer func() { p.head, p.noIn = head, noIn }()
			if p.eat(")") {
				return &node{K: kList, S: ",", L: line}
			}
			n := p.exprs()
			if p.l == py && (p.word("for") || p.word("async")) {
				n = p.comprehend(n)
			}
			if t.match > 0 {
				p.i = t.match
			}
			p.eat(")")
			return n
		case "[":
			if p.l == golang { // []T{...}, [3]T{...}
				p.skip()
				return p.goType(line)
			}
			p.i++
			n := &node{K: kList, S: "[", L: line}
			if p.l == php {
				n.N = p.pairs("]")
				if len(n.N) > 0 && n.N[0].K == kPair {
					n.K = kDict
				}
			} else {
				n.N = p.args("]")
				if len(n.N) == 1 && n.N[0].K == kList && n.N[0].S == "for" {
					n = n.N[0]
				}
			}
			if t.match > 0 {
				p.i = t.match
			}
			p.eat("]")
			return n
		case "{":
			p.i++
			n := &node{K: kDict, L: line}
			if p.l == java {
				n.K, n.S = kList, "["
				n.N = p.args("}")
			} else {
				n.N = p.pairs("}")
				if p.l == py && len(n.N) > 0 && n.N[0].K != kPair && n.N[0].K != kSpread {
					n.K, n.S = kList, "["
				}
			}
			if t.match > 0 {
				p.i = t.match
			}
			p.eat("}")
			return n
		case "<": // <Type>value
			if p.ts {
				p.i++
				p.skipType(false)
				p.eat(">")
				return p.unary()
			}
		case "#", "@":
			p.i++
			return p.primary()
		}
		return &node{L: line}
	case tName:
		switch t.s {
		case "true", "True", "TRUE":
			p.i++
			return &node{K: kConst, S: "true", L: line}
		case "false", "False", "FALSE":
			p.i++
			return &node{K: kConst, S: "false", L: line}
		case "null", "None", "NULL", "nil", "undefined":
			p.i++
			return &node{K: kConst, S: "null", L: line}
		case "new":
			if p.l == js || p.l == java || p.l == php {
				return p.fresh()
			}
		case "function", "async", "fn", "static":
			if p.l == js || p.l == php {
				if f := p.function(nil); f != nil {
					return f
				}
			}
		case "func":
			if p.l == golang {
				p.i++
				f := &node{K: kFunc, L: line}
				p.goFunc(f)
				return f
			}
		case "map", "chan", "struct", "interface":
			if p.l == golang {
				return p.goType(line)
			}
		case "class":
			if p.l == js || p.l == php {
				return p.class(nil)
			}
		case "array":
			if p.l == php && p.isOp(p.peek(1), "(") {
				p.i += 2
				n := &node{K: kList, S: "[", L: line, N: p.pairs(")")}
				if len(n.N) > 0 && n.N[0].K == kPair {
					n.K = kDict
				}
				p.eat(")")
				return n
			}
		case "match", "switch":
			if (p.l == php || p.l == java) && p.isOp(p.peek(1), "(") {
				return p.choose()
			}
		}
		p.i++
		return &node{K: kName, S: t.s, L: line}
	}
	return &node{L: line}
}

func (p *parser) one() *node {
	t := p.tok()
	p.i++
	if t.k == tStr {
		return &node{K: kStr, S: t.s, L: t.line}
	}
	n := &node{K: kParts, L: t.line}
	for _, x := range t.parts {
		if x.src == "" {
			n.N = append(n.N, &node{K: kStr, S: x.text, L: x.line})
		} else {
			n.N = append(n.N, p.inner(x))
		}
	}
	return n
}

// pairs reads what stands in an object, a dict or an array of PHP.
func (p *parser) pairs(close string) (l []*node) {
	noIn, head := p.noIn, p.head
	p.noIn, p.head = false, 0
	defer func() { p.noIn, p.head = noIn, head }()
	for !p.end() && !p.op(close) {
		at, t := p.i, p.tok()
		x := &node{K: kPair, L: t.line}
		if p.l == js {
			for p.tok().k == tName && contains(p.tok().s, "async get set static") && !p.isOp(p.peek(1), ": , ( }") || p.op("*") {
				p.i++
			}
			t = p.tok()
			switch {
			case p.op("..."):
				p.i++
				x = &node{K: kSpread, L: t.line, A: p.expr()}
			case p.op("["):
				p.i++
				x.A = p.expr()
				p.eat("]")
			default:
				x.S = t.s
				p.i++
			}
			switch {
			case x.K == kSpread:
			case p.op("(") || p.op("<"):
				f := &node{K: kFunc, S: x.S, L: t.line}
				p.method(f)
				x.B = f
			case p.eat(":"):
				x.B = p.expr()
			default:
				x.B = &node{K: kName, S: x.S, L: t.line}
				if p.eat("=") {
					x.B = &node{K: kSet, S: "=", L: t.line, A: x.B, B: p.expr()}
				}
			}
		} else {
			e := p.expr()
			switch {
			case p.eat("=>") || p.eat(":"):
				x.A, x.B = e, p.expr()
				if e.K == kStr || e.K == kName && p.l == golang {
					x.S = e.S
				}
				if p.l == py && (p.word("for") || p.word("async")) {
					c := p.comprehend(x.B)
					x = &node{K: kSpread, L: t.line, A: c}
				}
			default:
				if p.l == py && (p.word("for") || p.word("async")) {
					e = p.comprehend(e)
				}
				x = e
			}
		}
		l = append(l, x)
		if !p.eat(",") {
			if p.op(close) {
				break
			}
			p.i = max(p.i, at+1)
			if p.op(";") && p.l != golang {
				break
			}
			p.eat(";")
		}
	}
	return l
}

func (p *parser) fresh() *node { // new X(...)
	line := p.tok().line
	p.i++
	n := &node{K: kNew, L: line}
	switch {
	case p.word("class"):
		n.B = p.class(nil)
		return n
	case p.l == java:
		if p.op("[") || p.op("(") || p.op("{") {
			for p.op("[") {
				p.skip()
			}
			if p.op("{") {
				return p.primary()
			}
		} else {
			s, _ := p.typ()
			n.S = strings.TrimSuffix(s, "[]")
			array := s != n.S
			for p.op("[") {
				array = true
				p.skip()
			}
			if array {
				if p.op("{") {
					return p.primary()
				}
				return &node{K: kList, S: "[", L: line}
			}
		}
	default:
		c := p.primary()
		for p.op(".") || p.op("::") || p.op("->") {
			p.i++
			c = &node{K: kMember, A: c, S: p.tok().s, L: line}
			p.i++
		}
		n.S, n.A = strings.TrimPrefix(dotted(c), "\\"), c
		if p.ts && p.op("<") {
			p.i++
			p.skipType(false)
			for !p.end() && !p.op("(") && !p.op(";") && !p.eat(">") {
				p.i++
			}
		}
	}
	if p.eat("(") {
		n.N = p.args(")")
		p.eat(")")
	}
	if p.l == java && p.op("{") {
		if p.tok().match > 0 && p.isOp(p.peek(2), "= ,") || p.isOp(p.peek(1), "}") { // new X { A = 1 }
			from := p.i
			p.i++
			for _, a := range p.args("}") {
				if a.K == kSet && a.A.K == kName {
					n.N = append(n.N, &node{K: kPair, S: a.A.S, B: a.B, L: a.L})
				}
			}
			p.i = max(p.t[from].match, p.i)
			p.eat("}")
		} else {
			n.B = &node{K: kClass, L: line, S: "", N: p.members()}
		}
	}
	return n
}

// dotted writes a chain of names as text.
func dotted(n *node) string {
	if n == nil {
		return ""
	}
	switch n.K {
	case kName:
		return n.S
	case kMember:
		return dotted(n.A) + "." + n.S
	case kCall:
		return dotted(n.A) + "()"
	case kIndex:
		return dotted(n.A) + "[]"
	case kNew:
		return n.S + "()"
	}
	return ""
}

func (p *parser) postfix(n *node) *node {
	for {
		t := p.tok()
		if t.k == tParts || t.k == tStr && t.match != -2 { // sql`...`
			if p.l != js || t.nl || n.K != kName && n.K != kMember && n.K != kCall {
				return n
			}
			n = &node{K: kCall, S: "`", L: t.line, A: n, N: []*node{p.one()}}
			continue
		}
		if t.k != tOp {
			return n
		}
		switch t.s {
		case ".", "?.", "->", "?->", "::":
			if t.s == "." && p.l == php || t.s == "->" && p.l != php {
				return n
			}
			p.i++
			if t.s == "?." && (p.op("(") || p.op("[")) {
				continue
			}
			if p.ts && p.op("<") || p.l == java && p.op("<") { // Foo.<T>bar()
				for !p.end() && !p.eat(">") {
					p.i++
				}
			}
			if p.op("(") && p.l == golang { // x.(T)
				p.skip()
				continue
			}
			m := p.tok()
			if m.k == tOp && m.s == "{" {
				p.skip()
				n = &node{K: kMember, A: n, L: t.line}
				continue
			}
			if m.k != tName {
				return n
			}
			p.i++
			n = &node{K: kMember, A: n, S: m.s, L: m.line}
			if t.s == "::" {
				n.T = "::"
			}
		case "(":
			if t.nl && p.l == golang {
				return n
			}
			p.i++
			c := &node{K: kCall, A: n, L: t.line, N: p.args(")")}
			if n.K == kMember || n.K == kName {
				c.L = n.L
			}
			if t.match > p.i-1 {
				p.i = t.match
			}
			p.eat(")")
			n = c
		case "[":
			if p.l == js && t.nl && false {
				return n
			}
			p.i++
			x := &node{K: kIndex, A: n, L: t.line}
			if !p.op("]") {
				if !p.op(":") {
					x.B = p.exprs()
				}
				if p.op(":") || p.op("..") { // a part, N of where it starts and where it ends
					x.S, x.N = ":", []*node{x.B, nil}
					x.B = nil
					if p.i++; !p.op("]") && !p.op(":") && !p.op(",") {
						x.N[1] = p.expr()
					}
				}
			}
			if t.match > 0 {
				p.i = t.match
			}
			p.eat("]")
			n = x
		case "{":
			if p.l == php && !t.nl && (n.K == kName && strings.HasPrefix(n.S, "$")) && false || p.l != golang || p.head > 0 || !(n.K == kName && upper(n.S) || n.K == kMember && upper(n.S) || n.K == kIndex && n.A.K == kName && upper(n.A.S)) {
				return n
			}
			p.i++
			n = &node{K: kNew, S: dotted(n), L: t.line, N: p.pairs("}")}
			if t.match > 0 {
				p.i = t.match
			}
			p.eat("}")
		case "++", "--":
			if t.nl {
				return n
			}
			p.i++
			n = &node{K: kSet, S: t.s[:1] + "=", L: t.line, A: n, B: &node{K: kNum, S: "1", L: t.line}, T: "after"}
		case "!":
			if p.ts && !t.nl {
				p.i++
				continue
			}
			return n
		case "<":
			if !p.ts || n.K != kName && n.K != kMember {
				return n
			}
			from := p.i
			deep, ok := 0, true
			for ok && !p.end() {
				x := p.tok()
				switch {
				case x.k == tOp && x.s == "<":
					deep++
				case x.k == tOp && (x.s == ">" || x.s == ">>" || x.s == ">>>"):
					deep -= len(x.s)
				case x.k == tOp && (x.s == "{" || x.s == "[" || x.s == "("):
					p.skip()
					continue
				case x.k == tName || x.k == tStr || x.k == tOp && contains(x.s, ", . | & => ?"):
				default:
					ok = false
				}
				p.i++
				if deep <= 0 {
					break
				}
			}
			if x := p.tok(); !ok || deep != 0 || !(x.k == tOp && x.s == "(" || x.k == tParts || x.k == tStr) || p.i-from > 80 {
				p.i = from
				return n
			}
		default:
			return n
		}
	}
}

func upper(s string) bool { return s != "" && s[0] >= 'A' && s[0] <= 'Z' }

func (p *parser) goType(line int) *node { // map[K]V{...}, []T{...}, []T(x)
	n := &node{K: kDict, L: line}
	for !p.end() {
		t := p.tok()
		if t.k == tName && contains(t.s, "struct interface") {
			p.i++
			if p.op("{") {
				p.skip()
			}
			break
		}
		if t.k == tOp && t.s == "[" {
			p.skip()
			continue
		}
		if t.k == tName && contains(t.s, "map chan") || t.k == tOp && (t.s == "*" || t.s == "<-") {
			p.i++
			continue
		}
		if t.k == tName {
			n.S += t.s
			p.i++
			if p.eat(".") {
				n.S += "."
				continue
			}
		}
		break
	}
	if t := p.tok(); p.op("{") {
		p.i++
		n.N = p.pairs("}")
		if len(n.N) > 0 && n.N[0].K != kPair {
			n.K, n.S = kList, "["
		}
		if t.match > 0 {
			p.i = t.match
		}
		p.eat("}")
	} else if p.op("(") {
		p.i++
		l := p.args(")")
		p.eat(")")
		if len(l) > 0 {
			return &node{K: kCast, T: n.S, L: line, A: l[0]}
		}
	}
	return n
}

// --- functions and classes ---

func (p *parser) params(close string) (l []*node) {
	for !p.end() && !p.op(close) {
		at, t := p.i, p.tok()
		x := &node{K: kParam, L: t.line}
		switch p.l {
		case java:
			x.D = p.notes()
			for p.tok().k == tName && contains(p.tok().s, "final out ref in params this required") && p.peek(1).k == tName {
				p.i++
			}
			if p.tok().k == tName && p.isOp(p.peek(1), ", )") { // of a lambda
				x.S = p.tok().s
				p.i++
				break
			}
			x.T, _ = p.typ()
			if p.tok().k == tName {
				x.S = p.tok().s
				p.i++
			}
			for p.op("[") {
				p.skip()
			}
		case php:
			x.D = p.notes()
			p.eat("&")
			for !p.end() && !(p.tok().k == tName && strings.HasPrefix(p.tok().s, "$")) && !p.op(",") && !p.op(close) {
				if p.tok().k == tName {
					x.T = p.tok().s
				}
				p.i++
			}
			if p.tok().k == tName {
				x.S = p.tok().s
				p.i++
			}
		case js:
			x.D = p.notes()
			for p.tok().k == tName && contains(p.tok().s, "public private protected readonly override") && p.peek(1).k == tName {
				p.i++
				x.C = &node{K: kConst} // it becomes a field too
			}
			p.eat("...")
			if p.op("{") || p.op("[") {
				x.B = p.primary()
			} else {
				x.S = p.tok().s
				p.i++
			}
			p.eat("?")
			if p.ts && p.eat(":") {
				x.T = p.skipType(false)
			}
		case py:
			p.eat("*")
			p.eat("**")
			if p.eat("/") || p.op(",") {
				p.eat(",")
				continue
			}
			x.S = p.tok().s
			p.i++
			if close != ":" && p.eat(":") {
				e := p.expr()
				x.T = dotted(e)
				if e.K == kIndex && e.A != nil { // Annotated[str, Query()], Optional[str]
					x.T = dotted(e.A)
					x.A = e.B
				}
			}
		}
		if p.eat("=") {
			x.A = p.expr()
		}
		l = append(l, x)
		if !p.eat(",") && !p.op(close) {
			p.i = max(p.i, at+1)
		}
	}
	return l
}

// notes reads annotations, decorators and attributes.
func (p *parser) notes() (l []*node) {
	for {
		t := p.tok()
		switch {
		case p.l == php && p.op("#") && p.isOp(p.peek(1), "["):
			p.i++
			p.skip()
		case p.l == java && p.op("[") && p.peek(1).k == tName && p.tok().match > 0 && !p.isOp(p.after(), ". ; = )"): // C#
			p.i++
			for !p.end() && !p.op("]") {
				l = append(l, p.postfix(p.primary()))
				if !p.eat(",") && !p.op("]") {
					p.i++
				}
			}
			p.eat("]")
		case p.op("@") && p.peek(1).k == tName && p.peek(1).s != "interface":
			p.i++
			n := &node{K: kName, S: p.tok().s, L: t.line}
			p.i++
			for p.op(".") {
				p.i++
				n = &node{K: kMember, A: n, S: p.tok().s, L: t.line}
				p.i++
			}
			if p.op("(") && !p.tok().nl {
				m := p.tok().match
				p.i++
				c := &node{K: kCall, A: n, L: t.line}
				if p.l == java {
					for !p.end() && !p.op(")") {
						at := p.i
						if p.tok().k == tName && p.isOp(p.peek(1), "=") {
							s := p.tok().s
							p.i += 2
							c.N = append(c.N, &node{K: kPair, S: s, L: t.line, B: p.expr()})
						} else {
							c.N = append(c.N, p.expr())
						}
						if !p.eat(",") && !p.op(")") {
							p.i = max(p.i, at+1)
						}
					}
				} else {
					c.N = p.args(")")
				}
				if m > 0 {
					p.i = m
				}
				p.eat(")")
				n = c
			}
			l = append(l, n)
		default:
			return l
		}
	}
}

// method reads (params) [: type] { body } into f.
func (p *parser) method(f *node) {
	if p.op("<") {
		deep := 0
		for !p.end() {
			if p.op("<") {
				deep++
			} else if p.op(">") {
				if deep--; deep == 0 {
					p.i++
					break
				}
			}
			p.i++
		}
	}
	if !p.op("(") {
		return
	}
	m := p.tok().match
	p.i++
	f.N = p.params(")")
	if m > 0 {
		p.i = m
	}
	p.eat(")")
	switch {
	case p.l == js && p.eat(":"):
		f.T = p.skipType(true)
	case p.l == php:
		if p.eat("use") && p.op("(") {
			p.skip()
		}
		if p.eat(":") {
			for !p.end() && !p.op("{") && !p.op(";") && !p.op("=>") {
				f.T = p.tok().s
				p.i++
			}
		}
	case p.l == java:
		for !p.end() && !p.op("{") && !p.op(";") && !p.op("=>") { // throws, where, default
			p.i++
		}
	}
	switch {
	case p.op("{"):
		f.B = p.block()
	case p.eat("=>"):
		e := p.expr()
		f.B = &node{K: kReturn, A: e, L: e.L}
		p.eat(";")
	default:
		p.eat(";")
	}
}

func (p *parser) function(notes []*node) *node { // function name(...) {...}, fn($a) => b
	from, line := p.i, p.tok().line
	p.eat("static")
	p.eat("async")
	if !p.eat("function") && !(p.l == php && p.eat("fn")) {
		p.i = from
		return nil
	}
	p.eat("*")
	p.eat("&")
	f := &node{K: kFunc, L: line, D: notes}
	if p.tok().k == tName {
		f.S = p.tok().s
		p.i++
	}
	p.method(f)
	return f
}

func (p *parser) class(notes []*node) *node {
	c := &node{K: kClass, L: p.tok().line, D: notes}
	p.i++
	if p.tok().k == tName && !contains(p.tok().s, "extends implements") {
		c.S = p.tok().s
		p.i++
	}
	for !p.end() && !p.op("{") && !p.op(";") {
		if p.op("(") { // record X(int a)
			p.i++
			for _, a := range p.params(")") {
				a.K = kSet
				c.N = append(c.N, &node{K: kSet, S: "=", L: a.L, T: a.T, A: &node{K: kName, S: a.S, L: a.L}})
			}
			p.eat(")")
			continue
		}
		if p.tok().k == tName && !contains(p.tok().s, "extends implements") {
			c.T += p.tok().s + " "
		}
		p.i++
	}
	c.N = append(c.N, p.members()...)
	return c
}

const modifiers = "public private protected internal static final abstract synchronized native transient volatile default strictfp override virtual async readonly sealed partial extern unsafe new declare accessor required open"

func (p *parser) members() (l []*node) {
	if !p.op("{") {
		p.eat(";")
		return nil
	}
	stop := p.tok().match
	p.i++
	if p.l == java { // the names of an enum
		k := p.i
		for p.t[min(k, len(p.t)-1)].k == tName && k < len(p.t)-1 {
			k++
			if x := p.t[k]; x.k == tOp && x.s == "(" && x.match > 0 {
				k = x.match + 1
			}
			if x := p.t[min(k, len(p.t)-1)]; x.k == tOp && x.s == "," {
				k++
				continue
			} else if x.k == tOp && (x.s == ";" || x.s == "}") && k > p.i+1 || x.k == tOp && x.s == ";" && k == p.i+1 {
				p.i = k
			}
			break
		}
	}
	for !p.end() && !p.op("}") {
		at := p.i
		if n := p.memberOf(); n != nil {
			l = append(l, n)
		}
		if p.i == at {
			p.i++
		}
	}
	if stop > 0 {
		p.i = stop
	}
	p.eat("}")
	return l
}

func (p *parser) memberOf() *node {
	notes, static := p.notes(), false
	for {
		t := p.tok()
		if t.k == tName && contains(t.s, modifiers) && !p.isOp(p.peek(1), "( = ; : ? !") {
			static = static || t.s == "static"
			p.i++
			notes = append(notes, p.notes()...)
			continue
		}
		break
	}
	t := p.tok()
	mark := func(n *node) *node {
		if n != nil {
			n.D = notes
			if static && n.K == kFunc {
				n.T = "static " + n.T
			}
		}
		return n
	}
	switch {
	case p.eat(";"):
		return nil
	case p.op("{"):
		return p.block()
	case t.k == tName && contains(t.s, "class interface enum trait record struct") && p.peek(1).k == tName:
		return p.class(notes)
	case p.op("@") && p.peek(1).s == "interface":
		p.i++
		return p.class(notes)
	}
	switch p.l {
	case php:
		if p.word("function") {
			return mark(p.function(notes))
		}
		if p.eat("use") || p.eat("case") {
			for !p.end() && !p.eat(";") {
				p.i++
			}
			return nil
		}
		p.eat("const")
		for !p.end() && !p.isOp(p.peek(1), "= ;") && !p.op(";") {
			p.i++
		}
		n := &node{K: kSet, S: "=", L: t.line, A: &node{K: kName, S: strings.TrimPrefix(p.tok().s, "$"), L: t.line}}
		p.i++
		if p.eat("=") {
			n.B = p.expr()
		}
		p.eat(";")
		return n
	case js:
		for p.tok().k == tName && contains(p.tok().s, "get set async static") && !p.isOp(p.peek(1), "( = ; : ? !") || p.op("*") {
			p.i++
		}
		name := p.tok().s
		if p.op("[") {
			p.skip()
			name = ""
		} else {
			p.i++
		}
		if p.op("(") || p.op("<") {
			f := &node{K: kFunc, S: name, L: t.line}
			p.method(f)
			return mark(f)
		}
		p.eat("?")
		p.eat("!")
		n := &node{K: kSet, S: "=", L: t.line, A: &node{K: kName, S: name, L: t.line}}
		if p.eat(":") {
			n.T = p.skipType(false)
		}
		if p.eat("=") {
			n.B = p.expr()
		}
		p.eat(";")
		return mark(n)
	}
	if p.op("<") {
		for !p.end() && !p.eat(">") {
			p.i++
		}
	}
	if t := p.tok(); t.k == tName && p.isOp(p.peek(1), "(") { // a constructor
		p.i++
		f := &node{K: kFunc, S: "new", L: t.line}
		p.method(f)
		return mark(f)
	}
	ty, ok := p.typ()
	if !ok {
		return nil
	}
	name, line := p.tok().s, p.tok().line
	if p.tok().k != tName {
		return nil
	}
	p.i++
	if p.op("(") || p.op("<") {
		f := &node{K: kFunc, S: name, L: line}
		p.method(f)
		f.T = ty
		return mark(f)
	}
	if p.op("{") { // a property
		p.skip()
	}
	p.i -= 0
	n := &node{K: kSet, S: "=", T: ty, L: line, A: &node{K: kName, S: name, L: line}}
	for p.op("[") {
		p.skip()
	}
	if p.eat("=") || p.eat("=>") {
		n.B = p.expr()
	}
	if p.op(",") {
		b := &node{K: kBlock, S: ",", L: line, N: []*node{n}}
		for p.eat(",") {
			x := &node{K: kSet, S: "=", T: ty, L: p.tok().line, A: &node{K: kName, S: p.tok().s, L: p.tok().line}}
			p.i++
			if p.eat("=") {
				x.B = p.expr()
			}
			b.N = append(b.N, x)
		}
		n = b
	}
	p.eat(";")
	return mark(n)
}
