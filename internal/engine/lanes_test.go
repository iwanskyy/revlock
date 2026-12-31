package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const goCfg = `[project]
name = "app"
%s
[runner]
engine = "host"
[[check]]
name = "test"
run = "! { grep -q new-api api.txt && grep -q old-api user.txt; }"
[work]
copy = [".env"]
setup = "make deps"
`

func laneProject(t *testing.T, e *Engine) *Repo {
	t.Helper()
	d := t.TempDir()
	w := func(n, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(d, n)), 0o755)
		os.WriteFile(filepath.Join(d, n), []byte(s), 0o644)
	}
	w("revlock.toml", strings.Replace(goCfg, "%s", "", 1))
	w("api.txt", "old-api\n")
	w("user.txt", "none\n")
	w(".gitignore", ".env\n")
	w(".env", "SECRET=1\n")
	w("a.ts", "export function total() { return 1 }\n")
	w("b.ts", "import { total } from './a'\nexport const sum = total()\n")
	sh(t, d, "git init -q -b main && git config user.name t && git config user.email t@t && git add . && git commit -qm first")
	return trusted(t, e, must[*Repo](t)(e.Open(context.Background(), d)))
}

func put(t *testing.T, l *Lane, name, text string) {
	t.Helper()
	os.WriteFile(filepath.Join(l.Path, name), []byte(text), 0o644)
	sh(t, l.Path, "git add . && git commit -qm "+strings.ReplaceAll(name, ".", "-"))
}

func TestLanesStartFromTheLastGoodCommit(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	if res := must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil)); res.Status != "passed" {
		t.Fatal(res)
	}
	good := sh(t, r.Path, "git rev-parse HEAD")
	sh(t, r.Path, "echo unchecked > x.txt && git add . && git commit -qm unchecked")
	l, hints, err := e.WorkStart(ctx, r, WorkOpts{Agent: "claude", Session: "s1", Title: "Add a thing"})
	if err != nil {
		t.Fatal(err)
	}
	if h := sh(t, l.Path, "git rev-parse HEAD"); h != good {
		t.Fatalf("started from %s, not from the good commit %s", h, good)
	}
	if b, _ := os.ReadFile(filepath.Join(l.Path, ".env")); string(b) != "SECRET=1\n" || !strings.Contains(strings.Join(hints, " "), "make deps") {
		t.Fatal(string(b), hints)
	}
	if _, _, err := e.WorkStart(ctx, r, WorkOpts{Agent: "codex", Session: "s2", Title: "add a THING"}); err == nil || !strings.Contains(err.Error(), "already doing this") {
		t.Fatal("the same work was started twice:", err)
	}
	lr := must[*Repo](t)(e.LaneRepo(ctx, r, "s1"))
	if lr.Path != l.Path || lr.ID != r.ID {
		t.Fatal("a session does not act on its own lane:", lr.Path)
	}
	// Unfinished work survives giving up.
	os.WriteFile(filepath.Join(l.Path, "half.txt"), []byte("half\n"), 0o644)
	must[*Lane](t)(e.Drop(ctx, lr, "", l.ID))
	if _, err := os.Stat(l.Path); err == nil {
		t.Fatal("the folder was left behind")
	}
	if s := sh(t, r.Path, "git show "+l.Branch+":half.txt"); s != "half" {
		t.Fatal(s)
	}
}

