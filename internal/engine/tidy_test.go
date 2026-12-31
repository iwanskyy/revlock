package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTidy(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	w := func(n, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(r.Path, n)), 0o755)
		os.WriteFile(filepath.Join(r.Path, n), []byte(s), 0o644)
	}
	sum := func(name, v string) string {
		return "function " + name + "(" + v + "s) {\n  let total = 0;\n  for (const " + v + " of " + v + "s) {\n    if (" + v + ".free) continue;\n    total += " + v + ".price * " + v + ".amount;\n    if (" + v + ".gift) total -= " + v + ".gift * 2;\n  }\n  return Math.round(total * 100) / 100;\n}\n"
	}
	w("src/a.js", sum("basketTotal", "item")+"console.log(basketTotal([]))\n")
	w("src/b.js", sum("orderTotal", "line")+"console.log(orderTotal([]))\nfunction nobodyCalls(a) {\n  return a + 1\n}\nexport function GET(q) {\n  return q.url\n}\n")
	w("src/long.py", strings.Repeat("x = 1\n", 1300))
	sh(t, r.Path, "git add . && git commit -qm more && git branch done && git branch kept && git checkout -q kept && echo 1 > z && git add z && git commit -qm z && git checkout -q main")
	d := must[*Tidying](t)(e.Tidy(ctx, r))
	by := map[string]*Mess{}
	for _, m := range d.Mess {
		if by[m.Kind] != nil {
			t.Fatalf("%s twice: %+v", m.Kind, m)
		}
		by[m.Kind] = m
	}
	if m := by["twice"]; m == nil || len(m.Where) != 2 || m.Where[0] != "basketTotal in src/a.js:1" {
		t.Fatalf("%+v", m)
	}
	if m := by["unused"]; m == nil || m.Title != "Nothing uses “nobodyCalls”" {
		t.Fatalf("%+v", m)
	}
	if by["long"] == nil || by["branches"] == nil || strings.Join(by["branches"].Where, " ") != "done" || len(d.Mess) != 4 {
		t.Fatalf("%+v", by)
	}
	if e.TidyDue(ctx, r) {
		t.Fatal("it would look all the time")
	}
	if err := e.TidyLeave(ctx, r, by["long"].Key); err != nil {
		t.Fatal(err)
	}
	if d = must[*Tidying](t)(e.Tidy(ctx, r)); len(d.Mess) != 3 || d.Left != 1 {
		t.Fatalf("%+v", d)
	}
	o := must[*Object](t)(e.TidyIssue(ctx, r, "t", by["twice"].Key))
	if again := must[*Object](t)(e.TidyIssue(ctx, r, "t", by["twice"].Key)); again.ID != o.ID || o.Fields["points"] == "" {
		t.Fatal("two tasks for one thing")
	}
	if _, err := e.TidyIssue(ctx, r, "t", by["branches"].Key); err == nil {
		t.Fatal("an agent was sent to remove branches")
	}
	gone := must[[]string](t)(e.ClearLeftovers(ctx, r, []string{"done", "kept", "main"}))
	if len(gone) != 1 || strings.Contains(sh(t, r.Path, "git branch"), "done") || !strings.Contains(sh(t, r.Path, "git branch"), "kept") {
		t.Fatal(gone)
	}
}

// How long a look takes on a real project, when somebody names one.
func TestTidyReal(t *testing.T) {
	dir := os.Getenv("REVLOCK_TIDY")
	if dir == "" {
		t.Skip("REVLOCK_TIDY is not set")
	}
	ctx, e := context.Background(), machine(t)
	d := t.TempDir()
	sh(t, d, "git clone -q --no-hardlinks '"+dir+"' x")
	r := must[*Repo](t)(e.Open(ctx, filepath.Join(d, "x")))
	l := must[*Tidying](t)(e.Tidy(ctx, r))
	for _, m := range l.Mess {
		t.Logf("%s %s\n  %s", m.Kind, m.Title, strings.Join(m.Where, "\n  "))
	}
}
