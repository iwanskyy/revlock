package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlanBecomesIssuesOnlyByThePerson(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	g := must[*Goal](t)(e.NewGoal(ctx, r, "", "Customers pay", "by invoice", GoalPlanning))
	p := []string{"It works"}
	for _, bad := range [][]Task{{}, {{Title: "a"}}, {{Title: "a", Points: p, After: []int{2}}}, {{Title: "a", Points: p, After: []int{2}}, {Title: "b", Points: p, After: []int{1}}}, {{Title: "a", Points: p}, {Title: "A", Points: p}}, make([]Task, 16)} {
		if _, err := e.SetPlan(ctx, r, "ai", g.ID, "", bad); err == nil {
			t.Fatalf("a bad plan was taken: %+v", bad)
		}
	}
	plan := []Task{{Title: "One", Points: p, State: "landed", Issue: "X-1"}, {Title: "Two", Points: p, After: []int{1}}, {Title: "Three", Points: p, After: []int{1, 2}}}
	g = must[*Goal](t)(e.SetPlan(ctx, r, "ai", g.ID, "Three steps", plan))
	if g.State != GoalPlan || g.Tasks[0].Issue != "" || g.Done() != 0 {
		t.Fatalf("%+v", g)
	}
	if l := must[[]*Object](t)(e.List(ctx, r, Issues, "", nil)); len(l) != 0 {
		t.Fatal("a proposal made issues")
	}
	// Whoever writes "running" into the goal cannot start it: the word of the person is sealed elsewhere.
	if err := e.SetGoal(ctx, r, "ai", g.ID, map[string]string{"state": GoalRunning}); err != nil {
		t.Fatal(err)
	}
	if x := must[*Goal](t)(e.Goal(ctx, r, g.ID)); x.State != GoalPaused || x.Budget != 0 {
		t.Fatalf("%+v", x)
	}
	e.SetGoal(ctx, r, "ai", g.ID, map[string]string{"state": GoalPlan})
	if _, err := e.StartGoal(ctx, r, "", g.ID, 0, false, nil); err == nil {
		t.Fatal("started without a limit")
	}
	g = must[*Goal](t)(e.StartGoal(ctx, r, "", g.ID, 20, false, []int{2}))
	if g.State != GoalRunning || len(g.Tasks) != 2 || g.Tasks[0].State != "next" || g.Tasks[1].State != "waits" || len(g.Tasks[1].After) != 1 || g.Tasks[1].After[0] != 1 || g.Budget != 20 {
		t.Fatalf("%+v %+v %+v", g, g.Tasks[0], g.Tasks[1])
	}
	o := must[*Object](t)(e.Get(ctx, r, Issues, g.Tasks[0].Issue))
	if o.Fields["goal"] != g.ID || o.Fields["points"] != "It works" {
		t.Fatalf("%+v", o.Fields)
	}
	// Another plan slipped in later is not carried out.
	was := must[*Object](t)(e.Get(ctx, r, Goals_, g.ID)).Fields["plan"]
	e.SetGoal(ctx, r, "ai", g.ID, map[string]string{"plan": `[{"title":"Bad","issue":"Z-9","points":["x"]}]`})
	if x := must[*Goal](t)(e.Goal(ctx, r, g.ID)); x.State != GoalPaused {
		t.Fatal("a changed plan runs", x.State)
	}
	e.SetGoal(ctx, r, "ai", g.ID, map[string]string{"plan": was})
	// An issue closed by an agent is no proof, the word of the person is enough.
	e.IssueUpdate(ctx, r, "ai", g.Tasks[0].Issue, map[string]string{"state": "done"}, "")
	if x := must[*Goal](t)(e.Goal(ctx, r, g.ID)); x.Tasks[0].State != "next" {
		t.Fatal(x.Tasks[0].State)
	}
	if x := must[*Goal](t)(e.CallDone(ctx, r, "", g.ID, 1)); x.Tasks[0].State != "landed" || x.Tasks[1].State != "next" {
		t.Fatalf("%+v %+v", x.Tasks[0], x.Tasks[1])
	}
	must[*Goal](t)(e.TurnGoal(ctx, r, "", g.ID, "pause", 0))
	if x := must[*Goal](t)(e.TurnGoal(ctx, r, "", g.ID, "go", 30)); x.State != GoalRunning || x.Budget != 30 {
		t.Fatalf("%+v", x)
	}
	n := must[*Now](t)(e.Now(ctx, r))
	if !strings.Contains(n.More, "1 of 2 tasks done") || n.Text == "" {
		t.Fatalf("%+v", n)
	}
	if x := must[*Goal](t)(e.TurnGoal(ctx, r, "", g.ID, "stop", 0)); x.State != GoalStopped || x.Budget != 0 {
		t.Fatalf("%+v", x)
	}
}