func TestLanesThatBreakTogetherDoNotLand(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	start := func(s string) *Lane {
		l, _, err := e.WorkStart(ctx, r, WorkOpts{Agent: s, Session: s, Title: "Work of " + s})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	a, b := start("one"), start("two")
	put(t, a, "api.txt", "new-api\n")
	put(t, b, "user.txt", "old-api\n")
	for _, x := range []*Lane{a, b} {
		l := must[*Lane](t)(e.Lane(ctx, r, x.ID))
		if l = must[*Lane](t)(e.WorkFinish(ctx, r, l, "done", "cli")); l.State != laneReady {
			t.Fatal(l.State, l.Message)
		}
	}
	os.WriteFile(filepath.Join(r.Path, "mine.txt"), []byte("not committed\n"), 0o644) // must not get in the way
	lr := must[*Repo](t)(e.Open(ctx, a.Path))
	if l := must[*Lane](t)(e.Land(ctx, lr, "", a.ID, "cli")); l.State != laneLanded {
		t.Fatal(l.State)
	}
	if s, _ := e.Status(ctx, r); s.Check != "PASS" || len(s.Changes) != 1 {
		t.Fatalf("main is not on a signed commit, or its folder shows phantom changes: %+v", s)
	}
	if o := must[*Object](t)(e.Get(ctx, r, PRs, "1")); o.Fields["state"] != "merged" {
		t.Fatal(o.Fields)
	}
	if _, err := os.Stat(a.Path); err == nil {
		t.Fatal("the landed lane left its folder behind")
	}
	// The other one was green, but not together with what just landed.
	if err := e.Tend(ctx, r); err != nil {
		t.Fatal(err)
	}
	l := must[*Lane](t)(e.Lane(ctx, r, b.ID))
	if l.State != laneFailed || !strings.Contains(l.Message, "test failed") {
		t.Fatal(l.State, l.Message)
	}
	if _, err := e.Land(ctx, r, "", b.ID, "cli"); err == nil {
		t.Fatal("a broken combination landed")
	}
	put(t, b, "user.txt", "fixed\n")
	l = must[*Lane](t)(e.Lane(ctx, r, b.ID))
	if l = must[*Lane](t)(e.WorkFinish(ctx, r, l, "", "cli")); l.State != laneReady {
		t.Fatal(l.State, l.Message)
	}
	if err := e.SetPrefs(ctx, r, Prefs{Autoland: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.Tend(ctx, r); err != nil {
		t.Fatal(err)
	}
	if l = must[*Lane](t)(e.Lane(ctx, r, b.ID)); l.State != laneLanded {
		t.Fatal(l.State)
	}
}

func TestLaneOverlapsAndMessages(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	var l [4]*Lane
	for i, n := range []string{"w", "x", "y", "z"} {
		x, _, err := e.WorkStart(ctx, r, WorkOpts{Agent: n, Session: n, Title: n})
		if err != nil {
			t.Fatal(err)
		}
		l[i] = x
	}
	// Not committed yet: the clash has to show before anybody finishes.
	os.WriteFile(filepath.Join(l[0].Path, "a.ts"), []byte("export function total() { return 2 }\n"), 0o644)
	os.WriteFile(filepath.Join(l[1].Path, "a.ts"), []byte("export function total() { return 3 }\n"), 0o644)
	os.WriteFile(filepath.Join(l[2].Path, "b.ts"), []byte("import { total } from './a'\nexport const sum = total() + 1\n"), 0o644)
	idx := sh(t, l[0].Path, "git status --porcelain")
	kinds := func(id string) string {
		s := ""
		for _, o := range must[*Lane](t)(e.Lane(ctx, r, id)).Overlaps {
			s += o.Kind + ":" + o.Lane + ":" + strings.Join(o.Files, ",") + " "
		}
		return s
	}
	if k := kinds(l[0].ID); k != "conflict:2:a.ts " {
		t.Fatal(k)
	}
	if k := kinds(l[2].ID); k != "depends:1:a.ts depends:2:a.ts " {
		t.Fatal(k)
	}
	if k := kinds(l[3].ID); k != "" {
		t.Fatal(k)
	}
	if s := sh(t, l[0].Path, "git status --porcelain"); s != idx {
		t.Fatal("looking at a lane changed its index:", s)
	}
	if err := e.Say(ctx, r, "x in lane 2", l[0].ID, "let me go first"); err != nil {
		t.Fatal(err)
	}
	lr := must[*Repo](t)(e.Open(ctx, l[0].Path))
	if m := e.Unread(ctx, lr); len(m) != 1 || m[0].Body != "let me go first" {
		t.Fatal(m)
	}
	if m := e.Unread(ctx, lr); len(m) != 0 {
		t.Fatal("shown twice")
	}
}

func TestLiveSyncSharesPlansButNoCode(t *testing.T) {
	ctx := context.Background()
	_, rem := newStore(t)
	a := machine(t)
	ra := project(t, a, rem, "")
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true}))
	inv := must[*Invite](t)(ParseInvite(must[string](t)(a.Invite(ctx, ra, false))))
	b := machine(t)
	dir := filepath.Join(t.TempDir(), "copy")
	if err := b.Clone(ctx, inv, dir); err != nil {
		t.Fatal(err)
	}
	rb := must[*Repo](t)(b.Open(ctx, dir))
	commit(t, ra, "good secret plan\n")
	i := must[*Object](t)(a.IssueCreate(ctx, ra, "", "Shared issue", "", "", "manual"))
	must[*Object](t)(a.IssueUpdate(ctx, ra, "", i.ID, map[string]string{"assignee": "ana@laptop"}, ""))
	must[*Object](t)(a.Remember(ctx, ra, "", "decision", "Prices are in cents", "", []string{"code.txt"}))
	if _, _, err := a.WorkStart(ctx, ra, WorkOpts{Agent: "claude", Session: "q", Title: "In progress"}); err != nil {
		t.Fatal(err)
	}
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true, Live: true}))
	before := sh(t, rb.Path, "git rev-parse HEAD")
	must[*SyncResult](t)(b.Sync(ctx, rb, SyncOpts{Push: true, Live: true}))
	if o := must[*Object](t)(b.Get(ctx, rb, Issues, i.ID)); o.Fields["assignee"] != "ana" {
		t.Fatal(o.Fields)
	}
	if l := must[[]*Lane](t)(b.Lanes(ctx, rb)); len(l) != 1 || l[0].Title != "In progress" || l[0].Local {
		t.Fatalf("%+v", l)
	}
	if v := must[*FileView](t)(b.BrainFile(ctx, rb, "revlock.toml")); len(v.Notes) != 0 {
		t.Fatal(v.Notes)
	}
	head := sh(t, ra.Path, "git rev-parse HEAD")
	if rb.G.Has(ctx, head) || sh(t, rb.Path, "git rev-parse HEAD") != before {
		t.Fatal("live sharing moved code")
	}
	p := must[[]Person](t)(b.People(ctx, rb))
	if len(p) < 2 || !p[0].You {
		t.Fatalf("%+v", p)
	}
}

