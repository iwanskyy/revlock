package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/engine"
)

func (d *Daemon) job(t *testing.T, r *engine.Repo, id string, want string) *engine.JobView {
	t.Helper()
	var v *engine.JobView
	for range 300 {
		l, err := d.e.Jobs(d.ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range l {
			if v = x; x.ID == id && strings.Contains(x.Note, want) {
				return x
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%q did not come: %+v", want, v)
	return nil
}

func TestStandingJobRunsOnceWhenDue(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, `echo x >> "$HOME/../count" 2>/dev/null
echo '{"type":"result","subtype":"success","result":"All packages are new.","total_cost_usd":0.4,"usage":{"input_tokens":1,"output_tokens":1}}'`)
	j, err := d.e.SaveJob(d.ctx, r, engine.Job{Title: "Look after packages", When: "night", Hour: 0, Each: 1, Month: 1, On: true})
	if err != nil {
		t.Fatal(err)
	}
	runs := func() int { l, _ := d.e.AgentRuns(d.ctx, r.ID, ""); return len(l) }
	d.jobs(r)
	if runs() != 0 {
		t.Fatal("it ran for a night before it was made")
	}
	old := func() {
		if err := d.e.EditTrust(func(x *engine.Trust) error { x.Jobs[r.ID][0].Created = 5; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	old()
	d.jobs(r)
	v := d.job(t, r, j.ID, "nothing had to be changed")
	if o, _ := d.e.Get(d.ctx, r, engine.Issues, v.Issue); o.Fields["state"] != "done" {
		t.Fatalf("%+v", o.Fields)
	}
	d.jobs(r)
	if n := runs(); n != 1 {
		t.Fatal("ran again on the same day", n)
	}
	if v.Spent != .4 {
		t.Fatal(v.Spent)
	}
	// The month is nearly used up, then it is.
	d.e.JobDid(r, j.ID, v.Issue, "", 1)
	d.jobs(r)
	d.job(t, r, j.ID, "nothing had to be changed")
	if l, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(l) != 2 || l[0].Budget > .61 {
		t.Fatalf("%d %+v", len(l), l[0])
	}
	d.e.JobDid(r, j.ID, v.Issue, "", 1)
	d.jobs(r)
	d.job(t, r, j.ID, "used up")
	if runs() != 2 {
		t.Fatal("it went over the limit of the month")
	}
}

func TestStandingJobLeavesItsWorkToThePerson(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	x, err := d.e.KeepRecipe(d.ctx, r, engine.Recipe{Title: "Renew", Steps: "1. Look at made.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fake(t, `cat > told.txt; echo x > made.txt
echo '{"type":"result","subtype":"success","result":"Renewed.","total_cost_usd":0.4,"usage":{"input_tokens":1,"output_tokens":1}}'`)
	j, err := d.e.SaveJob(d.ctx, r, engine.Job{Title: "Renew", When: "night", Hour: 0, Each: 1, Month: 9, On: true, Recipe: x.ID})
	if err != nil {
		t.Fatal(err)
	}
	l, _ := d.e.Jobs(d.ctx, r)
	if err := d.runJob(r, l[0], ""); err != nil {
		t.Fatal(err)
	}
	v := d.job(t, r, j.ID, "waits for you")
	lanes, _ := d.e.Lanes(d.ctx, r)
	if len(lanes) != 1 || !lanes[0].Active() || lanes[0].Issue != v.Issue {
		t.Fatalf("%+v", lanes)
	}
	if b, _ := os.ReadFile(filepath.Join(lanes[0].Path, "told.txt")); len(b) > 0 && !strings.Contains(string(b), "Look at made.txt") {
		t.Fatal("the recipe was not told", string(b))
	} else if len(b) == 0 {
		t.Log("the prompt does not come through the input")
	}
	d.tendOne(r.ID, true)
	if o, _ := d.e.Get(d.ctx, r, engine.Issues, v.Issue); o.Fields["state"] == "done" {
		t.Fatal("it went in by itself")
	}
}

func TestQuestionIsAnsweredWithPlaces(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, untilTold)
	a, err := d.question(r, "What is this called?", "", "")
	if err != nil {
		t.Fatal(err)
	}
	place := filepath.Join(d.e.Home, "work", "look-"+a.ID)
	for range 100 {
		if _, err := os.Stat(place); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, x := range []string{"issue_create", "work_start", "recipe_propose"} {
		if y := d.as(t, r, a, x, map[string]any{"title": "x", "when": "x", "steps": []string{"x"}}); !y.IsError {
			t.Fatal("one that only answers can do", x)
		}
	}
	if x := d.as(t, r, a, "answer_give", map[string]any{"text": "App", "refs": []any{map[string]any{"file": "revlock.toml", "line": 999}}}); !x.IsError {
		t.Fatal("a wrong place was taken")
	}
	if x := d.as(t, r, a, "answer_give", map[string]any{"text": "App", "refs": []any{map[string]any{"file": "revlock.toml", "line": 2, "note": "its name"}}}); x.IsError {
		t.Fatal(x.Text)
	}
	os.WriteFile(filepath.Join(place, "told"), nil, 0o644)
	if a = d.ended(t, r, a.ID); a.State != "done" || a.Summary != "App" {
		t.Fatalf("%+v", a)
	}
	l, err := d.e.Replies(d.ctx, r, "")
	if err != nil || len(l) != 1 || l[0].Refs[0].Text != `name = "app"` {
		t.Fatalf("%+v %v", l, err)
	}
	if ls, _ := d.e.Lanes(d.ctx, r); len(ls) != 0 {
		t.Fatal("a question made a lane")
	}
	fake(t, `echo '{"type":"result","subtype":"success","result":"Dunno."}'`)
	if a, err = d.question(r, "And now?", a.ID, ""); err != nil {
		t.Fatal(err)
	}
	if a = d.ended(t, r, a.ID); a.State != "failed" || !strings.Contains(a.Summary, "no answer") {
		t.Fatalf("%+v", a)
	}
}
