package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"revlock/internal/gitx"
)

func TestLookWritesNothingAndSkipIsKept(t *testing.T) {
	e, home := importEngine(t)
	ctx := context.Background()
	dir := filepath.Join(home, "code", "shop")
	write(t, dir, map[string]string{"package.json": "{}", "src/a.ts": "1", "src/b/c.ts": "1", "old stuff/x.md": "1", "raw[1]/y.png": "1", ".gitignore": "logs/\n!old stuff/\n", "logs/a.txt": "1", ".env": "K=1", "node_modules/x/i.js": "1"})
	p, err := e.Look(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Fatal("looking started a history")
	}
	if _, err := os.Stat(filepath.Join(dir, "revlock.toml")); err == nil {
		t.Fatal("looking wrote revlock.toml")
	}
	var names, out []string
	for _, x := range p.Items {
		names = append(names, x.Path+"="+x.What)
	}
	for _, x := range p.Out {
		out = append(out, x.Path+"="+x.Why)
	}
	if got := strings.Join(names, "|"); got != "old stuff=Texts|raw[1]=Pictures|src=TypeScript code|.gitignore=What git leaves out|package.json=Packages and commands" || !p.First || p.Files != 6 {
		t.Fatalf("%s %+v", got, p)
	}
	if got := strings.Join(out, "|"); !strings.Contains(got, ".env=may hold passwords") || !strings.Contains(got, "logs/=the project's own") || !strings.Contains(got, "node_modules/=installed") {
		t.Fatal(got)
	}
	if n, _ := e.DB.Rows(ctx, `SELECT id FROM repos`); len(n) != 0 {
		t.Fatal("looking added the project")
	}
	for _, bad := range []string{"../x", "/etc", "a\nb", "", "a/../b"} {
		if _, err := e.Import(ctx, dir, Choice{Skip: []string{bad}}, nil); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	im, err := e.Import(ctx, dir, Choice{Skip: []string{"old stuff", "raw[1]", "src/b"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := (gitx.Git{Dir: dir}).Out(ctx, "ls-files"); got != ".gitignore\npackage.json\nrevlock.toml\nsrc/a.ts" {
		t.Fatalf("committed %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "raw[1]", "y.png")); err != nil {
		t.Fatal("a file that was not chosen is gone")
	}
	if p, _ = e.Look(ctx, dir); p.Repo != im.ID || p.Kind != "git" || p.Commits != 1 || !p.Toml {
		t.Fatalf("%+v", p)
	}
}

func TestHideAndRemove(t *testing.T) {
	e, home := importEngine(t)
	ctx := context.Background()
	dir := filepath.Join(home, "app")
	write(t, dir, map[string]string{"go.mod": "module x\n", "a.go": "package x\n", "docs/es/i.md": "# a\n", "docs/en/i.md": "# a\n"})
	g := gitx.Git{Dir: dir}
	for _, a := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "a"}, {"config", "user.email", "a@b.c"}, {"add", "-A"}, {"commit", "-qm", "one"}} {
		if _, err := g.Out(ctx, a...); err != nil {
			t.Fatal(err)
		}
	}
	if in, err := e.Has(ctx, dir); in || err != nil {
		t.Fatal("a project nobody added counts as added", err)
	}
	im, err := e.Import(ctx, dir, Choice{Skip: []string{"docs/es"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.ByID(ctx, im.ID)
	m, err := e.BrainMap(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range m.Files {
		if strings.HasPrefix(f.Path, "docs/es") {
			t.Fatal("a hidden folder is on the map")
		}
	}
	if l, _ := g.Out(ctx, "ls-files", "docs/es"); l == "" {
		t.Fatal("hiding changed the history")
	}
	l, err := e.Folders(ctx, r)
	if err != nil || len(l) == 0 || l[0].Path != "docs" || l[0].Hidden || l[0].Inside[0].Hidden || !l[0].Inside[1].Hidden {
		t.Fatalf("%+v %v", l, err)
	}
	if err := e.Remove(ctx, im.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Open(ctx, dir); !errors.Is(err, ErrLetGo) {
		t.Fatal("a project that was taken out came back by itself", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "revlock.toml")); err != nil {
		t.Fatal(err)
	}
	if again, err := e.Import(ctx, dir, Choice{}, nil); err != nil || again.ID != im.ID {
		t.Fatal(again, err)
	}
}

func TestDiffFilesListsEverything(t *testing.T) {
	e, home := importEngine(t)
	ctx := context.Background()
	dir := filepath.Join(home, "app")
	write(t, dir, map[string]string{"a b.txt": "1\n2\n", "z/c.txt": "1\n"})
	im, err := e.Import(ctx, dir, Choice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.ByID(ctx, im.ID)
	l, err := e.DiffFiles(ctx, r, DiffOpts{Target: "HEAD", MaxBytes: 1})
	if err != nil || len(l) != 3 || l[0] != (Changed{"a b.txt", 2, 0}) || l[2].Path != "z/c.txt" {
		t.Fatalf("%+v %v", l, err)
	}
	g := gitx.Git{Dir: dir}
	g.Out(ctx, "mv", "a b.txt", "moved.txt")
	if l, err = e.DiffFiles(ctx, r, DiffOpts{}); err != nil || len(l) != 1 || l[0].Path != "moved.txt" {
		t.Fatalf("%+v %v", l, err)
	}
}
