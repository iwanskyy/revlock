package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkIsTakenBack(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	land := func(title, file, text string) *Lane {
		t.Helper()
		l := begin(t, e, r, "claude-code", title, "")
		put(t, l, file, text)
		l = must[*Lane](t)(e.Lane(ctx, r, l.ID))
		if err := e.SetPlain(ctx, r, l, "People  can\nbuy "+title); err != nil {
			t.Fatal(err)
		}
		must[*Lane](t)(e.WorkFinish(ctx, r, l, "done", "ui"))
		return must[*Lane](t)(e.Land(ctx, r, "", l.ID, "ui"))
	}
	a := land("apples", "a.txt", "apples\n")
	b := land("pears", "b.txt", "pears\n")
	c := land("more apples", "a.txt", "apples\nand more\n")
	l := must[[]*Effect](t)(e.Effects(ctx, r))
	if len(l) != 3 || l[0].Plain != "People can buy more apples" || l[0].Undo != "yes" || l[0].Who != "claude-code" {
		t.Fatalf("%+v", l[0])
	}
	if _, err := e.UndoWork(ctx, r, a.ID); err == nil || !strings.Contains(err.Error(), "later work builds on this") {
		t.Fatal("what others build on was taken out:", err)
	}
	u := must[*Lane](t)(e.UndoWork(ctx, r, b.ID))
	if _, err := e.UndoWork(ctx, r, b.ID); err == nil {
		t.Fatal("taken back twice")
	}
	must[*Lane](t)(e.WorkFinish(ctx, r, u, "", "ui"))
	if s, _ := r.G.Out(ctx, "show", "main:b.txt"); s != "pears" {
		t.Fatal("it went in before anybody said so")
	}
	must[*Lane](t)(e.Land(ctx, r, "", u.ID, "ui"))
	if _, err := r.G.Out(ctx, "show", "main:b.txt"); err == nil {
		t.Fatal("it is still there")
	}
	if s, _ := r.G.Out(ctx, "show", "main:a.txt"); s != "apples\nand more" {
		t.Fatal("later work is gone too:", s)
	}
	for _, x := range must[[]*Effect](t)(e.Effects(ctx, r)) {
		if x.ID == b.ID && x.Undo != "done" || x.ID == c.ID && x.Undo != "yes" || x.ID == u.ID && !x.Undoes {
			t.Fatalf("%+v", x)
		}
	}
}

// The real thing: a site in a container, looked at before and after a change.
func TestProofsBeforeAndAfter(t *testing.T) {
	img := os.Getenv("REVLOCK_DOCKER_TEST")
	if img == "" {
		t.Skip("REVLOCK_DOCKER_TEST is not set")
	}
	if !strings.Contains(img, ":") {
		img = "node:22-alpine"
	}
	ctx, e := context.Background(), machine(t)
	d := t.TempDir()
	page := func(button string) string {
		return `require("http").createServer((q,r)=>{const p={"/":"<h1>Shop</h1>` + button + `","/same":"<h1>About</h1>"}[q.url];r.statusCode=p?200:404;r.setHeader("content-type","text/html");r.end("<body style='background:#fff'>"+(p||"no"))}).listen(4321)`
	}
	cfg := "[project]\nname = \"shop\"\n[runner]\nimage = \"" + img + "\"\n[[check]]\nname = \"build\"\nrun = \"true\"\n[preview]\ncommand = \"node server.js\"\nport = 4321\npages = [\"/\", \"/same\", \"/new\"]\n"
	os.WriteFile(filepath.Join(d, "revlock.toml"), []byte(cfg), 0o644)
	os.WriteFile(filepath.Join(d, "server.js"), []byte(page("")), 0o644)
	sh(t, d, "git init -q -b main && git config user.name t && git config user.email t@t && git add . && git commit -qm first")
	r := trusted(t, e, must[*Repo](t)(e.Open(ctx, d)))
	l := begin(t, e, r, "claude-code", "Button", "")
	put(t, l, "server.js", strings.Replace(page("<button style='margin:80px'>Buy</button>"), `"/same"`, `"/new":"<h1>New</h1>","/same"`, 1))
	l = must[*Lane](t)(e.WorkFinish(ctx, r, must[*Lane](t)(e.Lane(ctx, r, l.ID)), "x", "ui"))
	if ids := e.WantsPictures(ctx, r); len(ids) != 1 {
		t.Fatal(ids, l.State, l.Message)
	}
	if err := e.Pictures(ctx, r, l.ID); err != nil {
		t.Fatal(err)
	}
	if ids := e.WantsPictures(ctx, r); len(ids) != 0 {
		t.Fatal("it would take them again and again")
	}
	x := must[[]*Effect](t)(e.Effects(ctx, r))[0]
	if x.Pics != "done" || len(x.Pairs) != 2 || x.Pairs[0].Page != "/" || x.Pairs[1].Page != "/new" || x.Pairs[1].Before != "" {
		t.Fatalf("%+v", x)
	}
	if b := x.Pairs[0].Box; b[2] <= 0 || b[2] > 0.3 || b[3] > 0.3 {
		t.Fatal("it does not say where the page changed:", b)
	}
	for _, n := range []string{x.Pairs[0].Before, x.Pairs[0].After, x.Pairs[1].After} {
		if b, err := e.Shot(n); err != nil || len(b) < 1000 {
			t.Fatal(err)
		}
	}
}
