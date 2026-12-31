package flaws

import "strings"

// block reads { ... }.
func (p *parser) block() *node {
	n, stop := &node{K: kBlock, L: p.tok().line}, p.tok().match
	head, noIn := p.head, p.noIn
	p.head, p.noIn = 0, false
	defer func() { p.head, p.noIn = head, noIn }()
	if !p.eat("{") {
		return n
	}
	p.stmts(n, func() bool { return stop > 0 && p.i >= stop || stop <= 0 && p.op("}") })
	if stop > 0 {
		p.i = stop
	}
	p.eat("}")
	return n
}

func (p *parser) stmts(n *node, done func() bool) {
	for !p.end() && !done() {
		at := p.i
		if s := p.stmt(); s != nil {
			n.N = append(n.N, s)
		}
		if p.i == at {
			p.i++
		}
	}
}

// body reads a block or one statement. PHP also knows if (...): ... endif;
func (p *parser) body(ends string) *node {
	if p.op("{") {
		return p.block()
	}
	if p.l == php && p.eat(":") {
		n := &node{K: kBlock, L: p.tok().line}
		p.stmts(n, func() bool { t := p.tok(); return t.k == tName && contains(t.s, ends) })
		return n
	}
	if s := p.stmt(); s != nil {
		return s
	}
	return &node{K: kBlock, L: p.tok().line}
}

func (p *parser) group() *node { // (condition), or one without brackets
	if p.l == golang {
		p.head++
		defer func() { p.head-- }()
		return p.simple()
	}
	m := p.tok().match
	if !p.eat("(") {
		return p.expr()
	}
	n := p.exprs()
	if m > 0 {
		p.i = m
	}
	p.eat(")")
	return n
}

func (p *parser) stmt() *node {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 150 {
		p.i = len(p.t) - 1
		return nil
	}
	if p.l == py {
		return p.pyStmt()
	}
	t := p.tok()
	line := t.line
	if t.k == tOp {
		switch t.s {
		case ";":
			p.i++
			return nil
		case "{":
			return p.block()
		}
	}
	notes := p.notes()
	if p.tok().k == tName {
		if n, ok := p.known(notes); ok {
			return n
		}
	}
	if p.l == java {
		if n := p.local(); n != nil {
			return n
		}
	}
	n := p.simple()
	p.eat(";")
	if n != nil {
		n.L = max(n.L, line)
	}
	return n
}

// simple reads an expression or a Go assignment such as a, b := f().
func (p *parser) simple() *node {
	n := p.exprs()
	if t := p.tok(); t.k == tOp && contains(t.s, setters) && n.K == kList {
		p.i++
		n = &node{K: kSet, S: "=", L: n.L, A: n, B: p.exprs()}
	}
	return n
}

// local reads a variable with its type in front.
func (p *parser) local() *node {
	from, line := p.i, p.tok().line
	p.eat("final")
	ty, ok := p.typ()
	if !ok || p.tok().k != tName || !p.isOp(p.peek(1), "= ; : , [ )") || contains(p.tok().s, "instanceof is as in") {
		p.i = from
		return nil
	}
	b := &node{K: kBlock, S: ",", L: line}
	for {
		x := &node{K: kSet, S: "=", T: ty, L: p.tok().line, A: &node{K: kName, S: p.tok().s, L: p.tok().line}}
		p.i++
		for p.op("[") {
			p.skip()
		}
		if p.eat("=") {
			x.B = p.expr()
		}
		b.N = append(b.N, x)
		if !p.eat(",") {
			break
		}
	}
	p.eat(";")
	if len(b.N) == 1 {
		return b.N[0]
	}
	return b
}

