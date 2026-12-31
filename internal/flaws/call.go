package flaws

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

func (w *walker) call(n *node, e *env) *val {
	f := w.top()
	l := f.f.l
	var recv, fv *val
	name, on := "", ""
	switch n.A.K {
	case kName:
		name, fv = n.A.S, w.name(n.A, e)
		if s := short(fv.typ); fv.fn == nil && strings.Contains(s, ".") { // imported, or kept under another name
			i := strings.LastIndexByte(s, '.')
			on, name = s[:i], s[i+1:]
			if name == "default" || name == "" {
				on, name = "", s[:i]
			}
		} else if fv.fn == nil && fv.typ != "" && !strings.ContainsAny(fv.typ, " ()[]/") {
			name = fv.typ
		}
	case kMember:
		recv, name = w.eval(n.A.A, e), n.A.S
		on = strings.TrimSpace(dotted(n.A.A) + " " + recv.typ)
		if n.A.A.K == kStr {
			on = "''"
		}
		if x := e.get(dotted(n.A)); x != nil && x.fn != nil {
			fv = x
		}
	default:
		fv = w.eval(n.A, e)
	}
	if recv != nil && on == "" {
		on = "?"
	}
	if n.A.K == kName && cleaners.find(l, n.A.S, "") != nil && len(w.p.funcs[n.A.S]) == 0 {
		name = n.A.S
	}
	args, named := w.args(n.N, e)
	arg := func(i int) *val {
		if i < len(args) {
			return args[i]
		}
		return none
	}
	if n.S == "`" && len(n.N) == 1 && !contains(name, "raw unsafe html css styled") { // sql`...${x}` hands the values over apart
		return &val{typ: short(on) + "." + name + "()"}
	}
	if l == golang && strings.Contains(on, ".") || l == golang && on != "" {
		if i := strings.LastIndexByte(on, '/'); i >= 0 && !strings.Contains(on, " ") {
			on = on[i+1:] + " " + on
		}
	}

	// what a stranger sent
	if (recv == nil || recv.t == nil) && (fv == nil || fv.fn == nil) {
		if r := sources.way(l, name, on, "call"); r != nil {
			t := &taint{f: f.f, line: n.L, what: strings.TrimPrefix(short(on)+"."+name, ".") + "()", body: contains(name, "json get_json parseBody bodyToMono GetRawData Body")}
			if len(args) > 0 && arg(0).full && arg(0).s != "" && len(arg(0).s) < 40 {
				t.what = strings.TrimSuffix(t.what, ")") + arg(0).s + ")"
			}
			return &val{t: t, typ: strings.TrimPrefix(short(on)+"."+name+"()", ".")}
		}
	}
	if x := w.asked(n, name, on, recv, args); x != nil {
		return x
	}
	if l == golang && name == "Fprintf" && len(args) > 2 {
		args = []*val{args[0], w.formatted(nil, args[1:], nil, l)}
	}
	if l == js && name == "addEventListener" && arg(0).s == "message" && arg(1).fn != nil && (recv == nil || contains(dotted(n.A.A), "window self globalThis")) && !strings.Contains(f.f.src, ".origin") {
		w.level++
		w.run(arg(1).fn, []*val{{o: &obj{level: w.level, dict: map[string]*val{"data": {t: w.source("a message from another window", n)}}}}}, nil, false)
		w.level--
		return none
	}
	if l == js && n.A.K == kName && fv.typ == "setState()" && len(n.A.S) > 3 && len(args) == 1 {
		k := strings.ToLower(n.A.S[3:4]) + n.A.S[4:]
		e.set(k, join(e.get(k), args[0]), false)
		return none
	}
	w.special(n, name, on, recv, args, named)
	hit := w.reach(n, name, on, recv, args, named)

	// Go hands the place of the result over: Decode(&x)
	if contains(name, "Decode Unmarshal Bind BindJSON ShouldBind ShouldBindJSON ShouldBindQuery BodyParser QueryParser Scan parse_str") && len(n.N) > 0 && (l == golang || l == php) {
		var t *taint
		for _, a := range append(args, recv) {
			if x := a.dirty(0); x != nil {
				t = x.t
			}
		}
		if t == nil && contains(name, "Bind BindJSON ShouldBind ShouldBindJSON ShouldBindQuery BodyParser QueryParser") {
			t = &taint{f: f.f, line: n.L, what: short(on) + "." + name + "()", body: true}
		}
		if t != nil {
			w.assign(n.N[len(n.N)-1], &val{t: t, typ: arg(len(args) - 1).typ}, e, false)
		}
		return none
	}

	if r := cleaners.find(l, name, on); r != nil && !(recv != nil && recv.o != nil && recv.o.c != nil) {
		v := w.blur(args, named)
		if recv != nil && recv.t != nil && (v.t == nil || r.args == "this") {
			v = recv
		}
		if v.t == nil {
			return &val{typ: short(on) + "." + name + "()"}
		}
		if r.kind == "all" {
			return none
		}
		c := &val{t: v.t, safe: v.safe}
		if orig := firstDirty(args); orig != nil {
			c.t = orig.t
		}
		for _, k := range strings.Split(r.kind, ",") {
			c.safe |= kindBit[k]
		}
		return c
	}

	// functions of the project
	if fv != nil && fv.fn != nil {
		return w.run(fv.fn, args, named, false)
	}
	if fv != nil && fv.o != nil && fv.o.c != nil && l == py {
		return w.instance(fv.o.c, args, named, true)
	}
	if v, ok := w.builtin(n, name, on, recv, args, named, e); ok {
		return v
	}
	if c := w.targets(name, recv, on); len(c) > 0 {
		var v *val
		for _, x := range c {
			v = join(v, w.run(x, args, named, false))
		}
		return v
	}
	if l == py && upper(name) {
		if c := w.classOf(name); c != nil && c.f.l == py {
			return w.instance(c, args, named, true)
		}
	}

	typ := strings.TrimPrefix(short(on)+"."+name+"()", ".")
	if len(typ) > 120 {
		typ = typ[len(typ)-120:]
	}
	if f.f != w.now { // what is handed over here will be called
		for _, a := range args {
			if a.fn != nil && a.fn.f == f.f && w.runs[a.fn.n] < 3 {
				w.level++
				w.run(a.fn, nil, nil, false)
				w.level--
			}
		}
	}
	if clear[name] || hit && (recv == nil || recv.t == nil) {
		return &val{t: w.held(n, name, on), safe: all &^ kindBit["xss"], typ: typ, o: w.options(name, named)}
	}
	v := w.blur(args, named)
	if recv != nil {
		if x := recv.dirty(0); x != nil {
			t := x.t
			if !keep[name] && recv.t == nil {
				y := *t
				y.weak = true
				t = &y
			}
			v = join(&val{t: t, safe: x.safe}, v)
		}
	}
	if keep[name] {
		if o := firstDirty(args); o != nil && v.t != nil && (recv == nil || recv.t == nil) {
			v = &val{t: o.t, safe: v.safe}
		}
	}
	r := &val{t: v.t, safe: v.safe, typ: typ}
	if t := w.held(n, name, on); t != nil && v.t == nil {
		r.t, r.safe = t, all&^kindBit["xss"]
	}
	if contains(name, "urlparse urlsplit parse") && len(n.N) > 0 {
		r.src = n.N[0]
	}
	r.o = w.options(name, named)
	for _, a := range append(args, recv) {
		if g := a.guess(0); g != nil {
			r.rnd = g
		}
	}
	return r
}

