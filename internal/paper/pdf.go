package paper

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// A PDF is a list of numbered objects. This reads those that hold text, page by page, and puts the pieces back into lines.
// It does not follow the table at the end of the file, which is often damaged, but looks for the objects themselves.

type (
	name   string
	dict   map[string]any
	ref    int
	op     string
	object struct {
		v    any
		data []byte
	}
	doc struct {
		objs  map[int]*object
		fonts map[int]*font
	}
)

type lexer struct {
	b []byte
	i int
}

func white(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}
func delim(c byte) bool { return strings.IndexByte("()<>[]{}/%", c) >= 0 }

type end struct{}

func (l *lexer) next(deep int) any {
	for l.i < len(l.b) {
		if c := l.b[l.i]; white(c) {
			l.i++
		} else if c == '%' {
			for l.i < len(l.b) && l.b[l.i] != '\n' && l.b[l.i] != '\r' {
				l.i++
			}
		} else {
			break
		}
	}
	if l.i >= len(l.b) || deep > 60 {
		l.i = len(l.b)
		return nil
	}
	c := l.b[l.i]
	switch {
	case c == '/':
		s := l.i + 1
		for l.i++; l.i < len(l.b) && !white(l.b[l.i]) && !delim(l.b[l.i]); l.i++ {
		}
		return name(l.b[s:l.i])
	case c == '(':
		return l.str()
	case c == '<' && l.i+1 < len(l.b) && l.b[l.i+1] == '<':
		l.i += 2
		d := dict{}
		for {
			k := l.next(deep + 1)
			n, ok := k.(name)
			if !ok {
				if k == nil || k == (end{}) {
					return d
				}
				continue
			}
			v := l.next(deep + 1)
			if v == (end{}) || v == nil {
				return d
			}
			// "5 0 R" points at another object
			if f, ok := v.(float64); ok {
				at := l.i
				if _, ok := l.next(deep + 1).(float64); ok && l.next(deep+1) == op("R") {
					v = ref(f)
				} else {
					l.i = at
				}
			}
			d[string(n)] = v
		}
	case c == '<':
		e := bytes.IndexByte(l.b[l.i:], '>')
		if e < 0 {
			l.i = len(l.b)
			return nil
		}
		h := bytes.Map(func(r rune) rune {
			if strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return r
			}
			return -1
		}, l.b[l.i+1:l.i+e])
		l.i += e + 1
		if len(h)%2 == 1 {
			h = append(h, '0')
		}
		out := make([]byte, len(h)/2)
		hex.Decode(out, h)
		return out
	case c == '[':
		l.i++
		a := []any{}
		for {
			v := l.next(deep + 1)
			if v == nil || v == (end{}) {
				return a
			}
			if v == op("R") && len(a) > 1 {
				if f, ok := a[len(a)-2].(float64); ok {
					a = append(a[:len(a)-2], ref(f))
					continue
				}
			}
			a = append(a, v)
		}
	case c == ']':
		l.i++
		return end{}
	case c == '>':
		l.i++
		if l.i < len(l.b) && l.b[l.i] == '>' {
			l.i++
		}
		return end{}
	case c == '{' || c == '}' || c == ')':
		l.i++
		return op(c)
	}
	s := l.i
	for l.i < len(l.b) && !white(l.b[l.i]) && !delim(l.b[l.i]) {
		l.i++
	}
	w := string(l.b[s:l.i])
	if f, err := strconv.ParseFloat(w, 64); err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
		return f
	}
	return op(w)
}

func (l *lexer) str() []byte {
	out, deep := []byte{}, 0
	for ; l.i < len(l.b); l.i++ {
		c := l.b[l.i]
		switch c {
		case '(':
			if deep++; deep == 1 {
				continue
			}
		case ')':
			if deep--; deep == 0 {
				l.i++
				return out
			}
		case '\\':
			if l.i++; l.i >= len(l.b) {
				return out
			}
			switch c = l.b[l.i]; c {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b', 'f':
				c = ' '
			case '\r':
				if l.i+1 < len(l.b) && l.b[l.i+1] == '\n' {
					l.i++
				}
				continue
			case '\n':
				continue
			default:
				if c >= '0' && c <= '7' {
					n := 0
					for j := 0; j < 3 && l.i < len(l.b) && l.b[l.i] >= '0' && l.b[l.i] <= '7'; j++ {
						n = n*8 + int(l.b[l.i]-'0')
						l.i++
					}
					l.i--
					c = byte(n)
				}
			}
		}
		out = append(out, c)
	}
	return out
}

