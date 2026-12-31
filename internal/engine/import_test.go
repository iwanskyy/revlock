package engine

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/gitx"
)

func importEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	os.Mkdir(filepath.Join(home, ".tmp"), 0o755)
	t.Setenv("TMPDIR", filepath.Join(home, ".tmp"))
	t.Setenv("REVLOCK_HOME", filepath.Join(home, ".revlock"))
	t.Setenv("REVLOCK_PROJECTS", filepath.Join(home, "Revlock"))
	t.Setenv("GITHUB_TOKEN", "test")
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.DB.Close() })
	return e, home
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for n, s := range files {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestImportFolderKeepsSecretsOut(t *testing.T) {
	e, home := importEngine(t)
	dir := filepath.Join(home, "code", "my shop")
	write(t, dir, map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`, "src/a.js": "1", ".env": "KEY=1", ".env.example": "KEY=", "node_modules/x/i.js": "1", "big.bin": ""})
	os.Truncate(filepath.Join(dir, "big.bin"), bigFile+1)
	ctx := context.Background()
	im, err := e.Import(ctx, dir, Choice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := gitx.Git{Dir: dir}
	got, _ := g.Out(ctx, "ls-files")
	if got != ".env.example\npackage.json\nrevlock.toml\nsrc/a.js" || !im.Wrote || im.Commits != 1 {
		t.Fatalf("committed %q, %+v", got, im)
	}
	if s := strings.Join(im.LeftOut, " "); !strings.Contains(s, ".env") || !strings.Contains(s, "big.bin") {
		t.Fatalf("left out: %q", s)
	}
	if im, err = e.Import(ctx, dir, Choice{}, nil); err != nil || !im.Known || im.Commits != 1 {
		t.Fatalf("adding it twice: %+v %v", im, err)
	}
	for _, bad := range []string{home, "/", "nonsense", "", "ext::sh -c id", "--upload-pack=x", filepath.Join(home, "none")} {
		if _, err := e.Import(ctx, bad, Choice{}, nil); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestImportRepoLeavesWorkAlone(t *testing.T) {
	e, home := importEngine(t)
	dir := filepath.Join(home, "app")
	write(t, dir, map[string]string{"go.mod": "module x\n", "a.go": "package x\n"})
	ctx := context.Background()
	g := gitx.Git{Dir: dir}
	for _, a := range [][]string{{"init", "-q", "-b", "trunk"}, {"config", "user.name", "a"}, {"config", "user.email", "a@b.c"}, {"add", "-A"}, {"commit", "-qm", "one"}} {
		if _, err := g.Out(ctx, a...); err != nil {
			t.Fatal(err)
		}
	}
	write(t, dir, map[string]string{"a.go": "package x // mine\n", "new.go": "package x\n", "staged.go": "package x\n"})
	g.Out(ctx, "add", "staged.go")
	im, err := e.Import(ctx, dir, Choice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := g.Out(ctx, "status", "--porcelain")
	names, _ := g.Out(ctx, "show", "--name-only", "--format=", "HEAD")
	if st != " M a.go\nA  staged.go\n?? new.go" || names != "revlock.toml" || im.Commits != 2 {
		t.Fatalf("status %q, committed %q, %+v", st, names, im)
	}
	if r, _ := e.ByID(ctx, im.ID); r.Cfg.Project.DefaultBranch != "trunk" {
		t.Fatal(r.Cfg.Project.DefaultBranch)
	}
}

func TestImportZip(t *testing.T) {
	e, home := importEngine(t)
	mk := func(name string, files ...string) string {
		p := filepath.Join(home, name)
		f, _ := os.Create(p)
		z := zip.NewWriter(f)
		for _, n := range files {
			w, _ := z.Create(n)
			w.Write([]byte("x " + n))
		}
		z.Close()
		f.Close()
		return p
	}
	ctx := context.Background()
	p, err := e.Look(ctx, mk("look.zip", "todo-app/index.html", "todo-app/js/a.js", "__MACOSX/x"))
	if err != nil || p.Name != "todo-app" || p.Files != 2 || !p.Items[0].Dir || p.Items[0].Path != "js" {
		t.Fatalf("%+v %v", p, err)
	}
	if l, _ := os.ReadDir(e.ProjectsDir()); len(l) != 0 {
		t.Fatal("looking left folders behind")
	}
	im, err := e.Import(ctx, mk("download.zip", "todo-app/index.html", "todo-app/js/a.js", "todo-app/.git/config", "todo-app/.git/hooks/pre-commit", "__MACOSX/x"), Choice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := gitx.Git{Dir: im.Path}.Out(ctx, "ls-files")
	if im.Name != "todo-app" || got != "index.html\njs/a.js\nrevlock.toml" {
		t.Fatalf("%+v %q", im, got)
	}
	if b, _ := os.ReadFile(filepath.Join(im.Path, ".git", "config")); strings.HasPrefix(string(b), "x ") {
		t.Fatal("the archive's git settings were used")
	}
	im, err = e.Import(ctx, mk("flat.zip", "index.html", "../../evil.txt", "/abs.txt"), Choice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "evil.txt")); err == nil || im.Name != "flat" {
		t.Fatal("a file left the project folder")
	}
	if _, err := e.Import(ctx, mk("empty.zip"), Choice{}, nil); err == nil {
		t.Fatal("empty archive accepted")
	}
	if l, _ := os.ReadDir(e.ProjectsDir()); len(l) != 2 {
		t.Fatalf("%d folders left behind", len(l))
	}
}

func TestGitHubItems(t *testing.T) {
	e, home := importEngine(t)
	ctx := context.Background()
	up := filepath.Join(home, "up")
	write(t, up, map[string]string{"index.html": "1\n"})
	ug := gitx.Git{Dir: up}
	run := func(g gitx.Git, a ...string) string {
		t.Helper()
		s, err := g.Out(ctx, append([]string{"-c", "user.name=a", "-c", "user.email=a@b.c"}, a...)...)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	run(ug, "init", "-q", "-b", "main")
	run(ug, "add", "-A")
	run(ug, "commit", "-qm", "one")
	write(t, up, map[string]string{"index.html": "2\n"})
	run(ug, "commit", "-qam", "squashed #2")
	merged := run(ug, "rev-parse", "HEAD")
	run(ug, "checkout", "-qb", "feature")
	write(t, up, map[string]string{"index.html": "3\n"})
	run(ug, "commit", "-qam", "open one")
	run(ug, "update-ref", "refs/pull/3/head", "HEAD")
	run(ug, "update-ref", "refs/pull/4/head", "HEAD")
	run(ug, "checkout", "-q", "main")
	title, fail := "Crash on start", false
	old := githubAPI
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		at := func(m int) string { return time.Date(2025, 1, 1, 10, m, 0, 0, time.UTC).Format(time.RFC3339) }
		var v any
		switch q.URL.Path {
		case "/repos/o/r/issues":
			if fail {
				w.WriteHeader(403)
				return
			}
			one := []any{map[string]any{"number": 7, "title": title, "body": "b", "state": "open", "user": map[string]any{"login": "ana"}, "created_at": at(1), "updated_at": at(9), "labels": []any{map[string]any{"name": "critical bug"}}, "assignee": map[string]any{"login": "bo"}}}
			if q.URL.Query().Get("page") == "2" {
				pr := func(n int, st string, m any) any {
					return map[string]any{"number": n, "title": fmt.Sprint("pr ", n), "state": st, "user": map[string]any{"login": "bo"}, "created_at": at(n), "updated_at": at(n), "pull_request": map[string]any{"merged_at": m}}
				}
				v = []any{pr(2, "closed", at(5)), pr(3, "open", nil), pr(4, "open", nil)}
				break
			}
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/o/r/issues?page=2>; rel="next"`, srv.URL))
			v = one
		case "/repos/o/r/pulls":
			h := func(ref, repo string) any {
				return map[string]any{"ref": ref, "sha": "x", "repo": map[string]any{"full_name": repo}}
			}
			b := map[string]any{"ref": "main"}
			v = []any{map[string]any{"number": 2, "state": "closed", "merge_commit_sha": merged, "head": h("gone", "o/r"), "base": b, "updated_at": at(5)},
				map[string]any{"number": 3, "state": "open", "head": h("feature", "o/r"), "base": b, "updated_at": at(5)},
				map[string]any{"number": 4, "state": "open", "head": h("main", "fork/r"), "base": b, "updated_at": at(5)}}
		case "/repos/o/r/issues/comments":
			v = []any{map[string]any{"id": 1, "user": map[string]any{"login": "bo"}, "body": "me too", "created_at": at(3), "issue_url": srv.URL + "/repos/o/r/issues/7"}}
		case "/repos/o/r/pulls/comments":
			v = []any{map[string]any{"id": 1, "user": map[string]any{"login": "ana"}, "body": "typo", "created_at": at(6), "pull_request_url": srv.URL + "/repos/o/r/pulls/3", "path": "index.html", "line": 1}}
		}
		json.NewEncoder(w).Encode(v)
	}))
	defer srv.Close()
	githubAPI = srv.URL
	defer func() { githubAPI = old }()
	dir := filepath.Join(home, "r")
	run(gitx.Git{Dir: home}, "clone", "-q", up, dir)
	im, err := e.Import(ctx, dir, Choice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.ByID(ctx, im.ID)
	step := func(string) {}
	if err := e.gitHubItems(ctx, r, "o/r", "", im, step); err != nil {
		t.Fatal(err)
	}
	key := r.Cfg.Project.Key + "-7"
	o, err := e.Get(ctx, r, Issues, key)
	if err != nil || o.Fields["title"] != title || o.Fields["priority"] != "urgent" || o.Fields["assignee"] != "bo" || o.Author != "ana@github" || o.CreatedAt != "2025-01-01T10:01:00Z" || len(o.Comments) != 1 {
		t.Fatalf("%+v %v", o, err)
	}
	if im.Issues != 1 || im.PRs != 3 {
		t.Fatalf("%+v", im)
	}
	for id, want := range map[string]string{"2": "-1\n+2", "3": "-2\n+3", "4": "-2\n+3"} {
		v, err := e.PRRead(ctx, r, id, 1<<20)
		if err != nil || !strings.Contains(v.Diff, want) {
			t.Fatalf("request %s: %v %+v", id, err, v)
		}
	}
	// An edit made here stays when GitHub changes something else, and nothing is stored twice.
	if _, err := e.IssueUpdate(ctx, r, "me", key, map[string]string{"state": "in_progress"}, ""); err != nil {
		t.Fatal(err)
	}
	im = &Imported{}
	if err := e.gitHubItems(ctx, r, "o/r", "", im, step); err != nil || im.Issues+im.PRs != 0 {
		t.Fatalf("again: %+v %v", im, err)
	}
	title = "Crash on every start"
	if err := e.gitHubItems(ctx, r, "o/r", "", im, step); err != nil {
		t.Fatal(err)
	}
	if o, _ = e.Get(ctx, r, Issues, key); o.Fields["title"] != title || o.Fields["state"] != "in_progress" || len(o.Comments) != 1 {
		t.Fatalf("%+v", o)
	}
	if n, err := e.IssueCreate(ctx, r, "me", "next", "", "", "manual"); err != nil || n.ID != r.Cfg.Project.Key+"-8" {
		t.Fatalf("%+v %v", n, err)
	}
	fail = true
	if err := e.gitHubItems(ctx, r, "o/r", "", im, step); err == nil {
		t.Fatal("a refused request looked like an empty project")
	}
}

