package flaws

import (
	"math"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type file struct {
	path   string
	l      lang
	src    string
	page   string // all of a Vue or Svelte file, src has only its scripts
	lines  []string
	top    *node
	web    bool // answers requests with pages, such as Flask
	server bool // answers requests
	aside  bool // an example or a document
}

type function struct {
	n *node
	f *file
	c *class
}

type class struct {
	n      *node
	f      *file
	name   string
	bases  []string
	method map[string]*node
}

// A project is what all walkers share. Nothing in it changes once they run.
type project struct {
	files   []*file
	funcs   map[string][]*function
	classes map[string][]*class
	heirs   map[string][]*class
	props   map[string]string   // of .properties files
	names   map[string][]*file  // by the name without its ending, and by the folder of an index
	raw     map[string][]string // names a template writes without escaping them
}

// A walker runs through functions without running them: it keeps for each variable what is known about it.
type walker struct {
	p     *project
	mods  map[*file]*env
	seen  map[*node]bool
	wait  []*closure
	out   map[string]*Flaw
	level int // how many conditions the place depends on
	left  int // steps that may still be taken for one function
	calls []*frame
	past  map[string]*val
	fresh map[string]bool // values that were checked, by the way they are written
	exits []*exit
	found map[string]*file
	runs  map[*node]int
	last  map[*node]*val
	now   *file
	spare int // steps that may still be taken for one file
}

type frame struct {
	n     *node
	f     *file
	c     *class
	this  *val
	ret   *val
	entry bool // called by a visitor
	notes []*node
}

func (w *walker) top() *frame { return w.calls[len(w.calls)-1] }

// An exit collects what holds where a loop or a choice is left early.
type exit struct {
	base *env
	l    []*env
}

// leave notes the state at a break or continue.
func (w *walker) leave(e *env) {
	if len(w.exits) == 0 {
		return
	}
	x := w.exits[len(w.exits)-1]
	if len(x.l) > 12 {
		return
	}
	c := under(x.base)
	for y := e; y != nil && y != x.base; y = y.up {
		for k, v := range y.v {
			if _, ok := c.v[k]; !ok {
				c.v[k] = v
			}
		}
		if !y.fork {
			break
		}
	}
	x.l = append(x.l, c)
}

type flow uint8

const (
	on flow = iota
	out
	stop
	next
)

// --- statements ---

func (w *walker) block(l []*node, e *env) flow {
	for _, n := range l {
		if n.K == kFunc && n.S != "" { // may be used before it is written down
			e.set(n.S, &val{fn: w.closure(n, e), typ: n.S}, true)
		}
	}
	for _, n := range l {
		if f := w.exec(n, e); f != on {
			return f
		}
	}
	return on
}

func (w *walker) exec(n *node, e *env) flow {
	if n == nil {
		return on
	}
	if w.left--; w.left < 0 {
		return out
	}
	switch n.K {
	case kBlock:
		return w.block(n.N, e)
	case kIf:
		return w.branch(n.A, func(e *env) flow { return w.exec(n.B, e) }, func(e *env) flow { return w.exec(n.C, e) }, e)
	case kLoop:
		w.block(n.N, e)
		if n.S == "do" {
			if f := w.exec(n.B, e); f == out {
				return out
			}
		}
		w.repeat(e, func(e *env) flow {
			if n.A != nil {
				c := w.eval(n.A, e)
				if is, known := c.truth(); known && !is {
					return stop
				}
				w.refine(n.A, true, e)
			}
			f := w.exec(n.B, e)
			if n.C != nil && f != out {
				w.eval(n.C, e)
			}
			return f
		})
	case kEach:
		v := w.eval(n.B, e)
		x := w.elements(v, n)
		w.repeat(e, func(e *env) flow {
			w.assign(n.A, x, e, true)
			return w.exec(n.C, e)
		})
	case kSwitch:
		return w.choose(n, e)
	case kReturn:
		v := none
		if n.A != nil {
			v = w.eval(n.A, e)
		}
		f := w.top()
		f.ret = join(f.ret, v)
		w.returned(v, n)
		return out
	case kThrow:
		w.eval(n.A, e)
		return out
	case kBreak:
		w.leave(e)
		return stop
	case kNext:
		w.leave(e)
		return next
	case kTry:
		w.block(n.D, e)
		b := under(e)
		w.level++
		f := w.exec(n.B, b)
		l := []*env{}
		if f == on || len(n.N) == 0 {
			l = append(l, b)
		}
		all := f != on
		for _, c := range n.N {
			x := under(b)
			g := w.exec(c, x)
			if g == on {
				all = false
				l = append(l, x)
			}
		}
		w.level--
		if len(l) == 0 {
			l = append(l, b)
		}
		e.merge(l...)
		if n.C != nil {
			if g := w.exec(n.C, e); g != on {
				return g
			}
		}
		if all {
			return f
		}
	case kClass, kFunc:
		w.eval(n, e)
	case kImport:
		for _, x := range n.N {
			if x.S == "*" || x.T == "*" && n.S == "" {
				continue
			}
			t := x.T
			if n.S != "" && w.top().f.l == js {
				if t = n.S + "." + x.T; x.T == "*" || x.T == "default" {
					t = n.S
				}
			}
			if i := strings.IndexByte(x.S, '.'); i > 0 && w.top().f.l == py { // import a.b
				x = &node{S: x.S[:i]}
				t = x.S
			}
			e.set(x.S, &val{typ: t}, true)
		}
	default:
		w.eval(n, e)
	}
	return on
}

func (w *walker) branch(c *node, yes, no func(*env) flow, e *env) flow {
	v := w.eval(c, e)
	if is, known := v.truth(); known {
		if is {
			return yes(e)
		}
		return no(e)
	}
	w.level++
	a, b := under(e), under(e)
	w.refine(c, true, a)
	fa := yes(a)
	w.refine(c, false, b)
	fb := no(b)
	w.level--
	switch {
	case fa == on && fb == on:
		e.merge(a, b)
	case fa == on:
		e.merge(a)
	case fb == on:
		e.merge(b)
	default:
		e.merge(a, b)
		if fa != out {
			return fa
		}
		return fb
	}
	return on
}

func (w *walker) repeat(e *env, body func(*env) flow) {
	w.level++
	for i := 0; i < 2; i++ {
		b := under(e)
		x := &exit{base: e}
		w.exits = append(w.exits, x)
		f := body(b)
		w.exits = w.exits[:len(w.exits)-1]
		l := append([]*env{under(e)}, x.l...)
		if f == on {
			l = append(l, b)
		}
		e.merge(l...)
		if f == out || w.level > 4 {
			break
		}
	}
	w.level--
}

func (w *walker) choose(n *node, e *env) flow {
	for _, x := range n.D {
		w.exec(x, e)
	}
	v := &val{b: 1}
	if n.A != nil {
		v = w.eval(n.A, e)
	}
	run := func(i int, e *env) flow { // with what it falls through to
		x := &exit{base: e}
		w.exits = append(w.exits, x)
		defer func() {
			w.exits = w.exits[:len(w.exits)-1]
			if len(x.l) > 1 {
				e.merge(append(x.l, under(e))...)
			}
		}()
		for ; i < len(n.N); i++ {
			f := w.exec(n.N[i].B, e)
			if f == stop {
				return on
			}
			if f != on || n.N[i].S == "->" {
				return f
			}
		}
		return on
	}
	if v.constant() {
		other, sure := -1, true
		for i, c := range n.N {
			if len(c.N) == 0 {
				other = i
			}
			for _, x := range c.N {
				if y := w.eval(x, e); !y.constant() {
					sure = false
				} else if y.str() == v.str() && sure {
					return run(i, e)
				}
			}
		}
		if sure {
			if other >= 0 {
				return run(other, e)
			}
			return on
		}
	}
	w.level++
	var l []*env
	full, last := false, on
	for i, c := range n.N {
		b := under(e)
		full = full || len(c.N) == 0
		if n.A != nil && len(c.N) == 1 && n.N[max(0, i-1)].S == "->" || n.A != nil && len(c.N) == 1 && i == 0 {
			w.refine(&node{K: kBin, S: "==", A: n.A, B: c.N[0], L: c.L}, true, b)
		}
		if f := run(i, b); f == on {
			l = append(l, b)
		} else {
			last = f
		}
	}
	w.level--
	if !full {
		l = append(l, under(e))
	}
	if len(l) == 0 {
		return last
	}
	e.merge(l...)
	return on
}

// elements gives what a loop takes out of a value.
func (w *walker) elements(v *val, n *node) *val {
	var x *val
	if v.o != nil {
		x = v.o.each()
	}
	if v.t != nil {
		x = join(x, &val{t: v.t, safe: v.safe})
	}
	if x == nil {
		x = &val{typ: v.typ + "[]"}
	}
	if n.A != nil && n.A.K == kList && len(n.A.N) == 2 && x.o == nil {
		return &val{t: x.t, safe: x.safe, typ: x.typ}
	}
	return x
}

// assign stores a value where a node points to.
func (w *walker) assign(a *node, v *val, e *env, here bool) {
	if a == nil {
		return
	}
	switch a.K {
	case kName:
		w.named(a.S, v, a)
		e.set(a.S, v, here)
		if f := w.top(); f.this != nil && f.this.o != nil && f.f.l == java {
			if _, ok := f.this.o.dict[a.S]; ok && !here {
				f.this.o.put(text(a.S), v, w.level)
			}
		}
	case kMember:
		o := w.eval(a.A, e)
		w.named(a.S, v, a)
		w.store(o, a, v)
		if o.pick != nil && v.dirty(0) != nil {
			w.report("proto", a.L, o.pick, true)
		}
		if o.o != nil && a.S != "" {
			o.o.put(text(a.S), v, w.level)
		} else if o.t == nil {
			e.set(dotted(a), v, false)
			w.fresh[dotted(a)] = true
		}
	case kIndex:
		o, k := w.eval(a.A, e), none
		if a.B != nil {
			k = w.eval(a.B, e)
		}
		w.keyed(o, a, k, v)
		if o.pick != nil && (k.dirty(kindBit["proto"]) != nil || v.dirty(0) != nil) {
			w.report("proto", a.L, o.pick, k.t == nil)
		}
		if o.o == nil {
			o2 := *o
			o2.o = &obj{level: w.level, open: true}
			o = &o2
			w.assign(a.A, o, e, false)
		}
		if a.B == nil {
			o.o.add(v, w.level)
		} else {
			o.o.put(k, v, w.level)
		}
	case kList:
		for i, x := range a.N {
			if x.K == kSpread {
				x = x.A
			}
			y := v
			if v.o != nil {
				y = v.o.at(number(float64(i)))
			} else if v.typ != "" {
				y = &val{t: v.t, safe: v.safe, rnd: v.rnd, typ: v.typ}
			}
			w.assign(x, y, e, here)
		}
	case kDict:
		for _, x := range a.N {
			if x.K == kSpread {
				w.assign(x.A, v, e, here)
				continue
			}
			w.assign(x.B, w.member(v, x.S, x, e), e, here)
		}
	case kSet: // with a default
		if v.t == nil && v.o == nil {
			d := w.eval(a.B, e)
			v = join(v, &val{t: d.t, o: d.o, typ: v.typ, s: d.s, text: d.text})
		}
		w.assign(a.A, v, e, here)
	case kCond, kCast:
		w.assign(a.A, v, e, here)
	}
}

// --- expressions ---

func (w *walker) source(what string, n *node) *taint {
	return &taint{f: w.top().f, line: n.L, what: what}
}

func (w *walker) eval(n *node, e *env) *val {
	if n == nil {
		return none
	}
	if w.left--; w.left < 0 {
		return none
	}
	switch n.K {
	case kStr:
		return text(n.S)
	case kPat:
		return &val{s: n.S, text: true, full: true, typ: "RegExp"}
	case kNum:
		s := strings.TrimRight(strings.ToLower(n.S), "ldfn")
		if x, err := strconv.ParseFloat(s, 64); err == nil {
			return number(x)
		} else if y, err := strconv.ParseInt(n.S, 0, 64); err == nil {
			return number(float64(y))
		}
		return none
	case kConst:
		if n.S == "null" {
			return &val{null: true}
		}
		return boolean(n.S == "true")
	case kName:
		return w.name(n, e)
	case kParts:
		v := text("")
		for _, x := range n.N {
			y := w.eval(x, e)
			v = plus(v, y, true)
		}
		return v
	case kMark:
		for _, x := range n.N {
			if x.K == kPair {
				v := w.eval(x.B, e)
				w.attribute(x, v)
			} else {
				w.eval(x, e)
			}
		}
		return &val{typ: "markup"}
	case kBin:
		return w.binary(n, e)
	case kUn:
		v := w.eval(n.A, e)
		switch n.S {
		case "!":
			if is, known := v.truth(); known {
				return boolean(!is)
			}
			return none
		case "-":
			if v.num && v.t == nil {
				return number(-v.n)
			}
			return none
		case "+", "typeof", "delete", "~":
			return none
		case "++", "--":
			w.assign(n.A, none, e, false)
			return none
		}
		return v
	case kSet:
		return w.set(n, e)
	case kCond:
		v := w.eval(n.A, e)
		if is, known := v.truth(); known {
			if is {
				return w.eval(n.B, e)
			}
			return w.eval(n.C, e)
		}
		w.level++
		a, b := under(e), under(e)
		w.refine(n.A, true, a)
		x := w.eval(n.B, a)
		w.refine(n.A, false, b)
		y := w.eval(n.C, b)
		w.level--
		e.merge(a, b)
		return join(x, y)
	case kList:
		if n.S == "for" {
			b := under(e)
			w.level++
			for _, x := range n.D {
				if x.K == kEach {
					w.assign(x.A, w.elements(w.eval(x.B, b), x), b, true)
				} else {
					w.eval(x.A, b)
					w.refine(x.A, true, b)
				}
			}
			v := w.eval(n.N[0], b)
			w.level--
			return &val{o: &obj{rest: v, open: true, level: w.level}}
		}
		o := &obj{level: w.level}
		for _, x := range n.N {
			if x.K == kSpread {
				v := w.eval(x.A, e)
				if v.o != nil {
					o.rest = join(o.rest, v.o.each())
				}
				if v.t != nil {
					o.rest = join(o.rest, &val{t: v.t, safe: v.safe})
				}
				o.open = true
				continue
			}
			o.list = append(o.list, w.eval(x, e))
		}
		return &val{o: o}
	case kDict:
		o := &obj{level: w.level, dict: map[string]*val{}}
		v := &val{o: o, typ: n.S}
		for _, x := range n.N {
			switch {
			case x.K == kSpread:
				y := w.eval(x.A, e)
				if y.o != nil {
					o.rest = join(o.rest, y.o.each())
				}
				if y.t != nil {
					o.rest = join(o.rest, &val{t: y.t, safe: y.safe, typ: y.typ})
				}
			case x.K != kPair:
				o.add(w.eval(x, e), w.level)
			case x.A == nil:
				y := w.eval(x.B, e)
				w.named(x.S, y, x)
				o.dict[x.S] = y
			default:
				k, y := w.eval(x.A, e), w.eval(x.B, e)
				if k.full {
					w.named(k.s, y, x)
				}
				o.put(k, y, w.level)
				if k.t != nil {
					o.rest = join(o.rest, k)
				}
			}
		}
		return v
	case kSpread:
		return w.eval(n.A, e)
	case kPair:
		return w.eval(n.B, e)
	case kCast:
		v := w.eval(n.A, e)
		if contains(strings.TrimSuffix(strings.ToLower(n.T), "[]"), "int integer long short float double bool boolean uuid guid") {
			return none
		}
		return v
	case kFunc:
		c := w.closure(n, e)
		if n.S != "" {
			e.set(n.S, &val{fn: c, typ: n.S}, true)
		}
		return &val{fn: c}
	case kClass:
		return w.classValue(n, e)
	case kMember:
		return w.memberNode(n, e)
	case kIndex:
		o := w.eval(n.A, e)
		if n.B == nil {
			v := &val{t: o.t, safe: o.safe, rnd: o.rnd, o: o.o, typ: o.typ, s: o.s, text: o.text}
			if n.S == ":" && o.text {
				v.s, v.full = w.part(o, n.N, e)
				v.full = v.full && v.t == nil
			}
			return v
		}
		k := w.eval(n.B, e)
		if len(w.fresh) > 0 && k.full {
			if v := e.get(dotted(n.A) + "." + k.s); v != nil {
				return v
			}
		}
		return w.chosen(o, k, w.index(o, k, n))
	case kNew:
		return w.create(n, e)
	case kCall:
		return w.call(n, e)
	case kSwitch:
		if n.A == nil {
			return none
		}
		f := w.top()
		old := f.ret
		f.ret = nil
		w.choose(n, e)
		v := f.ret
		f.ret = old
		if v == nil {
			return none
		}
		return v
	case kBlock, kIf, kReturn, kThrow, kLoop, kEach:
		w.exec(n, e)
	}
	return none
}

func (w *walker) index(o, k *val, n *node) *val {
	if o.o != nil {
		v := o.o.at(k)
		if v == none && o.t != nil || v.t == nil && o.t != nil {
			return &val{t: o.t, safe: o.safe, typ: o.typ}
		}
		return v
	}
	if o.full && k.num && o.t == nil && k.n >= 0 && int(k.n) < len(o.s) {
		return text(o.s[int(k.n) : int(k.n)+1])
	}
	name := "[]"
	if k.full {
		name = k.s
	}
	return &val{t: o.t, safe: o.safe, rnd: o.rnd, typ: strings.TrimSpace(o.typ + "." + name)}
}

// chosen marks what a stranger's own word found in an object: with the word __proto__ it is what all objects share.
func (w *walker) chosen(o, k, v *val) *val {
	if w.top().f.l != js || o.t != nil || k.t == nil || k.safe&kindBit["proto"] != 0 || k.num || k.text && !strings.HasPrefix(k.s, "\x00") || strings.Contains(w.top().f.src, "__proto__") {
		return v
	}
	if o.o != nil && len(o.o.list) > 0 || contains(short(o.typ), "Map URLSearchParams FormData Headers") {
		return v
	}
	x := *v
	x.pick = k.t
	return &x
}

// part cuts a text as far as it is known.
func (w *walker) part(o *val, l []*node, e *env) (string, bool) {
	at := func(n *node) (int, bool) {
		if n == nil {
			return 0, true
		}
		v := w.eval(n, e)
		return int(v.n), v.num
	}
	if len(l) < 2 {
		return "\x00", false
	}
	a, ok := at(l[0])
	b, ok2 := at(l[1])
	if !ok || !ok2 {
		return "\x00", false
	}
	if o.full {
		if z := len(o.s); a >= 0 && a <= z {
			if b <= 0 && l[1] != nil {
				b += z
			} else if l[1] == nil {
				b = z
			}
			if b >= a && b <= z {
				return o.s[a:b], true
			}
		}
		return "\x00", false
	}
	s := o.s
	if i := strings.IndexByte(s, 0); a > i || a < 0 {
		s = "\x00"
	} else {
		s = s[a:]
	}
	if l[1] != nil {
		if i := strings.LastIndexByte(s, 0); b < 0 && len(s)+b > i {
			s = s[:len(s)+b]
		} else {
			s = s[:i+1]
		}
	}
	return s, false
}

// route gives the address a visitor must have used to get here, when it is a fixed one.
func (w *walker) route() (string, bool) {
	for i := len(w.calls) - 1; i >= 0; i-- {
		s := ""
		for _, d := range w.calls[i].notes {
			if d.K != kCall || !routeRe.MatchString(dotted(d.A)) {
				continue
			}
			if len(d.N) == 0 || d.N[0].K != kStr || s != "" || strings.ContainsAny(d.N[0].S, "<{:*(") {
				return "", false
			}
			s = d.N[0].S
		}
		if s != "" {
			return s, true
		}
	}
	return "", false
}

func (w *walker) name(n *node, e *env) *val {
	if v := e.get(n.S); v != nil {
		return v
	}
	f := w.top()
	switch n.S {
	case "this", "self", "$this", "cls", "static", "super":
		if f.this != nil {
			return f.this
		}
	case "$_GET", "$_POST", "$_REQUEST", "$_COOKIE", "$_FILES":
		return &val{t: w.source(n.S, n), typ: n.S}
	case "$_SERVER":
		return &val{typ: n.S}
	}
	if f.this != nil && f.this.o != nil && f.f.l == java {
		if v := f.this.o.dict[n.S]; v != nil {
			return v
		}
	}
	if f.f.l == php && !strings.HasPrefix(n.S, "$") {
		if v := e.get("const " + n.S); v != nil {
			return v
		}
	}
	return &val{typ: n.S}
}

func (w *walker) memberNode(n *node, e *env) *val {
	if len(w.fresh) > 0 {
		if v := e.get(dotted(n)); v != nil {
			return v
		}
	}
	return w.member(w.eval(n.A, e), n.S, n, e)
}

// member reads a field.
func (w *walker) member(v *val, name string, n *node, e *env) *val {
	f := w.top()
	on := v.typ
	if n.K == kMember && n.A != nil {
		on = dotted(n.A) + " " + v.typ
	}
	if v.o != nil {
		if x := v.o.dict[name]; x != nil {
			return x
		}
		if v.o.rest != nil && v.o.c == nil {
			return v.o.rest
		}
	}
	if v.t != nil && contains(name, "searchParams RawQuery query") && strings.Contains(strings.ToLower(v.t.what), "url") {
		t := *v.t
		t.what += "." + name
		return &val{t: &t, safe: v.safe, typ: strings.TrimPrefix(short(v.typ)+"."+name, ".")}
	}
	if v.t == nil {
		if f.f.l == js && strings.Contains(on, ".") { // the thing right before the dot must be the request
			on = lastName(dotted(n.A)) + " " + short(v.typ)[strings.LastIndexByte(short(v.typ), '.')+1:]
		}
		if r := sources.field(f.f.l, name, on); r != nil && (f.f.l != py || f.f.server) {
			if name == "path" && f.f.l == py {
				if s, ok := w.route(); ok {
					return text(s)
				}
			}
			if f.f.l != js || !contains(name, "url hostname") || !fits(on, []string{"import", "meta", "window"}) {
				return &val{t: &taint{f: f.f, line: n.L, what: short(on) + "." + name, body: contains(name, "body json Body query data")}, typ: short(on) + "." + name}
			}
		}
	}
	if clear[name] && f.f.l != py {
		return none
	}
	if v.t == nil && v.o != nil && v.o.c != nil {
		if m := w.method(v.o.c, name); m != nil {
			return &val{fn: &closure{n: m.n, f: m.f, c: m.c, this: v}}
		}
	}
	if v.t == nil && upper(name) == upper(short(on)) && upper(name) { // a constant of a class in the project
		if c := w.classOf(short(on)); c != nil {
			if x := w.static(c).o.dict[name]; x != nil {
				return x
			}
		}
	}
	if v.t == nil && v.typ != "" && f.f.l == py || v.t == nil && f.f.l == js && strings.HasPrefix(v.typ, ".") {
		if x := w.global(v.typ, name); x != nil {
			return x
		}
	}
	return &val{t: v.t, safe: v.safe, rnd: v.rnd, typ: strings.TrimPrefix(short(v.typ)+"."+name, ".")}
}

func short(s string) string {
	if i := strings.LastIndexByte(s, ' '); i >= 0 {
		s = s[i+1:]
	}
	return s
}

func (b book) field(l lang, name, on string) *rule { return b.way(l, name, on, "field") }
func (b book) way(l lang, name, on, way string) *rule {
	for i, r := range b[l][name] {
		if r.kind == way && fits(on, r.on) {
			return &b[l][name][i]
		}
	}
	return nil
}

func plus(a, b *val, parts bool) *val {
	v := &val{t: pickTaint(a.t, b.t), rnd: pickTaint(a.rnd, b.rnd)}
	at, bt := a, b
	if a.t == nil && a.o != nil {
		if x := a.dirty(0); x != nil {
			at = x
			v.t = pickTaint(x.t, b.t)
		}
	}
	if b.t == nil && b.o != nil {
		if x := b.dirty(0); x != nil {
			bt = x
			v.t = pickTaint(v.t, x.t)
		}
	}
	switch {
	case at.t != nil && bt.t != nil:
		v.safe = at.safe & bt.safe
	case at.t != nil:
		v.safe = at.safe
	default:
		v.safe = bt.safe
	}
	if !parts && a.num && b.num && v.t == nil {
		return number(a.n + b.n)
	}
	if a.text || b.text || parts {
		v.text = true
		v.s = clip(a.str() + b.str())
		v.full = v.t == nil && !strings.Contains(v.s, "\x00")
	}
	return v
}

func (w *walker) binary(n *node, e *env) *val {
	a := w.eval(n.A, e)
	switch n.S {
	case "&&", "and", "||", "or", "??":
		is, known := a.truth()
		and := n.S == "&&" || n.S == "and"
		if known && is != and {
			if and {
				return boolean(false)
			}
			return a
		}
		b := under(e)
		w.level++
		if n.S != "??" {
			w.refine(n.A, and, b)
		}
		v := w.eval(n.B, b)
		w.level--
		e.merge(under(e), b)
		if known {
			return v
		}
		if and {
			if w.top().f.l == js || w.top().f.l == py {
				return join(v, none)
			}
			return none
		}
		return join(a, v)
	}
	b := w.eval(n.B, e)
	if n.S == "+" {
		return plus(a, b, false)
	}
	if n.S == "%" && (a.text || a.t != nil) && w.top().f.l == py { // "..." % x
		v := plus(a, b, false)
		if a.text {
			s := a.s
			if b.full {
				s = strings.Replace(s, "%s", b.s, 1)
			}
			v.s, v.text, v.full = fill(s), true, false
		}
		return v
	}
	if n.S == "/" && !(a.num && b.num) && w.top().f.l == py { // of pathlib
		v := plus(a, b, false)
		v.typ, v.o = "pathlib.Path "+a.typ, nil
		return v
	}
	if a.t != nil || b.t != nil {
		return none
	}
	if a.num && b.num {
		switch n.S {
		case "-":
			return number(a.n - b.n)
		case "*":
			return number(a.n * b.n)
		case "/", "//":
			if b.n == 0 {
				return none
			}
			if n.S == "//" || w.top().f.l == java && a.n == math.Trunc(a.n) && b.n == math.Trunc(b.n) {
				return number(math.Floor(a.n / b.n))
			}
			return number(a.n / b.n)
		case "%":
			if b.n != 0 {
				return number(math.Mod(a.n, b.n))
			}
		case "<":
			return boolean(a.n < b.n)
		case ">":
			return boolean(a.n > b.n)
		case "<=":
			return boolean(a.n <= b.n)
		case ">=":
			return boolean(a.n >= b.n)
		}
	}
	if a.constant() && b.constant() {
		switch n.S {
		case "==", "===", "is":
			return boolean(a.str() == b.str())
		case "!=", "!==", "is not":
			return boolean(a.str() != b.str())
		case "in", "not in":
			if a.full && b.full {
				return boolean(strings.Contains(b.s, a.s) == (n.S == "in"))
			}
		}
	}
	return none
}

// fill puts the sign for something unknown where a format has a place.
func fill(s string) string {
	for _, x := range []string{"%s", "%d", "%r", "%v", "%q", "%i"} {
		s = strings.ReplaceAll(s, x, "\x00")
	}
	return s
}

func (w *walker) set(n *node, e *env) *val {
	v := none
	if n.B != nil {
		v = w.eval(n.B, e)
	}
	f := w.top()
	switch n.S {
	case "=":
	case "+=", ".=":
		if n.T == "after" {
			old := w.eval(n.A, e)
			if old.num {
				w.assign(n.A, number(old.n+1), e, false)
			}
			return old
		}
		old := w.eval(n.A, e)
		if old.o != nil && old.t == nil && !old.text && old.o.buf == nil { // a list
			if v.o != nil {
				for _, x := range v.o.list {
					old.o.add(x, w.level)
				}
				old.o.rest = join(old.o.rest, v.o.rest)
			}
			return old
		}
		v = plus(old, v, n.S == ".=")
	case "??=", "||=", "&&=":
		v = join(w.eval(n.A, e), v)
	default:
		v = none
	}
	if n.T != "" && v != none || n.T != "" && n.B == nil {
		t := strings.TrimPrefix(n.T, "let")
		if t = strings.TrimSpace(t); t != "" && !contains(t, "var auto dynamic any unknown") {
			c := *v
			c.typ = strings.TrimSpace(t + " " + v.typ)
			if contains(t, "int long short float double boolean bool Integer Long Double Boolean number") && f.f.l != golang {
				c.t = nil
			}
			v = &c
		}
	}
	w.assign(n.A, v, e, n.T != "")
	return v
}

// refine learns from a condition: a value that was found in a fixed list or fits a strict pattern does no harm.
func (w *walker) refine(c *node, is bool, e *env) {
	if c == nil {
		return
	}
	switch c.K {
	case kUn:
		if c.S == "!" {
			w.refine(c.A, !is, e)
		}
	case kList:
		if len(c.N) == 1 {
			w.refine(c.N[0], is, e)
		}
	case kBin:
		switch c.S {
		case "&&", "and":
			if is {
				w.refine(c.A, true, e)
				w.refine(c.B, true, e)
			}
		case "||", "or":
			if !is {
				w.refine(c.A, false, e)
				w.refine(c.B, false, e)
			}
		case "==", "===", "!=", "!==", "is", "is not":
			if (c.S[0] == '=' || c.S == "is") != is {
				return
			}
			for _, x := range [][2]*node{{c.A, c.B}, {c.B, c.A}} {
				if x[1].K == kStr || x[1].K == kNum || x[1].K == kMember && upper(x[1].S) || x[1].K == kConst {
					if x[0].K == kCall && x[1].K == kConst {
						w.refine(x[0], x[1].S == "true", e)
						return
					}
					if x[0].K == kUn && x[0].S == "typeof" {
						if contains(x[1].S, "number boolean bigint") {
							w.trust(x[0].A, all, e)
						} else if x[1].S == "string" {
							w.trust(x[0].A, kindBit["nosql"]|kindBit["proto"]|kindBit["mass"], e)
						}
						return
					}
					if x[1].K == kConst && x[1].S == "null" {
						return
					}
					w.trust(x[0], all, e)
					return
				}
			}
			if c.A.K == kCall && c.A.A.K == kMember && contains(c.A.A.S, "indexOf") && len(c.A.N) > 0 && c.S[0] == '!' { // list.indexOf(x) !== -1
				w.trust(c.A.N[0], all, e)
			}
		case "in", "not in":
			if (c.S == "in") != is && c.A.K == kStr {
				w.lacks(c.B, c.A.S, e)
			}
			if (c.S == "in") == is && c.B.K != kStr {
				if v := w.eval(c.B, e); v.t == nil && !(v.full && !v.null) {
					w.trust(c.A, all, e)
				}
			}
		case "instanceof":
			if is && c.B != nil && contains(c.B.S, "Integer Long Number int float") {
				w.trust(c.A, all, e)
			}
		case ">", ">=":
			if is && c.A.K == kCall && c.A.A.K == kMember && c.A.A.S == "indexOf" && len(c.A.N) > 0 {
				w.trust(c.A.N[0], all, e)
			}
		}
	case kCall:
		w.refineCall(c, is, e)
	}
}

func (w *walker) refineCall(c *node, is bool, e *env) {
	name, on := "", (*node)(nil)
	if c.A.K == kMember {
		name, on = c.A.S, c.A.A
	} else if c.A.K == kName {
		name = c.A.S
	}
	arg := func(i int) *node {
		if i < len(c.N) {
			return c.N[i]
		}
		return &node{}
	}
	low := strings.ToLower(name)
	switch {
	case !is:
		if contains(name, "isNaN") {
			w.trust(arg(0), all, e)
		}
		if contains(name, "contains includes Contains str_contains") && len(c.N) > 0 {
			if x := c.N[len(c.N)-1]; x.K == kStr {
				if on == nil || w.top().f.l == golang {
					on = c.N[0]
				}
				w.lacks(on, x.S, e)
			}
		}
	case contains(name, "contains includes has containsKey Contains ContainsKey indexOf some in_array array_key_exists exists_in"):
		l, x := on, arg(0)
		if contains(name, "in_array array_key_exists") {
			l = arg(1)
		} else if on != nil && w.top().f.l == golang && len(c.N) > 1 {
			l, x = arg(0), arg(1)
		}
		if l == nil || l.K == kStr {
			return
		}
		v := w.eval(l, e)
		if v.t == nil && x.K != kStr && !(v.full && len(v.s) > 0 && v.o == nil) {
			w.trust(x, all, e)
		}
	case contains(name, "startsWith startswith StartsWith HasPrefix str_starts_with"):
		x, to := on, arg(0)
		if name == "HasPrefix" || name == "str_starts_with" {
			x, to = arg(0), arg(1)
		}
		k := kindBit["path"]
		if to.K == kStr && len(to.S) == 1 {
			if y := w.eval(x, e); y.t != nil && (!y.text || y.s[0] == 0) && x.K == kName {
				z := *y
				z.s, z.text = to.S+"\x00", true
				e.set(x.S, &z, true)
			}
			return
		}
		if v := w.eval(to, e); v.text {
			if i := strings.Index(v.s, "://"); i > 0 && strings.Contains(v.s[i+3:], "/") {
				k |= kindBit["ssrf"] | kindBit["redirect"]
			}
		} else {
			k |= kindBit["ssrf"]
		}
		w.trust(x, k, e)
	case contains(name, "is_relative_to IsLocal isRelative"):
		if on != nil && name == "is_relative_to" {
			w.trust(on, kindBit["path"], e)
		} else {
			w.trust(arg(0), kindBit["path"], e)
		}
	case contains(name, "matches match fullmatch search test preg_match MatchString find IsMatch"):
		var re *val
		x, whole := on, name == "matches" || name == "fullmatch"
		if x == nil {
			x = arg(1)
		}
		v := w.eval(x, e)
		switch {
		case on == nil: // preg_match(pattern, x)
			re, x = w.eval(arg(0), e), arg(1)
		case v.typ == "RegExp" || strings.Contains(v.typ, "re.compile") || strings.Contains(v.typ, "MustCompile"):
			re, x = v, arg(0)
		case len(c.N) > 1: // re.match(pattern, x), Pattern.matches(pattern, x)
			re, x = w.eval(arg(0), e), arg(1)
			if v.typ == "re" && name == "match" && re.text && strings.HasSuffix(re.s, "$") {
				whole = true
			}
		default:
			re = w.eval(arg(0), e)
		}
		if re.text && strict(re.s, whole) {
			w.trust(x, all, e)
		}
	case contains(low, "isdigit isnumeric isalnum isalpha is_numeric is_int ctype_digit ctype_alnum ctype_alpha isinteger isuuid isint isalphanumeric isnumber isfinite isvalidobjectid"):
		if on != nil && len(c.N) == 0 {
			w.trust(on, all, e)
		} else {
			w.trust(arg(0), all, e)
		}
	case strings.HasPrefix(low, "isvalid") || strings.HasPrefix(low, "is_valid") || strings.HasPrefix(low, "is_safe") || strings.HasPrefix(low, "issafe") || strings.HasPrefix(low, "isallowed") || strings.HasPrefix(low, "is_allowed") || low == "url_has_allowed_host_and_scheme":
		w.trust(arg(0), all, e)
	case name == "isinstance" && len(c.N) == 2 && contains(dotted(c.N[1]), "int float bool"):
		w.trust(arg(0), all, e)
	case name == "isinstance" && len(c.N) == 2 && dotted(c.N[1]) == "str":
		w.trust(arg(0), kindBit["nosql"]|kindBit["mass"], e)
	}
}

// lacks notes that a text does not hold a sign, which some kinds of harm need.
func (w *walker) lacks(x *node, s string, e *env) {
	k := uint32(0)
	switch {
	case s == ".." || s == "../":
		k = kindBit["path"]
	case s == "'":
		k = kindBit["xpath"]
		if x.K == kIndex && x.S == ":" { // '...' with none inside is only a text
			if v := w.eval(x.A, e); v.text && strings.HasPrefix(v.s, "'") {
				k |= kindBit["code"]
			}
			x = x.A
		}
	case s == "<":
		k = kindBit["xss"]
	case s == "\n" || s == "\r":
		k = kindBit["log"] | kindBit["header"]
	case s == "://" || s == ":":
		k = kindBit["ssrf"]
	}
	if k != 0 {
		w.trust(x, k, e)
	}
}

// trust marks a value as harmless in this branch.
func (w *walker) trust(x *node, k uint32, e *env) {
	for x != nil {
		if x.K == kCall && x.A != nil && (x.A.K == kMember && len(x.N) == 0 || x.A.K == kName && len(x.N) == 1 || x.A.K == kMember && contains(x.A.S, "realpath resolve normalize abspath get")) && !w.inProject(x.A) {
			if x.A.K == kName || x.A.K == kMember && len(x.N) == 1 && x.A.S != "get" {
				x = x.N[0]
			} else if x.A.S == "get" {
				return
			} else {
				x = x.A.A
			}
			continue
		}
		if x.K == kCast || x.K == kSet {
			x = x.A
			continue
		}
		break
	}
	if x == nil {
		return
	}
	if k == all && x.K == kMember && contains(x.S, "netloc hostname host") || x.K == kMember && x.S == "getHost" { // of an address that was taken apart
		if o := w.eval(x.A, e); o.src != nil && o.src.K == kName {
			w.trust(o.src, kindBit["ssrf"]|kindBit["redirect"], e)
		}
	}
	v := w.eval(x, e)
	if v.t == nil && v.o == nil {
		return
	}
	c := *v
	if c.safe |= k; k == all {
		c.t, c.o = nil, nil
	}
	switch x.K {
	case kName:
		e.set(x.S, &c, true)
	case kMember:
		s := dotted(x)
		w.fresh[s] = true
		e.set(s, &c, true)
	case kIndex:
		if y := w.eval(x.B, e); y.full {
			s := dotted(x.A) + "." + y.s
			w.fresh[s] = true
			e.set(s, &c, true)
		}
	}
}

func (w *walker) inProject(a *node) bool {
	return a.K == kName && len(w.p.funcs[a.S]) > 0
}

// --- functions ---

func (w *walker) closure(n *node, e *env) *closure {
	f := w.top()
	c := &closure{n: n, f: f.f, e: e, c: f.c, this: f.this}
	if !w.seen[n] && f.f == w.now { // the other files have their own turn
		w.wait = append(w.wait, c)
	}
	return c
}

func (w *walker) args(l []*node, e *env) (pos []*val, named map[string]*val) {
	for _, x := range l {
		switch x.K {
		case kPair:
			if named == nil {
				named = map[string]*val{}
			}
			named[x.S] = w.eval(x.B, e)
		case kSpread:
			v := w.eval(x.A, e)
			if v.o != nil && !v.o.open && v.o.list != nil {
				pos = append(pos, v.o.list...)
			} else {
				pos = append(pos, v)
			}
		default:
			pos = append(pos, w.eval(x, e))
		}
	}
	return
}

// run goes through a function with these arguments and gives back what it returns.
func (w *walker) run(c *closure, args []*val, named map[string]*val, entry bool) *val {
	if c.n.B == nil {
		return none
	}
	if len(w.calls) > 9 || w.left < 0 {
		return w.blur(args, named)
	}
	for _, f := range w.calls {
		if f.n == c.n {
			for _, a := range args { // it goes down into an object by the words of a stranger, and writes there
				if a.pick != nil && c.f.l == js {
					w.report("proto", c.n.L, a.pick, true)
				}
			}
			return w.blur(args, named)
		}
	}
	key, ok := "", !entry
	if ok {
		key, ok = sign(c, args, named)
		if v := w.past[key]; ok && v != nil {
			return v
		}
	}
	if !entry {
		if w.runs[c.n]++; (w.runs[c.n] > 4 || len(w.calls) > 2 && w.last[c.n] != nil) && !w.carries(c, args, named) {
			if r := w.last[c.n]; r != nil { // gone through often enough, and nothing foreign goes in
				return r
			}
		}
		if w.runs[c.n] > 200 {
			return w.blur(args, named)
		}
	}
	w.seen[c.n] = true
	base := c.e
	if base == nil {
		base = w.module(c.f)
	}
	e := &env{v: map[string]*val{}, up: base}
	if entry {
		w.left = min(60000, max(3000, w.spare))
	}
	w.calls = append(w.calls, &frame{n: c.n, f: c.f, c: c.c, this: c.this, entry: entry, notes: c.n.D})
	i := 0
	params := c.n.N
	if c.f.l == py && c.c != nil && len(params) > 0 && !(len(c.n.D) > 0 && slices.ContainsFunc(c.n.D, func(d *node) bool { return d.S == "staticmethod" })) && (contains(params[0].S, "self cls mcs _self _cls this") || len(args)+len(named) != len(params)) {
		v := c.this
		if v == nil {
			v = &val{typ: "self"}
		}
		e.v[params[0].S] = v
		params = params[1:]
	}
	if r := strings.Fields(c.n.T); c.f.l == golang && len(r) == 2 {
		v := c.this
		if v == nil {
			v = &val{typ: r[1]}
		}
		e.v[r[0]] = v
	}
	for _, p := range params {
		var v *val
		if x := named[p.S]; x != nil {
			v = x
		} else if i < len(args) {
			v = args[i]
		}
		i++
		if v == nil && entry {
			v = w.given(p, c.n)
		}
		if v == nil {
			v = &val{}
			if p.A != nil && !entry {
				v = w.eval(p.A, e)
			}
		}
		if p.T != "" || v.typ == "" && entry {
			x := *v
			x.typ = strings.TrimSpace(p.S + " " + p.T + " " + v.typ)
			v = &x
		}
		if p.B != nil {
			w.assign(p.B, v, e, true)
		} else {
			e.v[p.S] = v
		}
		if p.C != nil && c.this != nil && c.this.o != nil {
			c.this.o.put(text(p.S), v, w.level)
		}
	}
	w.exec(c.n.B, e)
	r := w.top().ret
	w.calls = w.calls[:len(w.calls)-1]
	if r == nil {
		r = none
	}
	if ok && w.left > 0 {
		w.past[key] = r
	}
	if !entry && w.runs[c.n] < 6 && w.last[c.n] == nil && !w.carries(c, args, named) {
		w.last[c.n] = r
	}
	return r
}

// carries says whether something foreign goes into a call.
func (w *walker) carries(c *closure, args []*val, named map[string]*val) bool {
	for _, a := range args {
		if a.dirty(0) != nil || a.fn != nil && w.runs[c.n] < 30 {
			return true
		}
	}
	for _, a := range named {
		if a.dirty(0) != nil || a.fn != nil && w.runs[c.n] < 30 {
			return true
		}
	}
	if c.this != nil && c.this.o != nil {
		for _, a := range c.this.o.dict {
			if a.dirty(0) != nil {
				return true
			}
		}
	}
	return false
}

// sign names a call by what goes in, so that the same one is gone through once.
func sign(c *closure, args []*val, named map[string]*val) (string, bool) {
	var b strings.Builder
	b.WriteString(c.f.path + ":" + strconv.Itoa(c.n.L) + c.n.S)
	one := func(v *val) bool {
		if v.o != nil && (v.o.c != nil || v.dirty(0) != nil) || v.fn != nil {
			return false
		}
		b.WriteByte('|')
		if v.t != nil {
			b.WriteString(v.t.f.path + strconv.Itoa(v.t.line) + strconv.FormatUint(uint64(v.safe), 36))
			if v.t.weak {
				b.WriteByte('w')
			}
		}
		if v.rnd != nil {
			b.WriteByte('r')
		}
		if v.text || v.constant() {
			b.WriteString(v.str())
		} else {
			b.WriteString("\x01" + short(v.typ))
		}
		return true
	}
	if c.this != nil && c.this.o != nil && c.this.o.c != nil && len(c.this.o.dict) > 0 {
		for _, x := range c.this.o.dict {
			if x.dirty(0) != nil {
				return "", false
			}
		}
		b.WriteString("." + c.this.o.c.name)
	}
	for _, v := range args {
		if !one(v) {
			return "", false
		}
	}
	keys := make([]string, 0, len(named))
	for k := range named {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString("," + k)
		if !one(named[k]) {
			return "", false
		}
	}
	return b.String(), true
}

// blur is the result of something whose code is not known: it may hold what went in.
func (w *walker) blur(args []*val, named map[string]*val) *val {
	var v *val
	for _, a := range args {
		if x := a.dirty(0); x != nil {
			v = join(v, x)
		}
	}
	for _, a := range named {
		if x := a.dirty(0); x != nil {
			v = join(v, x)
		}
	}
	if v == nil {
		return none
	}
	t := *v.t
	t.weak = true
	return &val{t: &t, safe: v.safe}
}

// given is what a visitor hands to a function that answers requests.
func (w *walker) given(p *node, fn *node) *val {
	f := w.top()
	yes := func(what string, body bool) *val {
		return &val{t: &taint{f: f.f, line: max(p.L, fn.L), what: what, body: body}, typ: p.S + " " + p.T}
	}
	number := contains(strings.ToLower(short(strings.ReplaceAll(p.T, ".", " "))), "int integer long short double float boolean bool uuid localdate instant date datetime decimal bigdecimal guid")
	switch f.f.l {
	case java:
		for _, d := range p.D {
			n := d
			if d.K == kCall {
				n = d.A
			}
			switch s := dotted(n); {
			case contains(s, "RequestParam PathVariable RequestHeader CookieValue MatrixVariable RequestPart QueryParam PathParam FormParam HeaderParam CookieParam FromQuery FromRoute FromForm FromHeader ModelAttribute"):
				if number {
					return nil
				}
				return yes("@"+s+" "+p.S, false)
			case contains(s, "RequestBody FromBody"):
				return yes("@"+s+" "+p.S, true)
			}
		}
		if f.c != nil && strings.HasPrefix(fn.S, "set") && !number && slices.ContainsFunc(f.c.bases, func(b string) bool { return strings.HasSuffix(b, "ActionSupport") }) { // Struts
			return yes("request "+p.S, false)
		}
		for _, d := range fn.D {
			s := dotted(d)
			if d.K == kCall {
				s = dotted(d.A)
			}
			if (strings.HasSuffix(s, "Mapping") || strings.HasPrefix(s, "Http")) && len(p.D) == 0 && contains(p.T, "String MultipartFile string IFormFile") {
				return yes("request "+p.S, false)
			}
		}
	case py:
		for _, d := range fn.D {
			s := dotted(d)
			if d.K == kCall {
				s = dotted(d.A)
			}
			if routeRe.MatchString(s) && !number && !contains(p.S, "request self req db session user current_user background_tasks response ctx websocket") {
				if p.A != nil && p.A.K == kCall && contains(dotted(p.A.A), "Depends Security fastapi.Depends") {
					return nil
				}
				if p.A != nil && p.A.K == kList && len(p.A.N) > 0 && contains(strings.ToLower(dotted(p.A.N[0])), "int float bool") {
					return nil
				}
				return yes("request "+p.S, p.T != "" && p.T != "str")
			}
		}
	case js:
		for _, d := range p.D { // NestJS and its kind
			n, one := d, false
			if d.K == kCall {
				n, one = d.A, len(d.N) > 0 && d.N[0].K == kStr
			}
			if s := dotted(n); contains(s, "Query Param Body Headers Cookies HostParam UploadedFile UploadedFiles QueryParam QueryParams BodyParam HeaderParam CookieParam RawBody") && !number && p.T != "number" {
				if d.K == kCall && slices.ContainsFunc(d.N, func(x *node) bool {
					return strings.HasPrefix(dotted(x), "Parse") || x.K == kNew && strings.HasPrefix(x.S, "Parse")
				}) {
					return nil
				}
				return yes("@"+s+" "+p.S, strings.HasSuffix(s, "Body") && !one)
			}
		}
		if strings.Contains(f.f.src[:min(300, len(f.f.src))], "use server") && !number && p.T != "number" {
			return yes("action "+p.S, true)
		}
	}
	return nil
}

func (w *walker) module(f *file) *env {
	if e := w.mods[f]; e != nil {
		return e
	}
	e := &env{v: map[string]*val{}}
	w.mods[f] = e
	if len(w.calls) > 12 {
		return e
	}
	left, level := w.left, w.level
	w.left, w.level = 200000, 0
	w.calls = append(w.calls, &frame{n: f.top, f: f})
	w.block(f.top.N, e)
	w.calls = w.calls[:len(w.calls)-1]
	w.left, w.level = left, level
	return e
}

func (w *walker) method(c *class, name string) *function {
	for i := 0; c != nil && i < 6; i++ {
		if m := c.method[name]; m != nil && m.B != nil {
			return &function{m, c.f, c}
		}
		var up *class
		for _, b := range c.bases {
			if x := w.classOf(b); x != nil && x != c {
				up = x
				break
			}
		}
		c = up
	}
	return nil
}

func (w *walker) classOf(name string) *class {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	l := w.p.classes[strings.TrimSuffix(name, "[]")]
	if len(l) > 1 {
		for _, c := range l {
			if c.f == w.top().f {
				return c
			}
		}
	}
	if len(l) == 0 || len(l) > 4 {
		return nil
	}
	return l[0]
}

func (w *walker) classValue(n *node, e *env) *val {
	c := &class{n: n, f: w.top().f, name: n.S, bases: strings.Fields(n.T), method: map[string]*node{}}
	for _, m := range n.N {
		if m.K == kFunc {
			c.method[m.S] = m
		}
	}
	if n.S != "" {
		if l := w.p.classes[n.S]; len(l) > 0 && l[0].n == n {
			c = l[0]
		}
	}
	this := w.instance(c, nil, nil, false)
	for _, m := range n.N {
		if m.K == kFunc && !w.seen[m] && c.f == w.now {
			w.wait = append(w.wait, &closure{n: m, f: c.f, e: e, c: c, this: this})
		}
		if m.K == kBlock && m.S != "," || m.K == kClass {
			w.exec(m, e)
		}
	}
	v := &val{typ: n.S, o: &obj{dict: this.o.dict, level: 0}}
	if n.S != "" {
		e.set(n.S, v, true)
	}
	return &val{typ: n.S, o: this.o}
}

func (w *walker) static(c *class) *val { return w.instance(c, nil, nil, false) }

// instance makes an object of a class in the project, with its fields and what its constructor does.
func (w *walker) instance(c *class, args []*val, named map[string]*val, build bool) *val {
	this := &val{typ: c.name, o: &obj{dict: map[string]*val{}, level: w.level, c: c}}
	if len(w.calls) > 9 {
		return this
	}
	w.calls = append(w.calls, &frame{n: c.n, f: c.f, c: c, this: this})
	e := &env{v: map[string]*val{}, up: w.mods[c.f]}
	var fields func(l []*node)
	fields = func(l []*node) {
		for _, m := range l {
			switch {
			case m.K == kBlock && m.S == ",":
				fields(m.N)
			case m.K == kSet && m.A != nil && m.A.K == kName:
				v := none
				if m.B != nil {
					v = w.eval(m.B, e)
				}
				if m.T != "" && !v.constant() {
					x := *v
					x.typ = strings.TrimSpace(strings.TrimPrefix(m.T, "let") + " " + v.typ)
					v = &x
				} else if v == none {
					v = &val{typ: m.A.S}
				}
				w.named(m.A.S, v, m)
				this.o.dict[m.A.S] = v
				if w.top().f.l == py {
					e.v[m.A.S] = v
				}
			}
		}
	}
	fields(c.n.N)
	if m := c.method["constructor"]; m != nil && c.f.l == js {
		for _, p := range m.N {
			if p.C != nil && this.o.dict[p.S] == nil {
				this.o.dict[p.S] = &val{typ: strings.TrimSpace(p.S + " " + p.T)}
			}
		}
	}
	w.calls = w.calls[:len(w.calls)-1]
	if build {
		for _, k := range []string{"new", "constructor", "__init__", "__construct"} {
			var best *node
			for _, m := range c.n.N {
				if m.K == kFunc && m.S == k && (best == nil || len(m.N) == len(args)) {
					best = m
				}
			}
			if best != nil {
				w.run(&closure{n: best, f: c.f, c: c, this: this}, args, named, false)
				break
			}
		}
	}
	return this
}

// global finds a value or function of another file of the project by the name of its module.
func (w *walker) global(module, name string) *val {
	f := w.fileOf(module)
	if f == nil {
		return nil
	}
	return w.module(f).get(name)
}

func (w *walker) fileOf(module string) *file {
	key := string(rune('a'+w.top().f.l)) + module
	if f, ok := w.found[key]; ok {
		return f
	}
	f := w.lookFor(module)
	w.found[key] = f
	return f
}

func (w *walker) lookFor(module string) *file {
	m := strings.TrimLeft(module, "./@~")
	if w.top().f.l == py {
		m = strings.ReplaceAll(m, ".", "/")
	}
	if m == "" || len(m) < 2 {
		return nil
	}
	m = strings.TrimSuffix(m, path.Ext(m))
	last := m[strings.LastIndexByte(m, '/')+1:]
	for _, f := range w.p.names[last] {
		p := strings.TrimSuffix(f.path, path.Ext(f.path))
		if f.l == w.top().f.l && (p == m || strings.HasSuffix(p, "/"+m) || strings.HasSuffix(p, "/"+m+"/index") || strings.HasSuffix(p, m+"/__init__")) {
			return f
		}
	}
	return nil
}
