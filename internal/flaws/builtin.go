package flaws

import (
	"regexp"
	"strings"
)

var onlySet = regexp.MustCompile(`^/?\[\^[^\]./\\]*(\\[wd][^\]./\\]*)*\][+*]?/?[gimu]*$`)

// builtin knows what the common functions on texts, lists and maps do.
func (w *walker) builtin(n *node, name, on string, recv *val, args []*val, named map[string]*val, e *env) (*val, bool) {
	l := w.top().f.l
	arg := func(i int) *val {
		if i < len(args) {
			return args[i]
		}
		return none
	}

	// numbers that can be guessed
	low := strings.ToLower(on)
	if l == java && (name == "random" && strings.HasSuffix(low, "math") || strings.HasPrefix(name, "next") && strings.Contains(low, "random") && !strings.Contains(low, "secure")) ||
		l == js && name == "random" && on == "Math" ||
		l == py && contains(name, guessable[py]) && (lastName(low) == "random" || strings.Contains(low, "random.random")) && !strings.Contains(low, "system") ||
		l == php && contains(name, "rand mt_rand uniqid lcg_value") && recv == nil ||
		l == golang && strings.Contains(low, "math/rand") {
		v := &val{rnd: w.source(strings.TrimPrefix(short(on)+"."+name, ".")+"()", n), typ: "number"}
		if name == "nextBytes" && len(n.N) > 0 {
			w.assign(n.N[0], v, e, false)
		}
		return v, true
	}

	switch name {
	case "require":
		if l == js && arg(0).full {
			return &val{typ: arg(0).s}, true
		}
	case "ref", "shallowRef", "reactive", "signal": // Vue, Angular
		if l == js && recv == nil && len(args) == 1 {
			return arg(0), true
		}
	case "computed", "useMemo", "toComputed":
		if l == js && arg(0).fn != nil {
			return w.run(arg(0).fn, nil, nil, false), true
		}
	case "useState":
		if l == js {
			v := arg(0)
			if v.fn != nil {
				v = w.run(v.fn, nil, nil, false)
			}
			return &val{o: &obj{list: []*val{v, {typ: "setState()"}}, level: w.level}}, true
		}
	case "promisify", "bind", "useCallback", "memo", "asyncHandler", "catchAsync", "wrap":
		if len(args) > 0 && (arg(0).typ != "" || arg(0).fn != nil) {
			return arg(0), true
		}
		if name == "bind" && recv != nil {
			return recv, true
		}
	case "getProperty", "getString", "get":
		if recv != nil && arg(0).full && (name == "getProperty" || strings.Contains(low, "propert") || strings.Contains(low, "config")) && (recv.o == nil || len(recv.o.dict) == 0) && recv.t == nil {
			if s, ok := w.p.props[arg(0).s]; ok {
				return text(s), true
			}
			if len(args) > 1 {
				return arg(1), true
			}
		}
	case "format", "sprintf", "Sprintf", "formatted", "vsprintf":
		return w.formatted(recv, args, named, l), true
	case "join":
		if v := w.joined(recv, args, on, l); v != nil {
			return v, true
		}
	case "replace", "replaceAll", "sub", "preg_replace", "str_replace", "ReplaceAll", "ReplaceAllString":
		x, from, to := recv, arg(0), arg(1)
		if contains(name, "sub preg_replace str_replace") && len(args) > 2 || name == "ReplaceAll" && len(args) > 2 {
			from, to, x = arg(0), arg(1), arg(2)
			if name == "ReplaceAll" {
				x, from, to = arg(0), arg(1), arg(2)
			}
		} else if name == "sub" && recv != nil {
			from, to, x = recv, arg(0), arg(1)
		}
		if x == nil {
			break
		}
		if x.o != nil && x.o.buf != nil { // StringBuilder.replace
			return x, true
		}
		if x.full && from.full && to.full && from.typ == "" {
			return text(strings.ReplaceAll(x.s, from.s, to.s)), true
		}
		d := x.dirty(0)
		if d == nil {
			return &val{typ: x.typ, rnd: x.rnd}, true
		}
		v := &val{t: d.t, safe: d.safe, typ: x.typ, s: x.s, text: x.text}
		if from.full && to.full {
			switch {
			case onlySet.MatchString(from.s) && !strings.ContainsAny(to.s, `'"<>/;|&`):
				return none, true
			case from.s == "'" && !strings.HasPrefix(to.s, "'") || from.s == "'" && to.s == "''":
				v.safe |= kindBit["xpath"] | kindBit["ldap"]
				if to.s == "''" {
					v.safe |= kindBit["sql"]
				}
			case (from.s == "<" || from.s == "/</g") && !strings.Contains(to.s, "<"):
				v.safe |= kindBit["xss"]
			case strings.ContainsAny(from.s, "\n") && len(from.s) < 12 || strings.Contains(from.s, `\n`) || strings.Contains(from.s, `\r`):
				v.safe |= kindBit["log"] | kindBit["header"]
			}
		}
		return v, true
	case "assign", "extend":
		if l == js && len(args) > 1 {
			o := args[0]
			for _, a := range args[1:] {
				o = join(o, a)
			}
			return o, true
		}
	case "array_map":
		if len(args) == 2 && args[0].full && cleaners.find(l, args[0].s, "") != nil && cleaners.find(l, args[0].s, "").kind == "all" {
			return none, true
		}
		if v, ok := w.callback(name, recv, args); ok {
			return v, true
		}
	case "then", "map", "forEach", "filter", "find", "some", "every", "flatMap", "reduce", "each", "findFirst", "ifPresent", "tap", "catch":
		if v, ok := w.callback(name, recv, args); ok {
			return v, true
		}
	case "allOf", "asList", "of", "List", "listOf", "list", "Array":
		if recv == nil && len(args) == 1 && args[0].o != nil {
			return args[0], true
		}
		if contains(name, "asList of listOf") && l == java {
			return &val{o: &obj{list: args, level: w.level}}, true
		}
	case "str", "String", "toString", "ToString", "valueOf", "strval", "intern", "trim", "strip", "unicode", "asString":
		x := recv
		if x == nil || (name == "valueOf" || name == "toString") && len(args) == 1 {
			if len(args) == 0 {
				break
			}
			x = args[0]
		}
		if x.o != nil && x.o.buf != nil {
			b := *x.o.buf
			return &b, true
		}
		if x.t == nil && x.o != nil && x.o.c != nil {
			break
		}
		d := x.dirty(0)
		if d == nil {
			if x.full || x.num || x.text {
				return &val{s: x.str(), text: true, full: x.full || x.num, rnd: x.rnd}, true
			}
			return &val{rnd: x.guess(0), typ: x.typ}, true
		}
		return &val{t: d.t, safe: d.safe | safeText(l), s: x.s, text: x.text, typ: x.typ, rnd: x.rnd}, true
	case "Object", "dict":
		if l == py && len(args) == 0 {
			return &val{o: &obj{level: w.level, dict: named, rest: nil}}, true
		}
	}
	if recv == nil {
		return nil, false
	}

	// a text that is known
	if recv.full && recv.t == nil {
		s := recv.s
		switch name {
		case "charAt", "CharAt", "at":
			if i := int(arg(0).n); arg(0).num && i >= 0 && i < len(s) {
				return text(s[i : i+1]), true
			}
		case "length", "size", "__len__":
			return number(float64(len(s))), true
		case "toLowerCase", "lower":
			return text(strings.ToLower(s)), true
		case "toUpperCase", "upper":
			return text(strings.ToUpper(s)), true
		case "equals", "contains", "startsWith", "endsWith", "equalsIgnoreCase", "startswith", "endswith", "includes", "indexOf":
			if a := arg(0); a.full && a.t == nil {
				switch name {
				case "equals":
					return boolean(s == a.s), true
				case "equalsIgnoreCase":
					return boolean(strings.EqualFold(s, a.s)), true
				case "contains", "includes":
					return boolean(strings.Contains(s, a.s)), true
				case "startsWith", "startswith":
					return boolean(strings.HasPrefix(s, a.s)), true
				case "endsWith", "endswith":
					return boolean(strings.HasSuffix(s, a.s)), true
				}
				return number(float64(strings.Index(s, a.s))), true
			}
			return none, true
		}
	}

	o := recv.o
	if o == nil || o.c != nil {
		return nil, false
	}
	if o.buf != nil {
		switch name {
		case "append", "insert", "write", "Append":
			v := arg(0)
			if name == "insert" {
				v = arg(1)
			}
			x := plus(o.buf, v, true)
			if w.level > o.level {
				x = join(o.buf, x)
			}
			o.buf = x
			return recv, true
		case "toString", "substring", "ToString", "getvalue", "read":
			return o.buf, true
		case "length":
			return none, true
		case "setLength", "reverse", "delete", "deleteCharAt", "setCharAt":
			return recv, true
		}
		return nil, false
	}
	switch name {
	case "setFeature":
		if k := short(arg(0).typ) + arg(0).str(); strings.Contains(k, "external_ges") || strings.Contains(k, "external-general-entities") || strings.Contains(k, "external_pes") {
			o.put(text("external"), arg(1), w.level)
		}
		return none, true
	case "add", "append", "push", "addLast", "offer", "Add", "addElement", "array_push":
		if name == "add" && len(args) == 2 && arg(0).num {
			i := int(arg(0).n)
			if !o.open && i >= 0 && i <= len(o.list) && w.level <= o.level {
				o.list = append(o.list[:i:i], append([]*val{arg(1)}, o.list[i:]...)...)
			} else {
				o.add(arg(1), w.level)
			}
			return none, true
		}
		for _, a := range args {
			o.add(a, w.level)
		}
		return none, true
	case "unshift", "addFirst", "appendleft":
		if w.level <= o.level && !o.open {
			o.list = append([]*val{arg(0)}, o.list...)
		} else {
			o.add(arg(0), w.level)
		}
		return none, true
	case "addAll", "extend", "putAll", "update":
		if a := arg(0); a.o != nil {
			if a.o.dict != nil && len(a.o.list) == 0 {
				for k, v := range a.o.dict {
					o.put(text(k), v, w.level)
				}
			} else {
				for _, v := range a.o.list {
					o.add(v, w.level)
				}
			}
			o.rest = join(o.rest, a.o.rest)
		} else if a.t != nil {
			o.rest = join(o.rest, a)
		}
		for k, v := range named {
			o.put(text(k), v, w.level)
		}
		return none, true
	case "put", "set", "setProperty", "setdefault", "setAttribute", "Set", "putIfAbsent", "__setitem__":
		if len(args) == 3 && args[0].full && args[1].full { // of a section
			o.put(text(args[0].s+"."+args[1].s), args[2], w.level)
			return none, true
		}
		if len(args) >= 2 {
			o.put(arg(0), arg(1), w.level)
			return none, true
		}
	case "get", "getOrDefault", "getProperty", "elementAt", "getAttribute", "Get", "__getitem__", "at", "getString":
		if len(args) == 0 {
			break
		}
		if len(args) >= 2 && args[0].full && args[1].full && o.dict[args[0].s+"."+args[1].s] != nil {
			return o.dict[args[0].s+"."+args[1].s], true
		}
		v := o.at(arg(0))
		if v == none && recv.t != nil {
			return &val{t: recv.t, safe: recv.safe, typ: recv.typ}, true
		}
		if v == none && len(args) > 1 {
			return arg(1), true
		}
		return v, true
	case "remove", "pop", "removeAt", "shift", "poll", "removeFirst", "removeLast", "popleft", "delete", "RemoveAt":
		rest := func() *val {
			if v := o.each(); v.t != nil || recv.t == nil {
				return v
			}
			return &val{t: recv.t, safe: recv.safe, typ: recv.typ}
		}
		i := len(o.list) - 1
		if contains(name, "shift poll removeFirst popleft") || name == "remove" && len(args) == 0 {
			i = 0
		}
		if arg(0).num {
			i = int(arg(0).n)
			if i < 0 {
				i += len(o.list)
			}
		} else if len(args) > 0 {
			if arg(0).full && o.dict[arg(0).s] != nil {
				v := o.dict[arg(0).s]
				if w.level <= o.level {
					delete(o.dict, arg(0).s)
				}
				return v, true
			}
			if l == py && name == "remove" && w.level <= o.level {
				for k, x := range o.list {
					if arg(0).full && x.full && x.s == arg(0).s {
						o.list = append(o.list[:k:k], o.list[k+1:]...)
						return none, true
					}
				}
			}
			return rest(), true
		}
		if o.open || i < 0 || i >= len(o.list) {
			return rest(), true
		}
		v := o.list[i]
		if w.level <= o.level {
			o.list = append(o.list[:i:i], o.list[i+1:]...)
		} else {
			o.open = true
		}
		return v, true
	case "clear":
		if w.level <= o.level {
			o.list, o.dict, o.rest = nil, nil, nil
		}
		return none, true
	case "values", "keys", "entries", "entrySet", "keySet", "items", "iterator", "listIterator", "stream", "slice", "concat", "copy", "toArray", "elements", "subList", "reverse", "sort", "sorted", "collect", "toList", "flat", "clone", "ToList", "ToArray", "Clone":
		if name == "concat" {
			c := blend(o, orNone(arg(0)).o)
			return &val{t: pickTaint(recv.t, arg(0).t), o: c, typ: recv.typ}, true
		}
		return recv, true
	case "next", "nextElement", "peek", "first", "last", "getFirst", "getLast", "getValue", "getKey", "First", "Last", "FirstOrDefault":
		if len(args) == 0 && len(o.dict) == 0 {
			return o.each(), true
		}
	case "size", "length", "isEmpty", "count", "Count":
		return none, true
	case "contains", "includes", "containsKey", "indexOf", "has", "hasOwnProperty":
		return none, true
	case "add_section", "write", "flush", "close":
		return none, true
	}
	if len(name) > 3 && strings.HasPrefix(name, "set") && upper(name[3:]) && len(args) == 1 { // a bean
		o.put(text(strings.ToLower(name[3:4])+name[4:]), arg(0), w.level)
		if arg(0).t != nil && recv.t == nil && !contains(name, "setMaxAge setPath setDomain setTimeout") {
			o.rest = join(o.rest, arg(0))
		}
		return recv, true
	}
	if len(name) > 3 && strings.HasPrefix(name, "get") && upper(name[3:]) && len(args) == 0 {
		if v := o.dict[strings.ToLower(name[3:4])+name[4:]]; v != nil {
			return v, true
		}
	}
	return nil, false
}