func (p *parser) known(notes []*node) (*node, bool) {
	t := p.tok()
	line, next := t.line, p.peek(1)
	is := func(l string) bool { return contains(t.s, l) }
	if p.isOp(next, "= . , ) += :=") && !(t.s == "default" || t.s == "export") && !(t.s == "import" && next.s == ".") {
		return nil, false
	}
	switch {
	case is("if"):
		p.i++
		p.eat("constexpr")
		n := &node{K: kIf, L: line}
		n.A = p.group()
		if p.l == golang && p.eat(";") {
			first := n.A
			p.head++
			n.A = p.simple()
			p.head--
			n.B = p.block()
			n = &node{K: kBlock, S: ",", L: line, N: []*node{first, n}}
			p.orElse(n.N[1])
			return n, true
		}
		n.B = p.body("else elseif endif")
		p.orElse(n)
		return n, true
	case is("while") || is("until"):
		p.i++
		n := &node{K: kLoop, L: line, A: p.group()}
		n.B = p.body("endwhile")
		p.eat("endwhile")
		return n, true
	case is("do") && p.isOp(next, "{"):
		p.i++
		n := &node{K: kLoop, S: "do", L: line, B: p.block()}
		if p.eat("while") {
			n.A = p.group()
		}
		p.eat(";")
		return n, true
	case is("for foreach"):
		return p.loop(), true
	case is("switch") || is("match") && p.l == php || is("select") && p.l == golang:
		return p.choose(), true
	case is("return") || is("yield") && p.l == java:
		p.i++
		n := &node{K: kReturn, L: line}
		if !p.op(";") && !p.op("}") && !(p.l == js && p.tok().nl) {
			n.A = p.exprs()
		}
		p.eat(";")
		return n, true
	case is("throw") || is("panic") && p.l == golang && false:
		p.i++
		n := &node{K: kThrow, L: line, A: p.expr()}
		p.eat(";")
		return n, true
	case is("break continue goto fallthrough"):
		p.i++
		n := &node{K: kBreak, L: line}
		if t.s == "continue" {
			n.K = kNext
		} else if t.s != "break" {
			n = nil
		}
		if p.tok().k == tName && !p.tok().nl || p.tok().k == tNum {
			p.i++
		}
		p.eat(";")
		return n, true
	case is("try"):
		p.i++
		n := &node{K: kTry, L: line}
		if p.op("(") { // try (X x = ...)
			m := p.tok().match
			p.i++
			for !p.end() && p.i < m {
				at := p.i
				if s := p.stmt(); s != nil {
					n.D = append(n.D, s)
				}
				if p.i == at {
					p.i++
				}
			}
			p.i = max(p.i, m)
			p.eat(")")
		}
		n.B = p.block()
		for p.word("catch") || p.word("except") {
			p.i++
			if p.op("(") {
				p.skip()
			}
			if p.eat("when") && p.op("(") {
				p.skip()
			}
			n.N = append(n.N, p.block())
		}
		if p.eat("finally") {
			n.C = p.block()
		}
		return n, true
	case is("export") && p.l == js:
		p.i++
		p.eat("default")
		if p.op("{") || p.op("*") {
			for !p.end() && !p.op(";") && !(p.tok().nl && !p.op("{") && !p.op("}")) {
				if p.op("{") {
					p.skip()
					continue
				}
				p.i++
			}
			return nil, true
		}
		return p.stmt(), true
	case is("import") && p.l == js && !p.isOp(next, "("):
		return p.imports(), true
	case is("import package using namespace use") && (p.l != js && p.l != golang || p.l == golang && t.s != "use"):
		return p.bring(), true
	case is("var let const") && (p.l == js || p.l == java && p.peek(1).k == tName && p.isOp(p.peek(2), "= :")):
		return p.declare(), true
	case is("var const") && p.l == golang:
		return p.goVar(), true
	case is("type") && p.l == golang:
		p.i++
		c := &node{K: kClass, S: p.tok().s, L: line}
		p.i++
		for !p.end() && !p.op(";") {
			if p.op("{") || p.op("(") || p.op("[") {
				p.skip()
			} else {
				p.i++
			}
		}
		return c, true
	case is("func") && p.l == golang:
		p.i++
		f := &node{K: kFunc, L: line}
		if p.op("(") && p.after().k == tName {
			f.T = p.goRecv()
		}
		if p.tok().k == tName {
			f.S = p.tok().s
			p.i++
		} else {
			p.i--
			return nil, false
		}
		if p.op("[") {
			p.skip()
		}
		p.goFunc(f)
		return f, true
	case is("go defer") && p.l == golang:
		p.i++
		return p.expr(), true
	case (is("function") || is("async") && next.k == tName && next.s == "function") && (p.l == js || p.l == php):
		return p.function(notes), true
	case is("static") && p.l == php && next.k == tName && strings.HasPrefix(next.s, "$"):
		p.i++
		return nil, true
	case (is("class") || is("abstract final sealed public private protected static internal partial readonly") && p.l != golang) && p.l != 0:
		from := p.i
		for contains(p.tok().s, modifiers) && p.tok().k == tName {
			p.i++
		}
		if p.tok().k == tName && contains(p.tok().s, "class interface enum record struct trait") {
			return p.class(notes), true
		}
		if p.op("@") {
			p.i++
			return p.class(notes), true
		}
		if t.s == "static" && p.op("{") {
			return p.block(), true
		}
		p.i = from
		if t.s == "class" {
			p.i++
			return nil, true
		}
		if p.l == java {
			return p.memberOf(), true
		}
		return nil, false
	case is("interface") && next.k == tName && (p.l == js || p.l == java || p.l == php):
		if p.l == js {
			p.i += 2
			for !p.end() && !p.op("{") {
				p.i++
			}
			p.skip()
			return nil, true
		}
		return p.class(notes), true
	case is("enum trait record struct") && next.k == tName && p.l != golang:
		if p.l == js {
			p.i += 2
			p.skip()
			return nil, true
		}
		return p.class(notes), true
	case is("type namespace module declare") && p.ts && next.k == tName && !next.nl:
		if t.s == "type" {
			p.i += 2
			if p.op("<") {
				p.skipType(false)
			}
			if p.eat("=") {
				p.skipType(false)
			}
			p.eat(";")
			return nil, true
		}
		p.i++
		for !p.end() && !p.op("{") && !p.op(";") && !p.tok().nl {
			p.i++
		}
		if p.op("{") {
			return p.block(), true
		}
		return nil, true
	case is("echo") && p.l == php:
		p.i++
		n := &node{K: kCall, L: line, A: &node{K: kName, S: "echo", L: line}}
		n.N = append(n.N, p.expr())
		for p.eat(",") {
			n.N = append(n.N, p.expr())
		}
		p.eat(";")
		return n, true
	case is("synchronized lock using fixed checked unchecked") && p.l == java && p.isOp(next, "("):
		p.i++
		m := p.tok().match
		p.i++
		b := &node{K: kBlock, S: ",", L: line}
		if s := p.stmt(); s != nil {
			b.N = append(b.N, s)
		}
		p.i = max(p.i, m)
		p.eat(")")
		if s := p.stmt(); s != nil {
			b.N = append(b.N, s)
		}
		return b, true
	case next.k == tOp && next.s == ":" && p.l != php && !is("default case"): // a label
		p.i += 2
		return p.stmt(), true
	}
	return nil, false
}

