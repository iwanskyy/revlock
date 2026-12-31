package daemon

import (
	"testing"
	"time"
)

func TestTwoAnswersToOneIssue(t *testing.T) {
	d, dir, _ := setup(t)
	r, _ := d.e.Open(d.ctx, dir)
	answer := func(file string) string {
		return "echo " + file + " > " + file + ".txt\necho '{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"Done.\"}'\n"
	}
	two(t, answer("one"), answer("two"))
	id := d.issue(t, r, "Basket")
	l, err := d.race(d.ctx, r, id, nil)
	if err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	a, b := d.ended(t, r, l[0].ID), d.ended(t, r, l[1].ID)
	if a.State != "done" || b.State != "done" || a.Lane == b.Lane || a.Branch == b.Branch {
		t.Fatalf("%+v\n%+v", a, b)
	}
	if _, err := d.race(d.ctx, r, id, nil); err == nil {
		t.Fatal("a second race started over the first")
	}
	x, err := d.e.Lane(d.ctx, r, a.Lane)
	if err != nil || !x.Race || x.PR == "" {
		t.Fatal(x, err)
	}
	// Taking one adds it to the main code; dropping the other leaves the issue solved.
	for range 200 {
		if x, _ = d.e.Lane(d.ctx, r, b.Lane); x.State == "ready" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got, err := d.e.Land(d.ctx, r, me, b.Lane, "ui"); err != nil || got.State != "landed" {
		t.Fatalf("%+v %v", x, err)
	}
	if _, err := d.e.Drop(d.ctx, r, me, a.Lane); err != nil {
		t.Fatal(err)
	}
	if o, err := d.e.Get(d.ctx, r, "issues", id); err != nil || o.Fields["state"] == "todo" || o.Fields["state"] == "in_progress" {
		t.Fatal("the issue went back to the pile although the other answer is still there", o.Fields, err)
	}
}