// held knows what the database keeps and what another server answers. Somebody else may have written it,
// so it does harm only where it becomes a page.
func (w *walker) held(n *node, name, on string) *taint {
	what := ""
	switch f := w.top(); {
	case f.f.l == py && contains(name, "get first all one one_or_none first_or_404 get_or_404 fetchone fetchall fetchmany scalar scalars") && fits(on, []string{"query", "objects", "session", "cursor", "cur"}),
		f.f.l == php && contains(name, "fetch fetchAll fetchObject fetch_assoc fetch_array fetch_object fetch_all fetch_row mysqli_fetch_assoc mysqli_fetch_array mysqli_fetch_object mysqli_fetch_row mysqli_fetch_all pg_fetch_assoc get_row get_results"):
		what = "what the database holds"
	case f.f.l != js:
	case contains(name, "get all query findOne findFirst findMany findUnique findById findAll") && fits(on, sqlish):
		what = "what the database holds"
	case name == "fetch" && on == "", contains(name, "get post request") && fits(on, []string{"axios", "httpclient", "http", "ky", "got"}):
		what = "an answer from the network"
	}
	if what == "" {
		return nil
	}
	return &taint{f: w.top().f, line: n.L, what: what, weak: true, held: true}
}

// asked knows what a stranger sent where the name of the call alone does not say it.
func (w *walker) asked(n *node, name, on string, recv *val, args []*val) *val {
	f := w.top()
	say := func(what string) *val {
		return &val{t: &taint{f: f.f, line: n.L, what: what, body: strings.HasSuffix(what, "Body()")}, typ: what}
	}
	switch {
	case recv != nil && recv.t != nil && name == "Query" && f.f.l == golang && strings.HasSuffix(recv.t.what, "URL"):
		t := *recv.t
		t.what += ".Query()"
		return &val{t: &t, safe: recv.safe, typ: short(on) + ".Query()"}
	case f.f.l != js && f.f.l != py:
	case f.f.l == js && recv == nil && len(n.N) > 0 && contains(dotted(n.N[0]), "event evt e") && contains(name, "getQuery readBody readRawBody readFormData getRouterParam getRouterParams getHeader getHeaders getRequestHeader getCookie parseCookies getRequestURL getValidatedQuery readValidatedBody"):
		return say(name + "()")
	case f.f.l == js && name == "get" && contains(lastName(on), "req request") && len(args) == 1 && args[0].full && !strings.ContainsAny(args[0].s, "/:"):
		return say("req.get(" + args[0].s + ")")
	case contains(name, "create generateContent parse invoke") && recv != nil && recv.t == nil && fits(on, []string{"completions", "openai", "anthropic", "generativemodel"}) && len(args) > 0 || contains(name, "create") && recv != nil && fits(on, []string{"client.messages", "client.responses"}):
		v := say("the answer of an AI") // it repeats what stood in a mail or on a page
		v.t.weak = true
		return v
	}
	return nil
}

// options keeps what an object of somebody else's class was made with.
func (w *walker) options(name string, named map[string]*val) *obj {
	if w.top().f.l != py || !upper(name) && !strings.HasPrefix(name, "make_") {
		return nil
	}
	o := &obj{level: w.level, dict: map[string]*val{}}
	for k, a := range named {
		o.dict[k] = a
	}
	if strings.HasSuffix(name, "StringIO") {
		o.buf = text("")
	}
	return o
}

func firstDirty(l []*val) *val {
	for _, a := range l {
		if x := a.dirty(0); x != nil {
			return x
		}
	}
	return nil
}

