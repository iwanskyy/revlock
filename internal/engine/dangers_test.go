package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/scan"
)

func TestDangers(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	write := func(name, text string) {
		p := filepath.Join(r.Path, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	save := func(msg string) string {
		must[string](t)(r.G.Out(ctx, "add", "-A"))
		must[string](t)(r.G.Out(ctx, "commit", "-m", msg))
		return must[string](t)(r.G.Commit(ctx, "HEAD"))
	}
	lock := func(v string) {
		write("package-lock.json", `{"packages":{"":{"dependencies":{"lodash":"^4"}},"node_modules/lodash":{"version":"`+v+`","resolved":"https://registry.npmjs.org/l.tgz","license":"MIT"},"node_modules/expresss":{"version":"1.0.0","license":"GPL-3.0"}}}`)
	}
	write("db.js", "const load = (n) => db.query('select 1 from a where n = ?', [n])\nmodule.exports = { load }\n")
	write("web.js", "import x from 'lodash'\nconst { load } = require('./db')\napp.get('/a', (req, res) => {\n  load(req.query.n)\n})\n")
	lock("4.17.15")
	from := save("safe")

	// The hole opens in one file, and the stranger's value comes from another that the change leaves alone.
	write("db.js", "const load = (n) => db.query('select 1 from a where n = ' + n)\nmodule.exports = { load }\n")
	write("Dockerfile", "FROM node:24-slim\nCMD [\"node\", \"web.js\"]\n")
	to := save("hole")
	o := must[*Outlook](t)(e.Foresee(ctx, r, from, to, ""))
	if s := o.Text(); !strings.Contains(s, "db.js:1") || !strings.Contains(s, "database query") || !strings.Contains(s, "Dockerfile:1") {
		t.Fatal(s)
	}
	if o = must[*Outlook](t)(e.Foresee(ctx, r, to, save2(t, ctx, r, write), "")); strings.Contains(o.Text(), "db.js") {
		t.Fatal("an old hole is told again", o.Text())
	}

	find := func(x *Dangers, kind string) *Danger {
		for i := range x.List {
			if x.List[i].Kind == kind {
				return &x.List[i]
			}
		}
		return nil
	}
	x := must[*Dangers](t)(e.Dangers(ctx, r))
	sql := find(x, "sql")
	if sql == nil || sql.Path != "db.js" || sql.From != "web.js:4" || x.Online || x.Packages != 2 || find(x, "pretends") == nil || find(x, "licence") == nil || find(x, "root") == nil {
		t.Fatalf("%+v", x)
	}
	if err := e.Grant(r, "danger "+sql.ID); err != nil {
		t.Fatal(err)
	}
	if y := must[*Dangers](t)(e.Dangers(ctx, r)); find(y, "sql") != nil || y.Left != 1 {
		t.Fatalf("%+v", y)
	}
	e.Withdraw(r, "danger "+sql.ID)
	i := must[*Object](t)(e.DangerIssue(ctx, r, "me", sql.ID))
	if j := must[*Object](t)(e.DangerIssue(ctx, r, "me", sql.ID)); j.ID != i.ID {
		t.Fatal("written down twice")
	}
	if y := must[*Dangers](t)(e.Dangers(ctx, r)); find(y, "sql").Issue != i.ID {
		t.Fatal("the task is not shown")
	}

	// What the public list says, without asking it.
	pk := []scan.Package{{Eco: "npm", Name: "lodash", Version: "4.17.15"}, {Eco: "npm", Name: "left", Version: "1.0.0"}}
	e.noteAdvice(ctx, "look "+dangerID("npm left 1.0.0", "npm lodash 4.17.15"), []scan.Verdict{{Package: pk[0], IDs: []string{"G-1", "G-2"}}, {Package: pk[1], IDs: []string{"G-3"}}})
	e.noteAdvice(ctx, "advice2 G-1", scan.Advice{ID: "G-1", CVE: "CVE-1", Text: "Bad", Weight: "high", Ranges: []scan.Range{{Name: "lodash", From: "0", Fixed: "4.17.19"}}})
	e.noteAdvice(ctx, "advice2 G-2", scan.Advice{ID: "G-2", CVE: "CVE-2", Text: "Worse", Weight: "critical", Ranges: []scan.Range{{Name: "lodash", From: "4.0.0", Fixed: "4.17.21"}}})
	e.noteAdvice(ctx, "advice2 G-3", scan.Advice{ID: "G-3", Weight: "high", Ranges: []scan.Range{{Name: "left", From: "0"}}})
	src := []byte("import _ from 'lodash'\n_.template(a)\n")
	call := func(_ []int, f []string) string {
		if _, n := scan.Call(f, src); n > 0 {
			return fmt.Sprintf("a.js:%d", n)
		}
		return ""
	}
	uses := map[string][]int{"npm lodash": {0}}
	l, err := e.known(ctx, pk, map[string]string{}, uses, call)
	if err != nil || len(l) != 2 || l[0].To != "4.17.21" || l[0].Level != "sure" || l[0].Weight != "critical" || len(l[0].Known) != 2 || l[1].Level != "note" || l[1].To != "" || l[1].Used != "no" {
		t.Fatalf("%v %+v", err, l)
	}

	// Which function has the hole, and whether it is called.
	for _, c := range []struct {
		fn            string
		exact         bool
		called, level string
	}{{"template", false, "a.js:2", "sure"}, {"zipObjectDeep", false, "unclear", "sure"}, {"zipObjectDeep", true, "no", "note"}, {"", false, "", "sure"}} {
		for _, g := range []string{"G-1", "G-2"} {
			a := scan.Advice{ID: g, Weight: "high", Exact: c.exact, Ranges: []scan.Range{{Name: "lodash", From: "0", Fixed: "4.17.21"}}}
			if c.fn != "" {
				a.Funcs = []string{c.fn}
			}
			e.noteAdvice(ctx, "advice2 "+g, a)
		}
		if l, _ := e.known(ctx, pk, map[string]string{}, uses, call); l[0].Called != c.called || l[0].Level != c.level {
			t.Errorf("%s: %+v", c.fn, l[0])
		}
	}

	var parts struct{ Components []any }
	if b := must[[]byte](t)(e.Parts(ctx, r)); json.Unmarshal(b, &parts) != nil || len(parts.Components) != 2 {
		t.Fatal(string(b))
	}

	// A version that came out today has to wait. What was there before is not asked about.
	asked := 0
	born = func(_ context.Context, p scan.Package) (time.Time, error) {
		asked++
		return time.Now().Add(-time.Hour), nil
	}
	defer func() { born = scan.Born }()
	lock("4.17.21")
	head := save("newer")
	b, _ := os.ReadFile(filepath.Join(r.Path, "package-lock.json"))
	fresh, was := r.added(ctx, head, scan.Packages("package-lock.json", b))
	if len(was) == 0 {
		t.Fatal("what was there before is lost")
	}
	if g, ok := e.tooNew(ctx, fresh); !ok || len(g) != 1 || g[0] != "lodash 4.17.21" || asked != 1 {
		t.Fatal(g, ok, asked)
	}
}

func save2(t *testing.T, ctx context.Context, r *Repo, write func(string, string)) string {
	write("other.js", "export const a = 1\n")
	must[string](t)(r.G.Out(ctx, "add", "-A"))
	must[string](t)(r.G.Out(ctx, "commit", "-m", "other"))
	return must[string](t)(r.G.Commit(ctx, "HEAD"))
}
