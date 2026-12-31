package engine

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"revlock/internal/gitx"
)

// TestPack shows a pack for a real project: REVLOCK_PACK names a clone and REVLOCK_TASK what to do.
func TestPack(t *testing.T) {
	dir := os.Getenv("REVLOCK_PACK")
	if dir == "" {
		t.Skip("needs REVLOCK_PACK")
	}
	e := machine(t)
	r := &Repo{ID: "x", Path: dir, Main: dir, Name: "x", G: gitx.Git{Dir: dir}}
	ctx := context.Background()
	if _, err := e.DB.Exec(`INSERT INTO repos(id,local_path,name,created_at) VALUES('x',?,'x',0)`, dir); err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	m, err := e.Study(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("studied in %s: %d changes, asked %d, first %d, five %d, plain %d, %v", time.Since(at), m.Changes, m.Asked, m.First, m.Five, m.Plain, m.Signs)
	for range 2 {
		at = time.Now()
		s, err := e.Pack(ctx, r, os.Getenv("REVLOCK_TASK"), 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s\n%s", time.Since(at), s)
	}
	rows, _ := e.DB.Rows(ctx, `SELECT * FROM saved`)
	t.Log(rows)
}

// TestPackSpares measures how much less there is to read: REVLOCK_HISTORY names a folder with clones. The descriptions of
// the newest changes are the tasks, and the whole is the files the pack shows parts of.
func TestPackSpares(t *testing.T) {
	dir := os.Getenv("REVLOCK_HISTORY")
	if dir == "" {
		t.Skip("needs REVLOCK_HISTORY")
	}
	e, ctx := machine(t), context.Background()
	ds, _ := os.ReadDir(dir)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var given, whole, packs int
	var each []float64
	gate := make(chan bool, 3)
	for _, d := range ds {
		if !d.IsDir() || strings.HasSuffix(d.Name(), ".tree") {
			continue
		}
		wg.Go(func() {
			gate <- true
			defer func() { <-gate }()
			p := filepath.Join(dir, d.Name())
			r := &Repo{ID: d.Name(), Path: p, Main: p, Name: d.Name(), G: gitx.Git{Dir: p}}
			mu.Lock()
			_, err := e.DB.Exec(`INSERT INTO repos(id,local_path,name,created_at) VALUES(?,?,?,0)`, r.ID, p, r.ID)
			mu.Unlock()
			if err != nil {
				t.Error(err)
				return
			}
			out, err := r.G.Run(ctx, nil, nil, "log", "--no-merges", "-n", "40", "--format=%s")
			if err != nil {
				t.Error(d.Name(), err)
				return
			}
			var took time.Duration
			n := 0
			for i, s := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				at := time.Now()
				if _, err := e.Pack(ctx, r, s, 0); err == nil {
					n++
				}
				if i > 0 {
					took += time.Since(at)
				}
			}
			var g, w, times int
			e.DB.QueryRow(`SELECT COALESCE(SUM(given),0),COALESCE(SUM(whole),0),COALESCE(SUM(times),0) FROM saved WHERE repo_id=? AND what='pack'`, r.ID).Scan(&g, &w, &times)
			mu.Lock()
			defer mu.Unlock()
			given, whole, packs = given+g, whole+w, packs+times
			each = append(each, 1-float64(g)/float64(max(1, w)))
			t.Logf("%-11s %d asked, %d with less: %7d instead of %8d, %.0f%% less, %s each", r.Name, n, times, g, w, 100*(1-float64(g)/float64(max(1, w))), took/time.Duration(max(1, n-1)))
		})
	}
	wg.Wait()
	sort.Float64s(each)
	t.Logf("all: %d packs, %d instead of %d, %.1f%% less, the middle project %.1f%%", packs, given, whole, 100*(1-float64(given)/float64(whole)), 100*each[len(each)/2])
}
