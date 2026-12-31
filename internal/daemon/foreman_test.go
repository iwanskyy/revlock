package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/engine"
)

func (d *Daemon) goal(t *testing.T, r *engine.Repo, budget float64, land bool, tasks ...engine.Task) *engine.Goal {
	t.Helper()
	g, err := d.e.NewGoal(d.ctx, r, "", "Shop", "", engine.GoalPlanning)
	if err == nil {
		g, err = d.e.SetPlan(d.ctx, r, "ai", g.ID, "", tasks)
	}
	if err == nil {
		g, err = d.e.StartGoal(d.ctx, r, "", g.ID, budget, land, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	// A point is proven in a container, which these tests do without. The one with Docker covers that.
	for _, x := range g.Tasks {
		if _, err := d.e.IssueUpdate(d.ctx, r, "", x.Issue, map[string]string{"points": ""}, ""); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

// quiet waits until nothing works in the background any more.
func (d *Daemon) quiet() {
	d.stop()
	d.tending.Range(func(_, v any) bool { v.(*tending).mu.Lock(); return true })
}

// until drives a goal the way the daemon does, and plays the one who looks.
func (d *Daemon) until(t *testing.T, r *engine.Repo, id string, ok func(*engine.Goal) bool) *engine.Goal {
	t.Helper()
	told := map[string]bool{}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		d.tendOne(r.ID, true)
		l, _ := d.e.AgentRuns(d.ctx, r.ID, "state='running' AND role='check'")
		for _, a := range l {
			place := filepath.Join(d.e.Home, "work", "look-"+a.ID)
			if _, err := os.Stat(place); err != nil || told[a.ID] {
				continue
			}
			if x := d.as(t, r, a, "review_give", map[string]any{"verdict": "ok", "summary": "Good."}); x.IsError {
				t.Fatal(x.Text)
			}
			told[a.ID] = true
			os.WriteFile(filepath.Join(place, "told"), nil, 0o644)
		}
		g, err := d.e.Goal(d.ctx, r, id)
		if err != nil {
			t.Fatal(err)
		}
		if ok(g) {
			return g
		}
		time.Sleep(50 * time.Millisecond)
	}
	g, _ := d.e.Goal(d.ctx, r, id)
	runs, _ := d.e.AgentRuns(d.ctx, r.ID, "")
	for _, a := range runs {
		t.Logf("%+v", *a)
	}
	t.Fatal(g.Text())
	return nil
}

const worker = `case "$PWD" in */look-*) ` + `while ! [ -f told ]; do sleep 0.1; done
echo '{"type":"result","subtype":"success","result":"Looked.","total_cost_usd":0.5,"usage":{"input_tokens":1,"output_tokens":1}}'; exit;; esac
date +%s%N > "$$.txt"
echo '{"type":"result","subtype":"success","result":"Made.","total_cost_usd":1,"usage":{"input_tokens":1,"output_tokens":1}}'
`

func TestGoalIsCarriedOutInOrder(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, worker)
	p := []string{"It works"}
	g := d.goal(t, r, 30, true, engine.Task{Title: "First", Points: p}, engine.Task{Title: "Second", Points: p, After: []int{1}})
	d.tendOne(r.ID, true)
	if g, _ = d.e.Goal(d.ctx, r, g.ID); g.Tasks[1].State != "waits" {
		t.Fatal(g.Text())
	}
	g = d.until(t, r, g.ID, func(g *engine.Goal) bool { return g.State == engine.GoalDone })
	if g.Done() != 2 || g.Spent != 3 {
		t.Fatal(g.Text())
	}
	runs, _ := d.e.AgentRuns(d.ctx, r.ID, "")
	if len(runs) != 4 {
		t.Fatal("runs", len(runs))
	}
	if a := runs[1]; a.Title != "Second" || a.Role != "" || a.By != "goal" {
		t.Fatalf("%+v", a)
	}
}

func TestGoalAsksBeforeItAddsAndStopsAtItsLimit(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, worker)
	p := []string{"It works"}
	g := d.goal(t, r, 1.6, false, engine.Task{Title: "First", Points: p}, engine.Task{Title: "Second", Points: p, After: []int{1}})
	g = d.until(t, r, g.ID, func(g *engine.Goal) bool { return g.Tasks[0].State == "ready" })
	d.tendOne(r.ID, true)
	runs, _ := d.e.AgentRuns(d.ctx, r.ID, "")
	if n, err := d.e.Now(d.ctx, r); err != nil || n.Next == nil || n.Next.Kind != "land" || n.Next.ID != g.Tasks[0].Lane || strings.Contains(n.Text, "2 things need") {
		t.Fatalf("%+v %v", n, err)
	}
	if len(runs) != 2 || runs[0].Budget > 0.61 {
		t.Fatalf("%d runs, %+v", len(runs), runs[0])
	}
	if _, err := d.e.Land(d.ctx, r, "", g.Tasks[0].Lane, "ui"); err != nil {
		t.Fatal(err)
	}
	g = d.until(t, r, g.ID, func(g *engine.Goal) bool { return g.State == engine.GoalPaused })
	if g.Tasks[1].State != "next" || !strings.Contains(g.Why, "used up") {
		t.Fatal(g.Text())
	}
	if _, err := d.e.TurnGoal(d.ctx, r, "", g.ID, "go", 10); err != nil {
		t.Fatal(err)
	}
	d.until(t, r, g.ID, func(g *engine.Goal) bool { return g.Tasks[1].State == "ready" })
}

func TestGoalPausesGoesOnAndGivesUp(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, "echo x > \"$$.txt\"\nsleep 60\n")
	g := d.goal(t, r, 100, true, engine.Task{Title: "Slow", Points: []string{"It works"}})
	d.tendOne(r.ID, true)
	a := d.newest(t, r, 1)
	time.Sleep(300 * time.Millisecond)
	g, err := d.e.TurnGoal(d.ctx, r, "", g.ID, "pause", 0)
	if err != nil {
		t.Fatal(err)
	}
	d.stopGoal(r, g)
	if a = d.ended(t, r, a.ID); a.State != "stopped" {
		t.Fatalf("%+v", a)
	}
	d.tendOne(r.ID, true)
	if l, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(l) != 1 {
		t.Fatal("it went on although it is paused")
	}
	fake(t, "echo '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":true,\"result\":\"Broken.\",\"total_cost_usd\":1,\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}'\n")
	if _, err := d.e.TurnGoal(d.ctx, r, "", g.ID, "go", 0); err != nil {
		t.Fatal(err)
	}
	g = d.until(t, r, g.ID, func(g *engine.Goal) bool { return g.Tasks[0].State == "stuck" })
	l, _ := d.e.AgentRuns(d.ctx, r.ID, "")
	if len(l) != 1+engine.MaxTries || l[0].Lane != a.Lane {
		t.Fatal(len(l), g.Text())
	}
	d.tendOne(r.ID, true)
	time.Sleep(200 * time.Millisecond)
	if l, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(l) != 1+engine.MaxTries {
		t.Fatal("it never gives up")
	}
	o, _ := d.e.Now(d.ctx, r)
	if o.Next == nil || o.Next.Kind != "goal" {
		t.Fatalf("%+v", o)
	}
}

