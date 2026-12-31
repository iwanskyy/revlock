package flaws

import (
	"strconv"
	"strings"
)

// Where a value came from. weak means it went through something whose code is not known.
type taint struct {
	f    *file
	line int
	what string
	held bool // it came from the database or from another server
	weak bool
	body bool // it can be an object, not only text
}

// A value as far as it is known. Values do not change; what can change is in the obj they point to.
type val struct {
	t    *taint
	rnd  *taint // comes from a source of numbers that can be guessed
	safe uint32
	s    string // the text, with \x00 for what is not known
	text bool
	full bool // the text is known to the end
	n    float64
	num  bool
	b    int8 // 1 true, 2 false
	null bool
	o    *obj
	typ  string
	fn   *closure
	src  *node  // what was taken apart to get it
	pick *taint // the word of a stranger that found it in an object
}

type obj struct {
	list  []*val
	open  bool // the places in the list are not known any more
	dict  map[string]*val
	rest  *val // what lies at places that are not known
	buf   *val // of a StringBuilder and the like
	level int
	c     *class
}

type closure struct {
	n    *node
	f    *file
	e    *env
	c    *class
	this *val
}

type env struct {
	v    map[string]*val
	up   *env
	fork bool
}

var none = &val{}

func (e *env) get(k string) *val {
	for x := e; x != nil; x = x.up {
		if v, ok := x.v[k]; ok {
			return v
		}
	}
	return nil
}

func (e *env) set(k string, v *val, here bool) {
	x := e
	for ; !here && x != nil; x = x.up {
		if _, ok := x.v[k]; ok {
			break
		}
		if !x.fork { // a variable from further out
			for y := x.up; y != nil; y = y.up {
				if old, ok := y.v[k]; ok {
					y.v[k] = join(old, v)
					return
				}
			}
			break
		}
	}
	e.v[k] = v
}

func under(e *env) *env { return &env{v: map[string]*val{}, up: e, fork: true} }

// merge brings the branches together that go on.
func (e *env) merge(l ...*env) {
	seen := map[string]bool{}
	for _, b := range l {
		for k := range b.v {
			if seen[k] {
				continue
			}
			seen[k] = true
			var v *val
			for _, c := range l {
				if x := c.get(k); x != nil {
					v = join(v, x)
				}
			}
			e.v[k] = v
		}
	}
}

func text(s string) *val      { return &val{s: s, text: true, full: true} }
func number(n float64) *val   { return &val{n: n, num: true} }
func (v *val) constant() bool { return v.t == nil && (v.full || v.num || v.b != 0 || v.null) }

func boolean(b bool) *val {
	if b {
		return &val{b: 1}
	}
	return &val{b: 2}
}

// truth says whether a condition holds, when that is known.
func (v *val) truth() (is, known bool) {
	switch {
	case v.t != nil:
		return false, false
	case v.b != 0:
		return v.b == 1, true
	case v.num:
		return v.n != 0, true
	case v.null:
		return false, true
	case v.full:
		return v.s != "", true
	}
	return false, false
}

func (v *val) str() string {
	switch {
	case v.text:
		return v.s
	case v.num:
		return strconv.FormatFloat(v.n, 'f', -1, 64)
	case v.b == 1:
		return "true"
	case v.b == 2:
		return "false"
	case v.null:
		return "null"
	}
	return "\x00"
}

func clip(s string) string {
	if len(s) > 400 {
		return s[:399] + "\x00"
	}
	return s
}

// dirty finds what a stranger sent in a value or in what it holds.
func (v *val) dirty(k uint32) *val { return v.look(k, 0) }

// look stops after a while, because objects can hold each other.
func (v *val) look(k uint32, deep int) *val {
	left := 300
	return v.seek(k, deep, &left)
}

func (v *val) seek(k uint32, deep int, left *int) *val {
	if v == nil {
		return nil
	}
	if v.t != nil && v.safe&k == 0 {
		return v
	}
	if *left--; v.o == nil || deep > 4 || *left < 0 {
		return nil
	}
	if x := v.o.buf.seek(k, deep+1, left); x != nil {
		return x
	}
	if x := v.o.rest.seek(k, deep+1, left); x != nil {
		return x
	}
	for _, y := range v.o.list {
		if x := y.seek(k, deep+1, left); x != nil {
			return x
		}
	}
	if v.o.c == nil {
		for _, y := range v.o.dict {
			if x := y.seek(k, deep+1, left); x != nil {
				return x
			}
		}
	}
	return nil
}

func (v *val) guess(deep int) *taint {
	if v == nil {
		return nil
	}
	if v.rnd != nil || v.o == nil || deep > 3 {
		return v.rnd
	}
	for _, y := range v.o.list {
		if x := y.guess(deep + 1); x != nil {
			return x
		}
	}
	return v.o.buf.guess(deep + 1)
}

func pickTaint(a, b *taint) *taint {
	if a == nil || b != nil && a.weak && !b.weak {
		return b
	}
	return a
}

func join(a, b *val) *val { return joinAt(a, b, 0) }

