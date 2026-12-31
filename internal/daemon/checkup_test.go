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

// Every part is read once, one after the other. What was repaired waits for the person, what was only noticed is listed.
func TestCheckupReadsEveryPart(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	for _, n := range []string{"shop/cart.js", "mail/send.js", "user/name.js"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, n)), 0o755)
		os.WriteFile(filepath.Join(dir, n), []byte("export function "+strings.TrimSuffix(filepath.Base(n), ".js")+"(x) {\n"+strings.Repeat("  x = x * 3 + 1; // one more step of it\n", 1300)+"  return x\n}\n"), 0o644)
	}
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-qm", "more")
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, `echo '{"type":"system","subtype":"init","model":"small-1"}'
case "$PWD" in *mail*) echo repaired >> fix.txt; git add fix.txt; git -c user.name=a -c user.email=a@a commit -q -m "Repair" ;; esac
echo '{"type":"result","subtype":"success","result":"Read it.","total_cost_usd":0.2,"usage":{"input_tokens":1,"output_tokens":1}}'`)
	if err := d.e.StartCheckup(d.ctx, r, "", 20, false, false); err != nil {
		t.Fatal(err)
	}
	var v *engine.CheckupView
	for range 400 {
		d.checkup(r)
		var err error
		if v, err = d.e.Checkup(d.ctx, r); err != nil {
			t.Fatal(err)
		}
		if !v.On {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if v.On || v.Note != "done" || v.Left != 0 || len(v.Parts) < 3 || v.Model != "small-1" {
		t.Fatalf("%+v", v)
	}
	l, _ := d.e.AgentRuns(d.ctx, r.ID, "")
	if len(l) != len(v.Parts) || v.Spent < .2*float64(len(l))-.01 {
		t.Fatalf("%d runs for %d parts, $%.2f", len(l), len(v.Parts), v.Spent)
	}
	for _, p := range v.Parts {
		if p.State != "done" || p.Run == "" {
			t.Errorf("%+v", p)
		}
	}
	// Started again, nothing has changed, so nothing is read and nothing is paid.
	if err := d.e.StartCheckup(d.ctx, r, "", 20, false, false); err != nil {
		t.Fatal(err)
	}
	d.checkup(r)
	if n, _ := d.e.AgentRuns(d.ctx, r.ID, ""); len(n) != len(l) {
		t.Error("it read the same again")
	}
}

func TestCheckupStopsAtItsLimit(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, _ := d.e.Open(d.ctx, dir)
	fake(t, `echo '{"type":"result","subtype":"success","result":"Read it.","total_cost_usd":0.9,"usage":{"input_tokens":1,"output_tokens":1}}'`)
	os.WriteFile(filepath.Join(dir, "a.js"), []byte("export function a() {\n"+strings.Repeat("  b(1, 2, 3, 4)\n", 2200)+"}\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "c.js"), []byte("export function c() {\n"+strings.Repeat("  d(1, 2, 3, 4)\n", 2200)+"}\n"), 0o644)
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-qm", "more")
	d.e.StartCheckup(d.ctx, r, "", 1, false, false)
	for range 200 {
		d.checkup(r)
		if v, _ := d.e.Checkup(d.ctx, r); !v.On {
			if v.Note != "budget" || v.Left == 0 || v.Spent != .9 {
				t.Fatalf("%+v", v)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("it did not end")
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	c.Dir = dir
	if b, err := c.CombinedOutput(); err != nil {
		t.Fatal(string(b))
	}
}
