package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/store"
)

// past makes a finished piece of work with one run.
func past(t *testing.T, e *Engine, r *Repo, title, files, state string, cost float64, mins int64, more map[string]string) string {
	t.Helper()
	ctx := context.Background()
	f := map[string]string{"title": title, "agent": "claude-code", "state": state, "files": files, "uid": store.NewID(), "owner": owner()}
	for k, v := range more {
		f[k] = v
	}
	o := must[*Object](t)(e.Create(ctx, r, Lanes, "claude-code", "", f))
	a := &AgentRun{Repo: r.ID, Lane: o.ID, Agent: "claude-code"}
	if err := e.NewRun(a); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Exec(`UPDATE agent_runs SET state='done', cost_usd=?, started_at=1000, finished_at=? WHERE id=?`, cost, 1000+mins*60, a.ID); err != nil {
		t.Fatal(err)
	}
	return o.ID
}

func TestForecastCountsAndNeverGuesses(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	id := must[*Object](t)(e.IssueCreate(ctx, r, "t", "Total is wrong in a.ts", "", "", "manual")).ID
	past(t, e, r, "One", "x/y.go", laneLanded, 1, 10, nil)
	past(t, e, r, "Two", "x/z.go", laneLanded, 2, 20, nil)
	if f := must[*Forecast](t)(e.Forecast(ctx, r, id)); f.Known || !strings.Contains(f.Text, "No forecast yet") || len(f.Hints) == 0 {
		t.Fatalf("%+v", f)
	}
	past(t, e, r, "Three", "x/w.go", laneDropped, 3, 30, nil)
	f := must[*Forecast](t)(e.Forecast(ctx, r, id))
	if !f.Known || f.N != 3 || f.Clean != 2 || f.Cost.Mid != 2 || f.Cost.Low != 1.5 || f.Cost.High != 2.5 || f.Mins.Mid != 20 || f.Chance != "even" {
		t.Fatalf("%+v %+v %+v", f, f.Cost, f.Mins)
	}
	g := must[*Goal](t)(e.NewGoal(ctx, r, "", "Shop", "", GoalPlanning))
	p := []string{"Works"}
	must[*Goal](t)(e.SetPlan(ctx, r, "ai", g.ID, "", []Task{{Title: "A", Points: p}, {Title: "B", Points: p}, {Title: "C", Points: p, After: []int{1}}}))
	s := must[*Forecast](t)(e.GoalForecast(ctx, r, g.ID, nil))
	if s.Cost.Mid != 6 || s.Mins.Mid != 40 { // B is done beside the others
		t.Fatalf("%+v %+v", s.Cost, s.Mins)
	}
	if s = must[*Forecast](t)(e.GoalForecast(ctx, r, g.ID, []int{2, 3})); s.Cost.Mid != 2 || s.Mins.Mid != 20 {
		t.Fatalf("%+v %+v", s.Cost, s.Mins)
	}
	// What was foretold is held against what came out.
	past(t, e, r, "Four", "", laneLanded, 2, 1, map[string]string{"foretold": `{"cost":{"low":1,"mid":2,"high":3,"n":3}}`})
	past(t, e, r, "Five", "", laneLanded, 9, 1, map[string]string{"foretold": `{"cost":{"low":1,"mid":2,"high":3,"n":3}}`})
	if x := must[*Scores](t)(e.Scores(ctx, r, "", nil)).Told; x.N != 2 || x.Held != 1 {
		t.Fatalf("%+v", x)
	}
	// A run that does not say what it cost must not make work look free.
	for range 9 {
		past(t, e, r, "Silent", "", laneLanded, 0, 5, nil)
	}
	if f = must[*Forecast](t)(e.Forecast(ctx, r, id)); f.Cost.Low < 1 {
		t.Fatalf("%+v", f.Cost)
	}
}