func (p *parser) orElse(n *node) {
	switch {
	case p.eat("elseif") || p.word("else") && p.peek(1).k == tName && p.peek(1).s == "if":
		if p.eat("else") {
			p.i++
		}
		x := &node{K: kIf, L: p.tok().line, A: p.group()}
		if p.l == golang && p.eat(";") {
			p.head++
			x.A = p.simple()
			p.head--
		}
		x.B = p.body("else elseif endif")
		p.orElse(x)
		n.C = x
	case p.eat("else"):
		n.C = p.body("endif")
		p.eat("endif")
	default:
		p.eat("endif")
	}
}

func (p *parser) loop() *node {
	t := p.tok()
	p.i++
	p.eat("await")
	n := &node{K: kLoop, L: t.line}
	if p.l == golang {
		p.head++
		if !p.op("{") {
			var first *node
			if !p.op(";") && !p.word("range") {
				first = p.goHead()
			}
			if p.eat("range") || first != nil && first.K == kEach {
				e := &node{K: kEach, L: t.line, A: &node{K: kName, S: "_"}}
				if first != nil {
					e.A = first.A
					e.B = first.B
				} else {
					e.B = p.expr()
				}
				p.head--
				e.C = p.block()
				return e
			}
			if p.eat(";") {
				n.N = append(n.N, first)
				if !p.op(";") {
					n.A = p.expr()
				}
				p.eat(";")
				if !p.op("{") {
					n.C = p.simple()
				}
			} else {
				n.A = first
			}
		}
		p.head--
		n.B = p.block()
		return n
	}
	m := p.tok().match
	p.eat("(")
	if t.s == "foreach" && p.l == php {
		e := &node{K: kEach, L: t.line, B: p.expr()}
		p.eat("as")
		e.A = p.expr()
		if p.eat("=>") {
			e.A = &node{K: kList, S: ",", L: t.line, N: []*node{e.A, p.expr()}}
		}
		p.i = max(p.i, m)
		p.eat(")")
		e.C = p.body("endforeach")
		p.eat("endforeach")
		return e
	}
	// for (const x of y), for (T x : y), foreach (var x in y)
	from := p.i
	if p.tok().k == tName && contains(p.tok().s, "const let var final") {
		p.i++
	}
	var a *node
	if p.l == java {
		if ty, ok := p.typ(); ok {
			if p.tok().k == tName && !contains(p.tok().s, "in") {
				a = &node{K: kName, S: p.tok().s, T: ty, L: t.line}
				p.i++
			} else if p.isOp(p.tok(), ":") || p.word("in") {
				a = &node{K: kName, S: ty, L: t.line}
			}
		}
	} else if p.l == js {
		p.noIn = true
		a = p.primary()
		p.noIn = false
	}
	if a != nil && (p.op(":") && p.l == java || p.word("in") || p.word("of")) {
		in := p.word("in") && p.l == js
		p.i++
		e := &node{K: kEach, L: t.line, A: a, B: p.expr()}
		if in {
			e.S = "keys"
		}
		p.i = max(p.i, m)
		p.eat(")")
		e.C = p.body("")
		return e
	}
	p.i = from
	for !p.end() && !p.op(";") && p.i < m {
		at := p.i
		if s := p.stmt(); s != nil { // it takes its semicolon along
			n.N = append(n.N, s)
		}
		if p.i > at && p.i > 0 && p.t[p.i-1].k == tOp && p.t[p.i-1].s == ";" {
			p.i--
			break
		}
		p.eat(",")
	}
	p.eat(";")
	if !p.op(";") {
		n.A = p.exprs()
	}
	p.eat(";")
	if p.i < m {
		n.C = p.exprs()
	}
	p.i = max(p.i, m)
	p.eat(")")
	n.B = p.body("endfor")
	p.eat("endfor")
	return n
}