func TestPlanIsOnlyAProposal(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, "echo bad > sneaky.txt; "+untilTold)
	g, err := d.plan(r, "Shop", "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := d.newest(t, r, 1)
	place := filepath.Join(d.e.Home, "work", "look-"+a.ID)
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(filepath.Join(place, "sneaky.txt")); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if x := d.as(t, r, a, "issue_create", map[string]any{"title": "x"}); !x.IsError {
		t.Fatal("the planner can do other things")
	}
	if x := d.as(t, r, a, "brain_recall", nil); x.IsError {
		t.Fatal(x.Text)
	}
	if x := d.as(t, r, a, "goal_plan", map[string]any{"notes": "Two steps", "tasks": []any{map[string]any{"title": "A", "body": "a", "points": []string{"Works"}}}}); x.IsError {
		t.Fatal(x.Text)
	}
	os.WriteFile(filepath.Join(place, "told"), nil, 0o644)
	if a = d.ended(t, r, a.ID); a.State != "done" {
		t.Fatalf("%+v", a)
	}
	d.tendOne(r.ID, true)
	if g, _ = d.e.Goal(d.ctx, r, g.ID); g.State != engine.GoalPlan || len(g.Tasks) != 1 {
		t.Fatal(g.Text())
	}
	if l, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(l) != 1 {
		t.Fatal("it started on its own")
	}
	if _, err := os.Stat(filepath.Join(dir, "sneaky.txt")); err == nil {
		t.Fatal("the planner wrote into the project")
	}
}