func TestLessonBecomesARuleOnlyByThePerson(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	a, b := past(t, e, r, "One", "", laneLanded, 1, 1, nil), past(t, e, r, "Two", "", laneLanded, 1, 1, nil)
	step := r.Cfg.Check[0].Name
	for _, l := range []string{a, a, b} { // the same thing twice in one piece of work is one trouble
		if err := e.Trouble(ctx, r, l, Trouble{Kind: "check", Step: step, Text: step + " failed\nboom"}); err != nil {
			t.Fatal(err)
		}
	}
	e.Trouble(ctx, r, a, Trouble{Kind: "limit", Text: "Claude ran out"})
	l := must[[]*Lesson](t)(e.Lessons(ctx, r))
	if len(l) != 2 || l[0].Times != 2 || !strings.Contains(l[0].Rule, r.Cfg.Check[0].Run) || l[1].Rule != "" || l[1].Tip == "" {
		t.Fatalf("%+v %+v", l[0], l[1])
	}
	if s := must[string](t)(e.Recall(ctx, r)); strings.Contains(s, l[0].Rule) {
		t.Fatal("a proposal reached the agents")
	}
	k := must[*LookBack](t)(e.LookBack(ctx, r, a))
	if len(k.Troubles) != 2 || len(k.Lessons) != 2 || k.Cost != 1 || k.Runs != 1 {
		t.Fatalf("%+v", k)
	}
	if err := e.Learn(ctx, r, l[0].Key, l[0].Rule); err != nil {
		t.Fatal(err)
	}
	if s := must[string](t)(e.Recall(ctx, r)); !strings.Contains(s, l[0].Rule) {
		t.Fatal("the rule is not told", s)
	}
	if err := e.Learn(ctx, r, l[1].Key, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.Learn(ctx, r, l[1].Key, ""); err == nil {
		t.Fatal("decided twice")
	}
	if l = must[[]*Lesson](t)(e.Lessons(ctx, r)); len(l) != 0 {
		t.Fatalf("%+v", l[0])
	}
	// It happened again although there is a rule: that is worth knowing.
	time.Sleep(1100 * time.Millisecond)
	e.Trouble(ctx, r, b, Trouble{Kind: "check", Step: step, Text: "again"})
	if l = must[[]*Lesson](t)(e.Lessons(ctx, r)); len(l) != 1 || l[0].Rule != "" || !strings.Contains(l[0].Tip, "rule for it already") {
		t.Fatalf("%+v", l)
	}
}

func TestRecipeCountsOnlyWhenKept(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	past(t, e, r, "Add German language", "i18n/de.json\nmenu.ts", laneLanded, 1, 1, map[string]string{"fails": "yes"})
	good := past(t, e, r, "Add French language", "i18n/fr.json\nmenu.ts", laneLanded, 1, 1, nil)
	past(t, e, r, "Repair the basket", "basket.ts", laneLanded, 1, 1, nil)
	ideas := must[[]*Recipe](t)(e.RecipeIdeas(ctx, r))
	if len(ideas) != 1 || ideas[0].From != good || !strings.Contains(ideas[0].Why, "2 times") || len(ideas[0].Files) != 2 {
		t.Fatalf("%+v", ideas)
	}
	x := must[*Recipe](t)(e.ProposeRecipe(ctx, r, "codex", Recipe{Title: "Pay out", When: "Money", Steps: "1. Pay", Points: []string{"Paid"}}))
	if _, err := e.Recipe(ctx, r, x.ID); err == nil {
		t.Fatal("a proposal counts")
	}
	if s := must[string](t)(e.Recall(ctx, r)); strings.Contains(s, "Pay out") {
		t.Fatal("a proposal is told to agents")
	}
	id := must[*Object](t)(e.IssueCreate(ctx, r, "t", "Pay Ada", "", "", "manual")).ID
	if _, err := e.Follow(ctx, r, "", id, x.ID); err == nil {
		t.Fatal("a proposal can be followed")
	}
	x.Steps = "1. Ask first\n2. Pay"
	if x = must[*Recipe](t)(e.KeepRecipe(ctx, r, *x)); x.State != "kept" || !strings.Contains(x.Text(), "Ask first") {
		t.Fatalf("%+v", x)
	}
	if s := must[string](t)(e.Recall(ctx, r)); !strings.Contains(s, "Pay out") {
		t.Fatal("not told", s)
	}
	if o := must[*Object](t)(e.Follow(ctx, r, "", id, x.ID)); o.Fields["points"] != "Paid" {
		t.Fatalf("%+v", o.Fields)
	}
	past(t, e, r, "Pay Ada", "", laneLanded, 1, 1, map[string]string{"issue": id})
	if l := must[[]*Recipe](t)(e.Recipes(ctx, r)); len(l) != 1 || l[0].Uses != 1 || l[0].Clean != 1 {
		t.Fatalf("%+v", l)
	}
	must[*Recipe](t)(e.KeepRecipe(ctx, r, *ideas[0]))
	if l := must[[]*Recipe](t)(e.RecipeIdeas(ctx, r)); len(l) != 0 {
		t.Fatalf("offered again: %+v", l[0])
	}
	if err := e.DropRecipe(ctx, r, x.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Recipe(ctx, r, x.ID); err == nil {
		t.Fatal("a dropped one counts")
	}
}

func TestJobIsDueOnceAndKeepsItsLimits(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	at := func(s string) time.Time { x, _ := time.ParseInLocation("2006-01-02 15:04", s, time.Local); return x }
	for _, c := range []struct {
		j         Job
		now, want string
	}{{Job{When: "night", Hour: 3}, "2026-12-28 10:00", "2026-12-28 03:00"}, {Job{When: "night", Hour: 22}, "2026-12-28 10:00", "2026-12-27 22:00"},
		{Job{When: "week", Hour: 3, Day: 1}, "2026-12-28 10:00", "2026-12-28 03:00"}, {Job{When: "week", Hour: 11, Day: 1}, "2026-12-28 10:00", "2026-12-21 11:00"},
		{Job{When: "week", Hour: 3, Day: 0}, "2027-01-01 10:00", "2026-12-27 03:00"}} {
		if d := c.j.Due(at(c.now)); !d.Equal(at(c.want)) {
			t.Errorf("%+v at %s: %s", c.j, c.now, d)
		}
	}
	ok := Job{Title: "Look after packages", When: "night", Hour: 3, Each: 2, Month: 20, On: true}
	for _, f := range []func(*Job){func(j *Job) { j.Each = 0 }, func(j *Job) { j.Month = 1 }, func(j *Job) { j.When = "always" }, func(j *Job) { j.Hour = 24 }, func(j *Job) { j.Title = "" }, func(j *Job) { j.Recipe = "9" }, func(j *Job) { j.ID = "nope" }} {
		j := ok
		f(&j)
		if _, err := e.SaveJob(ctx, r, j); err == nil {
			t.Errorf("taken: %+v", j)
		}
	}
	j := must[*Job](t)(e.SaveJob(ctx, r, ok))
	v := must[[]*JobView](t)(e.Jobs(ctx, r))[0]
	if v.Next == 0 || v.Spent != 0 || v.ID != j.ID {
		t.Fatalf("%+v", v)
	}
	id, wait, err := e.JobIssue(ctx, r, v, "")
	if err != nil || wait != "" {
		t.Fatal(wait, err)
	}
	e.JobDid(r, j.ID, id, "x", 5)
	a := &AgentRun{Repo: r.ID, Issue: id, Agent: "claude-code", Budget: 2}
	if err := e.NewRun(a); err != nil {
		t.Fatal(err)
	}
	if v = must[[]*JobView](t)(e.Jobs(ctx, r))[0]; v.Spent != 2 || v.Issue != id {
		t.Fatalf("money that is set aside does not count: %+v", v)
	}
	if again, _, _ := e.JobIssue(ctx, r, v, ""); again != id {
		t.Fatal("unfinished work was begun a second time")
	}
	past(t, e, r, "x", "", laneReady, 0, 0, map[string]string{"issue": id})
	if _, wait, _ = e.JobIssue(ctx, r, v, ""); wait == "" {
		t.Fatal("it goes on although the person has not looked")
	}
	// An agent that writes into the project cannot make one: it is sealed with the decisions of the person.
	must[*Object](t)(e.IssueUpdate(ctx, r, "ai", id, map[string]string{"job": "made-up"}, ""))
	if l := must[[]*JobView](t)(e.Jobs(ctx, r)); len(l) != 1 {
		t.Fatal(len(l))
	}
	if err := e.DropJob(r, j.ID); err != nil {
		t.Fatal(err)
	}
	if l := must[[]*JobView](t)(e.Jobs(ctx, r)); len(l) != 0 {
		t.Fatal("still there")
	}
}

func TestAnswerRestsOnRealPlaces(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	d := must[*Doc](t)(e.SaveDoc(ctx, r, "", "Prices", "Everything costs 5\n\nVAT is 19 percent"))
	if _, err := e.SaveDoc(ctx, r, "", "Bad", "a\x00b"); err == nil {
		t.Fatal("a program was taken as a document")
	}
	if s := must[string](t)(e.Recall(ctx, r)); !strings.Contains(s, d.ID+": Prices") {
		t.Fatal(s)
	}
	if a := must[*Answer](t)(e.Ask(ctx, r, "How much is the VAT?")); len(a.Docs) != 1 {
		t.Fatalf("%+v", a)
	}
	head := sh(t, r.Path, "git rev-parse HEAD")
	ask := func() *AgentRun {
		a := &AgentRun{Repo: r.ID, Title: "What is the total?", Agent: "claude-code", Role: "ask", Merge: head}
		if err := e.NewRun(a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := ask()
	for _, bad := range []Ref{{File: "nope.ts", Line: 1}, {File: "a.ts", Line: 99}, {File: "../../etc/passwd", Line: 1}, {File: "doc:77", Line: 1}, {File: "doc:" + d.ID, Line: 2}} {
		if err := e.GiveAnswer(ctx, r, a.ID, "One.", []Ref{bad}, nil); err == nil {
			t.Fatalf("taken: %+v", bad)
		}
	}
	if err := e.GiveAnswer(ctx, r, a.ID, "One.", nil, nil); err == nil {
		t.Fatal("an answer without a place")
	}
	if err := e.GiveAnswer(ctx, r, "made-up", "One.", []Ref{{File: "a.ts", Line: 1}}, nil); err == nil {
		t.Fatal("anybody can answer")
	}
	if err := e.GiveAnswer(ctx, r, a.ID, "One.", []Ref{{File: "a.ts", Line: 1}, {File: "b.ts", Line: 2}, {File: "doc:" + d.ID, Line: 1}}, []Outdated{{Ref: Ref{File: "doc:" + d.ID, Line: 3}, Says: "19", But: "20"}}); err != nil {
		t.Fatal(err)
	}
	x := must[[]*Reply](t)(e.Replies(ctx, r, a.ID))[0]
	if x.State != "done" || x.Stale != 0 || x.New != 0 || x.Refs[0].State != "same" || x.Refs[0].Text == "" || x.Outdated[0].Text != "VAT is 19 percent" {
		t.Fatalf("%+v", x)
	}
	os.WriteFile(filepath.Join(r.Path, "a.ts"), []byte("export function total() { return 2 }\n"), 0o644)
	os.WriteFile(filepath.Join(r.Path, "b.ts"), []byte("import { total } from './a'\n\n\nexport const sum = total()\n"), 0o644)
	sh(t, r.Path, "git add . && git commit -qm more")
	x = must[[]*Reply](t)(e.Replies(ctx, r, ""))[0]
	if x.Refs[0].State != "changed" || x.Refs[1].State != "moved" || x.Refs[1].Now != 4 || x.Stale != 1 || x.New != 1 {
		t.Fatalf("%+v", x)
	}
	if err := e.DropReply(ctx, r, a.ID); err != nil {
		t.Fatal(err)
	}
	if l := must[[]*Reply](t)(e.Replies(ctx, r, "")); len(l) != 0 {
		t.Fatal("still there")
	}
}
