package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/engine"
)

// The whole way of "Let an AI sort them": the agent is told what to read, and what it answers shows at the find.
func TestSortingTheFinds(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	os.WriteFile(filepath.Join(dir, "server.js"), []byte("app.get('/a', (req, res) => {\n  db.query('select * from a where b = ' + req.query.b)\n})\n"), 0o644)
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-qm", "more")
	r, _ := d.e.Open(d.ctx, dir)
	// The stand-in says back what it was told, on one line.
	fake(t, `said=$(printf %s "$1" | tr '\n' ' ' | tr -d '"\\' | head -c 3000)
echo "{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"$said\",\"total_cost_usd\":0.1,\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}"`)
	was := makers.Load()
	m := (*was)[0]
	m.args = func(_ *Daemon, _ *engine.AgentRun, _, text string, _ float64) []string { return []string{text} }
	makers.Store(&[]maker{m})
	a, err := d.question(r, engine.SortTitle+" (pl)", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for range 400 {
		l, _ := d.e.AgentRuns(d.ctx, r.ID, "id=?", a.ID)
		if a = l[0]; a.State != "running" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	list, err := d.e.Dangers(d.ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, x := range list.List {
		if x.Path == "server.js" {
			id = x.ID
		}
	}
	if id == "" || !strings.Contains(a.Summary, id) || !strings.Contains(a.Summary, "server.js") || !strings.Contains(a.Summary, "Polish") {
		t.Fatalf("the agent was not told what to read: %q %q", id, a.Summary)
	}
	if _, err := d.e.DB.ExecContext(d.ctx, `INSERT INTO answers(id,repo_id,at,text,refs,outdated,commit_sha) VALUES(?,?,0,?,'[]','[]','')`, a.ID, r.ID, id+" | harmless | it only reads"); err != nil {
		t.Fatal(err)
	}
	list, _ = d.e.Dangers(d.ctx, r)
	for _, x := range list.List {
		if x.ID == id && (x.Second != "harmless" || x.Why != "it only reads") {
			t.Fatalf("%q %q", x.Second, x.Why)
		}
	}
}
