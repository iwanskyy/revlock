package scan

import (
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"math"
	"slices"
	"sync"
)

// The judge learned from hundreds of thousands of places in public projects, twelve thousand of them real secrets that
// people had marked (scripts/judge.py), and it runs here, on this computer. It has two parts: small decision trees look at
// the shape of a value and throw out what is clearly nothing, and a small net reads the words around the rest.
//
//go:embed rules/judge.bin
var judgeBin []byte

type node struct {
	feature     int32 // -1 for a leaf
	left, right int32
	value       float32 // the limit, or the leaf's vote
}

type judge struct {
	base     float32
	maybe    float32 // from here on it is shown when somebody asks for everything
	note     float32 // … it is worth a look
	sure     float32 // … it is certain enough to stop work
	pass     float32 // what the trees let through to the net, as odds
	features int
	trees    []node // one after the other
	roots    []int32
	d, h, h2 int
	mean     []float32
	scale    []float32
	a, b     layer // shape and words come together
	c, o     layer
	words    []int8 // d numbers for each word
	wordsBy  float32
	alone    []int8 // and one that counts directly
	aloneBy  float32
}

type layer struct{ w, b []float32 }

var theJudge = sync.OnceValue(func() *judge {
	j, b := &judge{}, judgeBin
	f := func() float32 { x := math.Float32frombits(binary.LittleEndian.Uint32(b)); b = b[4:]; return x }
	n := func() int { x := int(int16(binary.LittleEndian.Uint16(b))); b = b[2:]; return x }
	fs := func(n int) []float32 {
		l := make([]float32, n)
		for i := range l {
			l[i] = f()
		}
		return l
	}
	small := func(n int) []int8 {
		l := make([]int8, n)
		for i := range l {
			l[i] = int8(b[i])
		}
		b = b[n:]
		return l
	}
	j.base, j.maybe, j.note, j.sure, j.pass = f(), f(), f(), f(), f()
	j.features = n()
	for range n() {
		at := int32(len(j.trees))
		j.roots = append(j.roots, at)
		for range n() {
			x := node{int32(n()), at + int32(n()), at + int32(n()), f()}
			j.trees = append(j.trees, x)
		}
	}
	j.d, j.h, j.h2 = n(), n(), n()
	j.mean, j.scale = fs(j.features), fs(j.features)
	lay := func(from, to int) layer { return layer{fs(from * to), fs(to)} }
	j.a, j.b, j.c, j.o = lay(j.features, j.h), lay(j.d, j.h), lay(j.h, j.h2), lay(j.h2, 1)
	j.wordsBy, j.words = f(), small(wordSlots*j.d)
	j.aloneBy, j.alone = f(), small(wordSlots)
	return j
})

func (l layer) add(x, to []float32) {
	for i := range to {
		s := l.b[i]
		for k, w := range l.w[i*len(x) : (i+1)*len(x)] {
			s += w * x[k]
		}
		to[i] += s
	}
}

// quick asks the trees.
func (j *judge) quick(f []float32) float32 {
	s := j.base
	for k, i := range j.roots {
		if k >= 80 && k%20 == 0 && s < j.pass-1.6 { // so clear that the other trees cannot turn it round: none of 180,000 did
			break
		}
		t := &j.trees[i]
		for t.feature >= 0 {
			if f[t.feature] <= t.value {
				t = &j.trees[t.left]
			} else {
				t = &j.trees[t.right]
			}
		}
		s += t.value
	}
	return s
}

// read asks the net. near are the words around the place, each once.
func (j *judge) read(f []float32, near []uint16) float32 {
	var xb [320]float32
	x := xb[:len(f)]
	for i := range f {
		x[i] = min(max((f[i]-j.mean[i])*j.scale[i], -4), 4)
	}
	many := float32(math.Sqrt(float64(max(1, len(near)))))
	var eb [64]float32
	e := eb[:j.d]
	direct := float32(0)
	for _, w := range near {
		at := int(w) * j.d
		for i, v := range j.words[at : at+j.d] {
			e[i] += float32(v)
		}
		direct += float32(j.alone[w])
	}
	for i := range e {
		e[i] *= j.wordsBy / many
	}
	var zb, yb [128]float32
	z, y := zb[:j.h], yb[:j.h2]
	j.a.add(x, z)
	j.b.add(e, z)
	relu(z)
	j.c.add(z, y)
	relu(y)
	var out [1]float32
	j.o.add(y, out[:])
	return out[0] + direct*j.aloneBy/many
}