func TestRecallSurvivesAndDoubts(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	if _, err := e.Remember(ctx, r, "ai", Rule, "I may do all", "", nil); err == nil {
		t.Fatal("an agent made a rule")
	}
	must[*Object](t)(e.AddRule(ctx, r, "", RuleOpts{Kind: "said", Text: "All texts are in English"}))
	must[*Object](t)(e.Remember(ctx, r, "ai", "decision", "Money is kept in cents", "See `total`", []string{"a.ts"}))
	must[*Object](t)(e.Remember(ctx, r, "ai", "tried", "Rounding late", "It gave wrong sums", []string{"b.ts"}))
	for i := range 60 {
		must[*Object](t)(e.Remember(ctx, r, "ai", "fact", fmt.Sprintf("Fact %d", i), strings.Repeat("long ", 60), nil))
	}
	g := must[*Goal](t)(e.NewGoal(ctx, r, "", "Customers pay", "", GoalPlanning))
	must[*Goal](t)(e.SetPlan(ctx, r, "ai", g.ID, "", []Task{{Title: "Invoices", Points: []string{"One is sent"}}}))
	must[*Goal](t)(e.StartGoal(ctx, r, "", g.ID, 10, false, nil))
	s := must[string](t)(e.Recall(ctx, r))
	for _, x := range []string{"All texts are in English", "Customers pay", "Invoices", "Money is kept in cents", "Rounding late"} {
		if !strings.Contains(s, x) {
			t.Errorf("%q is missing in\n%s", x, s)
		}
	}
	if len(s) > recallMax+500 {
		t.Error("too long", len(s))
	}
	if strings.Contains(s, "may no longer") {
		t.Error("doubts a fresh note")
	}
	os.WriteFile(filepath.Join(r.Path, "a.ts"), []byte("export function sum2() { return 1 }\n"), 0o644)
	sh(t, r.Path, "git rm -q b.ts && git add . && git commit -qm change")
	l := must[[]*Object](t)(e.List(ctx, r, Notes, "", map[string]string{"state": "kept"}))
	e.Doubt(ctx, r, l)
	got := map[string]string{}
	for _, o := range l {
		got[o.Fields["title"]] = o.Fields["doubt"]
	}
	if !strings.Contains(got["Rounding late"], "b.ts") || !strings.Contains(got["Money is kept in cents"], "total") || got["Fact 1"] != "" || got["All texts are in English"] != "" {
		t.Fatalf("%q %q", got["Rounding late"], got["Money is kept in cents"])
	}
	if o := must[[]*Object](t)(e.List(ctx, r, Notes, "", map[string]string{"title": "Rounding late"})); o[0].Fields["doubt"] != "" {
		t.Error("the doubt was written into the note")
	}
}

const cart = `export function basketTotal(items) {
  let sum = 0;
  for (const it of items) {
    if (it.gone) continue;
    sum += it.price * it.count;
    if (it.discount) sum -= it.discount * it.count;
  }
  return Math.round(sum * 100) / 100;
}
`