// targets finds the functions of the project that a call may mean.
func (w *walker) targets(name string, recv *val, on string) (l []*closure) {
	f := w.top()
	add := func(m *function, this *val) {
		if m != nil && m.n.B != nil && len(l) < 4 {
			l = append(l, &closure{n: m.n, f: m.f, c: m.c, this: this})
		}
	}
	if recv != nil && recv.o != nil && recv.o.c != nil {
		add(w.method(recv.o.c, name), recv)
		if len(l) > 0 {
			return
		}
	}
	if recv == nil && f.c != nil && f.f.l == java {
		add(w.method(f.c, name), f.this)
		if len(l) > 0 {
			return
		}
	}
	if recv != nil {
		for _, t := range strings.Fields(recv.typ + " " + on) {
			t = strings.TrimSuffix(t, "()")
			if i := strings.LastIndexByte(t, '.'); i >= 0 {
				t = t[i+1:]
			}
			if !upper(t) {
				continue
			}
			c := w.classOf(t)
			if c == nil || c.f.l != f.f.l {
				continue
			}
			if m := w.method(c, name); m != nil {
				add(m, w.known(c))
				return
			}
			for _, h := range w.p.heirs[t] {
				if m := w.method(h, name); m != nil {
					add(m, w.known(h))
				}
			}
			if len(l) > 0 {
				return
			}
		}
	}
	c := w.p.funcs[name]
	if len(c) == 0 {
		return
	}
	same := func(m *function) bool { return m.f.l == f.f.l }
	for _, m := range c {
		if recv == nil && m.f == f.f && m.c == nil {
			add(m, nil)
			return
		}
	}
	if on != "" { // the module or the package stands before it
		s := strings.Fields(on)
		p := strings.TrimLeft(s[len(s)-1], "./@~")
		if i := strings.LastIndexAny(p, "./"); i >= 0 {
			p = p[i+1:]
		}
		for _, m := range c {
			if same(m) && len(p) > 1 && m.c == nil && (strings.TrimSuffix(path.Base(m.f.path), path.Ext(m.f.path)) == p || path.Base(path.Dir(m.f.path)) == p) {
				add(m, nil)
			}
		}
		if len(l) > 0 {
			return
		}
	}
	if len(c) <= 3 && !keep[name] && !clear[name] && (recv == nil || len(name) > 5) {
		for _, m := range c {
			if len(c) > 1 && m.c == nil || !same(m) {
				continue
			}
			var this *val
			if m.c != nil {
				this = w.known(m.c)
			}
			add(m, this)
		}
	}
	return
}

// known is an object of a class of which only its fields are known.
func (w *walker) known(c *class) *val { return w.instance(c, nil, nil, false) }

func (w *walker) create(n *node, e *env) *val {
	args, named := w.args(n.N, e)
	name := n.S
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	if n.B != nil {
		w.classValue(n.B, e)
	}
	w.special(n, "new."+name, n.S, nil, args, named)
	hit := w.reach(n, "new."+name, n.S, nil, args, named)
	if c := w.classOf(name); c != nil && c.f.l == w.top().f.l {
		return w.instance(c, args, named, true)
	}
	if v := e.get(name); v != nil && v.o != nil && v.o.c != nil {
		return w.instance(v.o.c, args, named, true)
	}
	o := &obj{level: w.level, dict: map[string]*val{}}
	v := &val{typ: n.S, o: o}
	switch name {
	case "StringBuilder", "StringBuffer", "StringWriter":
		o.buf = text("")
		if len(args) > 0 {
			o.buf = args[0]
		}
		return v
	case "ArrayList", "LinkedList", "Vector", "HashSet", "Array", "Set", "ArrayDeque", "Stack", "List", "TreeSet", "LinkedHashSet":
		for _, a := range args {
			if a.o != nil {
				o.list, o.rest, o.open = append(o.list, a.o.list...), a.o.rest, a.o.open
			} else if a.t != nil {
				o.rest = a
			}
		}
		return v
	case "HashMap", "Hashtable", "Map", "TreeMap", "LinkedHashMap", "Properties", "Object", "ConcurrentHashMap", "Dictionary":
		for _, a := range args {
			if a.o != nil {
				o.rest = a.o.each()
			}
		}
		return v
	case "RegExp":
		if len(args) > 0 && args[0].full {
			return &val{s: args[0].s, text: true, full: true, typ: "RegExp"}
		}
	case "String":
		if len(args) > 0 {
			return args[0]
		}
		return text("")
	case "Promise":
		for _, a := range args {
			if a.fn != nil {
				w.run(a.fn, nil, nil, false)
			}
		}
		return &val{typ: n.S}
	case "Date", "Error", "ObjectId", "AbortController", "WebSocket":
		return &val{typ: n.S}
	}
	for k, a := range named {
		o.dict[k] = a
	}
	for _, a := range n.N {
		if a.K == kPair && a.S != "" {
			w.named(a.S, named[a.S], a)
		}
	}
	b := w.blur(args, nil)
	if x := firstDirty(args); x != nil && keep["new."+name] {
		b = x
	}
	if !hit || keep["new."+name] || strings.Contains(name, "Stream") || strings.Contains(name, "File") {
		v.t, v.safe = b.t, b.safe
	}
	for _, a := range args {
		if a.rnd != nil {
			v.rnd = a.rnd
		}
	}
	if contains(name, "URL URI") && len(n.N) > 0 {
		v.src = n.N[0]
	}
	return v
}

