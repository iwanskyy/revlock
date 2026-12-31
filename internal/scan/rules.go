package scan

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"

	"revlock/internal/tokens"
)

// The rules for keys of known services are those of Betterleaks (MIT, see rules/LICENSE). The matching is written for
// Revlock: comments in the code cannot switch a rule off, because an agent could write them, and nothing that is found
// is ever sent anywhere.
//
//go:embed rules/betterleaks.json
var rulesJSON string

type rule struct {
	ID, Description, Regex, Path, Confidence, Filter string
	Keywords                                         []string
	ValueGroup                                       int
	SkipReport                                       bool // only counts as company of another rule
	Components                                       []component

	once     sync.Once
	re, path *regexp.Regexp
	filter   *vm.Program
	reach    int // the most letters one match can have, or 0
	run      run
	breaks   int // or else the most line breaks, plus one
}

// component is another rule that has to match close by.
type component struct {
	ID, Within string
	Optional   bool
}

type book struct {
	Prefilter, Filter string
	Rules             []*rule

	skip, common *vm.Program
	id           map[string]*rule
	open         []*rule // without a keyword
	first        [1 << 16][]key
	spot         [1 << 15]uint8 // see spots
}

type key struct {
	word string
	r    *rule
}

var load = sync.OnceValue(func() *book {
	c := &book{id: map[string]*rule{}}
	if err := json.Unmarshal([]byte(rulesJSON), c); err != nil {
		panic(err) // built in, and covered by a test
	}
	c.skip, c.common = compile(c.Prefilter), compile(c.Filter)
	for _, r := range c.Rules {
		c.id[r.ID] = r
		if len(r.Keywords) == 0 {
			c.open = append(c.open, r)
		}
		for _, k := range r.Keywords {
			k = strings.ToLower(k)
			at := int(k[0])<<8 | int(k[1])
			c.first[at] = append(c.first[at], key{k, r})
		}
	}
	c.fillSpots()
	return c
})

func (r *rule) ready() {
	r.once.Do(func() {
		if x, err := syntax.Parse(r.Regex, syntax.Perl); err == nil && r.Regex != "" {
			if n := runOf(x); n.min >= 8 {
				r.run = n
			}
			if n, br := longest(x); n < reach {
				r.reach = n/4 + 8
			} else if br <= 40 {
				r.breaks = br + 2
			}
		}
		if r.Regex != "" {
			r.re = regexp.MustCompile(r.Regex)
		}
		if r.Path != "" {
			r.path = regexp.MustCompile(r.Path)
		}
		if r.Filter != "" {
			r.filter = compile(r.Filter)
		}
	})
}

// Filters are small expressions, such as entropy(finding["secret"]) <= 3.
type env struct {
	Finding    map[string]any    `expr:"finding"`
	Attributes map[string]string `expr:"attributes"`
}

var patterns sync.Map // joined expressions -> *regexp.Regexp

func pattern(l []any) (*regexp.Regexp, error) {
	var b strings.Builder
	for i, x := range l {
		s, ok := x.(string)
		if !ok {
			return nil, fmt.Errorf("a pattern is not text")
		}
		if i > 0 {
			b.WriteByte('|')
		}
		b.WriteString("(?:" + s + ")")
	}
	if r, ok := patterns.Load(b.String()); ok {
		return r.(*regexp.Regexp), nil
	}
	r, err := regexp.Compile(b.String())
	if err == nil {
		patterns.Store(b.String(), r)
	}
	return r, err
}

func ratio(s string) float64 {
	if len(s) < 20 {
		s = strings.NewReplacer("\n", "", "\r", "").Replace(s)
	}
	n := tokens.Count(s)
	if n == 0 {
		return 0
	}
	return float64(len(s)) / float64(n)
}

func compile(s string) *vm.Program {
	f := func(name string, do func(a ...any) (any, error), types ...any) expr.Option {
		return expr.Function(name, do, types...)
	}
	p, err := expr.Compile(s, expr.Env(env{}), expr.AsBool(),
		f("entropy", func(a ...any) (any, error) { return entropy(fmt.Sprint(a[0])), nil }, new(func(any) float64)),
		f("tokenRatio", func(a ...any) (any, error) { return ratio(fmt.Sprint(a[0])), nil }, new(func(any) float64)),
		f("matchesAny", func(a ...any) (any, error) {
			r, err := pattern(a[1].([]any))
			return err == nil && r.MatchString(fmt.Sprint(a[0])), err
		}, new(func(any, []any) bool)),
		f("containsAny", func(a ...any) (any, error) {
			s := strings.ToLower(fmt.Sprint(a[0]))
			return slices.ContainsFunc(a[1].([]any), func(x any) bool { return strings.Contains(s, strings.ToLower(fmt.Sprint(x))) }), nil
		}, new(func(any, []any) bool)),
		f("findMatch", func(a ...any) (any, error) {
			r, err := pattern(a[1:2])
			if err != nil {
				return "", err
			}
			return r.FindString(fmt.Sprint(a[0])), nil
		}, new(func(any, string) string)))
	if err != nil {
		panic(err)
	}
	return p
}