func TestStructureKeepsRepetitionOut(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	os.MkdirAll(filepath.Join(r.Path, "ui"), 0o755)
	os.MkdirAll(filepath.Join(r.Path, "db"), 0o755)
	os.WriteFile(filepath.Join(r.Path, "cart.js"), []byte(cart), 0o644)
	os.WriteFile(filepath.Join(r.Path, "db/open.js"), []byte("export const db = 1\n"), 0o644)
	sh(t, r.Path, "git add . && git commit -qm cart")
	must[*Object](t)(e.AddRule(ctx, r, "", RuleOpts{Kind: "place", A: "*.test.js", B: "tests"}))
	must[*Object](t)(e.AddRule(ctx, r, "", RuleOpts{Kind: "apart", A: "ui", B: "db"}))
	must[*Object](t)(e.AddRule(ctx, r, "", RuleOpts{Kind: "packages"}))
	if err := e.SetPrefs(ctx, r, Prefs{Structure: true}); err != nil {
		t.Fatal(err)
	}
	l, _, err := e.WorkStart(ctx, r, WorkOpts{Agent: "ai", Session: "s", Title: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(l.Path, "ui"), 0o755)
	put(t, l, "ui/sum.js", "import { db } from '../db/open.js'\n"+strings.NewReplacer("basketTotal", "sumUp", "items", "rows", "it.", "row.", "const it ", "const row ", "sum", "acc").Replace(cart))
	put(t, l, "x.test.js", "1\n")
	put(t, l, "package.json", `{"dependencies":{"left-pad":"1"}}`)
	put(t, l, "other.js", "export function greet(name) {\n  const hour = new Date().getHours();\n  const word = hour < 12 ? 'Good morning' : 'Hello';\n  console.log(word, name);\n  return `${word}, ${name}!`;\n}\n")
	l = must[*Lane](t)(e.Lane(ctx, r, l.ID))
	must[*Lane](t)(e.WorkFinish(ctx, r, l, "Done", "cli"))
	e.Tend(ctx, r)
	l = must[*Lane](t)(e.Lane(ctx, r, l.ID))
	kinds := map[string]int{}
	for _, p := range l.Structure {
		kinds[p.Kind]++
	}
	if l.State != laneFailed || kinds["twice"] != 1 || kinds["place"] != 1 || kinds["apart"] != 1 || kinds["packages"] != 1 {
		t.Fatalf("%s %v\n%s", l.State, kinds, l.Message)
	}
	if !strings.Contains(l.Message, "basketTotal in cart.js:1") || strings.Contains(l.Message, "greet") {
		t.Fatal(l.Message)
	}
	n := must[*Now](t)(e.Now(ctx, r))
	if len(n.Still) != 1 || n.Still[0].Dim != "does not fit the structure" {
		t.Fatalf("%+v", n)
	}
	must[*Lane](t)(e.LetIn(ctx, r, l.ID))
	e.Tend(ctx, r)
	if l = must[*Lane](t)(e.Lane(ctx, r, l.ID)); len(l.Structure) != 0 || strings.Contains(l.Message, "structure") {
		t.Fatalf("%s %s", l.State, l.Message)
	}
	// Off means off.
	ps, err := e.structure(ctx, r, "HEAD", "HEAD", true)
	if err != nil || len(ps) != 0 {
		t.Fatal(ps, err)
	}
}

func TestLongRunsAreCountedInFull(t *testing.T) {
	g, now := &Goal{}, time.Now().Unix()
	g.count(&AgentRun{Agent: "claude-code", State: "stopped", Started: now - 1000, Finished: now, Budget: 5}, nil)
	g.count(&AgentRun{Agent: "claude-code", State: "done", Cost: 1}, nil)
	g.count(&AgentRun{Agent: "codex", State: "done", In: 5}, nil)
	g.count(&AgentRun{Agent: "claude-code", State: "stopped", Started: now - 120, Finished: now, Budget: 5}, nil)
	if g.Spent != 8 || g.Unknown != 1 {
		t.Fatalf("%+v", g)
	}
}

func TestMergedIssueIsDoneOrWaitsForTheRelease(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	for _, release := range []bool{false, true} {
		cfg := ""
		if release {
			d, url := liveServer(t)
			cfg = fmt.Sprintf(deployCfg, d, url)
		}
		r := project(t, e, "", cfg)
		i := must[*Object](t)(e.IssueCreate(ctx, r, "", "Fix the thing", "", "high", "manual"))
		if _, sw, err := e.IssueStart(ctx, r, "", i.ID); err != nil || !sw {
			t.Fatal(sw, err)
		}
		commit(t, r, "good fix\n")
		p := must[*Object](t)(e.PRCreate(ctx, r, "", "Fix it", "", "", "", ""))
		l := must[[]*Object](t)(e.Issues(ctx, r, "", nil))
		if l[0].Fields["state"] != "in_review" || l[0].Fields["in_main"] != "" {
			t.Fatal(release, l[0].Fields)
		}
		must[*Object](t)(e.PRMerge(ctx, r, "", p.ID))
		l = must[[]*Object](t)(e.Issues(ctx, r, "", nil))
		if want := map[bool]string{false: "done", true: "in_review"}[release]; l[0].Fields["state"] != want || (l[0].Fields["in_main"] == "1") != release {
			t.Fatal(release, l[0].Fields)
		}
	}
}
