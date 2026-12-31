package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResultsCountWhatHappened(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	x := must[*Results](t)(e.Results(ctx, r))
	if x.Times != 0 || x.Whole != 0 || len(x.Days) != 30 || len(x.Guarded) != 0 || x.Memory != nil {
		t.Fatalf("%+v", x)
	}
	e.Saved(ctx, r, "code", 100, 1000)
	e.Saved(ctx, r, "code", 50, 500)
	e.Saved(ctx, r, "pack", 900, 4000)
	e.Saved(ctx, r, "log", 500, 500) // nothing was spared
	for range 3 {
		e.Guarded(ctx, r.ID, "key", "abc", "A private key in k.pem")
	}
	e.Guarded(ctx, r.ID, "key", "def", "A private key in l.pem")
	e.Guarded(ctx, r.ID, "host", "x.example", "x.example")
	e.Guarded(ctx, "another", "host", "y.example", "y.example")
	x = must[*Results](t)(e.Results(ctx, r))
	if x.Given != 1050 || x.Whole != 5500 || x.Times != 3 || len(x.Kinds) != 2 || x.Kinds[0].What != "pack" || x.Since == 0 {
		t.Errorf("%+v", x)
	}
	if d := x.Days[29]; d.Given != 1050 || d.Whole != 5500 || x.Days[28].Whole != 0 {
		t.Errorf("%+v", x.Days[27:])
	}
	things := map[string][2]int{}
	for _, g := range x.Guarded {
		things[g.What] = [2]int{g.Things, g.Times}
	}
	if things["key"] != [2]int{2, 4} || things["host"] != [2]int{1, 1} || len(things) != 2 {
		t.Errorf("%v", things)
	}
}

// What a person says about a finding is remembered, moves the next ones like it, and can be taken back.
func TestDecisionsTeach(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	line := func(v string) string { return "db_password = \"" + v + "\"\n" }
	names := []string{"one.py", "two.py", "three.py", "four.py"}
	for i, v := range []string{"vT9x" + "$kQ2mZr7", "Lp4w" + "#nB8cYt3", "hK6s" + "!dF1jRg5", "Wq3z" + "%mX7vTn2"} {
		os.WriteFile(filepath.Join(r.Path, names[i]), []byte(line(v)), 0o644)
	}
	find := func(n string) (Leak, string) {
		l := must[*Leaks](t)(e.Leaks(ctx, r))
		for k, x := range map[string][]Leak{"sure": l.Sure, "look": l.Look, "rest": l.Rest} {
			for _, f := range x {
				if f.Path == n {
					return f, k
				}
			}
		}
		return Leak{}, ""
	}
	last, _ := find("four.py")
	if last.ID == "" {
		t.Fatal("it was not found")
	}
	for _, n := range names[:3] {
		f, _ := find(n)
		if err := e.Grant(r, "secret "+f.Path+":"+f.ID); err != nil {
			t.Fatal(err)
		}
		e.Decided(ctx, r, []string{"secret " + f.Path + ":" + f.ID})
		if _, where := find(n); where != "" {
			t.Errorf("%s was allowed and is still in %s", n, where)
		}
	}
	if now, where := find("four.py"); now.Score >= last.Score || where == "" {
		t.Errorf("before %d, now %d in %q", last.Score, now.Score, where)
	}
	if x := must[*Results](t)(e.Results(ctx, r)); x.Lessons.Harmless != 3 {
		t.Errorf("%+v", x.Lessons)
	}
	b, _ := os.ReadFile(filepath.Join(e.Home, "trust.json"))
	if strings.Contains(string(b), "kQ2mZr7") {
		t.Error("the value itself was kept")
	}
	one, _ := os.ReadFile(filepath.Join(r.Path, "four.py"))
	os.WriteFile(filepath.Join(r.Path, "four.py"), one, 0o644)
	if err := e.Teach(ctx, r, "four.py:"+last.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, where := find("four.py"); where != "sure" {
		t.Errorf("a person called it real, and it is in %q", where)
	}
	if e.Teach(ctx, r, "four.py:nothing", true) == nil || e.Teach(ctx, r, "x", true) == nil {
		t.Error("it learned from something that is not there")
	}
}