var objRe = regexp.MustCompile(`(?:^|[\s>])(\d{1,8})\s+(\d{1,5})\s+obj\b`)

func pdf(b []byte) (string, error) {
	d := &doc{objs: map[int]*object{}, fonts: map[int]*font{}}
	if bytes.Contains(b, []byte("/Encrypt")) {
		return "", errors.New("this PDF is locked. Open it, save it without a password and add that one")
	}
	left := most
	for at := 0; ; {
		m := objRe.FindSubmatchIndex(b[at:])
		if m == nil {
			break
		}
		n, _ := strconv.Atoi(string(b[at+m[2] : at+m[3]]))
		l := &lexer{b, at + m[1]}
		o := &object{v: l.next(0)}
		at = l.i
		if x, ok := o.v.(dict); ok {
			rest := bytes.TrimLeft(b[l.i:min(len(b), l.i+20)], " \r\n\t")
			if bytes.HasPrefix(rest, []byte("stream")) {
				s := l.i + bytes.Index(b[l.i:], []byte("stream")) + 6
				if s < len(b) && b[s] == '\r' {
					s++
				}
				if s < len(b) && b[s] == '\n' {
					s++
				}
				e := -1
				if f, ok := x["Length"].(float64); ok && f >= 0 && s+int(f) <= len(b) && bytes.HasPrefix(bytes.TrimLeft(b[s+int(f):min(len(b), s+int(f)+20)], " \r\n\t"), []byte("endstream")) {
					e = s + int(f)
				} else if j := bytes.Index(b[s:], []byte("endstream")); j >= 0 {
					e = s + j
				}
				if e < 0 {
					break
				}
				o.data = b[s:e]
				at = e
			}
		}
		d.objs[n] = o
	}
	// Newer files keep most objects packed together in streams.
	for _, o := range d.objs {
		x, ok := o.v.(dict)
		if !ok || x["Type"] != name("ObjStm") {
			continue
		}
		data := d.open(o, &left)
		first, _ := d.get(x["First"]).(float64)
		count, _ := d.get(x["N"]).(float64)
		if first <= 0 || int(first) > len(data) {
			continue
		}
		l := &lexer{data[:int(first)], 0}
		for range int(min(count, 100000)) {
			n, ok1 := l.next(0).(float64)
			off, ok2 := l.next(0).(float64)
			if !ok1 || !ok2 || off < 0 || int(first+off) > len(data) {
				break
			}
			if d.objs[int(n)] == nil {
				d.objs[int(n)] = &object{v: (&lexer{data, int(first + off)}).next(0)}
			}
		}
	}
	var out strings.Builder
	for _, p := range d.pages() {
		out.WriteString(d.page(p, &left))
		out.WriteString("\n\n")
		if out.Len() > 4<<20 {
			break
		}
	}
	return out.String(), nil
}

func (d *doc) get(v any) any {
	for range 20 {
		r, ok := v.(ref)
		if !ok {
			return v
		}
		o := d.objs[int(r)]
		if o == nil {
			return nil
		}
		v = o.v
	}
	return nil
}

func (d *doc) dict(v any) dict { x, _ := d.get(v).(dict); return x }

func (d *doc) open(o *object, left *int) []byte {
	x, _ := o.v.(dict)
	var fs []any
	switch f := d.get(x["Filter"]).(type) {
	case name:
		fs = []any{f}
	case []any:
		fs = f
	}
	b := o.data
	for i, f := range fs {
		switch d.get(f) {
		case name("FlateDecode"), name("Fl"):
			z, err := zlib.NewReader(bytes.NewReader(b))
			if err != nil {
				return nil
			}
			b, _ = io.ReadAll(io.LimitReader(z, int64(max(0, *left)))) // a damaged end still leaves the beginning
			*left -= len(b)
			p := d.dict(x["DecodeParms"])
			if a, ok := d.get(x["DecodeParms"]).([]any); ok && i < len(a) {
				p = d.dict(a[i])
			}
			if n, _ := d.get(p["Predictor"]).(float64); n >= 10 {
				w, _ := d.get(p["Columns"]).(float64)
				b = unfilter(b, max(1, int(w)))
			}
		case name("ASCII85Decode"), name("A85"):
			b = bytes.TrimSuffix(bytes.TrimSpace(b), []byte("~>"))
			out := make([]byte, len(b)*4+8)
			n, _, _ := ascii85.Decode(out, b, true)
			b = out[:n]
		case name("ASCIIHexDecode"), name("AHx"):
			b, _ = (&lexer{append([]byte("<"), b...), 0}).next(0).([]byte)
		default:
			return nil // a picture
		}
	}
	return b
}