func (p *parser) goHead() *node {
	a := p.exprs()
	if t := p.tok(); t.k == tOp && contains(t.s, ":= = += -=") {
		p.i++
		if p.eat("range") {
			return &node{K: kEach, A: a, B: p.expr(), L: a.L}
		}
		return &node{K: kSet, S: "=", A: a, B: p.exprs(), L: a.L}
	}
	return a
}

func (p *parser) choose() *node { // switch, match, select
	n := &node{K: kSwitch, L: p.tok().line}
	p.i++
	if p.l == golang {
		p.head++
		if !p.op("{") {
			n.A = p.simple()
			if p.eat(";") && !p.op("{") {
				n.A = p.simple()
			}
			if n.A != nil && n.A.K == kSet { // x := v.(type)
				n.D, n.A = []*node{n.A}, nil
			}
		}
		p.head--
	} else {
		n.A = p.group()
	}
	stop := p.tok().match
	if p.l == php && p.eat(":") {
	} else if !p.eat("{") {
		return n
	}
	last := func() bool { return p.end() || stop > 0 && p.i >= stop || p.word("endswitch") }
	for !last() {
		c := &node{K: kCase, L: p.tok().line}
		at := p.i
		switch {
		case p.eat("case"):
			for {
				if p.l == golang {
					c.N = append(c.N, p.simple())
				} else {
					from := p.i
					if p.l == java {
						if _, ok := p.typ(); ok && p.tok().k == tName && !p.isOp(p.tok(), ": ->") { // case String s
							p.i++
							c.N = append(c.N, &node{})
							break
						}
						p.i = from
					}
					if p.tok().k == tName && p.isOp(p.peek(1), "->") {
						c.N = append(c.N, &node{K: kName, S: p.tok().s, L: c.L})
						p.i++
					} else {
						c.N = append(c.N, p.rest(p.unary(), 0))
					}
				}
				if !p.eat(",") {
					break
				}
			}
		case p.eat("default"):
		case p.l == php || p.l == java: // match, switch expression of C#
			for !last() && !p.op("=>") {
				k := p.i
				c.N = append(c.N, p.expr())
				if !p.eat(",") && !p.op("=>") {
					p.i = max(p.i, k+1)
				}
			}
			if len(c.N) == 1 && c.N[0].K == kName && c.N[0].S == "default" {
				c.N = nil
			}
		}
		if p.eat("->") || p.eat("=>") {
			c.S = "->"
			if p.op("{") {
				c.B = p.block()
			} else if p.word("throw") || p.word("return") {
				c.B = p.stmt()
			} else {
				e := p.expr()
				c.B = &node{K: kReturn, S: "->", A: e, L: e.L}
			}
			p.eat(",")
			p.eat(";")
		} else {
			if !p.eat(":") {
				p.eat(";")
			}
			c.B = &node{K: kBlock, L: c.L}
			if p.l == golang {
				c.S = "->"
			}
			p.stmts(c.B, func() bool { return last() || p.word("case") || p.word("default") && p.isOp(p.peek(1), ": ->") })
		}
		n.N = append(n.N, c)
		if p.i == at {
			p.i++
		}
	}
	if stop > 0 {
		p.i = stop
	}
	p.eat("endswitch")
	p.eat("}")
	return n
}

