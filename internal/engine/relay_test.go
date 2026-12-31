package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/runner"
	"revlock/internal/store"
)

func begin(t *testing.T, e *Engine, r *Repo, agent, title, issue string) *Lane {
	t.Helper()
	l, _, err := e.WorkStart(context.Background(), r, WorkOpts{Agent: agent, Session: store.NewID(), Title: title, Issue: issue})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRelay(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	l := begin(t, e, r, "claude-code", "Add a cart", "")
	put(t, l, "cart.txt", "half\n")
	os.WriteFile(filepath.Join(l.Path, "open.txt"), []byte("not committed\n"), 0o644)
	if _, _, err := e.WorkTake(ctx, r, l.ID, WorkOpts{Agent: "codex", Session: "s2"}); err == nil {
		t.Fatal("work was taken from somebody who is at it")
	}
	l = must[*Lane](t)(e.Lane(ctx, r, l.ID))
	if err := e.HandOver(ctx, r, l, Baton{From: "claude-code", Why: "limit", Done: "The cart exists", Left: "Prices", Tried: []string{"A global cart broke the tests"}}); err != nil {
		t.Fatal(err)
	}
	n, text, err := e.WorkTake(ctx, r, l.ID, WorkOpts{Agent: "codex", Session: "s2"})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"cart-txt", "Unfinished: Add a cart", "The cart exists", "Prices", "A global cart broke", "usage limit", "claude-code"} {
		if !strings.Contains(text, w) {
			t.Errorf("%q is missing in:\n%s", w, text)
		}
	}
	if n.Path != l.Path || n.Agent != "codex" || len(n.Hands) != 1 || n.Hands[0] != "claude-code" || n.Baton != nil || n.Dirty != 0 {
		t.Fatalf("%+v", n)
	}
	if must[*Repo](t)(e.LaneRepo(ctx, r, "s2")).Path != l.Path {
		t.Fatal("the new session does not act on the lane")
	}
}

