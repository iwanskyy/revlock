package engine

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"revlock/internal/scan"
)

// Leak is a password or key that was found, and whether the project still holds it or only its past does.
type Leak struct {
	scan.Finding
	Old bool `json:"old"` // no longer in the current files, but anybody with the history can read it
	New bool `json:"new"` // in a file that is not committed yet
}

// Leaks is the result of a look through everything: the files as they are, and every version there ever was.
type Leaks struct {
	Files int         `json:"files"` // versions of files that were looked at
	Took  float64     `json:"took"`  // seconds
	Sure  []Leak      `json:"sure"`
	Look  []Leak      `json:"look"`
	Rest  []Leak      `json:"rest"`   // unlikely, but nothing is kept from the person
	Know  int         `json:"taught"` // decisions of a person it learned from here
	Holes []scan.Hole `json:"holes"`
}

func (e *Engine) Leaks(ctx context.Context, r *Repo) (*Leaks, error) {
	begin := time.Now()
	out, err := r.G.Run(ctx, nil, nil, "rev-list", "--objects", "--all")
	if err != nil {
		return nil, err
	}
	var l []blob
	for _, x := range strings.Split(string(out), "\n") {
		if sha, p, ok := strings.Cut(x, " "); ok && p != "" {
			l = append(l, blob{sha, p})
		}
	}
	res := &Leaks{Files: len(l), Sure: []Leak{}, Look: []Leak{}, Rest: []Leak{}, Holes: []scan.Hole{}}
	old, err := e.scanBlobs(ctx, r, l)
	if err != nil {
		return nil, err
	}
	// The files as they lie in the folder, with what is not committed yet and not left out on purpose.
	list, err := r.G.Run(ctx, nil, nil, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	here, tracked := map[string]scan.Finding{}, map[string]bool{}
	if t, err := r.G.Run(ctx, nil, nil, "ls-files", "-z"); err == nil {
		for _, n := range strings.Split(string(t), "\x00") {
			tracked[n] = true
		}
	}
	names := strings.Split(strings.TrimRight(string(list), "\x00"), "\x00")
	slices.Sort(names)
	names = slices.Compact(names)
	type looked struct {
		read  bool
		keys  []scan.Finding
		holes []scan.Hole
	}
	all, next := make([]looked, len(names)), atomic.Int64{}
	var wg sync.WaitGroup
	for range runtime.NumCPU() { // every core looks through files of its own
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(names) && ctx.Err() == nil; i = int(next.Add(1)) - 1 {
				n := names[i]
				p := filepath.Join(r.Path, filepath.FromSlash(n))
				if st, err := os.Lstat(p); n == "" || err != nil || !st.Mode().IsRegular() || st.Size() > scan.MaxFile {
					continue
				}
				if b, err := os.ReadFile(p); err == nil {
					all[i] = looked{true, scan.Secrets(n, b), scan.Holes(n, b)}
				}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, x := range all {
		if x.read {
			res.Files++
		}
		for _, f := range x.keys {
			here[f.ID] = f
		}
		for _, h := range x.holes {
			if h.Kind != "file" || tracked[names[i]] {
				res.Holes = append(res.Holes, h)
			}
		}
	}
	past := map[string]scan.Finding{}
	for _, f := range old {
		if _, ok := here[f.ID]; !ok {
			past[f.ID] = f
		}
	}
	committed := map[string]bool{}
	for _, f := range old {
		committed[f.ID] = true
	}
	for i, m := range []map[string]scan.Finding{here, past} {
		var fs []scan.Finding
		for _, f := range m {
			fs = append(fs, f)
		}
		stop, look, rest := e.judge(r, fs)
		for _, f := range stop {
			res.Sure = append(res.Sure, Leak{f, i == 1, !committed[f.ID]})
		}
		for _, f := range look {
			res.Look = append(res.Look, Leak{f, i == 1, !committed[f.ID]})
		}
		for _, f := range rest {
			res.Rest = append(res.Rest, Leak{f, i == 1, !committed[f.ID]})
		}
	}
	for _, x := range [][]Leak{res.Sure, res.Look, res.Rest} {
		sort.Slice(x, func(i, j int) bool {
			if x[i].Old != x[j].Old {
				return x[j].Old
			}
			if x[i].Score != x[j].Score {
				return x[i].Score > x[j].Score
			}
			return x[i].Path+strconv.Itoa(x[i].Line+1e6) < x[j].Path+strconv.Itoa(x[j].Line+1e6)
		})
	}
	if t, err := e.Trust(); err == nil {
		res.Know = len(t.Lessons[r.ID])
	}
	res.Took = time.Since(begin).Seconds()
	return res, nil
}

// newHoles lists the places a change opens, where a key gets out without being written in the code.
func (r *Repo) newHoles(ctx context.Context, from, to string) ([]scan.Hole, error) {
	out, err := r.G.Run(ctx, nil, nil, "diff", "--no-renames", "--diff-filter=AM", "--name-only", "-z", from, to)
	if err != nil {
		return nil, err
	}
	var files, ask []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" && !strings.Contains(f, "\n") && len(files) < 500 {
			files = append(files, f)
			ask = append(ask, from+":"+f, to+":"+f)
		}
	}
	if len(files) == 0 {
		return nil, nil
	}
	b, err := r.batch(ctx, ask)
	if err != nil {
		return nil, err
	}
	var l []scan.Hole
	for i, f := range files {
		was := map[string]bool{}
		for _, h := range scan.Holes(f, b[2*i]) {
			was[h.Kind+h.Text] = true
		}
		for _, h := range scan.Holes(f, b[2*i+1]) {
			if !was[h.Kind+h.Text] {
				l = append(l, h)
			}
		}
	}
	return l, nil
}