func (p *parser) declare() *node { // const a = 1, {b, c} = d
	b := &node{K: kBlock, S: ",", L: p.tok().line}
	p.i++
	if p.eat("enum") {
		p.i++
		p.skip()
		return nil
	}
	for !p.end() {
		x := &node{K: kSet, S: "=", L: p.tok().line, T: "let"}
		if p.op("{") || p.op("[") {
			x.A = p.primary()
		} else {
			x.A = &node{K: kName, S: p.tok().s, L: x.L}
			p.i++
		}
		p.eat("!")
		if p.ts && p.eat(":") {
			if s := p.skipType(false); s != "" {
				x.T = "let " + s
			}
		}
		if p.eat("=") {
			x.B = p.expr()
		}
		b.N = append(b.N, x)
		if !p.eat(",") {
			break
		}
	}
	p.eat(";")
	if len(b.N) == 1 {
		return b.N[0]
	}
	return b
}

func (p *parser) imports() *node { // import a, { b as c } from "d"
	n := &node{K: kImport, L: p.tok().line}
	p.i++
	p.eat("type")
	for !p.end() && p.tok().k != tStr && !p.op(";") {
		t := p.tok()
		switch {
		case t.k == tName && t.s == "from":
			p.i++
			continue
		case p.op("{"):
			p.i++
			for !p.end() && !p.op("}") {
				p.eat("type")
				x := &node{K: kPair, S: p.tok().s, T: p.tok().s, L: t.line}
				p.i++
				if p.eat("as") {
					x.S = p.tok().s
					p.i++
				}
				n.N = append(n.N, x)
				if !p.eat(",") && !p.op("}") {
					p.i++
				}
			}
		case p.op("*"):
			p.i++
			p.eat("as")
			n.N = append(n.N, &node{K: kPair, S: p.tok().s, T: "*", L: t.line})
		case t.k == tName:
			n.N = append(n.N, &node{K: kPair, S: t.s, T: "default", L: t.line})
		}
		p.i++
	}
	n.S = p.tok().s
	p.i++
	p.eat(";")
	return n
}

func (p *parser) bring() *node { // import a.b.C; use A\B; import ("x")
	n := &node{K: kImport, L: p.tok().line}
	word := p.tok().s
	p.i++
	if p.l == golang {
		if word == "package" {
			p.i++
			return nil
		}
		one := func() {
			name := ""
			if p.tok().k == tName || p.op(".") {
				name = p.tok().s
				p.i++
			}
			if s := p.tok(); s.k == tStr {
				if name == "" {
					name = s.s[strings.LastIndex(s.s, "/")+1:]
					if len(name) > 1 && name[0] == 'v' && digit(name[1]) {
						d := strings.TrimSuffix(s.s, "/"+name)
						name = d[strings.LastIndex(d, "/")+1:]
					}
				}
				n.N = append(n.N, &node{K: kPair, S: name, T: s.s, L: s.line})
				p.i++
			}
			p.eat(";")
		}
		if p.op("(") {
			m := p.tok().match
			p.i++
			for !p.end() && p.i < m {
				at := p.i
				if one(); p.i == at {
					p.i++
				}
			}
			p.i = max(p.i, m)
			p.eat(")")
		} else {
			one()
		}
		return n
	}
	static := p.eat("static")
	s := ""
	for !p.end() && !p.op(";") && !p.op("{") {
		if p.word("as") || p.op("=") {
			break
		}
		if p.op("::") {
			s += "."
		} else {
			s += p.tok().s
		}
		p.i++
	}
	if word == "namespace" && p.op("{") {
		return p.block()
	}
	s = strings.ReplaceAll(s, "\\", ".")
	name := s[strings.LastIndex(s, ".")+1:]
	if p.eat("as") {
		name = p.tok().s
	}
	for !p.end() && !p.eat(";") {
		p.i++
	}
	if word == "package" || word == "namespace" {
		return nil
	}
	if static && name != "*" {
		s = strings.TrimSuffix(s, "."+name) + "." + name
	}
	n.N = []*node{{K: kPair, S: name, T: s, L: n.L}}
	return n
}