func TestBrain(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	d := t.TempDir()
	for n, s := range map[string]string{
		"go.mod": "module x\n", "pay/total.go": "package pay\n\n// WHY: cents, because floats drift\nfunc Total() int { return round(1) }\n",
		"pay/round.go": "package pay\n\nfunc round(i int) int { return i }\n", "main.go": "package main\n\nimport \"x/pay\"\n\nfunc main() { pay.Total() }\n",
		"pay/total_test.go": "package pay\n\nimport \"testing\"\n\nfunc TestTotal(t *testing.T) { Total() }\n",
		"web/cart.tsx":      "import { api } from \"@/lib/api\";\nexport function Cart() {}\n", "src/lib/api.ts": "export const api = 1;\n",
		"py/app/run.py": "from .calc import add\nimport app.other\n", "py/app/calc.py": "def add(): pass\n", "py/app/other.py": "x = 1\n",
		"Sources/A.swift": "struct Wallet {}\n", "Sources/B.swift": "let w = Wallet()\n", "docs.md": "See `pay/total.go`.\n",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(d, n)), 0o755)
		os.WriteFile(filepath.Join(d, n), []byte(s), 0o644)
	}
	sh(t, d, "git init -q -b main && git add . && git commit -qm 'Round totals'")
	for range 3 {
		sh(t, d, "echo '// x' >> pay/round.go; echo '// y' >> src/lib/api.ts; git commit -qam both")
	}
	r := must[*Repo](t)(e.Open(ctx, d))
	uses := func(p string) string { return strings.Join(must[*FileView](t)(e.BrainFile(ctx, r, p)).Uses, " ") }
	for p, want := range map[string]string{"main.go": "pay/total.go", "pay/total.go": "pay/round.go", "web/cart.tsx": "src/lib/api.ts", "run.py": "py/app/calc.py py/app/other.py", "Sources/B.swift": "Sources/A.swift", "docs.md": "pay/total.go"} {
		if got := uses(p); got != want {
			t.Errorf("%s uses %q, want %q", p, got, want)
		}
	}
	must[*Object](t)(e.Remember(ctx, r, "claude", "tried", "Floats for totals", "Lost a cent on large carts.", []string{"pay"}))
	i := must[*Object](t)(e.IssueCreate(ctx, r, "", "Wrong total", "Crash in pay/round.go:3", "", "manual"))
	v := must[*FileView](t)(e.BrainFile(ctx, r, "round"))
	if v.Path != "pay/round.go" || v.Reaches != 4 || len(v.Tests) != 1 || len(v.Notes) != 1 || len(v.Issues) != 1 || v.Issues[0].ID != i.ID || len(v.Together) != 1 || v.Together[0].Path != "src/lib/api.ts" {
		t.Fatalf("%+v", v)
	}
	if s := v.Text(); !strings.Contains(s, "Tried, did not work: Floats for totals") {
		t.Fatal(s)
	}
	a := must[*Answer](t)(e.Ask(ctx, r, "how do we round the totals?"))
	if len(a.Files) == 0 || !strings.HasPrefix(a.Files[0].Path, "pay/") || len(a.Notes) != 1 || len(a.Commits) != 1 {
		t.Fatalf("%+v", a)
	}
	// An edit on disk shows at once.
	time.Sleep(2 * time.Millisecond)
	os.WriteFile(filepath.Join(d, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644)
	if got := uses("main.go"); got != "" {
		t.Fatal(got)
	}
	must[*BrainMap](t)(e.BrainMap(ctx, r))
}