func TestDiscover(t *testing.T) {
	e, home := importEngine(t)
	a, b, c := filepath.Join(home, "work", "a"), filepath.Join(home, "work", "b"), filepath.Join(home, "notes")
	write(t, a, map[string]string{"package.json": "{}", "sub/x.js": ""})
	write(t, b, map[string]string{"index.html": ""})
	write(t, c, map[string]string{"todo.txt": ""})
	ctx := context.Background()
	(gitx.Git{Dir: a}).Out(ctx, "init", "-q")
	(gitx.Git{Dir: a}).Out(ctx, "remote", "add", "origin", "git@github.com:me/a.git")
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	write(t, home, map[string]string{
		".claude/projects/x/1.jsonl":        "{}\n{\"cwd\":" + q(filepath.Join(a, "sub")) + "}\n",
		".codex/sessions/2026/1/1/r.jsonl":  `{"payload":{"cwd":` + q(a) + `}}`,
		".codex/config.toml":                "[projects." + q(b) + "]\ntrust_level = \"trusted\"\n",
		".claude/projects/h/1.jsonl":        `{"cwd":` + q(home) + `}`,
		".claude/projects/n/1.jsonl":        `{"cwd":` + q(c) + `}`,
		".gemini/projects.json":             `{"projects":{` + q(b) + `:"b"}}`,
		".grok/sessions/%2Fnowhere%2Fx/a":   "",
		".claude/projects/broken/1.jsonl":   "\x00\x01",
		".codex/sessions/2026/1/1/bad.json": "x",
	})
	l, err := e.Discover(ctx)
	if err != nil || len(l) != 2 {
		t.Fatalf("%v %v", l, err)
	}
	by := map[string]*Found{}
	for _, f := range l {
		by[f.Path] = f
	}
	if f := by[a]; f == nil || !f.Git || f.GitHub != "me/a" || len(f.By) != 2 {
		t.Fatalf("%+v", f)
	}
	if f := by[b]; f == nil || f.Git || len(f.By) != 2 {
		t.Fatalf("%+v", f)
	}
}

