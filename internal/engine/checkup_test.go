package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCheckupCutsAndRemembers(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	w := func(n, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(r.Path, n)), 0o755)
		os.WriteFile(filepath.Join(r.Path, n), []byte(s), 0o644)
	}
	long := func(name string) string {
		return "export function " + name + "(x) {\n" + strings.Repeat("  x = x * 3 + 1; // one more step of it\n", 1200) + "  return x\n}\n"
	}
	w("shop/cart.ts", long("cart"))
	w("shop/cart.test.ts", "import { cart } from './cart'\ntest('cart', () => cart(1))\n")
	w("mail/send.ts", long("send"))
	w("mail/read.ts", long("read"))
	sh(t, r.Path, "git add . && git commit -qm more")
	v := must[*CheckupView](t)(e.Checkup(ctx, r))
	in := map[string]string{}
	for _, p := range v.Parts {
		if p.State != "open" || p.Tokens > 2*partTokens || p.Title == "" {
			t.Errorf("%+v", p)
		}
		for _, f := range p.Files {
			if in[f] != "" {
				t.Error(f, "is in two parts")
			}
			in[f] = p.Key
		}
	}
	for _, f := range []string{"shop/cart.ts", "shop/cart.test.ts", "mail/send.ts", "mail/read.ts", "a.ts", "b.ts"} {
		if in[f] == "" {
			t.Error(f, "is read by nobody")
		}
	}
	if in["shop/cart.ts"] != in["shop/cart.test.ts"] || len(v.Parts) < 2 || v.Left != len(v.Parts) || v.On {
		t.Fatalf("%v %+v", in, v)
	}
	if err := e.StartCheckup(ctx, r, "", 0, false, false); err == nil {
		t.Error("it started without a limit")
	}
	if err := e.StartCheckup(ctx, r, "", 5, false, false); err != nil {
		t.Fatal(err)
	}
	for i, p := range v.Parts {
		a := &AgentRun{ID: "run" + p.Key, Lane: "1", Model: "small-1"}
		if err := e.CheckupDid(ctx, r, p, a, "running"); err != nil {
			t.Fatal(err)
		}
		if i == 0 && must[*CheckupView](t)(e.Checkup(ctx, r)).Parts[0].State != "running" {
			t.Error("it does not say what is read")
		}
		if err := e.CheckupEnded(ctx, r, a, "done"); err != nil {
			t.Fatal(err)
		}
	}
	if v = must[*CheckupView](t)(e.Checkup(ctx, r)); v.Left != 0 || v.Model != "small-1" || v.Newer != "" {
		t.Fatalf("%+v", v)
	}
	// Only what changed is read again, and a newer model may read all of it.
	w("mail/send.ts", long("send")+"// new\n")
	e.EditTrust(func(x *Trust) error { c := x.Checkups[r.ID]; c.Start += 100; x.Checkups[r.ID] = c; return nil })
	v = must[*CheckupView](t)(e.Checkup(ctx, r))
	for _, p := range v.Parts {
		if want := map[bool]string{true: "open", false: "same"}[slices.Contains(p.Files, "mail/send.ts")]; p.State != want {
			t.Errorf("%s is %s, not %s", p.Key, p.State, want)
		}
	}
	if err := e.SaveRun(&AgentRun{ID: "n", Repo: r.ID, Agent: "x", State: "done", Model: "large-2", Started: 9}); err != nil {
		t.Fatal(err)
	}
	if v = must[*CheckupView](t)(e.Checkup(ctx, r)); v.Newer != "large-2" {
		t.Errorf("newer: %q", v.Newer)
	}
	if err := e.StartCheckup(ctx, r, "", 5, true, false); err != nil {
		t.Fatal(err)
	}
	if v = must[*CheckupView](t)(e.Checkup(ctx, r)); v.Left != len(v.Parts) || !v.On {
		t.Fatalf("%+v", v)
	}
	b := e.CheckupBrief(ctx, r, v.Parts[slices.IndexFunc(v.Parts, func(p *CheckPart) bool { return slices.Contains(p.Files, "shop/cart.ts") })])
	if !strings.Contains(b, "- shop/cart.ts, 1203 lines") || strings.Contains(b, "- mail/") {
		t.Error(b[len(b)-600:])
	}
}

func TestRestIsForThePerson(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	key := "ghp_" + "wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx"
	l := []string{"a.ts:1: total is always 1\nIt never adds up anything.", " ", "b.ts:2: the key " + key + " is written here"}
	for range 2 {
		if err := e.KeepRest(ctx, r, "4", append(l, make([]string, 20)...)); err != nil {
			t.Fatal(err)
		}
	}
	v := must[*CheckupView](t)(e.Checkup(ctx, r))
	if len(v.Rest) != 2 || strings.Contains(v.Rest[0].Text+v.Rest[1].Text, key) {
		t.Fatalf("%+v", v.Rest)
	}
	i := slices.IndexFunc(v.Rest, func(x Rest) bool { return strings.HasPrefix(x.Text, "a.ts") })
	o := must[*Object](t)(e.RestTo(ctx, r, "t", v.Rest[i].ID, true))
	if o.Fields["title"] != "a.ts:1: total is always 1" || !strings.Contains(o.Fields["body"], "never adds up") {
		t.Errorf("%+v", o.Fields)
	}
	if _, err := e.RestTo(ctx, r, "t", v.Rest[1-i].ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RestTo(ctx, r, "t", v.Rest[1-i].ID, false); err == nil {
		t.Error("taken off twice")
	}
	e.KeepRest(ctx, r, "4", l) // the next check-up notices the same
	if v = must[*CheckupView](t)(e.Checkup(ctx, r)); len(v.Rest) != 0 {
		t.Errorf("came back: %+v", v.Rest)
	}
}