func (p *parser) goVar() *node {
	b := &node{K: kBlock, S: ",", L: p.tok().line}
	p.i++
	one := func() {
		x := &node{K: kSet, S: "=", L: p.tok().line}
		var l []*node
		for p.tok().k == tName {
			l = append(l, &node{K: kName, S: p.tok().s, L: p.tok().line})
			p.i++
			if !p.eat(",") {
				break
			}
		}
		for !p.end() && !p.op("=") && !p.op(";") {
			if p.tok().k == tName {
				x.T += p.tok().s + "."
			}
			if p.op("{") || p.op("(") || p.op("[") {
				p.skip()
			} else {
				p.i++
			}
		}
		x.T = strings.TrimSuffix(x.T, ".")
		if len(l) == 1 {
			x.A = l[0]
		} else {
			x.A = &node{K: kList, S: ",", N: l, L: x.L}
		}
		if p.eat("=") {
			x.B = p.exprs()
		}
		if len(l) > 0 {
			b.N = append(b.N, x)
		}
		p.eat(";")
	}
	if p.op("(") {
		m := p.tok().match
		p.i++
		for !p.end() && p.i < m {
			at := p.i
			if one(); p.i == at {
				p.i++
			}
		}
		p.i = max(p.i, m)
		p.eat(")")
	} else {
		one()
	}
	return b
}

func (p *parser) goRecv() string { // (r *T) gives "r T"
	m, s := p.tok().match, []string{}
	for p.i++; p.i < m; p.i++ {
		if p.tok().k == tName {
			s = append(s, p.tok().s)
		}
		if p.op("[") {
			p.skip()
			p.i--
		}
	}
	p.eat(")")
	if len(s) == 1 {
		s = []string{"_", s[0]}
	}
	return strings.Join(s, " ")
}

// goFunc reads (a, b string, c int) (results) { body }.
func (p *parser) goFunc(f *node) {
	if p.op("(") {
		m := p.tok().match
		p.i++
		for !p.end() && p.i < m {
			x := &node{K: kParam, L: p.tok().line}
			from := p.i
			for !p.end() && p.i < m && !p.op(",") {
				if p.tok().k == tName {
					if p.i == from {
						x.S = p.tok().s
					} else {
						x.T += p.tok().s + "."
					}
				}
				if p.op("(") || p.op("[") || p.op("{") {
					p.skip()
				} else {
					p.i++
				}
			}
			x.T = strings.TrimSuffix(x.T, ".")
			f.N = append(f.N, x)
			p.eat(",")
		}
		ty := ""
		for k := len(f.N) - 1; k >= 0; k-- {
			if f.N[k].T == "" {
				f.N[k].T = ty
			}
			ty = f.N[k].T
		}
		p.i = max(p.i, m)
		p.eat(")")
	}
	for !p.end() && !p.op("{") && !p.op(";") && !p.op(",") && !p.op(")") {
		if p.op("(") || p.op("[") {
			p.skip()
		} else if p.tok().k == tName && contains(p.tok().s, "struct interface") && p.isOp(p.peek(1), "{") {
			p.i++
			p.skip()
		} else {
			p.i++
		}
	}
	if p.op("{") {
		f.B = p.block()
	}
}

// --- Python ---

func (p *parser) pyBlock() *node {
	n := &node{K: kBlock, L: p.tok().line}
	if !p.eat(":") {
		for !p.end() && p.tok().k != tLine && !p.op(":") {
			p.i++
		}
		p.eat(":")
	}
	if p.tok().k != tLine { // on the same line
		for !p.end() && p.tok().k != tLine {
			at := p.i
			if s := p.pyStmt(); s != nil {
				n.N = append(n.N, s)
			}
			if p.t[p.i-1].k == tLine || p.t[p.i-1].k == tOut {
				break
			}
			if p.i == at {
				p.i++
			}
		}
		return n
	}
	p.i++
	if p.tok().k != tIn {
		return n
	}
	p.i++
	p.stmts(n, func() bool { return p.tok().k == tOut })
	p.i++
	return n
}