// reach reports when something a stranger sent arrives at a place that does harm.
func (w *walker) reach(n *node, name, on string, recv *val, args []*val, named map[string]*val) (hit bool) {
	f := w.top()
	arg := func(i int) *val {
		if i < len(args) {
			return args[i]
		}
		return nil
	}
	opt := func(k string) *val { // an option, wherever it stands
		if v := named[k]; v != nil {
			return v
		}
		for _, a := range args {
			if a.o != nil && a.o.dict[k] != nil {
				return a.o.dict[k]
			}
		}
		return none
	}
	for _, r := range sinks[f.f.l][name] {
		if !fits(on, r.on) {
			continue
		}
		if recv != nil && recv.t != nil && r.kind == "ssrf" || recv != nil && recv.o != nil && len(recv.o.dict) > 0 && r.kind == "ssrf" { // reads from what came in
			continue
		}
		if !contains(r.kind, "regex log trust proto mass header") {
			hit = true
		}
		bit := kindBit[r.kind]
		var in []*val
		switch r.args {
		case "*":
			in = append(in, args...)
		case "this":
			in = append(in, recv)
		case "kw":
			for _, v := range named {
				in = append(in, v)
			}
		default:
			i := int(r.args[0] - '0')
			if v := arg(i); v != nil {
				in = append(in, v)
			} else if i == 0 && len(args) == 0 {
				for k, v := range named {
					if contains(k, "sql query statement url command args cmd source filename path file template_string uri href location file_path path_or_file") {
						in = append(in, v)
					}
				}
			}
		}
		for _, v := range in {
			if name == "make_response" && v != nil && v.o != nil && len(v.o.list) > 0 { // with a status or headers
				v = v.o.list[0]
			}
			x := v.dirty(bit)
			if x == nil {
				continue
			}
			low := r.low
			direct := v.t != nil && !v.text // the whole value comes from the stranger
			switch r.need {
			case "sql":
				if v.text && !sqlRe.MatchString(v.s) {
					continue
				}
				if !v.text && (!fits(on, sqlish) || contains(name, "get Get all each run Select select find Find Where where") || f.f.l == golang && !contains(name, "Exec Query QueryRow QueryContext ExecContext QueryRowContext Raw")) {
					continue
				}
				if v.o != nil && v.t == nil { // an object with options
					continue
				}
			case "object":
				if v.o == nil && !(v.t != nil && x.t.body) || v.fn != nil || !x.t.body && !strings.Contains(x.t.what, "query") {
					continue
				}
				if f.f.l == py && !x.t.body {
					continue
				}
			case "html":
				if !v.text || !strings.Contains(v.s, "<") {
					continue
				}
			case "shell":
				is, known := opt("shell").truth()
				list := v.o != nil && len(v.o.list) > 0
				sh := list && contains(path.Base(v.o.list[0].str()), "sh bash zsh cmd cmd.exe powershell")
				if f.f.l == js && len(args) > 1 && args[0].full && contains(path.Base(args[0].s), "sh bash zsh cmd cmd.exe powershell") {
					sh = true
				}
				first := list && v.o.list[0].dirty(bit) != nil
				if !(known && is || sh || first || contains(name, "create_subprocess_shell") || f.f.l == js && !list && direct) {
					continue
				}
			case "sh":
				if !args[0].full || !contains(path.Base(args[0].s), "sh bash zsh cmd cmd.exe powershell") {
					continue
				}
			case "yaml":
				if ld := named["Loader"]; ld != nil && strings.Contains(ld.typ, "Safe") || len(args) > 1 && strings.Contains(args[1].typ, "Safe") || strings.Contains(on, "safe") {
					continue
				}
			case "xml":
				if !w.xmlOpen(on, args, named) {
					continue
				}
			case "noent":
				if is, _ := opt("noent").truth(); !is {
					continue
				}
			case "noroot":
				if opt("root") != none {
					continue
				}
			case "allowed":
				if is, known := opt("allowed_classes").truth(); known && !is {
					continue
				}
			case "location":
				if !strings.HasPrefix(strings.ToLower(v.s), "location:") {
					continue
				}
				c := *v
				c.s = strings.TrimSpace(v.s[9:])
				v = &c
			case "url":
				if v.text && !strings.HasPrefix(v.s, "\x00") && !strings.HasPrefix(v.s, "http") {
					continue
				}
			case "curl":
				if k := arg(1); k == nil || !strings.Contains(k.typ, "CURLOPT_URL") {
					continue
				}
			case "php":
				if !strings.Contains(f.f.src, "LIBXML_NOENT") && !strings.Contains(f.f.src, "libxml_disable_entity_loader(false)") {
					continue
				}
			case "text":
				if v.fn != nil {
					continue
				}
			}
			if fixed(r.kind, v) {
				continue
			}
			switch r.kind {
			case "redirect":
				if strings.Contains(strings.ToLower(x.t.what), "referer") || strings.Contains(strings.ToLower(x.t.what), "referrer") {
					low = true
				}
				if contains(lastName(x.t.what), "url URL originalUrl RequestURI path full_path Path nextUrl") { // stays on the same site
					continue
				}
			case "mass", "proto":
				if r.kind == "mass" && v.t == nil && v.o != nil && v.o.rest != nil && v.o.rest.t != nil { // {...body}
					v = v.o.rest
					x = v
				}
				if x != v || !v.t.body || v.text || !contains(lastName(v.typ), "body json query data get_json input all") {
					continue
				}
			case "xss":
				if f.f.l == js && contains(name, "send write end") && !(v.text && strings.Contains(v.s, "<")) {
					low = low || v.t == nil || x.t.body
					if v.t == nil {
						continue
					}
				}
				if x.t.held && f.f.l != php && !contains(name, "bypassSecurityTrustHtml html insertAdjacentHTML") && !(v.text && strings.Contains(v.s, "<")) {
					continue
				}
				if f.f.l == js && !v.text && contains(lastName(v.typ), "query body params headers cookies") { // becomes JSON
					continue
				}
				if f.f.l == golang && name == "Fprintf" && v.text && !strings.Contains(v.s, "<") && !strings.HasPrefix(v.s, "\x00") {
					low = true
				}
				if f.f.l == golang && contains(name, "Fprintf Fprint Fprintln WriteString") && r.args == "1" && (len(n.N) == 0 || !fits(dotted(n.N[0]), []string{"w", "rw", "writer", "resp", "response"})) {
					continue
				}
				if f.f.l == py && name == "write" && n.A.K == kMember && strings.Contains(dotted(n.A.A), "._") {
					continue
				}
				if f.f.l == java && contains(name, "append format write println print printf") && fits(on, []string{"system.out", "system.err", "logger", "sb", "stringbuilder"}) {
					continue
				}
			case "ssti":
				if f.f.l == py && contains(name, "Template") && fits(on, []string{"string"}) || f.f.l == js && contains(name, "render template compile") && !direct && !v.text {
					continue
				}
			case "code":
				if contains(name, "require import") && v.text && len(v.s) > 1 && v.s[0] != 0 {
					continue
				}
			case "log":
				if v.t == nil {
					continue
				}
			}
			w.report(r.kind, n.L, x.t, low)
			break
		}
	}
	return hit
}