func TestAskPerson(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	l := begin(t, e, r, "claude-code", "Add prices", "")
	o := AskOpts{Question: "Net or gross prices?", Options: []string{"Net", "Gross"}, Pick: "Gross", Agent: "claude-code", Lane: l.ID}
	q := must[*Object](t)(e.AskPerson(ctx, r, o))
	if again := must[*Object](t)(e.AskPerson(ctx, r, o)); again.ID != q.ID {
		t.Fatal("the same question was asked twice")
	}
	if _, err := e.AskPerson(ctx, r, AskOpts{Question: "What now?", Options: []string{"Go"}}); err == nil {
		t.Fatal("a question without a choice")
	}
	p := must[[]*Project](t)(e.Projects(ctx))
	if len(p) != 1 || len(p[0].Needs) == 0 || p[0].Needs[0].Kind != "question" {
		t.Fatalf("%+v", p[0].Needs)
	}
	if _, err := e.Answer(ctx, r, "", q.ID, "Gross"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Answer(ctx, r, "", q.ID, "Net"); err == nil {
		t.Fatal("answered twice")
	}
	o.Lane, o.Agent = "", "codex"
	if x := must[*Object](t)(e.AskPerson(ctx, r, o)); x.Fields["answer"] != "Gross" {
		t.Fatal("another agent does not get the earlier answer")
	}
	if n := must[[]*Object](t)(e.List(ctx, r, Notes, "", nil)); len(n) != 1 || n[0].Fields["kind"] != "decision" {
		t.Fatal(n)
	}
}

func TestSignatures(t *testing.T) {
	for _, x := range []struct{ file, was, now, name string }{
		{"a.go", "package a\nfunc F(a, b int) error { return nil }", "package a\nfunc F(a int, s string) error { return nil }", "F"},
		{"a.go", "package a\ntype T struct{}\nfunc (t *T) Do(n int) {}", "package a\ntype T struct{}\nfunc (t *T) Do() {}", "T.Do"},
		{"a.go", "package a\ntype T struct{ Name string }", "package a\ntype T struct{ Name []byte }", "T.Name"},
		{"a.ts", "export function f(a: number, b = 1): string { return '' }", "export function f(a: string, b = 1): string { return '' }", "f"},
		{"a.ts", "export const f = async (a: number) => a", "export const f = async (a: number, b: number) => a", "f"},
		{"a.ts", "export function f(a) { }", "export function g(a) { }", "f"},
		{"a.py", "def f(a, b):\n  pass", "def f(a):\n  pass", "f"},
		{"a.rs", "pub fn f<'a>(a: &'a str) -> u8 { 1 }", "pub fn f<'a>(a: &'a str) -> u16 { 1 }", "f"},
	} {
		a, b := signatures(x.file, []byte(x.was)), signatures(x.file, []byte(x.now))
		if s, ok := b[x.name]; ok && !breaks(a[x.name], s) {
			t.Errorf("%s: %q to %q is not seen as a change", x.file, a[x.name], s)
		}
	}
	for _, x := range []struct{ file, was, now, name string }{
		{"a.go", "package a\nfunc F(a int) {}", "package a\nfunc F(b int) { println(b) }", "F"},
		{"a.ts", "export function f(a) { return 1 }", "export function f(a, b = 2) {\n  return 2 }", "f"},
		{"a.ts", "export function f(a: number) {}", "export function f(a: number, o?: X) {}", "f"},
		{"a.py", "def f(a):\n  pass", "def f(a, *, deep=False):\n  pass", "f"},
		{"a.ts", "export const x = make(1)", "export const x = make(2, 3)", "x"},
	} {
		a, b := signatures(x.file, []byte(x.was)), signatures(x.file, []byte(x.now))
		if breaks(a[x.name], b[x.name]) {
			t.Errorf("%s: %q to %q breaks nobody", x.file, a[x.name], b[x.name])
		}
	}
}

func TestContractWarning(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	a, b := begin(t, e, r, "claude-code", "New totals", ""), begin(t, e, r, "codex", "Show the sum", "")
	put(t, a, "a.ts", "export function total(currency: string) { return 1 }\n")
	put(t, b, "b.ts", "import { total } from './a'\nexport const sum = total()\nexport const twice = total() * 2\n")
	put(t, b, "new.ts", "import { total } from './a'\n// total is nice\nconsole.log(total())\n")
	check := func(l *Lane) {
		t.Helper()
		if len(l.Overlaps) == 0 || l.Overlaps[0].Kind != "contract" {
			t.Fatalf("%+v", l.Overlaps)
		}
		s := l.Overlaps[0].Text()
		for _, w := range []string{"total(currency: string)", "a.ts", "b.ts:2", "b.ts:3", "new.ts:3", "claude-code"} {
			if !strings.Contains(s, w) {
				t.Errorf("%q is missing in %s", w, s)
			}
		}
		if strings.Contains(s, "new.ts:2") || strings.Contains(s, "b.ts:1") {
			t.Error("a comment or an import was taken for a use:", s)
		}
	}
	check(must[*Lane](t)(e.Lane(ctx, r, b.ID)))
	for _, o := range must[*Lane](t)(e.Lane(ctx, r, a.ID)).Overlaps {
		if o.Kind == "contract" {
			t.Fatal("the one who changes it was warned about it")
		}
	}
	// The same without the other one's code, as on another computer.
	if err := e.ShareContracts(ctx, r); err != nil {
		t.Fatal(err)
	}
	o := must[*Object](t)(e.Get(ctx, r, Lanes, a.ID))
	if !strings.Contains(o.Fields["contracts"], "currency") || strings.Contains(o.Fields["contracts"], "return") {
		t.Fatal(o.Fields["contracts"])
	}
	e.DB.Exec(`DELETE FROM lanes WHERE uid=?`, o.Fields["uid"])
	sh(t, r.Path, "git worktree remove --force '"+a.Path+"' && git branch -D "+a.Branch)
	check(must[*Lane](t)(e.Lane(ctx, r, b.ID)))
}

// handIn finishes a lane and starts a look at it.
func handIn(t *testing.T, e *Engine, r *Repo, l *Lane) (*Lane, *AgentRun) {
	t.Helper()
	ctx := context.Background()
	l = must[*Lane](t)(e.WorkFinish(ctx, r, must[*Lane](t)(e.Lane(ctx, r, l.ID)), "done", "cli"))
	head, merge := l.Proven()
	if merge == "" {
		t.Fatal(l.State, l.Message)
	}
	a := &AgentRun{Repo: r.ID, Lane: l.ID, Issue: l.Issue, Agent: "codex", Role: "check", Head: head, Merge: merge}
	if err := e.NewRun(a); err != nil {
		t.Fatal(err)
	}
	return l, a
}

func TestSecondLookGuardsTheMainBranch(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	if err := e.SetPrefs(ctx, r, Prefs{Autoland: true, Second: true}); err != nil {
		t.Fatal(err)
	}
	l := begin(t, e, r, "claude-code", "A change", "")
	put(t, l, "x.txt", "1\n")
	l, run := handIn(t, e, r, l)
	closed := func(why string) {
		t.Helper()
		if err := e.Tend(ctx, r); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Land(ctx, r, "", l.ID, "ui"); err == nil || !strings.Contains(err.Error(), why) {
			t.Fatal(err)
		}
		if err := e.Gate(ctx, r, l.PR); err == nil {
			t.Fatal("the change could go in through the other door")
		}
	}
	closed("no second AI")
	if _, err := e.Review(ctx, r, "made-up", "ok", "fine", "", nil, nil); err == nil {
		t.Fatal("anybody can review")
	}
	if v := must[*Review](t)(e.Review(ctx, r, run.ID, "ok", "fine", "", []Finding{{File: "x.txt", Line: 1, Problem: "Wrong"}}, nil)); v.Verdict != "problems" {
		t.Fatal("good with a problem in it")
	}
	closed("found problems")
	must[*Review](t)(e.Review(ctx, r, run.ID, "ok", "fine", "", nil, nil))
	// The work changes: the look no longer counts.
	put(t, l, "x.txt", "2\n")
	if _, err := e.Review(ctx, r, run.ID, "ok", "fine", "", nil, nil); err == nil {
		t.Fatal("a look at old work counts for new work")
	}
	l, run = handIn(t, e, r, l)
	closed("changed after")
	must[*Review](t)(e.Review(ctx, r, run.ID, "ok", "fine", "", nil, nil))
	// Somebody without the key writes a verdict.
	o := must[*Object](t)(e.Get(ctx, r, Lanes, l.ID))
	good := o.Fields["review"]
	must[*Object](t)(e.Append(ctx, r, Lanes, l.ID, "x", map[string]string{"review": strings.Replace(good, `"summary":"fine"`, `"summary":"great"`, 1)}, nil))
	closed("no second AI")
	must[*Object](t)(e.Append(ctx, r, Lanes, l.ID, "x", map[string]string{"review": good}, nil))
	if err := e.Tend(ctx, r); err != nil {
		t.Fatal(err)
	}
	if l = must[*Lane](t)(e.Lane(ctx, r, l.ID)); l.State != laneLanded {
		t.Fatal(l.State, l.Message)
	}
	if s := e.Assured(ctx, r, "", sh(t, r.Path, "git rev-parse main")); !strings.HasPrefix(s, "1 of 1 changes") {
		t.Fatal(s)
	}
}

func TestPointsAreThePersons(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	id := must[*Object](t)(e.IssueCreate(ctx, r, "t", "Cart", "", "", "manual")).ID
	o := must[*Object](t)(e.SetPoints(ctx, r, "t", id, "- It adds\n\n* It adds\n- It removes", true))
	if o.Fields["points"] != "It adds\nIt removes" {
		t.Fatal(o.Fields["points"])
	}
	if _, err := e.SetPoints(ctx, r, "claude-code", id, "Nothing", false); err == nil {
		t.Fatal("the agent moved the mark")
	}
	// Without a container nothing is tried, and nothing claims to be proven.
	l := begin(t, e, r, "claude-code", "", id)
	put(t, l, "x.txt", "1\n")
	_, run := handIn(t, e, r, l)
	v := must[*Review](t)(e.Review(ctx, r, run.ID, "ok", "fine", "", nil, []PointTry{{Point: 1, Run: "true"}}))
	if len(v.Points) != 2 || v.Points[0].State != "unsure" || v.Points[1].State != "unsure" {
		t.Fatalf("%+v", v.Points)
	}
	if err := e.SetPrefs(ctx, r, Prefs{Second: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Land(ctx, r, "", l.ID, "ui"); err == nil || !strings.Contains(err.Error(), "2 of 2 points are not proven") {
		t.Fatal(err)
	}
	if l := must[*Lane](t)(e.Land(ctx, r, "", l.ID, "anyway")); l.State != laneLanded {
		t.Fatal("a person cannot decide", l.State)
	}
}

const proofCfg = `[project]
name = "app"
[runner]
image = "%s"
network = "none"
[[check]]
name = "build"
run = "echo built > built.txt"
[preview]
command = "node server.js"
port = 4321
`

// The proofs run in a real container. Needs Docker and the node image.
func TestProofs(t *testing.T) {
	if os.Getenv("REVLOCK_DOCKER_TEST") == "" {
		t.Skip("REVLOCK_DOCKER_TEST is not set")
	}
	img := os.Getenv("REVLOCK_DOCKER_TEST")
	if !strings.Contains(img, ":") {
		img = "node:22-alpine"
	}
	ctx, e := context.Background(), machine(t)
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "revlock.toml"), []byte(strings.Replace(proofCfg, "%s", img, 1)), 0o644)
	os.WriteFile(filepath.Join(d, "server.js"), []byte(`require("http").createServer((q,r)=>{r.setHeader("content-type","text/html");r.end("<body style='background:#c0ffee'><h1>Shop</h1><img src='http://127.0.0.1:1/x'><button onclick='this.after(\"In the basket\")'>Buy</button>")}).listen(4321)`), 0o644)
	sh(t, d, "git init -q -b main && git config user.name t && git config user.email t@t && git add . && git commit -qm first")
	r := trusted(t, e, must[*Repo](t)(e.Open(ctx, d)))
	id := must[*Object](t)(e.IssueCreate(ctx, r, "t", "Shop", "", "", "manual")).ID
	must[*Object](t)(e.SetPoints(ctx, r, "t", id, "Built\nBroken\nNo such thing\nLooks good\nForgotten\nCan be bought\nCan be paid", true))
	l := begin(t, e, r, "claude-code", "", id)
	put(t, l, "x.txt", "1\n")
	_, run := handIn(t, e, r, l)
	t0 := time.Now()
	v := must[*Review](t)(e.Review(ctx, r, run.ID, "ok", "fine", "", nil, []PointTry{{Point: 1, Run: "grep built built.txt && test -f x.txt"}, {Point: 2, Run: "echo 2 is not 3; exit 1"}, {Point: 3, Run: "nosuchprogram"}, {Point: 4, Page: "/"},
		{Point: 6, Page: "/", Steps: []runner.Step{{Do: "click", On: "Buy"}, {Do: "see", Text: "In the basket"}}}, {Point: 7, Page: "/", Steps: []runner.Step{{Do: "click", On: "Pay"}, {Do: "see", Text: "Paid"}}}}))
	t.Log(time.Since(t0))
	want := []string{"works", "broken", "unsure", "look", "unsure", "works", "unsure"}
	for i, p := range v.Points {
		if p.State != want[i] {
			t.Errorf("%s: %s, wanted %s: %s", p.Text, p.State, want[i], p.Out)
		}
	}
	if v.Verdict != "problems" || !strings.Contains(v.Points[1].Out, "2 is not 3") {
		t.Fatalf("%+v", v)
	}
	b, err := e.Shot(v.Points[3].Shot)
	if err != nil || len(b) < 3000 {
		t.Fatal(err, len(b), v.Points[3].Out)
	}
	if o := os.Getenv("REVLOCK_SHOT"); o != "" {
		os.WriteFile(o, b, 0o644)
	}
	if b, err := e.Film(v.Points[5].Film); err != nil || !strings.Contains(string(b), "Press “Buy”") {
		t.Fatal(err, len(b))
	}
	if _, err := e.Shot("../trust"); err == nil {
		t.Fatal("any file can be read")
	}
}

func TestScores(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	mk := func(agent, state, fails, issue string) string {
		o := must[*Object](t)(e.Create(ctx, r, Lanes, agent, "", map[string]string{"title": "x", "agent": agent, "state": state, "fails": fails, "issue": issue, "uid": store.NewID(), "owner": owner()}))
		return o.ID
	}
	id := must[*Object](t)(e.IssueCreate(ctx, r, "t", "Something new", "", "", "manual")).ID
	can := []string{"claude-code", "codex"}
	mk("codex", laneLanded, "", "")
	mk("codex", laneLanded, "", "")
	for range 3 {
		mk("claude-code", laneLanded, "yes", "")
	}
	s := must[*Scores](t)(e.Scores(ctx, r, id, can))
	if s.Advice == nil || s.Advice.Agent != "claude-code" || len(s.All) != 2 {
		t.Fatalf("two tasks are not enough to go by: %+v", s)
	}
	mk("codex", laneLanded, "", "")
	mk("codex", laneWorking, "", "") // still running, so it says nothing yet
	if s = must[*Scores](t)(e.Scores(ctx, r, id, can)); s.Advice == nil || s.Advice.Agent != "codex" || !strings.Contains(s.Advice.Why, "3 of 3") {
		t.Fatalf("%+v", s.Advice)
	}
	if s = must[*Scores](t)(e.Scores(ctx, r, id, []string{"claude-code"})); s.Advice.Agent != "claude-code" {
		t.Fatal("suggests one that is not installed")
	}
}