func (p *parser) line() { // passes the rest of the line
	for !p.end() && p.tok().k != tLine && !p.op(";") {
		p.i++
	}
	if !p.end() {
		p.i++
	}
}

func (p *parser) pyStmt() *node {
	t := p.tok()
	line := t.line
	switch t.k {
	case tLine, tIn, tOut:
		p.i++
		return nil
	}
	var notes []*node
	for p.op("@") {
		p.i++
		notes = append(notes, p.expr())
		p.line()
	}
	t = p.tok()
	if t.k == tOp && t.s == ";" {
		p.i++
		return nil
	}
	if t.k == tName && !p.isOp(p.peek(1), "= . , )") {
		switch t.s {
		case "async":
			p.i++
			n := p.pyStmt()
			if n != nil && n.K == kFunc {
				n.D = notes
			}
			return n
		case "def":
			p.i++
			f := &node{K: kFunc, S: p.tok().s, L: line, D: notes}
			p.i++
			if p.op("[") {
				p.skip()
			}
			m := p.tok().match
			if p.eat("(") {
				f.N = p.params(")")
				p.i = max(p.i, m)
				p.eat(")")
			}
			if p.eat("->") {
				f.T = dotted(p.expr())
			}
			f.B = p.pyBlock()
			return f
		case "class":
			p.i++
			c := &node{K: kClass, S: p.tok().s, L: line, D: notes}
			p.i++
			if p.op("(") {
				m := p.tok().match
				p.i++
				for _, a := range p.args(")") {
					c.T += dotted(a) + " "
				}
				p.i = max(p.i, m)
				p.eat(")")
			}
			c.N = p.pyBlock().N
			return c
		case "if", "elif":
			p.i++
			n := &node{K: kIf, L: line, A: p.expr()}
			n.B = p.pyBlock()
			if p.word("elif") {
				n.C = p.pyStmt()
			} else if p.eat("else") {
				n.C = p.pyBlock()
			}
			return n
		case "while":
			p.i++
			n := &node{K: kLoop, L: line, A: p.expr()}
			n.B = p.pyBlock()
			if p.eat("else") {
				p.pyBlock()
			}
			return n
		case "for":
			p.i++
			p.noIn = true
			a := p.exprs()
			p.noIn = false
			p.eat("in")
			n := &node{K: kEach, L: line, A: a, B: p.exprs()}
			n.C = p.pyBlock()
			if p.eat("else") {
				p.pyBlock()
			}
			return n
		case "try":
			p.i++
			n := &node{K: kTry, L: line, B: p.pyBlock()}
			for p.word("except") {
				p.i++
				for !p.end() && !p.op(":") && p.tok().k != tLine {
					p.i++
				}
				n.N = append(n.N, p.pyBlock())
			}
			if p.eat("else") {
				n.B.N = append(n.B.N, p.pyBlock())
			}
			if p.eat("finally") {
				n.C = p.pyBlock()
			}
			return n
		case "with":
			p.i++
			b := &node{K: kBlock, S: ",", L: line}
			m := -1
			if p.op("(") && p.isOp(p.after(), ":") {
				m = p.tok().match
				p.i++
			}
			for !p.end() && !p.op(":") && p.i != m {
				at := p.i
				e := p.expr()
				if p.eat("as") {
					e = &node{K: kSet, S: "=", L: e.L, A: p.postfix(p.primary()), B: e}
				}
				b.N = append(b.N, e)
				if !p.eat(",") && p.i == at {
					p.i++
				}
			}
			if m > 0 {
				p.i = m + 1
			}
			b.N = append(b.N, p.pyBlock())
			return b
		case "match":
			if k := p.i; p.t[k+1].k != tOp || p.isOp(&p.t[k+1], "( [ { -") {
				for j := k; j < len(p.t) && p.t[j].k != tLine; j++ {
					if p.t[j+1].k == tLine && p.isOp(&p.t[j], ":") {
						return p.pyMatch()
					}
				}
			}
		case "return":
			p.i++
			n := &node{K: kReturn, L: line}
			if p.tok().k != tLine && !p.op(";") {
				n.A = p.exprs()
			}
			p.line()
			return n
		case "raise":
			p.i++
			n := &node{K: kThrow, L: line}
			if p.tok().k != tLine {
				n.A = p.expr()
			}
			p.line()
			return n
		case "break", "continue":
			p.i++
			p.line()
			if t.s == "break" {
				return &node{K: kBreak, L: line}
			}
			return &node{K: kNext, L: line}
		case "pass", "global", "nonlocal":
			p.line()
			return nil
		case "del":
			p.line()
			return nil
		case "assert":
			p.i++
			n := &node{K: kIf, L: line, A: &node{K: kUn, S: "!", L: line, A: p.expr()}, B: &node{K: kThrow, L: line}}
			p.line()
			return n
		case "import", "from":
			return p.pyImport()
		case "print": // Python 2
			if k := p.peek(1).k; k == tStr || k == tParts || k == tName {
				p.line()
				return nil
			}
		}
	}
	n := p.exprs()
	if p.eat(":") { // a: T = b
		ty := dotted(p.expr())
		n = &node{K: kSet, S: "=", T: ty, L: line, A: n}
		if p.eat("=") {
			n.B = p.exprs()
		}
	}
	var to []*node
	for p.op("=") {
		p.i++
		to = append(to, n)
		n = p.exprs()
	}
	if len(to) > 0 {
		b := &node{K: kBlock, S: ",", L: line}
		for _, a := range to {
			b.N = append(b.N, &node{K: kSet, S: "=", L: line, A: a, B: n})
		}
		if n = b; len(to) == 1 {
			n = b.N[0]
		}
	} else if n.K == kList && p.tok().k == tOp && contains(p.tok().s, setters) {
		p.i++
		p.exprs()
	}
	p.line()
	return n
}