func TestFeatureTree(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	if x := must[*Tree](t)(e.Tree(ctx, r)); !x.Guessed || len(x.Features) < 2 {
		t.Fatalf("%+v", x)
	}
	core := must[*Object](t)(e.PlaceFeature(ctx, r, "", FeatureOpts{Title: "Send documents", Role: "core", Files: []string{"b.ts"}}))
	sum := must[*Object](t)(e.PlaceFeature(ctx, r, "claude", FeatureOpts{Title: "Totals", Role: "side", Files: []string{"a.ts"}}))
	x := must[*Tree](t)(e.Tree(ctx, r))
	f := x.by(sum.ID)
	if x.Guessed || f.Parent != core.ID || len(f.Carries) != 1 || !strings.Contains(f.Doubt, "Send documents build on it") {
		t.Fatalf("%+v", f)
	}
	for _, o := range []FeatureOpts{{Title: "Another", Role: "core"}, {ID: core.ID, Role: "side"}, {ID: core.ID, State: "dropped"}, {ID: core.ID, Parent: sum.ID}, {Title: "No role"}, {Title: "Lost", Role: "key", Parent: "nowhere"}} {
		if _, err := e.PlaceFeature(ctx, r, "claude", o); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
	if h := e.Homeless(ctx, r, []string{"a.ts", "new/thing.ts", "README.md"}); len(h) != 1 || h[0] != "new/thing.ts" {
		t.Fatal(h)
	}
}

// A file changed to the same size in the second the index was written is still a change.
func TestCopyIndexSeesQuickChange(t *testing.T) {
	d := t.TempDir()
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	f, idx := filepath.Join(d, "a"), filepath.Join(d, ".git/index")
	os.WriteFile(f, []byte("one"), 0o644)
	os.Chtimes(f, at, at)
	sh(t, d, "git init -q && git config core.trustctime false && git config core.checkStat minimal && git add a")
	os.WriteFile(f, []byte("two"), 0o644)
	os.Chtimes(f, at, at)
	os.Chtimes(idx, at, at)
	to := filepath.Join(d, ".git/copy")
	if err := copyIndex(idx, to); err != nil {
		t.Fatal(err)
	}
	if out := sh(t, d, "GIT_INDEX_FILE=.git/copy git diff --name-only"); strings.TrimSpace(out) != "a" {
		t.Fatalf("the change was missed: %q", out)
	}
}
