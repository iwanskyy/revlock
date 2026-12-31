package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/engine"
)

// Ten workers, fourteen issues: all are done, each once, and every agent was told about the others.
func TestSwarm(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	two(t, `f="made-$$.txt"; echo done > "$f"; sleep 8
echo '{"type":"result","subtype":"success","result":"Made."}'
`, `echo done > "made-$$.txt"; sleep 8
echo '{"type":"result","subtype":"success","result":"Made."}'
`)
	for i := range 14 {
		d.issue(t, r, "Task number "+string(rune('a'+i)))
	}
	who := []string{"claude-code", "codex", "claude-code", "codex", "claude-code", "codex", "claude-code", "codex", "claude-code", "codex"}
	began := time.Now()
	s, err := d.startSwarm(d.ctx, r, who, nil)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Fatal("the answer waited for the agents:", took)
	}
	// Ten places are taken at once. How fast they fill depends on the computer, so that is only reported.
	for at, most := 0, 0; most < 10; most = max(most, at) {
		time.Sleep(20 * time.Millisecond)
		d.mu.Lock()
		at = len(d.running)
		d.mu.Unlock()
		d.swarms.Lock()
		over := len(d.swarms.of[r.ID].Queue) == 0 && !d.swarms.of[r.ID].busy()
		d.swarms.Unlock()
		if over || time.Since(began) > 90*time.Second {
			t.Log("most at once on this computer now:", most, s.Note)
			if most < 2 {
				t.Fatal("one at a time")
			}
			break
		}
	}
	t.Log("waited", time.Since(began))
	if _, err := d.startSwarm(d.ctx, r, who, nil); err == nil {
		t.Fatal("a second swarm over the first")
	}
	for i := 0; ; i++ {
		d.swarms.Lock()
		x := d.swarms.of[r.ID].copy()
		busy := d.swarms.of[r.ID].busy()
		d.swarms.Unlock()
		if !busy && len(x.Queue) == 0 {
			seen := map[string]bool{}
			for _, o := range x.Done {
				if o.State != "done" || seen[o.Issue] {
					t.Fatalf("%+v", x.Done)
				}
				seen[o.Issue] = true
			}
			if len(seen) != 14 {
				t.Fatal(len(seen), x.Note)
			}
			break
		}
		if i > 3000 {
			t.Fatalf("not finished: %+v", x)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if b := d.briefing(d.ctx, r, "none"); !strings.Contains(b, "board-"+r.ID) {
		t.Fatal(b)
	}
	if _, err := os.Stat(boardFile(d.e.Home, r.ID)); err != nil {
		t.Fatal(err)
	}
}

// Inside its closed folder an agent can read who else is at work, and no other agent's words get in as orders.
func TestAgentsSeeEachOther(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	board := boardFile(d.e.Home, r.ID)
	two(t, `sleep 2; cat '`+board+`' > seen.txt
echo '{"type":"result","subtype":"success","result":"Looked."}'
`, `echo x > shared.txt; sleep 6
echo '{"type":"result","subtype":"success","result":"Made."}'
`)
	other, err := d.startRun(r, d.issue(t, r, "Paint the shed"), "codex", "person")
	if err != nil {
		t.Fatal(err)
	}
	a, err := d.startRun(r, d.issue(t, r, "Look around"), "claude-code", "person")
	if err != nil {
		t.Fatal(err)
	}
	if a = d.ended(t, r, a.ID); a.State != "done" {
		t.Fatalf("%+v", a)
	}
	out, err := exec.Command("git", "-C", dir, "show", a.Branch+":seen.txt").Output()
	if err != nil || !strings.Contains(string(out), "Paint the shed") {
		t.Fatal(string(out), err)
	}
	d.ended(t, r, other.ID)
}

// What a stopped swarm had begun is gone on with by the next one, in the same lane.
func TestSwarmGoesOnWithWhatWasStopped(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	go_ := filepath.Join(t.TempDir(), "go")
	script := `echo part >> part.txt; while [ ! -f '` + go_ + `' ]; do sleep 0.2; done
echo '{"type":"result","subtype":"success","result":"Made."}'
`
	two(t, script, script)
	issue := d.issue(t, r, "Paint the shed")
	if _, err := d.startSwarm(d.ctx, r, []string{"claude-code"}, nil); err != nil {
		t.Fatal(err)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 1000 {
			if ok() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal(what)
	}
	runs := func() []*engine.AgentRun {
		l, err := d.e.AgentRuns(d.ctx, r.ID, "role=''")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	wait("never started", func() bool { return len(runs()) == 1 })
	time.Sleep(time.Second)
	d.stopSwarm(r)
	wait("never stopped", func() bool { return runs()[0].State == "stopped" })
	first := runs()[0]
	os.WriteFile(go_, nil, 0o600)
	// The agent cannot see that file from its closed folder, so it is given another script that just ends.
	two(t, "echo '{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"Made.\"}'\n", "exit 0\n")
	s, err := d.startSwarm(d.ctx, r, []string{"claude-code"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Queue) > 1 {
		t.Fatalf("%+v", s)
	}
	wait("not gone on with", func() bool { l := runs(); return len(l) == 2 && l[0].State == "done" })
	if again := runs()[0]; again.Lane != first.Lane || again.Issue != issue {
		t.Fatalf("%+v %+v", first, again)
	}
}