func (p *parser) pyMatch() *node {
	n := &node{K: kSwitch, L: p.tok().line}
	p.i++
	n.A = p.exprs()
	p.eat(":")
	p.i++
	if p.tok().k != tIn {
		return n
	}
	p.i++
	for !p.end() && p.tok().k != tOut {
		at := p.i
		if p.eat("case") {
			c := &node{K: kCase, S: "->", L: p.tok().line}
			if !p.word("_") {
				c.N = append(c.N, p.pyPat())
				for p.eat("|") {
					c.N = append(c.N, p.pyPat())
				}
			}
			for !p.end() && !p.op(":") && p.tok().k != tLine {
				p.i++
			}
			c.B = p.pyBlock()
			n.N = append(n.N, c)
		}
		if p.i == at {
			p.i++
		}
	}
	p.i++
	return n
}

func (p *parser) pyPat() *node {
	if k := p.tok().k; k == tStr || k == tNum {
		return p.primary()
	}
	n := p.postfix(p.primary())
	if n.K == kMember || n.K == kConst {
		return n
	}
	return &node{L: n.L}
}

func (p *parser) pyImport() *node {
	n := &node{K: kImport, L: p.tok().line}
	name := func() string {
		s := ""
		for p.tok().k == tName && !contains(p.tok().s, "import as") || p.op(".") || p.op("...") {
			s += p.tok().s
			p.i++
			if p.tok().k == tName && p.t[p.i-1].k == tName {
				break
			}
		}
		return s
	}
	if p.eat("from") {
		n.S = name()
		p.eat("import")
		p.eat("(")
		for !p.end() && p.tok().k != tLine && !p.op(")") {
			if p.tok().k == tName || p.op("*") {
				x := &node{K: kPair, S: p.tok().s, T: n.S + "." + p.tok().s, L: n.L}
				p.i++
				if p.eat("as") {
					x.S = p.tok().s
					p.i++
				}
				n.N = append(n.N, x)
				continue
			}
			p.i++
		}
		p.line()
		return n
	}
	p.i++
	for !p.end() && p.tok().k != tLine && !p.op(";") {
		at := p.i
		s := name()
		x := &node{K: kPair, S: s, T: s, L: n.L}
		if p.eat("as") {
			x.S = p.tok().s
			p.i++
		}
		n.N = append(n.N, x)
		if !p.eat(",") && p.i == at {
			p.i++
		}
	}
	p.line()
	return n
}