func holds(p *vm.Program, e env) bool {
	if p == nil {
		return false
	}
	v, err := expr.Run(p, e)
	b, _ := v.(bool)
	return err == nil && b
}

func entropy(s string) float64 {
	if s == "" {
		return 0
	}
	var n [256]float64
	for i := range len(s) {
		n[s[i]]++
	}
	var h float64
	for _, c := range n {
		if c > 0 {
			p := c / float64(len(s))
			h -= p * math.Log2(p)
		}
	}
	return h
}

// hit is one place in a file that may hold a secret.
type hit struct {
	rule       *rule // nil when only its name or place speaks for it
	from, to   int   // the value
	line, last int   // from 0
	guess      *guess
	score      float32
	at         int // in the original, when it was found in decoded text
	deep       bool
	near       []uint16 // the words around it, for the judge
}

// plainText says whether every letter is one byte.
func plainText(s string) bool {
	or := byte(0)
	for i := range len(s) {
		or |= s[i]
	}
	return or < 0x80
}

// longest says how many bytes, and how many line breaks, the longest match can have.
func longest(r *syntax.Regexp) (n, br int) {
	const no = 1 << 20
	switch r.Op {
	case syntax.OpLiteral:
		for _, c := range r.Rune {
			n += 4
			br += int(bit(c == '\n'))
		}
	case syntax.OpCharClass:
		n = 4
		for i := 0; i < len(r.Rune); i += 2 {
			if r.Rune[i] <= '\n' && r.Rune[i+1] >= '\n' {
				br = 1
			}
		}
	case syntax.OpAnyChar:
		return 4, 1
	case syntax.OpAnyCharNotNL:
		return 4, 0
	case syntax.OpStar, syntax.OpPlus, syntax.OpRepeat:
		a, b := longest(r.Sub[0])
		m := no
		if r.Op == syntax.OpRepeat && r.Max >= 0 {
			m = r.Max
		}
		return min(no, a*m), min(no, b*m)
	case syntax.OpAlternate:
		for _, s := range r.Sub {
			a, b := longest(s)
			n, br = max(n, a), max(br, b)
		}
	default:
		for _, s := range r.Sub {
			a, b := longest(s)
			n, br = min(no, n+a), min(no, br+b)
		}
	}
	return
}

// run is an unbroken row of certain letters that every match contains, such as the 40 of an AWS secret. Looking for it is
// far cheaper than trying the whole expression.
type run struct {
	min int
	set *[256]bool
}

func runOf(r *syntax.Regexp) (best run) {
	switch r.Op {
	case syntax.OpCharClass:
		t := &[256]bool{}
		for i := 0; i < len(r.Rune); i += 2 {
			for c := r.Rune[i]; c <= min(r.Rune[i+1], 0x7f); c++ {
				t[c] = true
			}
			if r.Rune[i+1] >= 0x80 {
				for c := 0x80; c < 256; c++ {
					t[c] = true
				}
			}
		}
		return run{1, t}
	case syntax.OpRepeat:
		if x := runOf(r.Sub[0]); r.Min > 0 && x.min > 0 {
			if r.Sub[0].Op == syntax.OpCharClass {
				x.min = r.Min
			}
			return x
		}
	case syntax.OpPlus, syntax.OpCapture:
		return runOf(r.Sub[0])
	case syntax.OpConcat:
		for _, s := range r.Sub {
			if x := runOf(s); x.min > best.min {
				best = x
			}
		}
	case syntax.OpAlternate:
		t := &[256]bool{}
		best = run{1 << 20, t}
		for _, s := range r.Sub {
			x := runOf(s)
			if x.min == 0 {
				return run{}
			}
			best.min = min(best.min, x.min)
			for i, y := range x.set {
				t[i] = t[i] || y
			}
		}
	}
	return
}

func (r run) in(s string) bool {
	n := 0
	for i := range len(s) {
		if !r.set[s[i]] {
			n = 0
		} else if n++; n >= r.min {
			return true
		}
	}
	return false
}

const reach = 6000 // how far around its keyword a rule is tried