// unfilter undoes the row filters of PNG, one byte to a column.
func unfilter(b []byte, w int) []byte {
	out, up := make([]byte, 0, len(b)), make([]byte, w)
	for len(b) > w {
		k, row := b[0], append([]byte{}, b[1:w+1]...)
		for i := range row {
			l, ul := byte(0), byte(0)
			if i > 0 {
				l, ul = row[i-1], up[i-1]
			}
			switch k {
			case 1:
				row[i] += l
			case 2:
				row[i] += up[i]
			case 3:
				row[i] += byte((int(l) + int(up[i])) / 2)
			case 4:
				p := int(l) + int(up[i]) - int(ul)
				a, b, c := abs(p-int(l)), abs(p-int(up[i])), abs(p-int(ul))
				if a <= b && a <= c {
					row[i] += l
				} else if b <= c {
					row[i] += up[i]
				} else {
					row[i] += ul
				}
			}
		}
		out, up, b = append(out, row...), row, b[w+1:]
	}
	return out
}

func abs(n int) int { return max(n, -n) }

type page struct {
	d   dict
	res dict
}

func (d *doc) pages() (l []page) {
	seen := map[int]bool{}
	var walk func(v any, res dict)
	walk = func(v any, res dict) {
		if r, ok := v.(ref); ok {
			if seen[int(r)] {
				return
			}
			seen[int(r)] = true
		}
		x := d.dict(v)
		if r := d.dict(x["Resources"]); r != nil {
			res = r
		}
		if kids, ok := d.get(x["Kids"]).([]any); ok {
			for _, k := range kids {
				walk(k, res)
			}
		} else if x["Type"] == name("Page") {
			l = append(l, page{x, res})
		}
	}
	var ids []int
	for n := range d.objs {
		ids = append(ids, n)
	}
	sort.Ints(ids)
	for _, n := range ids {
		if x, ok := d.objs[n].v.(dict); ok && x["Type"] == name("Catalog") {
			walk(x["Pages"], nil)
		}
	}
	if len(l) == 0 { // the tree is damaged: take the pages in the order of their numbers
		for _, n := range ids {
			if x, ok := d.objs[n].v.(dict); ok && x["Type"] == name("Page") {
				l = append(l, page{x, d.dict(x["Resources"])})
			}
		}
	}
	return l
}

type piece struct {
	x, y, end, size float64
	s               string
}

func (d *doc) page(p page, left *int) string {
	var data []byte
	add := func(v any) {
		if r, ok := v.(ref); ok && d.objs[int(r)] != nil {
			data = append(append(data, d.open(d.objs[int(r)], left)...), '\n')
		}
	}
	if l, ok := d.get(p.d["Contents"]).([]any); ok {
		for _, v := range l {
			add(v)
		}
	} else {
		add(p.d["Contents"])
	}
	var out []piece
	d.run(data, p.res, matrix{1, 0, 0, 1, 0, 0}, &out, left, 0)
	return lines(out)
}

type matrix [6]float64

func (a matrix) mul(b matrix) matrix {
	return matrix{a[0]*b[0] + a[1]*b[2], a[0]*b[1] + a[1]*b[3], a[2]*b[0] + a[3]*b[2], a[2]*b[1] + a[3]*b[3], a[4]*b[0] + a[5]*b[2] + b[4], a[4]*b[1] + a[5]*b[3] + b[5]}
}