var sqlish = strings.Fields("db database conn connection cursor cur stmt statement session engine pool client knex sequelize mysql pg postgres sqlite sql pdo jdbctemplate jdbc entitymanager em prisma query tx transaction mysqli wpdb orm gorm dapper context")

func lastName(s string) string {
	s = strings.TrimSuffix(short(s), "()")
	return s[strings.LastIndexByte(s, '.')+1:]
}

// fixed says whether the part a stranger may choose cannot do this kind of harm.
func fixed(kind string, v *val) bool {
	if !v.text {
		return false
	}
	pre, _, _ := strings.Cut(v.s, "\x00")
	switch kind {
	case "ssrf", "redirect":
		if i := strings.Index(pre, "://"); i > 0 {
			return strings.ContainsAny(pre[i+3:], "/?#")
		}
		return pre != "" && strings.ContainsAny(pre[:1], "/?#") || kind == "redirect" && strings.ContainsAny(pre, "?#/")
	case "code", "ssti":
		return false
	case "path":
		return strings.HasPrefix(pre, "data:")
	}
	return false
}

func (w *walker) xmlOpen(on string, args []*val, named map[string]*val) bool {
	l := append([]*val{}, args...)
	for _, v := range named {
		l = append(l, v)
	}
	for _, v := range l {
		if v.o != nil {
			if x := v.o.dict["resolve_entities"]; x != nil {
				is, known := x.truth()
				return !known || is
			}
			if x := v.o.dict["external"]; x != nil {
				is, _ := x.truth()
				return is
			}
		}
	}
	return false
}

func (w *walker) report(kind string, line int, t *taint, low bool) {
	f := w.top().f
	level := "sure"
	if low || t != nil && t.weak {
		level = "look"
		if low && t != nil && t.weak {
			level = "note"
		}
	}
	if t == nil && w.level > 0 && kind == "tls" && level == "sure" { // somebody chose it
		level = "look"
	}
	if contains(kind, "log header regex trust") || low && kind == "hash" || f.aside {
		level = "note"
	}
	x := &Flaw{Kind: kind, Path: f.path, Line: line, Level: level}
	if t != nil {
		x.From = &Place{t.f.path, t.line, t.what}
	}
	id := kind + "\x00" + f.path + "\x00" + itoa(line)
	if old := w.out[id]; old == nil || rank[level] < rank[old.Level] {
		w.out[id] = x
	}
}

var rank = map[string]int{"sure": 0, "look": 1, "note": 2}

// named looks at a value that gets a name, because the name often says what it is for.
func (w *walker) named(name string, v *val, n *node) {
	if v == nil {
		return
	}
	if r := v.guess(0); r != nil && secretRe.MatchString(name) {
		w.report("random", n.L, r, r.weak || strings.HasSuffix(strings.ToLower(name), "key"))
	}
	is, known := v.truth()
	if !known {
		return
	}
	f := w.top().f
	switch strings.Trim(name, "$") {
	case "rejectUnauthorized", "strictSSL", "NODE_TLS_REJECT_UNAUTHORIZED":
		if !is || v.str() == "0" {
			w.report("tls", n.L, nil, false)
		}
	case "InsecureSkipVerify", "insecureSkipVerify", "allowInsecure":
		if is {
			w.report("tls", n.L, nil, false)
		}
	case "WTF_CSRF_ENABLED", "csrf_protection", "CSRF_ENABLED":
		if !is {
			w.report("csrf", n.L, nil, false)
		}
	case "DEBUG":
		if is && (strings.Contains(path.Base(f.path), "settings") || strings.Contains(path.Base(f.path), "config")) && f.l == py && !strings.Contains(f.path, "dev") && !strings.Contains(f.path, "local") {
			w.report("debug", n.L, nil, true)
		}
	case "SESSION_COOKIE_SECURE", "CSRF_COOKIE_SECURE", "SESSION_COOKIE_HTTPONLY":
		if !is {
			w.report("cookie", n.L, nil, false)
		}
	}
}

// store looks at a value that goes into a field.
func (w *walker) store(o *val, a *node, v *val) {
	on := strings.TrimSpace(dotted(a.A) + " " + o.typ)
	switch a.S {
	case "innerHTML", "outerHTML":
		if x := v.dirty(kindBit["xss"]); x != nil {
			w.report("xss", a.L, x.t, false)
		}
	case "href", "location":
		if a.S == "location" || fits(on, []string{"location"}) {
			if x := v.dirty(kindBit["redirect"]); x != nil && !fixed("redirect", v) {
				w.report("redirect", a.L, x.t, false)
			}
		}
	case "debug":
		if is, known := v.truth(); known && is && fits(on, []string{"app"}) {
			w.report("debug", a.L, nil, false)
		}
	case "verify":
		if is, known := v.truth(); known && !is && fits(on, []string{"session", "requests", "client"}) {
			w.report("tls", a.L, nil, false)
		}
	case "verify_mode":
		if strings.Contains(v.typ, "CERT_NONE") {
			w.report("tls", a.L, nil, false)
		}
	case "check_hostname":
		if is, known := v.truth(); known && !is {
			w.report("tls", a.L, nil, false)
		}
	case "Arguments", "FileName", "CommandText":
		k := "cmd"
		if a.S == "CommandText" {
			k = "sql"
		}
		if x := v.dirty(kindBit[k]); x != nil && w.top().f.l == java {
			w.report(k, a.L, x.t, false)
		}
	}
}

