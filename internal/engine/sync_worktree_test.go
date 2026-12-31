package engine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"revlock/internal/gitx"
)

type syncWorktreePair struct {
	a, b   *Engine
	ra, rb *Repo
	path   string
	branch string
}

func newSyncWorktreePair(t *testing.T, where string) syncWorktreePair {
	t.Helper()
	ctx := context.Background()
	_, rem := newStore(t)
	a := machine(t)
	ra := project(t, a, rem, "")
	sh(t, ra.Path, "echo 'shared notes' > notes.txt && git add notes.txt && git commit -qm notes")
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true}))
	b := machine(t)
	inv := must[*Invite](t)(ParseInvite(must[string](t)(a.Invite(ctx, ra, false))))
	dir := filepath.Join(t.TempDir(), "clone")
	if err := b.Clone(ctx, inv, dir); err != nil {
		t.Fatal(err)
	}
	rb := must[*Repo](t)(b.Open(ctx, dir))
	p := syncWorktreePair{a: a, b: b, ra: ra, rb: rb, path: dir, branch: "main"}
	switch where {
	case "linked":
		p.path, p.branch = filepath.Join(t.TempDir(), "topic worktree"), "topic"
		sh(t, rb.Path, fmt.Sprintf("git worktree add -q -b topic %q", p.path))
		sh(t, ra.Path, "git switch -qc topic")
	case "unopened":
		p.branch = "topic"
		sh(t, rb.Path, "git branch topic")
		sh(t, ra.Path, "git switch -qc topic")
	}
	return p
}

func (p syncWorktreePair) push(t *testing.T) string {
	t.Helper()
	commit(t, p.ra, "good remote\n")
	must[*SyncResult](t)(p.a.Sync(context.Background(), p.ra, SyncOpts{Push: true}))
	return must[string](t)(p.ra.G.Commit(context.Background(), "HEAD"))
}

func TestSyncCheckedOutWorktree(t *testing.T) {
	for _, where := range []string{"current", "linked", "unopened"} {
		t.Run(where, func(t *testing.T) {
			ctx := context.Background()
			p := newSyncWorktreePair(t, where)
			before := must[string](t)(p.rb.G.Commit(ctx, "HEAD"))
			want := p.push(t)
			res := must[*SyncResult](t)(p.b.Sync(ctx, p.rb, SyncOpts{}))
			if !slices.Contains(res.Pulled, p.branch) {
				t.Errorf("fast-forwarded branch not reported: %+v", res)
			}
			if got := must[string](t)(p.rb.G.Commit(ctx, p.branch)); got != want {
				t.Errorf("branch = %s, want %s", got, want)
			}
			g := gitx.Git{Dir: p.path}
			wantFile := "good remote\n"
			if where == "unopened" {
				wantFile = "good one\n"
			}
			if got := must[[]byte](t)(os.ReadFile(filepath.Join(p.path, "code.txt"))); string(got) != wantFile {
				t.Errorf("worktree file = %q, want %q", got, wantFile)
			}
			if status := must[string](t)(g.Out(ctx, "status", "--porcelain")); status != "" {
				t.Errorf("phantom changes after sync: %q", status)
			}
			if where != "current" && must[string](t)(p.rb.G.Commit(ctx, "HEAD")) != before {
				t.Error("sync moved the unrelated current branch")
			}
		})
	}
}

