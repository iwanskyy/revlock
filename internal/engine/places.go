package engine

import (
	"math"
	"path"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// The task pack. An agent says what it is about to do and gets the few pieces of code that this will most likely touch,
// the decisions that apply and the tests to run, instead of reading whole files to find them. Where a change belongs is
// learned from this project: every past change says which words led to which files. Nothing leaves the computer and no
// model is asked.

// wordOf is a word as a number, so that the words of a big project take little room.
type wordOf uint32

type wordCount struct {
	w wordOf
	n uint16
}

func hashWord(s string) wordOf {
	h := uint32(2166136261)
	for i := range len(s) {
		h = (h ^ uint32(s[i])) * 16777619
	}
	return wordOf(h)
}

// stem cuts endings off, so that "parsing", "parsed" and "parser" meet.
func stem(w string) string {
	for _, x := range [...]string{"ations", "ation", "ings", "ing", "ers", "ies", "ed", "er", "es", "s"} {
		if len(w)-len(x) >= 3 && strings.HasSuffix(w, x) {
			w = w[:len(w)-len(x)]
			break
		}
	}
	if len(w) > 3 && w[len(w)-1] == 'e' {
		w = w[:len(w)-1]
	}
	if n := len(w); n > 3 && w[n-1] == w[n-2] && w[n-1] != 's' {
		w = w[:n-1]
	}
	return w
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isUpper(c byte) bool  { return c >= 'A' && c <= 'Z' }

// eachWord cuts a text into words the way people name things: parseHTTPHeader is parse, http and header, and the whole
// name counts as well.
func eachWord(s string, f func(string)) {
	for i := 0; i < len(s); {
		if !isLetter(s[i]) && !isDigit(s[i]) {
			i++
			continue
		}
		j, parts := i, 0
		for j < len(s) && (isLetter(s[j]) || isDigit(s[j]) || s[j] == '_') {
			j++
		}
		if j-i > 60 { // no name a person gave
			i = j
			continue
		}
		for a := i; a < j; {
			if s[a] == '_' {
				a++
				continue
			}
			b := a + 1
			switch {
			case isDigit(s[a]):
				for b < j && isDigit(s[b]) {
					b++
				}
			case isUpper(s[a]) && b < j && isUpper(s[b]):
				for b < j && isUpper(s[b]) && (b+1 >= j || !isLetter(s[b+1]) || isUpper(s[b+1])) {
					b++
				}
			default:
				for b < j && isLetter(s[b]) && !isUpper(s[b]) {
					b++
				}
			}
			if w := strings.ToLower(s[a:b]); len(w) > 1 && !stop[w] {
				f(stem(w))
			}
			parts++
			a = b
		}
		if parts > 1 {
			f("=" + strings.ToLower(strings.ReplaceAll(s[i:j], "_", "")))
		}
		i = j
	}
}

func countWords(s string) []wordCount {
	m := map[wordOf]uint16{}
	eachWord(s, func(w string) {
		if h := hashWord(w); m[h] < 1000 {
			m[h]++
		}
	})
	out := make([]wordCount, 0, len(m))
	for w, n := range m {
		out = append(out, wordCount{w, n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].w < out[j].w })
	return out
}

func countOf(l []wordCount, w wordOf) int {
	i := sort.Search(len(l), func(i int) bool { return l[i].w >= w })
	if i < len(l) && l[i].w == w {
		return int(l[i].n)
	}
	return 0
}

// change is one earlier change: what it was about and what it touched.
type change struct {
	sha   string
	task  string
	words map[wordOf]bool
	files []string
	time  int64
}

// places is everything needed to say where a change belongs.
type places struct {
	files  []*BrainFile
	at     map[string]int
	whole  []map[wordOf]bool // whole names of the declarations
	names  []map[wordOf]bool // words of the declarations
	paths  []map[wordOf]bool
	total  []float64 // words in the file
	mean   float64
	seen   map[wordOf]int // in how many files a word stands
	past   []change       // newest first
	told   map[wordOf]int // in how many past changes a word stands
	weight [signs]float64
}

// What speaks for a file. The numbers in `weight` say how much each of them counts, and every project learns its own.
const (
	byBody     = iota // the words of the task stand in the file
	byName            // … in the names of its functions and types
	byPath            // … in its path
	byBase            // … in its file name
	bySimilar         // changes with a similar description touched it
	byLed             // the words of the task led here before
	byFolder          // … or led to its folder
	byOften           // it changes often
	byLately          // it changed lately
	byNear            // it is used by or uses a likely file
	byAlong           // it changes together with a likely file
	byTest            // it is a test
	byLength          // it is long
	byCover           // how much of the task the file speaks of at all
	byDeclared        // the task names something that is declared here
	byPart            // one single function speaks of most of the task
	signs
)

// general is where every project starts from: learned from public projects (TestMemory), and never from yours.
var general = [signs]float64{4.1, 1.2, 6.6, 0.8, 1.9, 0.3, 1.1, 0.8, 1.2, 0.5, -0.1, -5.1, -0.1, 1.1, 1.6, 1.1}

func newPlaces(b *Brain, h []change) *places {
	p := &places{at: map[string]int{}, seen: map[wordOf]int{}, told: map[wordOf]int{}, past: h, weight: general}
	for _, f := range b.Files {
		if langs[strings.ToLower(path.Ext(f.Path))] != "doc" {
			p.files = append(p.files, f)
		}
	}
	sort.Slice(p.files, func(i, j int) bool { return p.files[i].Path < p.files[j].Path })
	for i, f := range p.files {
		p.at[f.Path] = i
		n, names, paths, whole := 0.0, map[wordOf]bool{}, map[wordOf]bool{}, map[wordOf]bool{}
		for _, w := range f.src.words {
			p.seen[w.w]++
			n += float64(w.n)
		}
		for _, s := range f.Symbols {
			eachWord(s.Name, func(w string) { names[hashWord(w)] = true })
			whole[hashWord("!"+strings.ToLower(s.Name))] = true
		}
		eachWord(strings.TrimSuffix(f.Path, path.Ext(f.Path)), func(w string) { paths[hashWord(w)] = true })
		p.names, p.paths, p.whole, p.total = append(p.names, names), append(p.paths, paths), append(p.whole, whole), append(p.total, n)
		p.mean += n
	}
	p.mean = max(1, p.mean/float64(max(1, len(p.files))))
	for _, c := range h {
		for w := range c.words {
			p.told[w]++
		}
	}
	return p
}

func (p *places) rare(w wordOf) float64 {
	return math.Log(1 + (float64(len(p.files))-float64(p.seen[w])+0.5)/(float64(p.seen[w])+0.5))
}

func (p *places) rareTold(w wordOf) float64 {
	return math.Log(1 + float64(len(p.past)+1)/float64(p.told[w]+1))
}

func wordsIn(task string) map[wordOf]bool {
	m := map[wordOf]bool{}
	eachWord(task, func(w string) { m[hashWord(w)] = true })
	return m
}

// look gives every file its signs for a task. since leaves out the changes with a lower index in p.past: to test the
// memory, a change may only be judged by what was known before it.
func (p *places) look(task string, since int) [][signs]float64 {
	q := wordsIn(task)
	n := len(p.files)
	out := make([][signs]float64, n)
	all, base := 0.0, map[wordOf]float64{}
	for w := range q {
		base[w] = p.rare(w)
		all += base[w]
	}
	all = max(all, 1e-9)
	low := strings.ToLower(task)
	var called []wordOf // names written the way code is written
	for _, w := range strings.FieldsFunc(task, func(r rune) bool { return !(r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)) }) {
		if len(w) > 3 && (strings.Contains(strings.Trim(w, "_"), "_") || strings.ToLower(w[1:]) != w[1:] || strings.Contains(task, "`"+w) || strings.Contains(task, w+"(")) {
			called = append(called, hashWord("!"+strings.ToLower(w)))
		}
	}
	for i, f := range p.files {
		o := &out[i]
		for _, w := range called {
			if p.whole[i][w] {
				o[byDeclared] = 1
			}
		}
		for _, part := range f.src.parts {
			s := 0.0
			for w, r := range base {
				if countOf(part, w) > 0 {
					s += r / all
				}
			}
			o[byPart] = max(o[byPart], s)
		}
		for w, r := range base {
			if countOf(f.src.words, w) > 0 {
				o[byCover] += r / all
			}
			if c := float64(countOf(f.src.words, w)); c > 0 {
				o[byBody] += r * c * 2.2 / (c + 1.2*(0.25+0.75*p.total[i]/p.mean))
			}
			if p.names[i][w] {
				o[byName] += r / all
			}
			if p.paths[i][w] {
				o[byPath] += r / all
			}
		}
		b := path.Base(f.Path)
		b = strings.ToLower(strings.TrimSuffix(b, path.Ext(b)))
		if len(b) > 2 && b != "index" && b != "main" && b != "mod" && b != "lib" && b != "__init__" {
			if k := strings.Index(low, b); k >= 0 && (k == 0 || !isLetter(low[k-1])) && (k+len(b) == len(low) || !isLetter(low[k+len(b)])) {
				o[byBase] = 1
			}
		}
		if f.Test {
			o[byTest] = 1
		}
		o[byLength] = math.Log1p(float64(f.Lines)) / 8
	}
	top(out, byBody)

	// What earlier changes say.
	type near1 struct {
		i int
		s float64
	}
	var like []near1
	now := int64(0)
	if since < len(p.past) {
		now = p.past[since].time
	}
	norm := 0.0
	for w := range q {
		norm += p.rareTold(w) * p.rareTold(w)
	}
	folders := map[string]float64{}
	for k := since; k < len(p.past); k++ {
		c := &p.past[k]
		dot, own := 0.0, 0.0
		for w := range c.words {
			r := p.rareTold(w)
			own += r * r
			if q[w] {
				dot += r * r
			}
		}
		if dot > 0 {
			like = append(like, near1{k, dot / math.Sqrt(own*norm+1e-9)})
		}
		age := float64(now-c.time) / 86400
		for _, f := range c.files {
			if i, ok := p.at[f]; ok {
				share := 1 / math.Sqrt(float64(len(c.files)))
				out[i][byOften] += share * math.Exp(-age/180)
				out[i][byLately] += share * math.Exp(-age/14)
			}
		}
		for w := range c.words { // from a word to the files it led to
			if !q[w] {
				continue
			}
			r := p.rareTold(w) / float64(len(c.files))
			for _, f := range c.files {
				if i, ok := p.at[f]; ok {
					out[i][byLed] += r / math.Sqrt(float64(p.told[w]))
					folders[path.Dir(f)] += r / math.Sqrt(float64(p.told[w]))
				}
			}
		}
	}
	sort.Slice(like, func(i, j int) bool { return like[i].s > like[j].s })
	for _, l := range like[:min(len(like), 12)] {
		c := &p.past[l.i]
		for _, f := range c.files {
			if i, ok := p.at[f]; ok {
				out[i][bySimilar] += l.s * l.s / math.Sqrt(float64(len(c.files)))
			}
		}
	}
	for i, f := range p.files {
		out[i][byFolder] = folders[path.Dir(f.Path)]
		out[i][byOften] = math.Log1p(out[i][byOften])
		out[i][byLately] = math.Log1p(out[i][byLately])
	}
	for _, k := range []int{bySimilar, byLed, byFolder, byOften, byLately} {
		top(out, k)
	}

	// A likely file speaks for its neighbours.
	first := p.sum(out)
	order := best(first, 8)
	for r, i := range order {
		f, s := p.files[i], 1/float64(r+2)
		for _, l := range [][]string{f.Uses, f.UsedBy} {
			for _, x := range l {
				if j, ok := p.at[x]; ok && j != i {
					out[j][byNear] += s / math.Sqrt(float64(len(l)))
				}
			}
		}
	}
	mates := map[string]float64{}
	for r, i := range order {
		mates[p.files[i].Path] = 1 / float64(r+2)
	}
	for k := since; k < len(p.past); k++ {
		c := &p.past[k]
		if len(c.files) < 2 || len(c.files) > 12 {
			continue
		}
		s := 0.0
		for _, f := range c.files {
			s += mates[f]
		}
		if s == 0 {
			continue
		}
		for _, f := range c.files {
			if i, ok := p.at[f]; ok {
				out[i][byAlong] += (s - mates[f]) / float64(len(c.files))
			}
		}
	}
	top(out, byNear)
	top(out, byAlong)
	return out
}

// top brings a sign to 0…1, so that the weights mean the same for every task.
func top(o [][signs]float64, k int) {
	m := 0.0
	for i := range o {
		m = max(m, o[i][k])
	}
	if m > 0 {
		for i := range o {
			o[i][k] /= m
		}
	}
}

func (p *places) sum(o [][signs]float64) []float64 {
	s := make([]float64, len(o))
	for i := range o {
		for k, x := range o[i] {
			s[i] += x * p.weight[k]
		}
	}
	return s
}

func best(s []float64, n int) []int {
	ix := make([]int, len(s))
	for i := range ix {
		ix[i] = i
	}
	sort.SliceStable(ix, func(i, j int) bool { return s[ix[i]] > s[ix[j]] })
	return ix[:min(n, len(ix))]
}

type lesson struct {
	task  string
	signs [][signs]float64
	right []int
}

// learn moves the weights towards what would have found the files of past changes, and never far from where it started:
// few lessons change little.
func learn(from [signs]float64, l []lesson, rounds int, hold float64) [signs]float64 {
	w := from
	if len(l) == 0 {
		return w
	}
	var speed [signs]float64
	for range rounds {
		var g [signs]float64
		var mu sync.Mutex
		var wg sync.WaitGroup
		for part := range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var own [signs]float64
				for n := part; n < len(l); n += 4 {
					x := l[n]
					s, m := make([]float64, len(x.signs)), math.Inf(-1)
					for i := range x.signs {
						for k, v := range x.signs[i] {
							s[i] += v * w[k]
						}
						m = max(m, s[i])
					}
					sum := 0.0
					for i := range s {
						s[i] = math.Exp(s[i] - m)
						sum += s[i]
					}
					for i := range s {
						for k, v := range x.signs[i] {
							own[k] -= s[i] / sum * v
						}
					}
					for _, i := range x.right {
						for k, v := range x.signs[i] {
							own[k] += v / float64(len(x.right))
						}
					}
				}
				mu.Lock()
				for k := range g {
					g[k] += own[k]
				}
				mu.Unlock()
			}()
		}
		wg.Wait()
		for k := range w {
			d := g[k]/float64(len(l)) - hold*(w[k]-from[k])/float64(len(l))
			speed[k] = 0.9*speed[k] + d
			w[k] += 0.25 * speed[k]
		}
	}
	return w
}

