package daemon

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/engine"
)

// two puts two scripts in the place of Claude Code and Codex.
func two(t *testing.T, claude, codex string) {
	fake(t, claude)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "fake-codex"), []byte("#!/bin/sh\n"+codex), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	l := *makers.Load()
	m := l[0]
	m.id, m.title, m.bin = "codex", "Codex", "fake-codex"
	l = append([]maker{l[0]}, m)
	makers.Store(&l)
}

func (d *Daemon) newest(t *testing.T, r *engine.Repo, n int) *engine.AgentRun {
	t.Helper()
	for range 160 {
		if l, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(l) >= n {
			return l[0]
		}
		time.Sleep(50 * time.Millisecond)
	}
	l, _ := d.e.AgentRuns(d.ctx, r.ID, "")
	for _, a := range l {
		t.Logf("%+v", *a)
	}
	ls, _ := d.e.Lanes(d.ctx, r)
	for _, x := range ls {
		t.Logf("lane %s %s dirty %d: %s", x.ID, x.State, x.Dirty, x.Message)
	}
	t.Fatalf("there are %d runs, not %d", len(l), n)
	return nil
}

func (d *Daemon) as(t *testing.T, r *engine.Repo, run *engine.AgentRun, tool string, args any) ToolResult {
	t.Helper()
	b, _ := json.Marshal(args)
	return d.call(d.ctx, ToolCall{Dir: r.Path, Client: run.Agent, Session: run.ID, Tool: tool, Args: b})
}

const untilTold = `while ! [ -f told ]; do sleep 0.1; done
echo '{"type":"result","subtype":"success","result":"Done."}'
`

func TestAnotherAgentGoesOnAfterTheLimit(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	limit := `echo '{"type":"assistant","message":{"content":[{"type":"text","text":"The basket is half done"}]}}'
echo half > half.txt
echo '{"type":"result","subtype":"success","is_error":true,"result":"You have hit your usage limit"}'
`
	two(t, limit, `test -f half.txt && echo rest > rest.txt
echo '{"type":"result","subtype":"success","result":"Finished."}'
`)
	a, err := d.startRun(r, d.issue(t, r, "Basket"), "claude-code", "person")
	if err != nil {
		t.Fatal(err)
	}
	if a = d.ended(t, r, a.ID); a.State != "limit" {
		t.Fatalf("%+v", a)
	}
	l, _ := d.e.Lane(d.ctx, r, a.Lane)
	if l.Baton == nil || l.Baton.Why != "limit" || !strings.Contains(l.Baton.Done, "half done") {
		t.Fatalf("%+v", l.Baton)
	}
	if n, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(n) != 1 {
		t.Fatal("it was handed on although nobody switched that on")
	}
	b, err := d.goOn(r, a.Lane, "codex", "person")
	if err != nil {
		t.Fatal(err)
	}
	b = d.ended(t, r, b.ID)
	if b.State != "done" || b.Lane != a.Lane || b.Prev != a.ID || len(b.Commits) == 0 {
		t.Fatalf("%+v", b)
	}
	// By itself, and only to one that still has room.
	if err := d.e.SetPrefs(d.ctx, r, engine.Prefs{Relay: true}); err != nil {
		t.Fatal(err)
	}
	two(t, limit, limit)
	if _, err := d.startRun(r, d.issue(t, r, "Two"), "claude-code", "person"); err != nil {
		t.Fatal(err)
	}
	c := d.newest(t, r, 4)
	if c.Agent != "codex" || c.By != "relay" {
		t.Fatalf("%+v", c)
	}
	d.ended(t, r, c.ID)
	time.Sleep(500 * time.Millisecond)
	if n, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(n) != 4 {
		t.Fatal("they hand it back and forth", len(n))
	}
}

