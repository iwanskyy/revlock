package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/agents"
	"revlock/internal/box"
	"revlock/internal/engine"
)

// fake puts a script in the place of Claude Code. It runs in the real sandbox.
func fake(t *testing.T, script string) {
	if box.Available() != nil {
		t.Skip("no sandbox on this system")
	}
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "fake-agent"), []byte("#!/bin/sh\n"+script), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	was := makers.Load()
	t.Cleanup(func() { makers.Store(was) })
	makers.Store(&[]maker{{id: "claude-code", title: "Claude Code", bin: "fake-agent", line: claudeLine, full: true,
		args: func(*Daemon, *engine.AgentRun, string, string, float64) []string { return nil }}})
}

func (d *Daemon) issue(t *testing.T, r *engine.Repo, title string) string {
	o, err := d.e.IssueCreate(d.ctx, r, "t", title, "", "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	return o.ID
}

func (d *Daemon) ended(t *testing.T, r *engine.Repo, id string) *engine.AgentRun {
	for range 400 {
		a, err := d.e.AgentRunByID(d.ctx, r.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		d.mu.Lock()
		_, on := d.running[id]
		d.mu.Unlock()
		if a.State != "running" && !on {
			return a
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the run did not end")
	return nil
}

func TestAgentRun(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	secret := filepath.Join(d.e.Home, "outside")
	fake(t, `echo fixed > fix.txt
git -c user.name=a -c user.email=a@a commit -q --allow-empty -m "Fix it" >/dev/null 2>&1
echo no > "`+secret+`" 2>/dev/null
echo no > "`+dir+`/revlock.toml" 2>/dev/null
echo '{"type":"assistant","message":{"content":[{"type":"text","text":"I fix it"}]}}'
echo '{"type":"result","subtype":"success","result":"Fixed.","total_cost_usd":0.25,"usage":{"input_tokens":10,"cache_read_input_tokens":5,"output_tokens":3}}'
`)
	id := d.issue(t, r, "It is broken")
	a, err := d.startRun(r, id, "", "person")
	if err != nil {
		t.Fatal(err)
	}
	a = d.ended(t, r, a.ID)
	if a.State != "done" || a.Cost != 0.25 || a.In != 15 || a.Out != 3 || !strings.HasPrefix(a.Summary, "Fixed.") || len(a.Commits) == 0 {
		t.Fatalf("%+v", a)
	}
	if l, err := d.e.Lane(d.ctx, r, a.Lane); err != nil || l.State != "ready" {
		t.Fatal("work it did not hand in itself was not checked", l, err)
	}
	if _, err := os.Stat(secret); err == nil {
		t.Fatal("it wrote outside its folder")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "revlock.toml")); !strings.Contains(string(b), "[project]") {
		t.Fatal("it changed the person's copy")
	}
	if w, err := d.e.WhyCommit(d.ctx, r, a.Commits[0]); err != nil || w == nil || w.ID != a.ID {
		t.Fatal("the commit does not say where it came from", w, err)
	}
	if w, _ := d.e.WhyCommit(d.ctx, r, strings.Repeat("0", 40)); w != nil {
		t.Fatal("an unknown commit has a reason")
	}
	l, _ := d.e.RunLines(d.ctx, a.ID)
	if len(l) == 0 || l[0]["text"] != "I fix it" {
		t.Fatal(l)
	}
}

func TestAgentRunLimitsAndStop(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, "sleep 30\n")
	var runs []*engine.AgentRun
	// A person may start more than the automatic ones; here they have said three.
	if err := agents.Write(d.e.Home, agents.Setup{AtOnce: maxRuns}); err != nil {
		t.Fatal(err)
	}
	var first string
	for i := range maxRuns {
		id := d.issue(t, r, "Issue "+string(rune('a'+i)))
		a, err := d.startRun(r, id, "", "person")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = id
			if _, err := d.startRun(r, id, "", "person"); err == nil || !strings.Contains(err.Error(), "already at work on") {
				t.Fatal("the same issue went to two agents", err)
			}
		}
		runs = append(runs, a)
	}
	if _, err := d.startRun(r, d.issue(t, r, "One more"), "", "person"); err == nil {
		t.Fatal("no limit")
	}
	for _, a := range runs {
		d.mu.Lock()
		stop := d.running[a.ID].stop
		d.mu.Unlock()
		stop(errStopped)
	}
	for _, a := range runs {
		if a = d.ended(t, r, a.ID); a.State != "stopped" {
			t.Fatalf("%+v", a)
		}
	}
	_ = first
}

func TestCrashGoesToAnAgentOnlyWhenAsked(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, `echo '{"type":"result","subtype":"error_max_budget_usd","is_error":true}'`)
	id := d.issue(t, r, "TypeError in checkout")
	count := func() int { l, _ := d.e.AgentRuns(d.ctx, r.ID, ""); return len(l) }
	d.fixCrash(r, id)
	if count() != 0 {
		t.Fatal("started without being asked")
	}
	p := d.e.Prefs(d.ctx, r)
	p.Autofix = true
	if err := d.e.SetPrefs(d.ctx, r, p); err != nil {
		t.Fatal(err)
	}
	d.fixCrash(r, id)
	l, _ := d.e.AgentRuns(d.ctx, r.ID, "")
	if len(l) != 1 || l[0].By != "crash" {
		t.Fatal(l)
	}
	if a := d.ended(t, r, l[0].ID); a.State != "failed" || !strings.Contains(a.Summary, "max budget") {
		t.Fatalf("%+v", a)
	}
	d.fixCrash(r, id)
	if count() != 1 {
		t.Fatal("the same crash was given twice")
	}
	for i := range maxAuto + 1 {
		n := d.issue(t, r, "Crash "+string(rune('a'+i)))
		d.fixCrash(r, n)
		for _, a := range func() []*engine.AgentRun { l, _ := d.e.AgentRuns(d.ctx, r.ID, ""); return l }() {
			d.ended(t, r, a.ID)
		}
	}
	if count() != maxAuto {
		t.Fatal("more than the daily limit", count())
	}
}
