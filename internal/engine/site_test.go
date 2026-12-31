package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNotesFolderAndSite(t *testing.T) {
	e, r, _ := two(t)
	ctx, v := t.Context(), t.TempDir()
	for n, s := range map[string]string{
		"Prices.md":          "# Plans\n\nSee [[Customers]] and **bold** `<b>` [site](https://a.example/x) [bad](javascript:alert(1))\n\n| Plan | Price |\n| --- | --- |\n| Basic | 12 |\n\n<script>alert(1)</script>\n- [ ] ask\n- [x] done",
		"sub/Customers.csv":  "Name;Paid\nAnna;12\nJan;8",
		"Board.canvas":       `{"nodes":[{"id":"a","type":"text","text":"<img src=x onerror=1>","x":0,"y":0,"width":200,"height":80},{"id":"b","type":"file","file":"Prices.md","x":300,"y":0,"width":200,"height":80}],"edges":[{"id":"e","fromNode":"a","toNode":"b"}]}`,
		".obsidian/app.json": "{}", "movie.mp4": "no",
	} {
		p := filepath.Join(v, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // the second time replaces, it does not double
		l, no, err := e.AddFile(ctx, r, v)
		if err != nil || len(l) != 3 || len(no) != 0 {
			t.Fatal(l, no, err)
		}
	}
	ds, _ := e.Docs(ctx, r)
	kinds := map[string]string{}
	for _, d := range ds {
		kinds[d.Title] = d.Kind
	}
	if len(ds) != 3 || kinds["Prices"] != "text" || kinds["Customers"] != "table" || kinds["Board"] != "canvas" {
		t.Fatal(kinds)
	}
	dir := filepath.Join(t.TempDir(), "out")
	for range 2 {
		if n, err := e.Site(ctx, r, dir, nil); n != 3 || err != nil {
			t.Fatal(n, err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "prices.html"))
	s := string(b)
	for _, w := range []string{`<a href="customers.html">Customers</a>`, "<b>bold</b>", "<code>&lt;b&gt;</code>", "<td>Basic</td>", "☑ done", "Linked from: ", `href="https://a.example/x"`} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %s", w)
		}
	}
	c, _ := os.ReadFile(filepath.Join(dir, "board.html"))
	if strings.Contains(s, "<script") || strings.Contains(s, `href="javascript`) || strings.Contains(string(c), "<img") {
		t.Error("something in a document became part of the page")
	}
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		t.Error(err)
	}
	if _, err := e.Site(ctx, r, v, nil); err == nil {
		t.Error("a folder with other things in it was written into")
	}
}
