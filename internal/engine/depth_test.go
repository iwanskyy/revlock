package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"revlock/internal/scan"
)

const deepLock = `{"lockfileVersion":3,"packages":{
"":{"dependencies":{"web":"1"}},
"node_modules/web":{"version":"1.0.0","dependencies":{"query":"1","idle":"1"}},
"node_modules/query":{"version":"1.0.0"},
"node_modules/idle":{"version":"1.0.0"}}}`

func TestReachThrough(t *testing.T) {
	dir := t.TempDir()
	put := func(p, s string) {
		p = filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	pk := scan.Packages("package-lock.json", []byte(deepLock))
	uses := map[string][]int{"npm web": {0}}
	look := func() map[string]Danger {
		w := newWeb(dir)
		w.add("package-lock.json", []byte(deepLock))
		l := []Danger{
			{Kind: "known", Used: "no", Weight: "critical", Level: "look", Package: "query 1.0.0", funcs: []string{"parseDeep"}},
			{Kind: "known", Used: "no", Weight: "high", Level: "note", Package: "idle 1.0.0"},
		}
		w.reach(l, pk, uses)
		return map[string]Danger{"query": l[0], "idle": l[1]}
	}
	x := look() // nothing is installed: only the lock file speaks
	if strings.Join(x["query"].Through, " ") != "web" || x["query"].Read || x["query"].Level != "look" || x["query"].Called != "" {
		t.Errorf("%+v", x["query"])
	}
	put("node_modules/web/index.js", "const q = require('query')\nmodule.exports = s => q.parseDeep(s)\n")
	put("node_modules/web/test/a.js", "require('idle')")
	x = look()
	if q := x["query"]; !q.Read || q.Called != "node_modules/web/index.js" || q.Level != "sure" {
		t.Errorf("%+v", q)
	}
	if i := x["idle"]; i.Called != "no" || i.Level != "note" || i.Through != nil {
		t.Errorf("%+v", i)
	}
}

func TestUpgrade(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	for p, s := range map[string]string{
		"package-lock.json": `{"lockfileVersion":3,"packages":{"":{"dependencies":{"kit":"1"}},"node_modules/kit":{"version":"1.2.0"}}}`,
		"a.js":              "import kit, { trim as t, pad } from 'kit'\nkit.old(1)\nkit.notInKit()\nother.gone()\n",
	} {
		os.WriteFile(filepath.Join(r.Path, p), []byte(s), 0o644)
	}
	readPackage = func(_ context.Context, p scan.Package) (*scan.Inside, *scan.Words, error) {
		s := "exports.trim = 1; exports.pad = 2; exports.old = 3"
		if p.Version != "1.2.0" {
			s = "exports.trim = 1; exports.pad = 2; require('child_process').execSync('ls')"
		}
		in, w := scan.LookText(p, map[string]string{"index.js": s})
		return in, w, nil
	}
	defer func() { readPackage = scan.Read }()
	u, err := e.Upgrade(ctx, r, "kit", "2.0.0")
	if err != nil || u.Uses != 3 || len(u.Gone) != 1 || u.Gone[0].Name != "old" || u.Gone[0].At != "a.js:2" || !u.Major || len(u.News) != 1 {
		t.Fatalf("%+v %v", u, err)
	}
	for _, n := range []string{"../x", "none"} {
		if _, err := e.Upgrade(ctx, r, n, "1.0.0"); err == nil {
			t.Error(n)
		}
	}
}
