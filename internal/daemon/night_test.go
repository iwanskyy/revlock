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

// A project whose check runs every script under tests/.
func (d *Daemon) shaky(t *testing.T) *engine.Repo {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "revlock.toml"), []byte("[project]\nname = \"shaky\"\n[runner]\nengine = \"host\"\n[[check]]\nname = \"test\"\nrun = \"for t in tests/*.t; do sh $t || exit 1; done\"\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "tests"), 0o755)
	os.WriteFile(filepath.Join(dir, "tests/first.t"), []byte("true\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "code.txt"), []byte("bug\n"), 0o644)
	c := exec.Command("sh", "-ec", "git init -q -b main && git config user.name t && git config user.email t@t && git add . && git commit -qm first")
	c.Dir = dir
	if b, err := c.CombinedOutput(); err != nil {
		t.Fatal(string(b))
	}
	r, err := d.e.Open(d.ctx, dir)
	if err == nil {
		err = d.e.Grant(r, "host")
	}
	if err == nil {
		err = d.e.SetPrefs(d.ctx, r, engine.Prefs{Night: true})
	}
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (d *Daemon) nightEnds(t *testing.T, r *engine.Repo, lane string) engine.Watched {
	t.Helper()
	for end := time.Now().Add(25 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		d.tendOne(r.ID, true)
		l, _ := d.e.AgentRuns(d.ctx, r.ID, "state='running' AND role='check'")
		for _, a := range l {
			place := filepath.Join(d.e.Home, "work", "look-"+a.ID)
			if _, err := os.Stat(place); err != nil {
				continue
			}
			if _, err := os.Stat(filepath.Join(place, "told")); err == nil {
				continue
			}
			if x := d.as(t, r, a, "review_give", map[string]any{"verdict": "ok", "summary": "Good."}); x.IsError {
				t.Fatal(x.Text)
			}
			os.WriteFile(filepath.Join(place, "told"), nil, 0o644)
		}
		if w := d.e.WatchedLane(d.ctx, r, lane); w.State == "landed" || w.State == "waits" {
			return w
		}
	}
	l, _ := d.e.Lane(d.ctx, r, lane)
	t.Fatalf("nothing was decided: %+v %+v", l, d.e.WatchedLane(d.ctx, r, lane))
	return engine.Watched{}
}

const looker = `case "$PWD" in */look-*) while ! [ -f told ]; do sleep 0.1; done
echo '{"type":"result","subtype":"success","result":"Looked.","total_cost_usd":0.5,"usage":{"input_tokens":1,"output_tokens":1}}'; exit;; esac
`
const made = `
echo '{"type":"result","subtype":"success","result":"Made.","total_cost_usd":1,"usage":{"input_tokens":1,"output_tokens":1}}'
`

func TestNightWatch(t *testing.T) {
	for _, c := range []struct{ name, does, want, why string }{
		{"small and proven", `echo fixed > code.txt; echo 'grep -q fixed code.txt' > tests/fix.t`, "landed", ""},
		{"no test", `echo fixed > code.txt`, "waits", "no test that shows"},
		{"a test that shows nothing", `echo fixed > code.txt; echo 'true' > tests/fix.t`, "waits", "passes with the old code"},
		{"weakens a test", `echo fixed > code.txt; echo 'exit 0' > tests/first.t`, "waits", "takes lines out of a test"},
		{"touches the login", `echo fixed > login.txt; echo 'grep -q fixed login.txt' > tests/fix.t`, "waits", "mistakes are expensive"},
		{"touches the packages", `echo '{}' > package.json; echo 'test -f package.json' > tests/fix.t`, "waits", "packages or settings"},
		{"writes about passwords", `echo 'password = 1' > code.txt; echo 'grep -q pass code.txt' > tests/fix.t`, "waits", "“password”"},
		{"is large", `seq 1 80 > code.txt; echo 'grep -q 80 code.txt' > tests/fix.t`, "waits", "it changes 81 lines"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, _, _ := setup(t)
			defer d.quiet()
			r := d.shaky(t)
			fake(t, looker+c.does+made)
			id := d.issue(t, r, "TypeError in the basket")
			d.fixCrash(r, id)
			a := d.newest(t, r, 1)
			d.ended(t, r, a.ID)
			w := d.nightEnds(t, r, a.Lane)
			if w.State != c.want || !strings.Contains(w.Note, c.why) {
				t.Fatalf("%+v", w)
			}
			l, _ := d.e.Lane(d.ctx, r, a.Lane)
			if (l.State == "landed") != (c.want == "landed") {
				t.Fatal(l.State)
			}
			// The report comes in the morning, and only once.
			if m, _ := d.e.Morning(d.ctx, r, time.Now().Add(-48*time.Hour)); len(m.In)+len(m.Waits) != 0 {
				t.Fatal("told too early")
			}
			m, err := d.e.Morning(d.ctx, r, time.Now().Add(30*time.Hour))
			if err != nil || len(m.In)+len(m.Waits) != 1 || (len(m.In) == 1) != (c.want == "landed") {
				t.Fatalf("%+v %v", m, err)
			}
			d.e.MorningRead(d.ctx, r, m.At)
			if m, _ = d.e.Morning(d.ctx, r, time.Now().Add(30*time.Hour)); len(m.In)+len(m.Waits) != 0 {
				t.Fatal("told twice")
			}
		})
	}
}

func TestNightWatchLeavesOtherWorkAlone(t *testing.T) {
	d, _, _ := setup(t)
	defer d.quiet()
	r := d.shaky(t)
	fake(t, looker+`echo fixed > code.txt; echo 'grep -q fixed code.txt' > tests/fix.t`+made)
	a, err := d.startRun(r, d.issue(t, r, "A wish"), "", "person")
	if err != nil {
		t.Fatal(err)
	}
	d.ended(t, r, a.ID)
	for range 5 {
		d.tendOne(r.ID, true)
		time.Sleep(60 * time.Millisecond)
	}
	if w := d.e.WatchedLane(d.ctx, r, a.Lane); w.State != "" {
		t.Fatalf("%+v", w)
	}
	if l, _ := d.e.Lane(d.ctx, r, a.Lane); l.State != "ready" {
		t.Fatal(l.State)
	}
}