func (d *doc) run(b []byte, res dict, ctm matrix, out *[]piece, left *int, deep int) {
	if deep > 6 {
		return
	}
	l := &lexer{b, 0}
	var st []any
	var saved []matrix
	tm, line := matrix{1, 0, 0, 1, 0, 0}, matrix{1, 0, 0, 1, 0, 0}
	size, lead, wide, charGap, wordGap, rise := 0.0, 0.0, 1.0, 0.0, 0.0, 0.0
	var f *font
	num := func(i int) float64 {
		if i = len(st) - i; i >= 0 && i < len(st) {
			v, _ := st[i].(float64)
			return v
		}
		return 0
	}
	show := func(v any) {
		b, ok := v.([]byte)
		if !ok || f == nil || len(*out) > 200000 {
			return
		}
		s, w, n, gaps := f.read(b)
		m := tm.mul(ctm)
		move := (w*size + float64(n)*charGap + float64(gaps)*wordGap) * wide
		tm = matrix{1, 0, 0, 1, move, 0}.mul(tm)
		e := tm.mul(ctm)
		if s != "" {
			*out = append(*out, piece{m[4], m[5] + rise, e[4], math.Abs(size) * math.Hypot(m[2], m[3]), s})
		}
	}
	feed := func(x, y float64) { line = matrix{1, 0, 0, 1, x, y}.mul(line); tm = line }
	for {
		v := l.next(0)
		if v == nil {
			return
		}
		o, ok := v.(op)
		if !ok {
			if st = append(st, v); len(st) > 1000 {
				st = st[500:]
			}
			continue
		}
		switch o {
		case "q":
			if len(saved) < 200 {
				saved = append(saved, ctm)
			}
		case "Q":
			if n := len(saved); n > 0 {
				ctm, saved = saved[n-1], saved[:n-1]
			}
		case "cm":
			ctm = matrix{num(6), num(5), num(4), num(3), num(2), num(1)}.mul(ctm)
		case "BT":
			tm, line = matrix{1, 0, 0, 1, 0, 0}, matrix{1, 0, 0, 1, 0, 0}
		case "Tf":
			size = num(1)
			if len(st) > 1 {
				if n, ok := st[len(st)-2].(name); ok {
					f = d.font(d.dict(res["Font"])[string(n)], left)
				}
			}
		case "Tm":
			line = matrix{num(6), num(5), num(4), num(3), num(2), num(1)}
			tm = line
		case "Td":
			feed(num(2), num(1))
		case "TD":
			lead = -num(1)
			feed(num(2), num(1))
		case "T*":
			feed(0, -lead)
		case "TL":
			lead = num(1)
		case "Tc":
			charGap = num(1)
		case "Tw":
			wordGap = num(1)
		case "Tz":
			wide = num(1) / 100
		case "Ts":
			rise = 0
		case "Tj", "'", "\"":
			if o != "Tj" {
				feed(0, -lead)
			}
			if len(st) > 0 {
				show(st[len(st)-1])
			}
		case "TJ":
			if len(st) > 0 {
				a, _ := st[len(st)-1].([]any)
				for _, v := range a {
					if n, ok := v.(float64); ok {
						tm = matrix{1, 0, 0, 1, -n / 1000 * size * wide, 0}.mul(tm)
					} else {
						show(v)
					}
				}
			}
		case "Do":
			if len(st) > 0 {
				n, _ := st[len(st)-1].(name)
				if r, ok := d.dict(res["XObject"])[string(n)].(ref); ok && d.objs[int(r)] != nil {
					if x, _ := d.objs[int(r)].v.(dict); x["Subtype"] == name("Form") {
						m := ctm
						if a, ok := d.get(x["Matrix"]).([]any); ok && len(a) == 6 {
							var t matrix
							for i := range t {
								t[i], _ = d.get(a[i]).(float64)
							}
							m = t.mul(ctm)
						}
						in := d.dict(x["Resources"])
						if in == nil {
							in = res
						}
						d.run(d.open(d.objs[int(r)], left), in, m, out, left, deep+1)
					}
				}
			}
		case "BI": // a small picture inside the page
			if e := bytes.Index(l.b[l.i:], []byte("EI")); e >= 0 {
				l.i += e + 2
			}
		}
		st = st[:0]
	}
}

// lines puts pieces that stand at the same height next to each other, from the top of the page to its bottom.
func lines(l []piece) string {
	type row struct {
		y, size float64
		p       []piece
	}
	var rows []*row
	for _, p := range l {
		var r *row
		for i := len(rows) - 1; i >= 0 && i >= len(rows)-60; i-- {
			if math.Abs(rows[i].y-p.y) < max(1, 0.35*min(p.size, rows[i].size)) {
				r = rows[i]
				break
			}
		}
		if r == nil {
			r = &row{y: p.y, size: p.size}
			rows = append(rows, r)
		}
		r.p = append(r.p, p)
		r.size = max(r.size, p.size)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].y > rows[j].y })
	var out strings.Builder
	for i, r := range rows {
		sort.SliceStable(r.p, func(a, b int) bool { return r.p[a].x < r.p[b].x })
		if i > 0 {
			out.WriteString("\n")
			if gap := rows[i-1].y - r.y; gap > 1.9*max(r.size, 1) {
				out.WriteString("\n")
			}
		}
		for j, p := range r.p {
			if j > 0 {
				gap := p.x - r.p[j-1].end
				if gap > 2.5*p.size {
					out.WriteString("   ")
				} else if gap > 0.16*p.size && !strings.HasSuffix(r.p[j-1].s, " ") && !strings.HasPrefix(p.s, " ") {
					out.WriteString(" ")
				}
			}
			out.WriteString(p.s)
		}
	}
	return out.String()
}

