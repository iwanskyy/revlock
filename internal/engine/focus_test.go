package engine

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

func two(t *testing.T) (*Engine, *Repo, *Repo) {
	t.Helper()
	t.Setenv("REVLOCK_HOME", t.TempDir())
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.DB.Close() })
	mk := func(name, file string) *Repo {
		dir := t.TempDir()
		c := exec.Command("sh", "-ec", "git init -q -b main; git config user.email a@a; git config user.name a; printf '[project]\nname = \""+name+"\"\nkey = \"AB\"\n' > revlock.toml; echo 1 > "+file+"; git add .; git commit -qm 'Begin "+name+"'")
		c.Dir = dir
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatal(string(b))
		}
		r, err := e.Open(context.Background(), dir)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	return e, mk("teashop", "checkout.js"), mk("moon-base", "rocket.js")
}

func TestFocusGivesOneThing(t *testing.T) {
	ctx := context.Background()
	e, a, b := two(t)
	low, _ := e.IssueCreate(ctx, a, "", "Paint the door", "", "low", "manual")
	big, _ := e.IssueCreate(ctx, b, "", "Fix the engine", "", "urgent", "manual")
	f, err := e.Focus(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if f.Now == nil || f.Now.ID != low.ID || f.Now.Kind != "todo" || len(f.Next) != 1 || f.Now.Why == "" {
		t.Fatalf("the open project comes first: %+v", f)
	}
	if err := e.Later(ctx, a, f.Now.Need, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if f, _ = e.Focus(ctx, a.ID); f.Now.ID != big.ID || len(f.Later) != 1 {
		t.Fatalf("%+v", f)
	}
	e.DB.Exec(`UPDATE later SET until=?`, time.Now().Unix()-1)
	if f, _ = e.Focus(ctx, a.ID); f.Now.ID != low.ID || len(f.Later) != 0 {
		t.Fatalf("it did not come back: %+v", f)
	}
}

func TestLimitAsksWhatToPutAway(t *testing.T) {
	ctx := context.Background()
	e, a, b := two(t)
	if err := e.SetLimit(2); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i, r := range []*Repo{a, b, a} {
		o, err := e.IssueCreate(ctx, r, "", "Task", "", "", "manual")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, o.ID)
		if i < 2 {
			if _, _, err := e.IssueStart(ctx, r, "", o.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	var full *FullError
	if err := e.Room(ctx, a.ID, "issue", ids[2]); !errors.As(err, &full) || len(full.Open) != 2 {
		t.Fatal(err)
	}
	if err := e.Room(ctx, a.ID, "issue", ids[0]); err != nil {
		t.Fatal("what is open may go on:", err)
	}
	if err := e.PutAway(ctx, b, "", "issue", ids[1]); err != nil {
		t.Fatal(err)
	}
	if err := e.Room(ctx, a.ID, "issue", ids[2]); err != nil {
		t.Fatal(err)
	}
	f, _ := e.Focus(ctx, a.ID)
	if len(f.Away) != 1 || len(f.Open) != 1 || f.Away[0].Repo != b.ID {
		t.Fatalf("%+v", f)
	}
	for _, s := range f.Next {
		if s.Repo == b.ID {
			t.Fatal("something put away is offered again")
		}
	}
	l, _, err := e.WorkStart(ctx, a, WorkOpts{Title: "Rebuild"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.PutAway(ctx, a, "", "lane", l.ID); err != nil {
		t.Fatal(err)
	}
	if f, _ = e.Focus(ctx, a.ID); len(f.Away) != 2 || len(f.Open) != 1 {
		t.Fatalf("%+v", f)
	}
	e.SetLimit(0)
	if err := e.Room(ctx, b.ID, "issue", "x"); err != nil {
		t.Fatal(err)
	}
}

func TestThoughtFindsItsProject(t *testing.T) {
	ctx := context.Background()
	e, a, b := two(t)
	e.IssueCreate(ctx, a, "", "Checkout page", "", "", "manual")
	x, err := e.Jot(ctx, "", "the checkout should ask for a coupon", "")
	if err != nil || x.Repo != a.ID {
		t.Fatalf("%+v %v", x, err)
	}
	o, _ := e.Get(ctx, a, Issues, x.Issue)
	if o.Fields["state"] != "triage" || o.Fields["source"] != "thought" {
		t.Fatalf("%+v", o.Fields)
	}
	if x, _ = e.Jot(ctx, "", "Moon base: more windows", ""); x.Repo != b.ID {
		t.Fatalf("%+v", x)
	}
	if o, _ = e.Get(ctx, b, Issues, x.Issue); o.Fields["title"] != "more windows" {
		t.Fatalf("%+v", o.Fields)
	}
	if x, _ = e.PlaceThought(ctx, "", x.ID, a.ID); x.Repo != a.ID {
		t.Fatalf("%+v", x)
	}
	if o, _ = e.Get(ctx, b, Issues, o.ID); o.Fields["state"] != "done" {
		t.Fatal("it is in both projects")
	}
	y, _ := e.Jot(ctx, "", "buy milk", b.ID)
	if y.Repo != "" || len(y.Maybe) != 2 || y.Maybe[0].Repo != b.ID {
		t.Fatalf("%+v", y)
	}
	if l, _ := e.Thoughts(ctx); len(l) != 1 || l[0].ID != y.ID {
		t.Fatalf("%+v", l)
	}
	if err := e.DropThought(ctx, "", y.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.Thoughts(ctx); len(l) != 0 {
		t.Fatal("still there")
	}
}

func TestThreadLeadsBack(t *testing.T) {
	ctx := context.Background()
	e, a, _ := two(t)
	o, _ := e.IssueCreate(ctx, a, "", "Coupons", "", "", "manual")
	if v, err := e.Thread(ctx, a); err != nil || v.Since != 0 || v.Was != "Begin teashop" || v.Next == nil || v.Next.ID != o.ID {
		t.Fatalf("%+v %v", v, err)
	}
	if err := e.Looked(ctx, a, "issues", o.ID, "Coupons"); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-3 * time.Hour).Unix()
	e.DB.Exec(`UPDATE visits SET seen=?1, at=?1`, past)
	c := exec.Command("git", "commit", "-q", "--allow-empty", "-m", "More")
	c.Dir = a.Path
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	v, err := e.Thread(ctx, a)
	if err != nil || v.Since != past || v.How != "looked" && v.How != "saved" || len(v.Changed) == 0 {
		t.Fatalf("%+v %v", v, err)
	}
	if v2, _ := e.Thread(ctx, a); v2.Since != past {
		t.Fatal("a second look forgot the visit")
	}
}