func TestSyncLeavesDirtyWorktreeUntouched(t *testing.T) {
	for _, where := range []string{"current", "linked"} {
		for _, dirty := range []string{"unstaged-overlap", "staged-overlap", "unstaged-unrelated", "staged-unrelated", "untracked", "staged-and-unstaged"} {
			t.Run(where+"/"+dirty, func(t *testing.T) {
				ctx := context.Background()
				p := newSyncWorktreePair(t, where)
				p.push(t)
				file := "code.txt"
				if strings.Contains(dirty, "unrelated") {
					file = "notes.txt"
				} else if dirty == "untracked" {
					file = "draft.txt"
				}
				if err := os.WriteFile(filepath.Join(p.path, file), []byte("unsaved work\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(dirty, "staged") {
					sh(t, p.path, "git add "+file)
				}
				if dirty == "staged-and-unstaged" {
					if err := os.WriteFile(filepath.Join(p.path, file), []byte("more unsaved work\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				g := gitx.Git{Dir: p.path}
				head := must[string](t)(g.Commit(ctx, "HEAD"))
				status := must[string](t)(g.Out(ctx, "status", "--porcelain"))
				indexPath := must[string](t)(g.Out(ctx, "rev-parse", "--path-format=absolute", "--git-path", "index"))
				index := must[[]byte](t)(os.ReadFile(indexPath))
				files := map[string][]byte{}
				for _, name := range []string{"code.txt", "notes.txt", file} {
					files[name] = must[[]byte](t)(os.ReadFile(filepath.Join(p.path, name)))
				}

				_, err := p.b.Sync(ctx, p.rb, SyncOpts{})
				if err == nil || !strings.Contains(err.Error(), p.path) || !strings.Contains(err.Error(), p.branch) {
					t.Errorf("want error identifying dirty branch and worktree, got %v", err)
				}
				if got := must[string](t)(g.Commit(ctx, "HEAD")); got != head {
					t.Errorf("dirty worktree HEAD moved: %s -> %s", head, got)
				}
				if got := must[string](t)(g.Out(ctx, "status", "--porcelain")); got != status {
					t.Errorf("dirty status changed: %q -> %q", status, got)
				}
				if got := must[[]byte](t)(os.ReadFile(indexPath)); !bytes.Equal(got, index) {
					t.Error("dirty worktree index changed")
				}
				for name, want := range files {
					if got := must[[]byte](t)(os.ReadFile(filepath.Join(p.path, name))); !bytes.Equal(got, want) {
						t.Errorf("dirty worktree file %s changed: %q -> %q", name, want, got)
					}
				}
				// Once the person saves their work, a retry can apply the waiting commit.
				sh(t, p.path, "git reset --hard -q && git clean -fdq")
				res := must[*SyncResult](t)(p.b.Sync(ctx, p.rb, SyncOpts{}))
				if !slices.Contains(res.Pulled, p.branch) {
					t.Errorf("retry did not pull saved branch: %+v", res)
				}
				if got := must[[]byte](t)(os.ReadFile(filepath.Join(p.path, "code.txt"))); string(got) != "good remote\n" {
					t.Errorf("retry did not update files: %q", got)
				}
			})
		}
	}
}

func TestSyncLeavesUnavailableWorktreeBranchUntouched(t *testing.T) {
	ctx := context.Background()
	p := newSyncWorktreePair(t, "linked")
	before := must[string](t)(p.rb.G.Commit(ctx, p.branch))
	p.push(t)
	if err := os.RemoveAll(p.path); err != nil {
		t.Fatal(err)
	}
	if _, err := p.b.Sync(ctx, p.rb, SyncOpts{}); err == nil || !strings.Contains(err.Error(), p.path) {
		t.Errorf("want error identifying unavailable worktree, got %v", err)
	}
	if got := must[string](t)(p.rb.G.Commit(ctx, p.branch)); got != before {
		t.Errorf("branch with unavailable worktree moved: %s -> %s", before, got)
	}
}

func TestLiveSyncLeavesLinkedWorktreeUntouched(t *testing.T) {
	ctx := context.Background()
	p := newSyncWorktreePair(t, "linked")
	before := must[string](t)(p.rb.G.Commit(ctx, p.branch))
	p.push(t)
	if err := os.WriteFile(filepath.Join(p.path, "code.txt"), []byte("unsaved work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := must[*SyncResult](t)(p.b.Sync(ctx, p.rb, SyncOpts{Live: true}))
	if len(res.Pulled) != 0 {
		t.Errorf("live sync reported code movement: %+v", res)
	}
	if got := must[string](t)(p.rb.G.Commit(ctx, p.branch)); got != before {
		t.Errorf("live sync moved linked branch: %s -> %s", before, got)
	}
	if got := must[[]byte](t)(os.ReadFile(filepath.Join(p.path, "code.txt"))); string(got) != "unsaved work\n" {
		t.Errorf("live sync changed unsaved work: %q", got)
	}
}