func TestManyIssuesStayFast(t *testing.T) {
	e, home := importEngine(t)
	dir := filepath.Join(home, "big")
	write(t, dir, map[string]string{"index.html": ""})
	ctx := context.Background()
	im, err := e.Import(ctx, dir, Choice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.ByID(ctx, im.ID)
	w, _ := e.newWriter(ctx, r, Issues)
	for i := 1; i <= 3000; i++ {
		at := time.Unix(int64(1_700_000_000+i), 0)
		w.put(fmt.Sprint("u", i), i, "ana", at, at, map[string]string{"title": fmt.Sprint("t", i), "state": "todo"}, nil)
	}
	begin := time.Now()
	if err := w.flush(ctx); err != nil {
		t.Fatal(err)
	}
	l, err := e.List(ctx, r, Issues, "", nil)
	if err != nil || len(l) != 3000 {
		t.Fatal(len(l), err)
	}
	elapsed := time.Since(begin)
	t.Log(elapsed)
	// Race instrumentation is not a speed benchmark. Keep the full 3000-issue
	// correctness check above, but enforce the normal-run budget only without it.
	if raceEnabled {
		t.Log("race instrumentation enabled; the 20s speed budget applies to normal runs")
	} else if elapsed > 20*time.Second {
		t.Fatal("too slow")
	}
}

func TestGitHubBothWays(t *testing.T) {
	e, home := importEngine(t)
	ctx := context.Background()
	t.Setenv("GITHUB_TOKEN", "t")
	type issue struct {
		Number    int       `json:"number"`
		Title     string    `json:"title"`
		Body      string    `json:"body"`
		State     string    `json:"state"`
		User      ghUser    `json:"user"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	t0 := time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC)
	issues := []*issue{{7, "Crash", "b", "open", ghUser{"ana"}, t0, t0}}
	type talk struct {
		ID        int64     `json:"id"`
		User      ghUser    `json:"user"`
		Body      string    `json:"body"`
		CreatedAt time.Time `json:"created_at"`
		IssueURL  string    `json:"issue_url"`
	}
	said, writes, no := []talk{}, 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "GET" {
			if no {
				w.WriteHeader(403)
				return
			}
			writes++
		}
		var b map[string]string
		json.NewDecoder(q.Body).Decode(&b)
		var n int
		switch p := strings.TrimPrefix(q.URL.Path, "/repos/o/r/issues"); {
		case p == "" && q.Method == "GET":
			json.NewEncoder(w).Encode(issues)
		case p == "" && q.Method == "POST":
			x := &issue{8, b["title"], b["body"], "open", ghUser{"me"}, time.Now(), time.Now()}
			issues = append(issues, x)
			json.NewEncoder(w).Encode(x)
		case p == "/comments":
			json.NewEncoder(w).Encode(said)
		case strings.HasSuffix(p, "/comments"):
			fmt.Sscanf(p, "/%d/", &n)
			said = append(said, talk{int64(len(said) + 100), ghUser{"me"}, b["body"], time.Now(), fmt.Sprint("x/issues/", n)})
			json.NewEncoder(w).Encode(said[len(said)-1])
		case q.Method == "PATCH":
			fmt.Sscanf(p, "/%d", &n)
			for _, x := range issues {
				if x.Number == n {
					for k, v := range map[string]*string{"title": &x.Title, "body": &x.Body, "state": &x.State} {
						if b[k] != "" {
							*v = b[k]
						}
					}
				}
			}
			w.Write([]byte("{}"))
		default:
			t.Error(q.Method, q.URL.Path)
		}
	}))
	defer srv.Close()
	old := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = old }()
	dir := filepath.Join(home, "r")
	write(t, dir, map[string]string{"index.html": "1\n"})
	im, err := e.Import(ctx, dir, Choice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.ByID(ctx, im.ID)
	from := time.Now().Add(-time.Minute)
	round := func() int {
		t.Helper()
		was := writes
		if err := e.gitHubItems(ctx, r, "o/r", "", &Imported{}, func(string) {}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.gitHubSend(ctx, r, "o/r", from); err != nil {
			t.Fatal(err)
		}
		return writes - was
	}
	if n := round(); n != 0 {
		t.Fatal("what came from there went back", n)
	}
	key := r.Cfg.Project.Key + "-7"
	if _, err := e.IssueUpdate(ctx, r, "", key, map[string]string{"state": "done"}, "Fixed today"); err != nil {
		t.Fatal(err)
	}
	e.IssueUpdate(ctx, r, "claude-code", key, nil, "an agent talks")
	mine, _ := e.IssueCreate(ctx, r, "", "New one", "text", "", "manual")
	e.IssueCreate(ctx, r, "claude-code", "By an agent", "", "", "manual")
	e.IssueCreate(ctx, r, "", "A thought", "", "", "thought")
	if n := round(); n != 3 || issues[0].State != "closed" || len(issues) != 2 || issues[1].Title != "New one" || len(said) != 1 || said[0].Body != "Fixed today" {
		t.Fatalf("%d %+v %+v", n, issues, said)
	}
	for range 2 {
		if n := round(); n != 0 {
			t.Fatal("the same went out again", n)
		}
	}
	l, _ := e.List(ctx, r, Issues, "", nil)
	if o, _ := e.Get(ctx, r, Issues, key); len(l) != 4 || len(o.Comments) != 2 || o.Fields["state"] != "done" {
		t.Fatalf("an echo came back: %d %+v", len(l), o)
	}
	// A change there still comes here, and does not go back.
	issues[1].Title, issues[1].State = "New name", "closed"
	if n := round(); n != 0 {
		t.Fatal(n)
	}
	if o, _ := e.Get(ctx, r, Issues, mine.ID); o.Fields["title"] != "New name" || o.Fields["state"] != "done" {
		t.Fatalf("%+v", o)
	}
	// What GitHub refused is tried again later.
	no = true
	e.IssueUpdate(ctx, r, "", mine.ID, nil, "Again")
	if _, err := e.gitHubSend(ctx, r, "o/r", from); err == nil {
		t.Fatal("a refusal went unnoticed")
	}
	no = false
	if n := round(); n != 1 || len(said) != 2 {
		t.Fatal(n, said)
	}
}