func TestAgentInCirclesIsStopped(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	step := `echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"npm test"}}]}}'; sleep 0.1; `
	fake(t, `case "$(cat mode 2>/dev/null)" in "") ;; esac
i=0; while [ $i -lt 12 ]; do echo $i > now.txt; `+step+` i=$((i+1)); done
echo '{"type":"result","subtype":"success","result":"Fine."}'
`)
	a, err := d.startRun(r, d.issue(t, r, "Busy"), "", "person")
	if err != nil {
		t.Fatal(err)
	}
	if a = d.ended(t, r, a.ID); a.State != "done" {
		t.Fatalf("somebody who makes progress was stopped: %+v", a)
	}
	fake(t, `while true; do `+step+` done`)
	if a, err = d.startRun(r, d.issue(t, r, "Lost"), "", "person"); err != nil {
		t.Fatal(err)
	}
	if a = d.ended(t, r, a.ID); a.State != "failed" || !strings.Contains(a.Summary, "circles") {
		t.Fatalf("%+v", a)
	}
}

func TestAgentThatForgetsToEndIsDone(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	was := afterLimit
	afterLimit = time.Second
	defer func() { afterLimit = was }()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, `echo x > made.txt; git add made.txt; git -c user.name=a -c user.email=a@a commit -qm made
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"It is handed in."}]}}'
sleep 60
`)
	a, err := d.startRun(r, d.issue(t, r, "Hangs"), "", "person")
	if err != nil {
		t.Fatal(err)
	}
	l, _ := d.e.Lane(d.ctx, r, a.Lane)
	for range 100 {
		if _, err := os.Stat(filepath.Join(l.Path, "made.txt")); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if x := d.as(t, r, a, "work_finish", map[string]any{"summary": "Made"}); x.IsError {
		t.Fatal(x.Text)
	}
	if a = d.ended(t, r, a.ID); a.State != "done" || a.Summary != "It is handed in." {
		t.Fatalf("%+v", a)
	}
}

// The agent that talks with the person asks for one yes. Everything after that is done by Revlock.
func TestOneYesStartsAGoal(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, untilTold)
	ask := func(session, tool, args string) ToolResult {
		return d.call(d.ctx, ToolCall{Dir: dir, Client: "claude-code", Session: session, Tool: tool, Args: json.RawMessage(args)})
	}
	if x := ask("chat", "goal_plan", `{"title":"Shop","tasks":[{"title":"Basket","body":"b","points":["A basket can be filled"]}]}`); x.IsError || !strings.Contains(x.Text, "goal_start") {
		t.Fatal(x.Text)
	}
	answer := func(ok bool) (ToolResult, string) {
		done := make(chan ToolResult, 1)
		go func() { done <- ask("chat", "goal_start", `{"goal_id":"1"}`) }()
		id, impact := d.waitPending(t), ""
		d.e.DB.QueryRow(`SELECT impact FROM mcp_events WHERE id=?`, id).Scan(&impact)
		if err := d.resolve(id, ok, ""); err != nil {
			t.Fatal(err)
		}
		return <-done, impact
	}
	x, impact := answer(false)
	if g, _ := d.e.Goal(d.ctx, r, "1"); !x.IsError || g.State != engine.GoalPlan {
		t.Fatal("started without a yes:", x.Text)
	}
	if !strings.HasPrefix(impact, "Start \"Shop\": 1 task, up to $5\n") || !strings.Contains(impact, "A basket can be filled") {
		t.Fatal(impact)
	}
	if f, err := d.e.Focus(d.ctx, r.ID); err != nil || f.Now == nil || f.Now.Kind != "plan" || f.Now.Budget != 5 || len(f.Now.Steps) != 1 {
		t.Fatalf("%+v %v", f.Now, err)
	}
	if x, _ = answer(true); x.IsError {
		t.Fatal(x.Text)
	}
	g, _ := d.e.Goal(d.ctx, r, "1")
	if g.State != engine.GoalRunning || g.Budget != 5 || g.Land {
		t.Fatal(g.Text())
	}
	a := d.newest(t, r, 1)
	if a.By != "goal" {
		t.Fatalf("%+v", a)
	}
	for end := time.Now().Add(10 * time.Second); !d.ours(a.ID) && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if x := ask(a.ID, "goal_start", `{"goal_id":"1"}`); !x.IsError || !strings.Contains(x.Text, "only the agent that talks") {
		t.Fatal(x.Text)
	}
}