// safeText is what plain text cannot do, while an object could.
func safeText(l lang) uint32 {
	if l == js || l == py {
		return kindBit["nosql"] | kindBit["proto"] | kindBit["mass"]
	}
	return 0
}

func (w *walker) formatted(recv *val, args []*val, named map[string]*val, l lang) *val {
	f := recv
	if f == nil || !f.text {
		if len(args) > 0 && args[0].text {
			f, args = args[0], args[1:]
		} else if len(args) > 1 && args[1].text { // with a Locale
			f, args = args[1], args[2:]
		}
	}
	v := &val{text: true, s: "\x00"}
	if f != nil {
		v.t, v.safe, v.s = f.t, f.safe, fill(f.s)
		if l == py {
			v.s = regexp.MustCompile(`\{[^{}]*\}`).ReplaceAllString(v.s, "\x00")
		}
	}
	for _, a := range args {
		v = &val{t: v.t, safe: v.safe, s: v.s, text: true, rnd: pickTaint(v.rnd, a.guess(0))}
		if x := a.dirty(0); x != nil {
			if v.t == nil {
				v.t, v.safe = x.t, x.safe
			} else {
				v.t, v.safe = pickTaint(v.t, x.t), v.safe&x.safe
			}
		}
	}
	for _, a := range named {
		if x := a.dirty(0); x != nil {
			if v.t == nil {
				v.t, v.safe = x.t, x.safe
			} else {
				v.t, v.safe = pickTaint(v.t, x.t), v.safe&x.safe
			}
		}
	}
	return v
}