// known finds the keys of services. low is text in lower case, byte for byte as long as text.
func (c *book) known(path, text, low string, ls lineIndex, where []int32) []hit {
	if len(where) == 0 && len(c.open) == 0 {
		return nil
	}
	letter := 1 // how many bytes one can have here
	if !plainText(low) {
		letter = 4
	}
	spans := map[*rule][][2]int{}
	for _, x := range where {
		i := int(x)
		for _, k := range c.first[uint16(low[i])<<8|uint16(low[i+1])] {
			if len(k.word) > 2 && (i+2 >= len(low) || low[i+2] != k.word[2]) || !strings.HasPrefix(low[i:], k.word) {
				continue
			}
			k.r.ready()
			from, to := max(0, i-k.r.reach*letter), min(len(text), i+len(k.word)+k.r.reach*letter)
			if k.r.breaks > 0 {
				n := ls.at(i)
				from, to = ls.l[max(0, n-k.r.breaks+1)], len(text)
				if n+k.r.breaks < len(ls.l) {
					to = ls.l[n+k.r.breaks]
				}
			} else if k.r.reach == 0 {
				from, to = ls.start(max(0, i-reach)), ls.end(min(len(text), i+reach))
			}
			if from < i-3*reach { // one very long line
				from = i - 2*reach
			}
			if to > i+3*reach {
				to = i + 2*reach
			}
			if k.r.ID == "private-key" {
				to = min(len(text), i+4*reach)
			}
			l := spans[k.r]
			if n := len(l); n > 0 && from <= l[n-1][1] {
				l[n-1][1] = max(l[n-1][1], to)
			} else {
				spans[k.r] = append(l, [2]int{from, to})
			}
		}
	}
	for _, r := range c.open {
		spans[r] = [][2]int{{0, len(text)}}
	}
	found := map[*rule][]hit{}
	var find func(r *rule) []hit
	find = func(r *rule) []hit {
		if l, done := found[r]; done {
			return l
		}
		found[r] = nil
		if len(spans[r]) == 0 {
			return nil
		}
		r.ready()
		if slices.ContainsFunc(r.Components, func(x component) bool { return !x.Optional && len(spans[c.id[x.ID]]) == 0 }) {
			return nil
		}
		if r.re == nil || r.path != nil && !r.path.MatchString(path) {
			return nil
		}
		var out []hit
		for _, sp := range spans[r] {
			if r.run.min > 0 && !r.run.in(text[sp[0]:sp[1]]) {
				continue
			}
			for _, m := range r.re.FindAllStringSubmatchIndex(text[sp[0]:sp[1]], 2000) {
				from, to := m[0], m[1]
				if g := r.ValueGroup; g > 0 && 2*g+1 < len(m) && m[2*g] >= 0 {
					from, to = m[2*g], m[2*g+1]
				} else if g == 0 {
					for i := 2; i+1 < len(m); i += 2 {
						if m[i] >= 0 && m[i] < m[i+1] {
							from, to = m[i], m[i+1]
							break
						}
					}
				}
				secret := text[sp[0]+from : sp[0]+to]
				f := map[string]any{"secret": secret, "match": text[sp[0]+m[0] : sp[0]+m[1]], "fragment_raw": text, "match_start_idx": sp[0] + m[0], "match_end_idx": sp[0] + m[1],
					"match_line_start_idx": ls.start(sp[0] + m[0]), "match_line_end_idx": ls.end(sp[0] + m[1])}
				e := env{f, map[string]string{"path": path}}
				if holds(c.common, e) || holds(r.filter, e) {
					continue
				}
				h := hit{rule: r, from: sp[0] + from, to: sp[0] + to}
				h.line, h.last = ls.at(h.from), ls.at(max(h.from, h.to-1))
				out = append(out, h)
			}
		}
		// Some keys only count when what belongs to them is close by.
		for _, x := range r.Components {
			o := c.id[x.ID]
			if x.Optional || o == nil || len(out) == 0 {
				continue
			}
			near := 1 << 30
			if n, err := strconv.Atoi(strings.TrimSuffix(x.Within, "L")); err == nil {
				near = n
			}
			other := find(o)
			out = slices.DeleteFunc(out, func(h hit) bool {
				return !slices.ContainsFunc(other, func(y hit) bool { return max(h.line-y.line, y.line-h.line) <= near })
			})
		}
		found[r] = out
		return out
	}
	var out []hit
	for _, r := range c.Rules {
		if !r.SkipReport && len(spans[r]) > 0 {
			out = append(out, find(r)...)
		}
	}
	return out
}

type lineIndex struct {
	text string
	l    []int // where each line starts
}

func linesOf(s string) lineIndex {
	x := lineIndex{s, make([]int, 1, strings.Count(s, "\n")+1)}
	for i := 0; ; {
		n := strings.IndexByte(s[i:], '\n')
		if n < 0 {
			return x
		}
		i += n + 1
		x.l = append(x.l, i)
	}
}

func (x lineIndex) at(p int) int {
	n, ok := slices.BinarySearch(x.l, p)
	if !ok {
		n--
	}
	return n
}
func (x lineIndex) start(p int) int { return x.l[x.at(p)] }
func (x lineIndex) end(p int) int {
	if n := x.at(p) + 1; n < len(x.l) {
		return x.l[n] - 1
	}
	return len(x.text)
}
func (x lineIndex) line(n int) string {
	if n < 0 || n >= len(x.l) {
		return ""
	}
	return strings.TrimSuffix(x.text[x.l[n]:x.end(x.l[n])], "\r")
}