type font struct {
	two    bool // two bytes for one letter
	to     map[int]string
	widths map[int]float64
	other  float64
}

func (d *doc) font(v any, left *int) *font {
	id := -1
	if r, ok := v.(ref); ok {
		if f := d.fonts[int(r)]; f != nil {
			return f
		}
		id = int(r)
	}
	x := d.dict(v)
	if x == nil {
		return nil
	}
	f := &font{to: map[int]string{}, widths: map[int]float64{}, other: 0.5}
	if x["Subtype"] == name("Type0") {
		f.two, f.other = true, 1
		if l, ok := d.get(x["DescendantFonts"]).([]any); ok && len(l) > 0 {
			k := d.dict(l[0])
			if n, ok := d.get(k["DW"]).(float64); ok {
				f.other = n / 1000
			}
			a, _ := d.get(k["W"]).([]any)
			for i := 0; i+1 < len(a); {
				from, _ := d.get(a[i]).(float64)
				if l, ok := d.get(a[i+1]).([]any); ok {
					for j, w := range l {
						n, _ := d.get(w).(float64)
						f.widths[int(from)+j] = n / 1000
					}
					i += 2
				} else if i+2 < len(a) {
					to, _ := d.get(a[i+1]).(float64)
					n, _ := d.get(a[i+2]).(float64)
					for c := int(from); c <= int(min(to, from+70000)); c++ {
						f.widths[c] = n / 1000
					}
					i += 3
				} else {
					break
				}
			}
		}
	} else {
		first, _ := d.get(x["FirstChar"]).(float64)
		l, _ := d.get(x["Widths"]).([]any)
		scale := 1000.0
		if x["Subtype"] == name("Type3") {
			scale = 1000
			if m, ok := d.get(x["FontMatrix"]).([]any); ok && len(m) > 0 {
				if n, ok := d.get(m[0]).(float64); ok && n > 0 {
					scale = 1 / n
				}
			}
		}
		for i, w := range l {
			n, _ := d.get(w).(float64)
			f.widths[int(first)+i] = n / scale
		}
		for c := 32; c < 256; c++ {
			f.to[c] = string(latin(byte(c)))
		}
		if e := d.dict(x["Encoding"]); e != nil {
			l, _ := d.get(e["Differences"]).([]any)
			c := 0
			for _, v := range l {
				switch v := d.get(v).(type) {
				case float64:
					c = int(v)
				case name:
					if s := glyph(string(v)); s != "" {
						f.to[c] = s
					}
					c++
				}
			}
		}
	}
	if r, ok := x["ToUnicode"].(ref); ok && d.objs[int(r)] != nil {
		f.learn(d.open(d.objs[int(r)], left))
	}
	if id >= 0 {
		d.fonts[id] = f
	}
	return f
}

func wideText(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
	}
	if len(b) == 1 {
		return string(rune(b[0]))
	}
	return string(utf16.Decode(u))
}

func code(b []byte) (n int) {
	for _, c := range b[:min(len(b), 4)] {
		n = n<<8 | int(c)
	}
	return n
}