func (w *walker) keyed(o *val, a *node, k, v *val) {
	on := strings.TrimSpace(dotted(a.A) + " " + o.typ)
	if fits(on, []string{"session", "$_session"}) {
		for _, y := range []*val{k, v} {
			if x := y.dirty(kindBit["trust"]); x != nil {
				w.report("trust", a.L, x.t, true)
			}
		}
	}
	if k.full {
		w.named(k.s, v, a)
		if strings.EqualFold(k.s, "Access-Control-Allow-Origin") && v.t != nil {
			w.report("cors", a.L, v.t, false)
		}
	}
}

func (w *walker) attribute(x *node, v *val) {
	switch x.S {
	case "dangerouslySetInnerHTML":
		if v.o != nil {
			if y := v.o.dict["__html"].dirty(kindBit["xss"]); y != nil {
				w.report("xss", x.L, y.t, false)
			}
		}
	case "href", "src":
		if v.t != nil && !v.text && v.safe&kindBit["xss"] == 0 && (strings.Contains(v.t.what, "location") || strings.Contains(v.t.what, "searchParams")) {
			w.report("xss", x.L, v.t, true)
		}
	}
}

// returned looks at what goes back to a visitor.
func (w *walker) returned(v *val, n *node) {
	f := w.top()
	if r := v.guess(0); r != nil && secretRe.MatchString(f.n.S) {
		w.report("random", n.L, r, r.weak)
	}
	if !f.entry {
		return
	}
	x := v.dirty(kindBit["xss"])
	if x == nil || x.t.held && !(v.text && strings.Contains(v.s, "<")) {
		return
	}
	switch f.f.l {
	case py:
		if v.o != nil && v.t == nil && !(len(v.o.list) > 0 && v.o.list[0].dirty(kindBit["xss"]) != nil) {
			return // becomes JSON
		}
		if f.f.web && slices.ContainsFunc(f.notes, func(d *node) bool {
			return d.K == kCall && routeRe.MatchString(dotted(d.A)) && !strings.HasSuffix(dotted(d.A), "websocket")
		}) {
			if v.o != nil && len(v.o.list) > 1 && !v.o.list[0].text { // with a status
				w.report("xss", n.L, x.t, true)
				return
			}
			w.report("xss", n.L, x.t, !v.text && x.t.body)
		}
	case js: // NestJS sends a text as a page
		if len(f.notes) == 0 || !slices.ContainsFunc(f.notes, func(d *node) bool { return d.K == kCall && contains(dotted(d.A), "Get Post Put Patch Delete All") }) {
			return
		}
		if v.o != nil {
			if u := v.o.dict["url"]; u != nil && slices.ContainsFunc(f.notes, func(d *node) bool { return d.K == kCall && dotted(d.A) == "Redirect" }) {
				if y := u.dirty(kindBit["redirect"]); y != nil && !fixed("redirect", u) {
					w.report("redirect", n.L, y.t, false)
				}
			}
			return
		}
		if (v.text || strings.Contains(f.n.T, "string")) && !v.t.body {
			w.report("xss", n.L, x.t, !v.text)
		}
	case java:
		if f.c == nil || f.n.T != "String" && !strings.HasPrefix(f.n.T, "ResponseEntity") {
			return
		}
		has := func(l []*node, s string) bool {
			return slices.ContainsFunc(l, func(d *node) bool { return d.S == s || d.K == kCall && dotted(d.A) == s })
		}
		if has(f.c.n.D, "RestController") || has(f.notes, "ResponseBody") {
			w.report("xss", n.L, x.t, !(v.text && strings.Contains(v.s, "<")))
		} else if s, _, ok := strings.Cut(v.s, "\x00"); v.text && ok && strings.HasPrefix(s, "redirect:") && !fixed("redirect", &val{text: true, s: v.s[9:]}) {
			w.report("redirect", n.L, x.t, false)
		}
	}
}

var (
	oldHash   = regexp.MustCompile(`(?i)^(md2|md4|md5|sha-?1|sha)$`)
	oldCipher = regexp.MustCompile(`(?i)^(des|desede|3des|rc2|rc4|arcfour|blowfish|bf)([/-]|$)|^aes(-\d+)?(/|-)ecb|^aes$|^(tripledes)`)
	sessionRe = regexp.MustCompile(`(?i)(sess|token|auth|jwt|\bsid\b|remember|login)`)
	guessable = map[lang]string{
		py: "random randint choice choices randrange getrandbits uniform sample shuffle betavariate normalvariate triangular gauss randbytes expovariate lognormvariate paretovariate vonmisesvariate weibullvariate gammavariate",
	}
)

