package engine

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"revlock/internal/gitx"
)

// TestMemory measures the task pack on real projects: REVLOCK_HISTORY names a folder with clones. The code is read as it
// stood before the last changes, and each of these changes is then asked about by its description alone.
func TestMemory(t *testing.T) {
	dir := os.Getenv("REVLOCK_HISTORY")
	if dir == "" {
		t.Skip("needs REVLOCK_HISTORY")
	}
	ctx := context.Background()
	ds, _ := os.ReadDir(dir)
	type set struct {
		name        string
		p           *places
		train, test []lesson
		asked       []string
	}
	var sets []*set
	var wg sync.WaitGroup
	var mu sync.Mutex
	gate := make(chan bool, 4)
	for _, d := range ds {
		if !d.IsDir() || strings.HasSuffix(d.Name(), ".tree") {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			gate <- true
			defer func() { <-gate }()
			g := gitx.Git{Dir: filepath.Join(dir, d.Name())}
			b, h := oldBrain(t, ctx, g, filepath.Join(dir, d.Name()+".tree"), 250)
			if b == nil {
				return
			}
			p := newPlaces(b, h.past)
			cut := 0
			for cut < len(h.past) && cut < h.cut {
				cut++
			}
			s := &set{name: d.Name(), p: p, test: p.lessons(0, cut), train: p.lessons(cut, cut+250)}
			mu.Lock()
			defer mu.Unlock()
			sets = append(sets, s)
			t.Logf("%-11s %5d files %5d past changes, asked about %d, learns from %d", s.name, len(p.files), len(h.past)-cut, len(s.test), len(s.train))
		}()
	}
	wg.Wait()
	sort.Slice(sets, func(i, j int) bool { return sets[i].name < sets[j].name })
	score := func(w [signs]float64, l []lesson, p *places) (hit1, hit5, rec5, rec10 float64) {
		q := *p
		q.weight = w
		for _, x := range l {
			o := best(q.sum(x.signs), 10)
			a, b := 0, 0
			for i, f := range o {
				if hasInt(x.right, f) {
					if i == 0 {
						hit1++
					}
					if i < 5 {
						a++
					}
					b++
				}
			}
			if a > 0 {
				hit5++
			}
			rec5 += float64(a) / float64(min(5, len(x.right)))
			rec10 += float64(b) / float64(min(10, len(x.right)))
		}
		n := math.Max(1, float64(len(l)))
		return hit1 / n, hit5 / n, rec5 / n, rec10 / n
	}
	var all []lesson
	for _, s := range sets {
		all = append(all, s.train[:min(len(s.train), 120)]...)
	}
	world := learn(general, all, 150, 0)
	t.Logf("learned from all: %.2f", world)
	only := func(ks ...int) (w [signs]float64) {
		for _, k := range ks {
			w[k] = 1
		}
		return
	}
	names := []string{"words only", "general", "learned elsewhere", "learned here too"}
	total := make([][4]float64, len(names))
	for _, s := range sets {
		var other []lesson
		for _, o := range sets {
			if o != s {
				other = append(other, o.train[:min(len(o.train), 80)]...)
			}
		}
		away := learn(general, other, 120, 0)
		here := learn(away, s.train, 80, 30)
		for i, w := range [][signs]float64{only(byBody, byName, byPath), general, away, here} {
			a, b, c, d := score(w, s.test, s.p)
			for k, v := range []float64{a, b, c, d} {
				total[i][k] += v / float64(len(sets))
			}
			if i != 0 && i != 3 {
				continue
			}
			t.Logf("%-11s %-18s first %.2f  among 5 %.2f  found of 5 %.2f  of 10 %.2f", s.name, names[i], a, b, c, d)
		}
	}
	for i, x := range total {
		t.Logf("ALL %-18s first %.3f  among 5 %.3f  found of 5 %.3f  of 10 %.3f", names[i], x[0], x[1], x[2], x[3])
	}
}

type oldHistory struct {
	past []change
	cut  int
}

// oldBrain reads the project as it stood n changes ago, together with the whole history.
func oldBrain(t *testing.T, ctx context.Context, g gitx.Git, tree string, n int) (*Brain, *oldHistory) {
	out, err := g.Run(ctx, nil, nil, "-c", "core.quotePath=false", "log", "--no-merges", "--first-parent", "-n", "3000", "--format=%x01%H%x1f%an%x1f%ct%x1f%s", "--name-only")
	if err != nil {
		t.Log(g.Dir, err)
		return nil, nil
	}
	recs := strings.Split(string(out), "\x01")[1:]
	if n > len(recs)/3 {
		n = len(recs) / 3
	}
	h := &oldHistory{}
	at := ""
	for i, r := range recs {
		l := strings.Split(strings.TrimSpace(r), "\n")
		f := strings.SplitN(l[0], "\x1f", 4)
		if i == n {
			at, h.cut = f[0], len(h.past)
		}
		var files []string
		for _, x := range l[1:] {
			if x = strings.TrimSpace(x); x != "" {
				files = append(files, x)
			}
		}
		var tm int64
		json.Unmarshal([]byte(f[2]), &tm)
		if w := wordsIn(f[3]); len(files) > 0 && len(files) <= 30 && len(w) > 0 {
			h.past = append(h.past, change{f[0], f[3], w, files, tm})
		}
	}
	if _, err := os.Stat(tree); err != nil {
		if _, err := g.Run(ctx, nil, nil, "worktree", "add", "--detach", tree, at); err != nil {
			t.Log(err)
			return nil, nil
		}
	}
	b := &Brain{Files: map[string]*BrainFile{}}
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(tree, p)
		if generated.MatchString(rel) || langs[strings.ToLower(filepath.Ext(rel))] == "" {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil || len(src) > brainMaxSize {
			return nil
		}
		x := parseFile(rel, src)
		b.Files[rel] = &BrainFile{Path: rel, Area: area(rel), Test: isTest(rel), Lines: x.lines, Symbols: x.symbols, src: x}
		return nil
	})
	b.connect(tree)
	return b, h
}

var _ = sort.Ints