// learn reads the table that says which letter a number stands for.
func (f *font) learn(b []byte) {
	l := &lexer{b, 0}
	var st []any
	for {
		v := l.next(0)
		if v == nil || len(f.to) > 200000 {
			return
		}
		o, ok := v.(op)
		if !ok {
			st = append(st, v)
			continue
		}
		switch o {
		case "endbfchar":
			for i := 0; i+1 < len(st); i += 2 {
				a, ok1 := st[i].([]byte)
				b, ok2 := st[i+1].([]byte)
				if ok1 && ok2 {
					f.to[code(a)] = wideText(b)
				}
			}
		case "endbfrange":
			for i := 0; i+2 < len(st); i += 3 {
				a, ok1 := st[i].([]byte)
				z, ok2 := st[i+1].([]byte)
				if !ok1 || !ok2 {
					continue
				}
				from, to := code(a), min(code(z), code(a)+70000)
				switch t := st[i+2].(type) {
				case []byte:
					r := []rune(wideText(t))
					for c := from; c <= to && len(r) > 0; c++ {
						f.to[c] = string(r)
						r[len(r)-1]++
					}
				case []any:
					for j, v := range t {
						if b, ok := v.([]byte); ok && from+j <= to {
							f.to[from+j] = wideText(b)
						}
					}
				}
			}
		}
		st = st[:0]
	}
}

func (f *font) read(b []byte) (s string, w float64, n, gaps int) {
	var out strings.Builder
	step := 1
	if f.two {
		step = 2
	}
	for i := 0; i+step <= len(b); i += step {
		c := code(b[i : i+step])
		out.WriteString(f.to[c])
		if x, ok := f.widths[c]; ok {
			w += x
		} else {
			w += f.other
		}
		n++
		if step == 1 && c == 32 {
			gaps++
		}
	}
	return out.String(), w, n, gaps
}

var upper = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

func latin(c byte) rune {
	if c >= 0x80 && c < 0xa0 {
		return upper[c-0x80]
	}
	return rune(c)
}

var glyphs = map[string]string{"space": " ", "period": ".", "comma": ",", "hyphen": "-", "minus": "−", "colon": ":", "semicolon": ";", "slash": "/", "parenleft": "(", "parenright": ")", "bracketleft": "[", "bracketright": "]", "braceleft": "{", "braceright": "}", "quoteright": "’", "quoteleft": "‘", "quotedblleft": "“", "quotedblright": "”", "quotedblbase": "„", "quotesingle": "'", "quotedbl": "\"", "endash": "–", "emdash": "—", "bullet": "•", "ellipsis": "…", "exclam": "!", "question": "?", "at": "@", "numbersign": "#", "dollar": "$", "percent": "%", "ampersand": "&", "asterisk": "*", "plus": "+", "equal": "=", "less": "<", "greater": ">", "underscore": "_", "bar": "|", "backslash": "\\", "asciitilde": "~", "Euro": "€", "section": "§", "copyright": "©", "registered": "®", "degree": "°", "fi": "fi", "fl": "fl", "ff": "ff", "ffi": "ffi", "ffl": "ffl", "zero": "0", "one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9", "lslash": "ł", "Lslash": "Ł", "germandbls": "ß", "ae": "æ", "AE": "Æ", "oslash": "ø", "Oslash": "Ø", "dotlessi": "ı", "nbspace": " "}

var marks = []struct{ end, in, out string }{
	{"acute", "aceilnorsuyzACEILNORSUYZ", "áćéíĺńóŕśúýźÁĆÉÍĹŃÓŔŚÚÝŹ"}, {"ogonek", "aeiuAEIU", "ąęįųĄĘĮŲ"}, {"dotaccent", "zceZCEIg", "żċėŻĊĖİġ"},
	{"caron", "cdenrstzCDENRSTZ", "čďěňřšťžČĎĚŇŘŠŤŽ"}, {"dieresis", "aeiouyAEIOU", "äëïöüÿÄËÏÖÜ"}, {"grave", "aeiouAEIOU", "àèìòùÀÈÌÒÙ"}, {"circumflex", "aeiouAEIOU", "âêîôûÂÊÎÔÛ"}, {"tilde", "anoANO", "ãñõÃÑÕ"}, {"cedilla", "csCS", "çşÇŞ"}, {"ring", "auAU", "åůÅŮ"}, {"hungarumlaut", "ouOU", "őűŐŰ"},
}

func glyph(s string) string {
	if g := glyphs[s]; g != "" {
		return g
	}
	if len(s) == 1 {
		return s
	}
	if h, ok := strings.CutPrefix(s, "uni"); ok && len(h) >= 4 {
		if n, err := strconv.ParseUint(h[:4], 16, 32); err == nil {
			return string(rune(n))
		}
	}
	for _, m := range marks {
		if b, ok := strings.CutSuffix(s, m.end); ok && len(b) == 1 {
			if i := strings.Index(m.in, b); i >= 0 {
				return string([]rune(m.out)[i])
			}
		}
	}
	return ""
}