func joinAt(a, b *val, deep int) *val {
	switch {
	case a == nil || a == b:
		return b
	case b == nil:
		return a
	}
	v := &val{t: pickTaint(a.t, b.t), rnd: pickTaint(a.rnd, b.rnd), typ: a.typ, fn: a.fn, o: a.o, pick: pickTaint(a.pick, b.pick)}
	switch {
	case a.t != nil && b.t != nil:
		v.safe = a.safe & b.safe
	case a.t != nil:
		v.safe = a.safe
	default:
		v.safe = b.safe
	}
	if b.typ != "" && b.typ != a.typ && len(a.typ) < 200 && !strings.Contains(a.typ, b.typ) {
		v.typ = strings.TrimSpace(a.typ + " " + b.typ)
	}
	if v.fn == nil {
		v.fn = b.fn
	}
	if v.o == nil || b.o != nil && a.o != b.o {
		v.o = blendAt(a.o, b.o, deep+1)
	}
	if a.t == nil && b.t == nil {
		if a.num && b.num && a.n == b.n {
			v.num, v.n = true, a.n
		}
		if a.b == b.b {
			v.b = a.b
		}
		v.null = a.null && b.null
	}
	x, y := a, b
	if x.t == nil && x.full && y.t != nil { // a fixed value or a stranger's: the stranger's counts
		x = y
	} else if y.t == nil && y.full && x.t != nil {
		y = x
	}
	if y.text && (!x.text || len(y.s) > len(x.s)) {
		x, y = y, x
	}
	if x.text {
		v.s, v.text = x.s, true
		if v.full = x.full && y.full && x.s == y.s; !v.full && x.full {
			v.s += "\x00"
		}
	}
	return v
}

func blend(a, b *obj) *obj { return blendAt(a, b, 0) }

func blendAt(a, b *obj, deep int) *obj {
	if a == nil {
		return b
	}
	if b == nil || a == b {
		return a
	}
	if deep > 3 {
		if x := (&val{o: b}).dirty(0); x == nil || (&val{o: a}).dirty(0) != nil {
			return a
		}
		return b
	}
	o := &obj{open: true, level: min(a.level, b.level), rest: joinAt(a.rest, b.rest, deep), buf: joinAt(a.buf, b.buf, deep), c: a.c}
	if len(a.list) == len(b.list) && !a.open && !b.open {
		o.open = false
		for i := range a.list {
			o.list = append(o.list, joinAt(a.list[i], b.list[i], deep))
		}
	} else {
		o.list = append(append(o.list, a.list...), b.list...)
		if len(o.list) > 40 {
			var r *val
			for _, x := range o.list {
				r = joinAt(r, x, deep)
			}
			o.list, o.rest = nil, joinAt(o.rest, r, deep)
		}
	}
	if a.dict != nil || b.dict != nil {
		o.dict = map[string]*val{}
		for k, x := range a.dict {
			o.dict[k] = joinAt(x, b.dict[k], deep)
		}
		for k, x := range b.dict {
			if o.dict[k] == nil {
				o.dict[k] = x
			}
		}
	}
	return o
}

// each brings all elements together.
func (o *obj) each() *val {
	v := o.rest
	for _, x := range o.list {
		v = join(v, x)
	}
	if o.c == nil {
		for _, x := range o.dict {
			v = join(v, x)
		}
	}
	if v == nil {
		return none
	}
	return v
}

// at reads the element with this key.
func (o *obj) at(k *val) *val {
	switch {
	case k.num && !o.open && k.t == nil:
		i := int(k.n)
		if i < 0 {
			i += len(o.list)
		}
		if i >= 0 && i < len(o.list) {
			return o.list[i]
		}
		if x := o.dict[k.str()]; x != nil {
			return x
		}
	case k.full:
		if x := o.dict[k.s]; x != nil {
			return join(x, o.rest)
		}
		if o.rest != nil {
			return o.rest
		}
		if o.c == nil && len(o.list) > 0 {
			return o.each()
		}
		return none
	}
	return o.each()
}

// put stores an element. In a branch that may not run, what was there stays possible.
func (o *obj) put(k, v *val, level int) {
	if v == nil {
		v = none
	}
	switch {
	case k.num && !o.open && int(k.n) >= 0 && int(k.n) < len(o.list):
		if level > o.level {
			v = join(o.list[int(k.n)], v)
		}
		o.list[int(k.n)] = v
	case k.full || k.num:
		if o.dict == nil {
			o.dict = map[string]*val{}
		}
		if old := o.dict[k.str()]; old != nil && level > o.level {
			v = join(old, v)
		}
		if len(o.dict) < 200 {
			o.dict[k.str()] = v
		}
	default:
		o.rest = join(o.rest, v)
	}
}

func (o *obj) add(v *val, level int) {
	if level > o.level {
		o.open = true
	}
	if len(o.list) < 60 {
		o.list = append(o.list, v)
	} else {
		o.open, o.rest = true, join(o.rest, v)
	}
}
