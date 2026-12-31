package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCyclesAndDates(t *testing.T) {
	e, r, _ := two(t)
	ctx := t.Context()
	if r.CycleWeeks() != 1 {
		t.Fatal("a cycle is one week unless somebody says more")
	}
	for _, n := range []int{2, 4} { // the second time the line is there already
		if err := e.SetCycle(r, n); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(r.Path, "revlock.toml"))
		if strings.Count(string(b), "cycle_weeks") != 1 {
			t.Fatalf("%s", b)
		}
	}
	if r, _ = e.Open(ctx, r.Path); r.CycleWeeks() != 4 {
		t.Fatal(r.CycleWeeks())
	}
	if e.SetCycle(r, 9) == nil {
		t.Fatal("nine weeks")
	}
	o, err := e.IssueCreate(ctx, r, "a", "Pay", "", "", "manual")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]string{{"due": "tomorrow"}, {"cycle": "2027-13-01"}, {"estimate": "4"}} {
		if _, err := e.IssueUpdate(ctx, r, "a", o.ID, bad, ""); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	if o, err = e.IssueUpdate(ctx, r, "a", o.ID, map[string]string{"due": "2027-01-31", "cycle": "2027-01-25", "estimate": "3", "state": "done"}, ""); err != nil || o.Fields["done_at"] == "" || o.Fields["due"] != "2027-01-31" {
		t.Fatal(o, err)
	}
	at := o.Fields["done_at"]
	if o, _ = e.IssueUpdate(ctx, r, "a", o.ID, map[string]string{"priority": "low"}, ""); o.Fields["done_at"] != at {
		t.Fatal("a later change moved the day it was finished")
	}
	if o, _ = e.IssueUpdate(ctx, r, "a", o.ID, map[string]string{"state": "todo"}, ""); o.Fields["done_at"] != "" {
		t.Fatal("open again, but still finished")
	}
}
