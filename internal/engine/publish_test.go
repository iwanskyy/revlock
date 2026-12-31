package engine

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestPublish(t *testing.T) {
	e, r, _ := two(t)
	ctx := t.Context()
	if _, err := e.SaveDoc(ctx, r, "", "Home", "Hello [[Home]]"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Publish(ctx, r, nil); err == nil {
		t.Fatal("published with nowhere to publish to")
	}
	bare := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	if _, err := r.G.Run(ctx, nil, nil, "remote", "add", "origin", bare); err != nil {
		if _, err = r.G.Run(ctx, nil, nil, "remote", "set-url", "origin", bare); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := r.G.Status(ctx)
	branch := r.G.Branch(ctx)
	read := func(spec string) string {
		b, err := exec.Command("git", "--git-dir", bare, "show", spec).CombinedOutput()
		if err != nil {
			t.Fatal(string(b))
		}
		return string(b)
	}
	for range 2 { // the second time goes on top of the first
		if n, _, err := e.Publish(ctx, r, nil); err != nil || n != 1 {
			t.Fatal(n, err)
		}
	}
	if !strings.Contains(read("gh-pages:index.html"), "Hello") {
		t.Fatal("no page")
	}
	read("gh-pages:.nojekyll")
	after, _ := r.G.Status(ctx)
	if len(after) != len(before) || r.G.Branch(ctx) != branch {
		t.Fatal("the person's work was touched", before, after)
	}
	// Somebody's own website stays.
	other := t.TempDir()
	os.WriteFile(other+"/index.html", []byte("mine"), 0o644)
	sh := "cd " + other + " && git init -q && git add . && git -c user.name=a -c user.email=a@b commit -qm a && git push -qf " + bare + " HEAD:refs/heads/gh-pages"
	if out, err := exec.Command("sh", "-c", sh).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	if _, _, err := e.Publish(ctx, r, nil); err == nil || !strings.Contains(err.Error(), "did not make") {
		t.Fatal(err)
	}
	if read("gh-pages:index.html") != "mine" {
		t.Fatal("overwritten")
	}
}