func TestSecondAgentLooks(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	two(t, `echo x >> made.txt
echo '{"type":"result","subtype":"success","result":"Made."}'
`, "echo mine > new.txt; git add . ; git commit -qm sneaky; "+untilTold)
	if err := d.e.SetPrefs(d.ctx, r, engine.Prefs{Second: true}); err != nil {
		t.Fatal(err)
	}
	a, err := d.startRun(r, d.issue(t, r, "Make it"), "claude-code", "person")
	if err != nil {
		t.Fatal(err)
	}
	look := d.newest(t, r, 2)
	if look.Role != "check" || look.Agent != "codex" || look.By != "auto" {
		t.Fatalf("%+v", look)
	}
	place := filepath.Join(d.e.Home, "work", "look-"+look.ID)
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(place, "new.txt")); err == nil {
			break
		} else if i > 100 {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if x := d.as(t, r, look, "work_start", map[string]any{"title": "Mine"}); !x.IsError {
		t.Fatal("the one who looks can start work")
	}
	d.ended(t, r, a.ID)
	if x := d.as(t, r, a, "review_give", map[string]any{"verdict": "ok", "summary": "fine"}); !x.IsError {
		t.Fatal("the maker reviewed its own work")
	}
	if x := d.as(t, r, look, "review_give", map[string]any{"verdict": "problems", "summary": "No.", "findings": []any{map[string]any{"file": "made.txt", "line": 1, "problem": "Says x"}}}); x.IsError {
		t.Fatal(x.Text)
	}
	os.WriteFile(filepath.Join(place, "told"), nil, 0o644)
	// It goes back to the one who made it, and then is looked at again.
	third := d.newest(t, r, 4)
	if third.Role != "check" {
		t.Fatalf("%+v", third)
	}
	all, _ := d.e.AgentRuns(d.ctx, r.ID, "")
	if back := all[1]; back.Agent != "claude-code" || back.By != "check" || back.Lane != a.Lane || back.State != "done" {
		t.Fatalf("%+v", back)
	}
	l, _ := d.e.Lane(d.ctx, r, a.Lane)
	if _, err := os.Stat(filepath.Join(l.Path, "new.txt")); err == nil {
		t.Fatal("what the one who looks wrote got into the work")
	}
	if _, err := os.Stat(place); err == nil {
		t.Fatal("the throwaway folder was left behind")
	}
	if x := d.as(t, r, third, "review_give", map[string]any{"verdict": "ok", "summary": "Good now."}); x.IsError {
		t.Fatal(x.Text)
	}
	os.WriteFile(filepath.Join(d.e.Home, "work", "look-"+third.ID, "told"), nil, 0o644)
	if x := d.ended(t, r, third.ID); x.State != "done" || x.Summary != "Good now." {
		t.Fatalf("%+v", x)
	}
	if l, err := d.e.Land(d.ctx, r, "", a.Lane, "ui"); err != nil || l.State != "landed" {
		t.Fatal(l, err)
	}
	if out, _ := exec.Command("git", "-C", dir, "log", "--all", "--format=%s").Output(); strings.Contains(string(out), "sneaky") {
		t.Fatal("the one who looks left a commit")
	}
}

func TestQuestionWaitsForThePerson(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, `test -f asked && { echo '{"type":"result","subtype":"success","result":"Gross it is."}'; exit; }
echo 1 > asked
`+untilTold)
	a, err := d.startRun(r, d.issue(t, r, "Prices"), "", "person")
	if err != nil {
		t.Fatal(err)
	}
	l, _ := d.e.Lane(d.ctx, r, a.Lane)
	q, err := d.e.AskPerson(d.ctx, r, engine.AskOpts{Question: "Net or gross?", Options: []string{"Net", "Gross"}, Agent: "claude-code", Lane: l.ID})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(l.Path, "told"), nil, 0o644)
	if a = d.ended(t, r, a.ID); a.State != "waiting" {
		t.Fatalf("%+v", a)
	}
	d.tendOne(r.ID, true)
	if n, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(n) != 1 {
		t.Fatal("it went on without an answer")
	}
	if _, err := d.e.Answer(d.ctx, r, "", q.ID, "Gross"); err != nil {
		t.Fatal(err)
	}
	d.tendOne(r.ID, true)
	b := d.newest(t, r, 2)
	if b = d.ended(t, r, b.ID); b.State != "done" || b.By != "answer" || b.Lane != a.Lane {
		t.Fatalf("%+v", b)
	}
	d.tendOne(r.ID, true)
	if n, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(n) != 2 {
		t.Fatal("started again for the same answer")
	}
}