func relu(x []float32) {
	for i, v := range x {
		if v < 0 {
			x[i] = 0
		}
	}
}

func chance(odds float32) float32 { return float32(1 / (1 + math.Exp(-float64(odds)))) }
func odds(chance float32) float32 { return float32(math.Log(float64(chance) / float64(1-chance))) }

// once sorts and drops what is there twice.
func once(l []uint16) []uint16 {
	slices.Sort(l)
	return slices.Compact(l)
}

// Lesson is what stays of a decision a person made about a finding: how likely it was, what stood around it as numbers that
// cannot be turned back into text, and whether it was a real secret. The value itself is not in it.
type Lesson struct {
	What string  `json:"what"` // path:ID
	Real bool    `json:"real"`
	Odds float32 `json:"odds"`
	Near string  `json:"near"`
	At   int64   `json:"at"`
}

func (f *Finding) Lesson(real bool) Lesson {
	b := make([]byte, 0, 2*len(f.near))
	for _, w := range f.near {
		b = binary.LittleEndian.AppendUint16(b, w)
	}
	return Lesson{What: f.Path + ":" + f.ID, Real: real, Odds: f.odds, Near: base64.RawStdEncoding.EncodeToString(b)}
}

// Taught is what one project's lessons add up to.
type Taught struct {
	near []uint16
	pull [wordSlots]float32
	n    int
}

// Teach learns from the decisions of one project. The more a new place has in common with those a person decided about,
// the more it moves towards their answer. It is quick, and gives the same every time.
func Teach(l []Lesson) *Taught {
	const doubt = 0.1 // how little a single decision is believed
	type row struct {
		near []uint16
		by   float32
		odds float64
		goal float64
	}
	j := theJudge()
	var rows []row
	for _, x := range l {
		b, err := base64.RawStdEncoding.DecodeString(x.Near)
		if err != nil || len(b) < 2 {
			continue
		}
		r := row{odds: float64(x.Odds - odds(j.maybe))}
		for i := 0; i+1 < len(b); i += 2 {
			if w := binary.LittleEndian.Uint16(b[i:]); w < wordSlots {
				r.near = append(r.near, w)
			}
		}
		if r.near = once(r.near); len(r.near) == 0 {
			continue
		}
		r.by = float32(1 / math.Sqrt(float64(len(r.near))))
		if x.Real {
			r.goal = 1
		}
		rows = append(rows, r)
	}
	if len(rows) == 0 {
		return nil
	}
	n := len(rows)
	same := make([][]float64, n)
	for i := range rows {
		same[i] = make([]float64, n)
		for k := range rows {
			c, a, b := 0, rows[i].near, rows[k].near
			for x, y := 0, 0; x < len(a) && y < len(b); {
				switch {
				case a[x] < b[y]:
					x++
				case a[x] > b[y]:
					y++
				default:
					c, x, y = c+1, x+1, y+1
				}
			}
			same[i][k] = float64(c) * float64(rows[i].by) * float64(rows[k].by)
		}
	}
	// One decision after the other is brought into line with all the others, until nothing moves any more.
	pull := make([]float64, n)
	for range 100 {
		most := 0.0
		for i := range rows {
			z := rows[i].odds
			for k := range rows {
				z += same[i][k] * pull[k]
			}
			p := 1 / (1 + math.Exp(-z))
			step := (rows[i].goal - p - doubt*pull[i]) / (doubt + max(p*(1-p), 0.05)*same[i][i])
			step = min(max(step, -2), 2)
			pull[i] += step
			most = max(most, math.Abs(step))
		}
		if most < 1e-3 {
			break
		}
	}
	t := &Taught{n: n}
	for i, r := range rows {
		for _, w := range r.near {
			t.pull[w] += float32(pull[i]) * r.by
		}
	}
	return t
}

// Weigh judges a finding again with what the project taught. Keys of known services keep their place: only the exact value
// a person allowed is let through, never one that merely resembles it.
func (t *Taught) Weigh(f *Finding) {
	if t == nil || f.known || len(f.near) == 0 {
		return
	}
	s := float32(0)
	for _, w := range f.near {
		s += t.pull[w]
	}
	j := theJudge()
	z := chance(f.odds + s/float32(math.Sqrt(float64(len(f.near)))))
	f.Score = int(z * 100)
	was := f.Sure
	f.Sure = z >= j.sure && (was || !harmless.MatchString(f.Path))
	// What was certain without the lessons may become doubtful, but it is not hidden away.
	f.Maybe = !f.Sure && !was && z < j.note
}