// lessons replays past changes: what the memory would have said before each of them, and what was really touched.
func (p *places) lessons(from, to int) []lesson {
	out := make([]lesson, max(0, min(to, len(p.past))-from))
	var wg sync.WaitGroup
	for part := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := part; n < len(out); n += 4 {
				c := p.past[from+n]
				var right []int
				for _, f := range c.files {
					if i, ok := p.at[f]; ok && !p.files[i].Test {
						right = append(right, i)
					}
				}
				if len(right) == 0 || len(right) > 8 || len(c.words) < 2 {
					continue
				}
				out[n] = lesson{c.task, p.look(c.task, from+n+1), right}
			}
		}()
	}
	wg.Wait()
	k := out[:0]
	for _, x := range out {
		if x.right != nil {
			k = append(k, x)
		}
	}
	return k
}

// partWords counts the words of every declaration on its own.
func partWords(src string, syms []Symbol) [][]wordCount {
	if len(syms) == 0 {
		return nil
	}
	l := strings.Split(src, "\n")
	out := make([][]wordCount, len(syms))
	for i, s := range syms {
		if s.Line < 1 || s.Line > len(l) {
			continue
		}
		if i > 200 {
			break
		}
		from, to := partOf(l, syms, i)
		out[i] = countWords(strings.Join(l[from:min(to, from+400)], "\n"))
	}
	return out
}