func (w *walker) joined(recv *val, args []*val, on string, l lang) *val {
	if fits(on, []string{"path", "filepath", "posixpath", "os.path"}) || l == php && recv == nil && len(args) == 0 {
		v := text("")
		for i, a := range args {
			if i > 0 {
				v = plus(v, text("/"), true)
			}
			v = plus(v, a, true)
		}
		return v
	}
	var o, sep *val
	switch {
	case l == py || l == php && len(args) > 1:
		if len(args) == 0 {
			return nil
		}
		o, sep = args[len(args)-1], orNone(recv)
	case l == golang || l == java && len(args) > 1:
		if len(args) < 2 {
			return nil
		}
		o, sep = args[0], args[1]
		if l == java {
			o, sep = &val{o: &obj{list: args[1:]}}, args[0]
			if len(args) == 2 {
				o = args[1]
			}
		}
	case recv != nil:
		o, sep = recv, text(",")
		if len(args) > 0 {
			sep = args[0]
		}
	}
	if o == nil || o.o == nil {
		return nil
	}
	v := text("")
	l2 := o.o.list
	if o.o.open || o.o.rest != nil || len(l2) == 0 {
		l2 = []*val{o.o.each()}
		v = &val{text: true, s: "\x00"}
	}
	for i, x := range l2 {
		if i > 0 {
			v = plus(v, sep, true)
		}
		v = plus(v, x, true)
	}
	return v
}

// callback runs a function that is handed over for each element.
func (w *walker) callback(name string, recv *val, args []*val) (*val, bool) {
	var fn *closure
	src := recv
	for _, a := range args {
		if a.fn != nil {
			fn = a.fn
		} else if name == "array_map" || src == nil {
			src = a
		}
	}
	if fn == nil || src == nil {
		return nil, false
	}
	x := src
	if src.o != nil && name != "then" && name != "tap" {
		x = src.o.each()
		if x.t == nil && src.t != nil {
			x = &val{t: src.t, safe: src.safe, typ: src.typ}
		}
	}
	w.level++
	in := []*val{x}
	if name == "reduce" {
		in = []*val{x, x}
		if len(args) > 1 {
			in[0] = join(args[1], x)
		}
	}
	r := w.run(fn, in, nil, false)
	w.level--
	switch name {
	case "map", "flatMap", "array_map":
		return &val{o: &obj{rest: r, open: true, level: w.level}}, true
	case "filter", "forEach", "each", "tap":
		return src, true
	case "find", "findFirst":
		return x, true
	case "some", "every", "ifPresent":
		return none, true
	case "catch":
		return join(src, r), true
	}
	return r, true
}
