package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStarters(t *testing.T) {
	ctx := context.Background()
	e, _, _ := two(t)
	t.Setenv("HOME", t.TempDir())
	try := map[string][]string{"site": {"node", "--test"}, "app": {"node", "--test"}, "tool": {"python3", "-m", "unittest"}, "api": {"go", "test", "./..."}, "empty": nil}
	for k, c := range try {
		im, err := e.Begin(ctx, k, `My "tea" & <co> `+k, "Sells tea.", nil)
		if err != nil {
			t.Fatal(k, err)
		}
		r, err := e.ByID(ctx, im.ID)
		if err != nil || r.Cfg == nil || im.Commits != 1 {
			t.Fatal(k, err, im)
		}
		b, _ := os.ReadFile(filepath.Join(r.Path, "README.md"))
		if !strings.Contains(string(b), "Sells tea.") {
			t.Fatal(k, string(b))
		}
		if s, _ := r.G.Out(ctx, "status", "--porcelain"); s != "" {
			t.Fatal(k, s)
		}
		if c == nil {
			continue
		}
		if _, err := exec.LookPath(c[0]); err != nil {
			t.Log(k, "not tried:", err)
			continue
		}
		x := exec.Command(c[0], c[1:]...)
		x.Dir = r.Path
		if b, err := x.CombinedOutput(); err != nil {
			t.Fatal(k, string(b))
		}
	}
	if _, err := e.Begin(ctx, "nothing", "x", "", nil); err == nil {
		t.Fatal("made something unknown")
	}
	if _, err := e.Begin(ctx, "site", " ", "", nil); err == nil {
		t.Fatal("made something without a name")
	}
}