// special knows the calls that are a hole by themselves.
func (w *walker) special(n *node, name, on string, recv *val, args []*val, named map[string]*val) {
	f := w.top()
	l := f.f.l
	arg := func(i int) *val {
		if i < len(args) {
			return args[i]
		}
		return none
	}
	low := strings.ToLower(on)
	secretly := func() bool { // whether it is about a password
		for _, x := range n.N {
			if secretRe.MatchString(dotted(x)) && !strings.HasSuffix(strings.ToLower(dotted(x)), "key") {
				return true
			}
		}
		return strings.Contains(strings.ToLower(f.n.S), "passw")
	}
	off := func(v *val) bool { is, known := orNone(v).truth(); return known && !is }
	is := func(v *val) bool { is, known := orNone(v).truth(); return known && is }
	get := func(v *val, k string) *val {
		if v.o != nil && v.o.dict[k] != nil {
			return v.o.dict[k]
		}
		return none
	}
	switch l {
	case java:
		switch {
		case name == "getInstance" && strings.Contains(low, "messagedigest") && oldHash.MatchString(arg(0).str()):
			w.report("hash", n.L, nil, true)
		case contains(name, "md5Hex sha1Hex md5 sha1 getMd5Digest getSha1Digest") && strings.Contains(low, "digestutils"), name == "Create" && contains(short(low), "md5 sha1"):
			w.report("hash", n.L, nil, !secretly())
		case name == "getInstance" && strings.Contains(low, "cipher") && oldCipher.MatchString(arg(0).str()), name == "Create" && contains(short(low), "des tripledes rc2"):
			w.report("crypto", n.L, nil, false)
		case contains(name, "addCookie Append") && len(args) > 0:
			c := arg(0)
			if name == "Append" {
				c = arg(2)
			}
			if c.o != nil && strings.Contains(c.typ, "Cookie") {
				s := get(c, "secure")
				if off(s) {
					w.report("cookie", n.L, nil, false)
				} else if s == none {
					w.report("cookie", n.L, nil, true)
				}
			}
		case name == "disable" && strings.HasSuffix(low, "csrf()"):
			w.report("csrf", n.L, nil, false)
		case name == "csrf" && len(n.N) == 1 && n.N[0].K == kMember && n.N[0].S == "disable":
			w.report("csrf", n.L, nil, false)
		}
	case js:
		switch {
		case name == "createHash" && oldHash.MatchString(arg(0).str()):
			w.report("hash", n.L, nil, !secretly())
		case contains(name, "createCipheriv createDecipheriv") && oldCipher.MatchString(arg(0).str()), name == "createCipher":
			w.report("crypto", n.L, nil, false)
		case name == "cookie" && fits(on, []string{"res", "response", "reply"}):
			o := arg(2)
			if off(get(o, "secure")) || off(get(o, "httpOnly")) || sessionRe.MatchString(arg(0).str()) && (o == none || o.o != nil && o.o.rest == nil && (o.o.dict["httpOnly"] == nil || o.o.dict["secure"] == nil)) {
				w.report("cookie", n.L, nil, !sessionRe.MatchString(arg(0).str()))
			}
		case contains(name, "session cookieSession expressSession") && len(args) == 1 && arg(0).o != nil && recv == nil:
			if c := get(arg(0), "cookie"); off(get(c, "secure")) || off(get(c, "httpOnly")) {
				w.report("cookie", n.L, nil, true)
			}
		case name == "values" && strings.Contains(low, "insert") || name == "set" && strings.Contains(low, "update("), contains(name, "create createMany update updateMany upsert") && get(arg(0), "data") != none:
			v := arg(0)
			if x := get(v, "data"); x != none {
				v = x
			}
			if v.t == nil && v.o != nil && v.o.rest != nil {
				v = v.o.rest
			}
			if v.t != nil && v.t.body && !v.text && v.safe&kindBit["mass"] == 0 && contains(lastName(v.typ), "body json query data") {
				w.report("mass", n.L, v.t, true)
			}
		case name == "cors" && len(args) == 1:
			o := arg(0)
			if g := get(o, "origin"); is(get(o, "credentials")) && (is(g) || g.str() == "*") && !(g.full && g.s != "*") {
				w.report("cors", n.L, nil, false)
			}
		case name == "test" && recv != nil && recv.full && slow(recv.s) && arg(0).dirty(kindBit["redos"]) != nil:
			w.report("redos", n.L, arg(0).dirty(kindBit["redos"]).t, true)
		case contains(name, "match matchAll replace replaceAll search split") && recv != nil && arg(0).full && strings.Contains(arg(0).typ, "RegExp") && slow(arg(0).s) && recv.dirty(kindBit["redos"]) != nil:
			w.report("redos", n.L, recv.dirty(kindBit["redos"]).t, true)
		case contains(name, "setHeader header set append") && strings.EqualFold(arg(0).str(), "Access-Control-Allow-Origin") && arg(1).t != nil:
			w.report("cors", n.L, arg(1).t, false)
		case name == "verify" && strings.Contains(low, "jwt") || name == "jwtVerify":
			if a := get(arg(2), "algorithms"); a.o != nil {
				for _, x := range a.o.list {
					if x.str() == "none" {
						w.report("jwt", n.L, nil, false)
					}
				}
			}
			if off(arg(1)) || arg(1).null {
				w.report("jwt", n.L, nil, false)
			}
		}
	case py:
		switch {
		case contains(name, "md5 sha1") && strings.Contains(low, "hashlib"), name == "new" && strings.Contains(low, "hashlib") && oldHash.MatchString(arg(0).str()):
			if !off(named["usedforsecurity"]) || named["usedforsecurity"] == nil {
				w.report("hash", n.L, nil, !secretly())
			}
		case name == "new" && (contains(lastName(low), "des des3 arc4 arc2 blowfish") || strings.HasSuffix(arg(1).typ, "MODE_ECB")):
			w.report("crypto", n.L, nil, false)
		case name == "set_cookie" && (len(args) > 1 || len(named) > 1):
			s, h := named["secure"], named["httponly"]
			k := arg(0).str() + short(arg(0).typ)
			if s != nil && off(s) || h != nil && off(h) && sessionRe.MatchString(k) {
				w.report("cookie", n.L, nil, false)
			} else if s == nil && (sessionRe.MatchString(k) || true) && named["**"] == nil {
				w.report("cookie", n.L, nil, true)
			}
		case name == "run" && is(named["debug"]) && named["debug"] != nil && fits(on, []string{"app", "application", "socketio", "uvicorn", "server"}):
			w.report("debug", n.L, nil, false)
		case named["verify"] != nil && off(named["verify"]) && fits(on, []string{"requests", "httpx", "session", "client", "-"}) && contains(name, "get post put patch delete head request Client AsyncClient"):
			w.report("tls", n.L, nil, false)
		case name == "_create_unverified_context", named["cert_reqs"] != nil && strings.Contains(named["cert_reqs"].typ, "CERT_NONE"):
			w.report("tls", n.L, nil, false)
		case name == "setattr" && arg(1).t != nil && arg(1).safe&kindBit["mass"] == 0:
			w.report("mass", n.L, arg(1).t, true)
		case upper(name) && len(n.N) > 0 && n.N[len(n.N)-1].K == kSpread && firstDirty(args) != nil:
			v := args[len(args)-1]
			if c := w.classOf(name); c != nil && v.t != nil && v.t.body && slices.ContainsFunc(c.bases, func(b string) bool { return contains(lastName(b), "Model Base Document DeclarativeBase") }) {
				w.report("mass", n.L, v.t, true)
			}
		case name == "decode" && strings.Contains(low, "jwt"):
			if off(get(orNone(named["options"]), "verify_signature")) || named["verify"] != nil && off(named["verify"]) {
				w.report("jwt", n.L, nil, false)
			}
			if a := named["algorithms"]; a != nil && a.o != nil {
				for _, x := range a.o.list {
					if x.str() == "none" {
						w.report("jwt", n.L, nil, false)
					}
				}
			}
		case name == "CORS" && is(orNone(named["supports_credentials"])) && (named["origins"] == nil || named["origins"].str() == "*"),
			name == "add_middleware" && is(orNone(named["allow_credentials"])) && named["allow_origins"] != nil && named["allow_origins"].o != nil && len(named["allow_origins"].o.list) > 0 && named["allow_origins"].o.list[0].str() == "*":
			w.report("cors", n.L, nil, false)
		case contains(name, "match search fullmatch findall sub split") && lastName(low) == "re" && slow(arg(0).s) && firstDirty(args) != nil:
			w.report("redos", n.L, firstDirty(args).t, true)
		case contains(name, "render_template render TemplateResponse"):
			w.template(n, args, named)
		}
	case php:
		switch {
		case contains(name, "md5 sha1") && recv == nil && secretly():
			w.report("hash", n.L, nil, false)
		case contains(name, "openssl_encrypt openssl_decrypt") && oldCipher.MatchString(arg(1).str()), strings.HasPrefix(name, "mcrypt_"):
			w.report("crypto", n.L, nil, false)
		case name == "curl_setopt" && contains(lastName(arg(1).typ), "CURLOPT_SSL_VERIFYPEER CURLOPT_SSL_VERIFYHOST") && off(arg(2)):
			w.report("tls", n.L, nil, false)
		case contains(name, "setcookie setrawcookie") && (sessionRe.MatchString(arg(0).str()) && len(args) < 7 && !(arg(2).o != nil && arg(2).o.dict["httponly"] != nil) || off(arg(6))):
			w.report("cookie", n.L, nil, true)
		}
	case golang:
		switch {
		case contains(name, "New Sum") && contains(lastName(strings.Fields(low + " x")[0]), "md5 sha1") && secretly():
			w.report("hash", n.L, nil, false)
		case contains(name, "NewCipher NewTripleDESCipher") && contains(strings.Fields(low + " x")[0], "des rc4"):
			w.report("crypto", n.L, nil, false)
		}
	}
	if contains(name, "render view make") && l != py && len(args) > 1 {
		w.template(n, args, named)
	}
}

