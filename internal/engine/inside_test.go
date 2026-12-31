package engine

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"revlock/internal/scan"
)

func TestInside(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	defer func() { unpack, latest, born, lookUp = scan.Unpack, scan.Latest, scan.Born, scan.LookUp }()
	var read atomic.Int64
	unpack = func(_ context.Context, p scan.Package) (*scan.Inside, error) {
		read.Add(1)
		in := &scan.Inside{Eco: p.Eco, Name: p.Name, Version: p.Version, Files: 3}
		switch {
		case p.Name == "gone":
			return nil, errors.New("no answer")
		case p.Name == "thief":
			in.Level, in.Why = "sure", []string{"It runs hidden code while it is installed."}
		case p.Name == "grows" && p.Version == "2.0.0":
			in.Can = []scan.Trait{{Kind: "run", At: "a.js:1"}}
		}
		return in, nil
	}
	latest = func(context.Context, string, string) (string, error) { return "2.0.0", nil }
	born = func(context.Context, scan.Package) (time.Time, error) { return time.Now().Add(-1000 * time.Hour), nil }
	standOf = func(context.Context, scan.Package) (*scan.Standing, error) { return &scan.Standing{Score: 71}, nil }
	lookUp = func(_ context.Context, l []scan.Package) ([]scan.Verdict, error) {
		if l[0].Name == "listed" {
			return []scan.Verdict{{Package: l[0], Bad: true}}, nil
		}
		return nil, nil
	}
	for name, want := range map[string]string{"plain": "yes", "@scope/plain@1.0.0": "yes", "thief": "no", "listed": "no", "lodahs": "look"} {
		x, err := e.LookInside(ctx, "npm", name)
		if err != nil || x.Answer != want {
			t.Errorf("%s: %+v %v, want %s", name, x, err, want)
		}
	}
	for _, name := range []string{"", "../x", "a b", "a@1/../2", "https://x"} {
		if _, err := e.LookInside(ctx, "npm", name); err == nil {
			t.Error("accepted: " + name)
		}
	}
	read.Store(0)
	pk := func(l ...string) (out []scan.Package) {
		for _, s := range l {
			n, v, _ := strings.Cut(s, " ")
			out = append(out, scan.Package{Eco: "npm", Name: n, Version: v})
		}
		return
	}
	bad, look, open := e.newParts(ctx, pk("thief 1.0.0", "grows 2.0.0", "gone 1.0.0", "plain 3.0.0"), pk("grows 1.0.0"))
	if len(bad) != 1 || len(look) != 1 || !strings.Contains(look[0], "starts other programs") || open != 1 {
		t.Fatal(bad, look, open)
	}
	n := read.Load()
	e.newParts(ctx, pk("thief 1.0.0", "grows 2.0.0"), nil)
	if read.Load() != n {
		t.Error("a version is read twice")
	}
	if err := e.LetPackage("npm", "thief", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if bad, _, _ = e.newParts(ctx, pk("thief 1.0.0"), nil); len(bad) != 0 {
		t.Error("the person let it in", bad)
	}
}