func orNone(v *val) *val {
	if v == nil {
		return none
	}
	return v
}

// template looks whether a page writes one of these values without escaping it.
func (w *walker) template(n *node, args []*val, named map[string]*val) {
	file := ""
	vals := map[string]*val{}
	for k, v := range named {
		vals[k] = v
	}
	for _, a := range args {
		if a.full && file == "" {
			file = a.s
		}
		if a.o != nil {
			for k, v := range a.o.dict {
				vals[k] = v
			}
		}
	}
	base := path.Base(strings.ReplaceAll(file, ".", "/"))
	if strings.Contains(path.Base(file), ".") && !strings.HasSuffix(file, ".") {
		base = strings.TrimSuffix(path.Base(file), path.Ext(file))
	}
	for _, k := range w.p.raw[base] {
		if v := vals[k]; v != nil {
			if x := v.dirty(kindBit["xss"]); x != nil {
				w.report("xss", n.L, x.t, false)
			}
		}
	}
}

var (
	again = regexp.MustCompile(`\((?:\?:)?((?:[^()\\]|\\.)*)\)(?:[*+]|\{\d+,\})`)
	grows = regexp.MustCompile(`^(?:\[(?:[^\]\\]|\\.)*\]|\\[wdsWDS]|[\w.])[*+]\??$|^(?:\[(?:[^\]\\]|\\.)*\]|\\[wdsWDS]|\.)[*+](?:\[(?:[^\]\\]|\\.)*\]|\\[wdsWDS]|\.)[*?]$`)
)

// slow says whether a pattern repeats something that itself repeats, such as (a+)+. Some texts then take it for ever.
func slow(re string) bool {
	for _, m := range again.FindAllStringSubmatch(re, -1) {
		if grows.MatchString(m[1]) {
			return true
		}
	}
	return false
}
