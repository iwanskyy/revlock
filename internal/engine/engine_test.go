package engine

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"revlock/internal/attest"
	"revlock/internal/gitx"
	"revlock/internal/remote"
	"revlock/internal/runner"
)

// fakeStore is an S3-like server with conditional writes.
type fakeStore struct {
	mu       sync.Mutex
	m        map[string][]byte
	conflict atomic.Int32
	failPut  atomic.Bool
}

func (f *fakeStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.m[r.URL.Path]
	tag := func(b []byte) string { s := sha256.Sum256(b); return `"` + hex.EncodeToString(s[:8]) + `"` }
	switch r.Method {
	case "GET":
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("ETag", tag(b))
		w.Write(b)
	case "PUT":
		if f.failPut.Load() && strings.HasSuffix(r.URL.Path, "/manifest") {
			w.WriteHeader(403)
			return
		}
		if (r.Header.Get("If-None-Match") == "*" && ok) || (r.Header.Get("If-Match") != "" && (!ok || r.Header.Get("If-Match") != tag(b))) {
			f.conflict.Add(1)
			w.WriteHeader(412)
			return
		}
		f.m[r.URL.Path], _ = io.ReadAll(r.Body)
	case "DELETE":
		delete(f.m, r.URL.Path)
		w.WriteHeader(204)
	}
}

func newStore(t *testing.T) (*fakeStore, string) {
	f := &fakeStore{m: map[string][]byte{}}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	return f, "revlock://" + strings.TrimPrefix(s.URL, "http://") + "/1234567890"
}

// trusted stands for a person who let the project's checks run without a container.
func trusted(t *testing.T, e *Engine, r *Repo) *Repo {
	t.Helper()
	if err := e.Grant(r, "host"); err != nil {
		t.Fatal(err)
	}
	return r
}

func machine(t *testing.T) *Engine {
	t.Helper()
	t.Setenv("REVLOCK_HOME", t.TempDir())
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.DB.Close() })
	return e
}

func sh(t *testing.T, dir, s string) string {
	t.Helper()
	c := exec.Command("sh", "-ec", s)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null")
	b, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", s, err, b)
	}
	return strings.TrimSpace(string(b))
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

const baseCfg = `[project]
name = "app"
%s
[runner]
engine = "host"
[[check]]
name = "test"
run = "grep -q good code.txt"
[[check]]
name = "build"
run = "mkdir -p dist && cp code.txt dist/app && echo built"
artifacts = ["dist"]
%s`

func project(t *testing.T, e *Engine, rem, extra string) *Repo {
	t.Helper()
	d := t.TempDir()
	if rem != "" {
		c := remote.Creds{Token: "x"}
		c.TeamKey, c.KeyID = remote.NewTeamKey()
		if err := e.SaveCreds(rem, c); err != nil {
			t.Fatal(err)
		}
		rem = fmt.Sprintf("remote = %q", rem)
	}
	os.WriteFile(filepath.Join(d, "revlock.toml"), []byte(fmt.Sprintf(baseCfg, rem, extra)), 0o644)
	os.WriteFile(filepath.Join(d, "code.txt"), []byte("good one\n"), 0o644)
	os.WriteFile(filepath.Join(d, ".gitignore"), []byte("dist/\n"), 0o644)
	sh(t, d, "git init -q -b main && git add . && git commit -qm first")
	return trusted(t, e, must[*Repo](t)(e.Open(context.Background(), d)))
}

func commit(t *testing.T, r *Repo, text string) {
	t.Helper()
	os.WriteFile(filepath.Join(r.Path, "code.txt"), []byte(text), 0o644)
	sh(t, r.Path, "git add . && git commit -qm change")
}

func TestCheckSignsOnlyCleanFullPasses(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := project(t, e, "", "")
	if x := must[*RunResult](t)(e.Check(ctx, r, "cli", []string{"test"}, nil)); x.Attestation != "" {
		t.Fatal("partial run was signed")
	}
	x := must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	if x.Status != "passed" || x.Attestation == "" || len(x.Artifacts) != 1 || x.Artifacts[0].Name != "dist/app" {
		t.Fatalf("%+v", x)
	}
	if _, err := os.Stat(filepath.Join(r.Path, "dist")); err == nil {
		t.Fatal("the check wrote into the working copy")
	}
	os.WriteFile(filepath.Join(r.Path, "new.txt"), []byte("untracked"), 0o644)
	if x := must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil)); x.Status != "passed" || x.Attestation != "" {
		t.Fatal("dirty tree was signed")
	}
	e.DB.ExecContext(ctx, `DELETE FROM attestations`)
	if s := must[*Status](t)(e.Status(ctx, r)); s.Check != "NONE" || s.Ran == nil || !s.Ran.Dirty || s.Ran.Status != "passed" || !s.Ran.Newest {
		t.Fatalf("an unsigned pass is not told apart: %+v", s)
	}
	os.Remove(filepath.Join(r.Path, "new.txt"))
	commit(t, r, "bad\n")
	x = must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	if x.Status != "failed" || x.Attestation != "" || x.Steps[1].Status != "skipped" {
		t.Fatalf("%+v", x)
	}
	if s := must[*Status](t)(e.Status(ctx, r)); s.Check != "FAIL" {
		t.Fatal(s.Check)
	}
}

func TestCheckTimeoutKillsChildren(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := project(t, e, "", "")
	r.Cfg.Runner.Timeout = "1s"
	r.Cfg.Check[0].Run = "sleep 30 & sleep 30"
	t0 := time.Now()
	x := must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	if x.Status != "failed" || !strings.Contains(x.Note, "timed out") || time.Since(t0) > 8*time.Second {
		t.Fatalf("%+v after %s", x, time.Since(t0))
	}
}

func TestAttestationTampering(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := project(t, e, "", "")
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	head := must[string](t)(r.G.Commit(ctx, "HEAD"))
	_, env, err := e.Attestation(ctx, r, head)
	if err != nil {
		t.Fatal(err)
	}
	tr, _ := e.Trusted(ctx, r)
	raw, _ := base64.StdEncoding.DecodeString(env.PayloadB64)
	bad := *env
	bad.PayloadB64 = base64.StdEncoding.EncodeToString([]byte(strings.Replace(string(raw), "passed", "failed", 1)))
	if _, err := attest.Verify(&bad, tr); err == nil {
		t.Fatal("tampered payload accepted")
	}
	other := machine(t)
	if tr2, _ := other.Trusted(ctx, r); len(tr2) != 1 {
		t.Fatal("unexpected keys")
	} else if _, err := attest.Verify(env, tr2); err == nil {
		t.Fatal("unknown signer accepted")
	}
}

const deployCfg = `[deploy.prod]
command = "if grep -q broken dist/app; then echo deploying broken; fi; cp dist/app %[1]s/live; echo $REVLOCK_ACTION $REVLOCK_VERSION >> %[1]s/log"
healthcheck = "%[2]s"
healthcheck_timeout = "2s"
`

func liveServer(t *testing.T) (string, string) {
	d := t.TempDir()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b, _ := os.ReadFile(filepath.Join(d, "live"))
		if strings.Contains(string(b), "broken") {
			w.WriteHeader(500)
		}
		w.Write(b)
	}))
	t.Cleanup(s.Close)
	return d, s.URL
}

func TestShipGateRollback(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	d, url := liveServer(t)
	r := project(t, e, "", fmt.Sprintf(deployCfg, d, url))
	if _, err := e.Ship(ctx, r, "v1.0.0", "prod", ""); err == nil {
		t.Fatal("shipped without a check")
	}
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	os.WriteFile(filepath.Join(r.Path, "x"), nil, 0o644)
	if _, err := e.Ship(ctx, r, "v1.0.0", "prod", ""); err == nil {
		t.Fatal("shipped a dirty tree")
	}
	os.Remove(filepath.Join(r.Path, "x"))
	if x := must[*ReleaseResult](t)(e.Ship(ctx, r, "1.0.0", "prod", "")); x.Status != "healthy" || x.Healthcheck != 200 {
		t.Fatalf("%+v", x)
	}
	commit(t, r, "good two\n")
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	if _, err := e.Ship(ctx, r, "v1.0.0", "prod", ""); err == nil {
		t.Fatal("version reused for another commit")
	}
	must[*ReleaseResult](t)(e.Ship(ctx, r, "v1.1.0", "prod", ""))
	commit(t, r, "good but broken\n")
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	x := must[*ReleaseResult](t)(e.Ship(ctx, r, "v1.2.0", "prod", ""))
	if x.Status != "rolled_back" || x.RolledBackTo != "v1.1.0" {
		t.Fatalf("%+v", x)
	}
	live := func() string { b, _ := os.ReadFile(filepath.Join(d, "live")); return strings.TrimSpace(string(b)) }
	if live() != "good two" || e.Environment(ctx, r, "prod").Active != "v1.1.0" {
		t.Fatal("automatic rollback did not restore v1.1.0:", live())
	}
	if x := must[*ReleaseResult](t)(e.Rollback(ctx, r, "prod", "", "")); x.Status != "healthy" || live() != "good one" {
		t.Fatalf("%+v %s", x, live())
	}
	if _, err := e.Rollback(ctx, r, "prod", "", ""); err == nil {
		t.Fatal("rolled back past the first release")
	}
	// A blob changed on disk must never be deployed.
	vs, _ := e.versions(ctx, r)
	os.WriteFile(e.blob(vs["v1.1.0"].Artifacts[0].SHA256), []byte("evil"), 0o600)
	if _, err := e.Rollback(ctx, r, "prod", "v1.1.0", ""); err == nil {
		t.Fatal("deployed a tampered artifact")
	}
}

func TestSyncTwoMachines(t *testing.T) {
	ctx := context.Background()
	fs, rem := newStore(t)
	d, url := liveServer(t)
	a := machine(t)
	ra := project(t, a, rem, fmt.Sprintf(deployCfg, d, url))
	must[*RunResult](t)(a.Check(ctx, ra, "cli", nil, nil))
	must[*Object](t)(a.IssueCreate(ctx, ra, "", "First issue", "body", "", "manual"))
	if x := must[*ReleaseResult](t)(a.Ship(ctx, ra, "v1.0.0", "prod", "")); x.Warning != "" {
		t.Fatal(x.Warning)
	}
	commit(t, ra, "good two\n")
	must[*RunResult](t)(a.Check(ctx, ra, "cli", nil, nil))
	must[*ReleaseResult](t)(a.Ship(ctx, ra, "v1.1.0", "prod", ""))
	for k, v := range fs.m {
		if strings.Contains(string(v), "First issue") || strings.Contains(string(v), "refs/heads") {
			t.Fatal("plaintext in storage:", k)
		}
	}

	b := machine(t)
	inv := must[*Invite](t)(ParseInvite(must[string](t)(a.Invite(ctx, ra, false))))
	dir := filepath.Join(t.TempDir(), "clone")
	if err := b.Clone(ctx, inv, dir); err != nil {
		t.Fatal(err)
	}
	rb := must[*Repo](t)(b.Open(ctx, dir))
	if s := must[*Status](t)(b.Status(ctx, rb)); s.Check != "PASS" || s.Branch != "main" || s.Dirty {
		t.Fatalf("clone state: %+v", s)
	}
	if l := must[[]*Object](t)(b.List(ctx, rb, Issues, "first", nil)); len(l) != 1 {
		t.Fatal("issue did not travel")
	}
	// The other machine rolls production back with artifacts it never built.
	if x := must[*ReleaseResult](t)(b.Rollback(ctx, rb, "prod", "", "")); x.Status != "healthy" || x.Version != "v1.0.0" {
		t.Fatalf("%+v", x)
	}
	// Both comment on the same issue and create a new one offline: nothing may be lost.
	must[*Object](t)(a.IssueUpdate(ctx, ra, "a", "APP-1", nil, "from a"))
	must[*Object](t)(b.IssueUpdate(ctx, rb, "b", "APP-1", nil, "from b"))
	must[*Object](t)(a.IssueCreate(ctx, ra, "", "Made by a", "", "", "manual"))
	must[*Object](t)(b.IssueCreate(ctx, rb, "", "Made by b", "", "", "manual"))
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true}))
	must[*SyncResult](t)(b.Sync(ctx, rb, SyncOpts{Push: true}))
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true}))
	for _, x := range []struct {
		e *Engine
		r *Repo
	}{{a, ra}, {b, rb}} {
		if o := must[*Object](t)(x.e.Get(ctx, x.r, Issues, "APP-1")); len(o.Comments) != 2 {
			t.Fatalf("comments: %+v", o.Comments)
		}
		titles := map[string]bool{}
		for _, o := range must[[]*Object](t)(x.e.List(ctx, x.r, Issues, "", nil)) {
			titles[o.Fields["title"]] = true
		}
		if !titles["Made by a"] || !titles["Made by b"] || len(titles) != 3 {
			t.Fatal(titles)
		}
	}
	if v := a.Environment(ctx, ra, "prod").Active; v != "v1.0.0" {
		t.Fatal("rollback did not travel:", v)
	}
	// Diverged branches are reported, never overwritten.
	commit(t, ra, "good a\n")
	commit(t, rb, "good b\n")
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true}))
	x := must[*SyncResult](t)(b.Sync(ctx, rb, SyncOpts{Push: true}))
	if len(x.Diverged) != 1 || len(x.Pushed) != 0 {
		t.Fatalf("%+v", x)
	}
	// A revoked machine loses its voice.
	if err := b.RevokeKey(ctx, rb, a.KeyID); err == nil {
		t.Fatal("a member revoked an admin")
	}
	if err := a.RevokeKey(ctx, ra, b.KeyID); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Sync(ctx, rb, SyncOpts{Push: true}); err == nil {
		t.Fatal("a revoked key pushed")
	}
}

func TestSyncParallelPushes(t *testing.T) {
	ctx := context.Background()
	fs, rem := newStore(t)
	a := machine(t)
	ra := project(t, a, rem, "")
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true}))
	inv := must[*Invite](t)(ParseInvite(must[string](t)(a.Invite(ctx, ra, false))))
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range 4 {
		e := machine(t)
		dir := filepath.Join(t.TempDir(), "c")
		if err := e.Clone(ctx, inv, dir); err != nil {
			t.Fatal(err)
		}
		r := must[*Repo](t)(e.Open(ctx, dir))
		sh(t, dir, fmt.Sprintf("git switch -q -c b%d && echo %d > f%d && git add . && git commit -qm b%d", i, i, i, i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.Sync(ctx, r, SyncOpts{Push: true})
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{}))
	refs := must[map[string]string](t)(ra.G.Refs(ctx, "refs/remotes/revlock"))
	if len(refs) != 5 {
		t.Fatal("lost a push:", refs)
	}
	t.Logf("%d conflicts resolved", fs.conflict.Load())
	sh(t, ra.Path, "git fsck --strict")
}

func TestSyncInterruptedAndCompacted(t *testing.T) {
	ctx := context.Background()
	fs, rem := newStore(t)
	a := machine(t)
	ra := project(t, a, rem, "")
	must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true}))
	commit(t, ra, "good x\n")
	fs.failPut.Store(true)
	if _, err := a.Sync(ctx, ra, SyncOpts{Push: true}); err == nil {
		t.Fatal("expected a failure")
	}
	fs.failPut.Store(false)
	inv := must[*Invite](t)(ParseInvite(must[string](t)(a.Invite(ctx, ra, false))))
	b := machine(t)
	dir := filepath.Join(t.TempDir(), "c")
	if err := b.Clone(ctx, inv, dir); err != nil {
		t.Fatal("remote unusable after an interrupted push:", err)
	}
	for i := range compactAfter + 3 {
		commit(t, ra, fmt.Sprintf("good %d\n", i))
		must[*SyncResult](t)(a.Sync(ctx, ra, SyncOpts{Push: true}))
	}
	l, _ := a.link(ra)
	m, _, _ := l.manifest(ctx)
	if len(m.Bundles) > 5 {
		t.Fatal("not compacted:", len(m.Bundles))
	}
	n := 0
	for k := range fs.m {
		if strings.Contains(k, "/bundles/") {
			n++
		}
	}
	if n > len(m.Bundles)+1 { // +1 for the upload interrupted above
		t.Fatalf("%d bundles left behind for %d in use", n, len(m.Bundles))
	}
	rb := must[*Repo](t)(b.Open(ctx, dir))
	must[*SyncResult](t)(b.Sync(ctx, rb, SyncOpts{}))
	if must[string](t)(rb.G.Commit(ctx, "HEAD")) != must[string](t)(ra.G.Commit(ctx, "HEAD")) {
		t.Fatal("clone did not catch up through a compaction")
	}
	c := machine(t)
	if err := c.Clone(ctx, inv, filepath.Join(t.TempDir(), "d")); err != nil {
		t.Fatal(err)
	}
}

func TestPRMergeAndIssueFlow(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	d, url := liveServer(t)
	r := project(t, e, "", fmt.Sprintf(deployCfg, d, url))
	i := must[*Object](t)(e.IssueCreate(ctx, r, "", "Fix the thing", "", "high", "manual"))
	if _, sw, err := e.IssueStart(ctx, r, "", i.ID); err != nil || !sw {
		t.Fatal(sw, err)
	}
	commit(t, r, "good fix\n")
	p := must[*Object](t)(e.PRCreate(ctx, r, "", "Fix it", "", "", "", ""))
	if o := must[*Object](t)(e.Get(ctx, r, Issues, i.ID)); o.Fields["state"] != "in_review" {
		t.Fatal(o.Fields)
	}
	must[*Object](t)(e.PRComment(ctx, r, "", p.ID, "code.txt", 1, "nice"))
	if v := must[*PRView](t)(e.PRRead(ctx, r, p.ID, 0)); !strings.Contains(v.Diff, "+good fix") || len(v.PR.Comments) != 1 {
		t.Fatalf("%+v", v)
	}
	// Merging into a branch that is not checked out.
	must[*Object](t)(e.PRMerge(ctx, r, "", p.ID))
	sh(t, r.Path, "git switch -q main")
	if b, _ := os.ReadFile(filepath.Join(r.Path, "code.txt")); string(b) != "good fix\n" {
		t.Fatal(string(b))
	}
	if v := must[*PRView](t)(e.PRRead(ctx, r, p.ID, 0)); !strings.Contains(v.Diff, "+good fix") {
		t.Fatal("a merged change lost its diff")
	}
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	x := must[*ReleaseResult](t)(e.Ship(ctx, r, "v1.0.0", "prod", ""))
	if len(x.Closed) != 1 {
		t.Fatalf("%+v", x)
	}
	// Conflicts are refused with the file name, and nothing moves.
	sh(t, r.Path, "git switch -q -c c1")
	commit(t, r, "good c1\n")
	sh(t, r.Path, "git switch -q main")
	commit(t, r, "good main\n")
	p2 := must[*Object](t)(e.PRCreate(ctx, r, "", "Clash", "c1", "main", "", ""))
	if _, err := e.PRMerge(ctx, r, "", p2.ID); err == nil || !strings.Contains(err.Error(), "code.txt") {
		t.Fatal(err)
	}
}

func TestDiffShowsUntrackedWithoutTouchingIndex(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := project(t, e, "", "")
	os.WriteFile(filepath.Join(r.Path, "nowy plik.txt"), []byte("hej\n"), 0o644)
	os.WriteFile(filepath.Join(r.Path, "yarn.lock"), []byte("noise\n"), 0o644)
	x := must[string](t)(e.Diff(ctx, r, DiffOpts{}))
	if !strings.Contains(x, "+hej") || strings.Contains(x, "noise") {
		t.Fatal(x)
	}
	if s := sh(t, r.Path, "git status --porcelain"); !strings.Contains(s, "?? ") {
		t.Fatal("index was modified:", s)
	}
	if _, err := e.Diff(ctx, r, DiffOpts{Target: "--output=/tmp/pwned"}); err == nil {
		t.Fatal("option injection")
	}
}

func TestCrashIssueContextWithSourceMap(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := project(t, e, "", "")
	head := must[string](t)(r.G.Commit(ctx, "HEAD"))
	commit(t, r, "good crash\n")
	h2 := must[string](t)(r.G.Commit(ctx, "HEAD"))
	// Generated line 1, column 10 maps to code.txt line 3, column 5, name boom.
	sm := `{"version":3,"sources":["webpack://./code.txt"],"sourcesContent":["a\nb\n    boom()\n"],"names":["boom"],"mappings":"AAAA,SAEIA"}`
	sum := sha256.Sum256([]byte(sm))
	sha := hex.EncodeToString(sum[:])
	os.WriteFile(e.blob(sha), []byte(sm), 0o600)
	art, _ := json.Marshal([]attest.Artifact{{Name: "dist/app.js.map", SHA256: sha, Size: int64(len(sm))}})
	ins := `INSERT INTO versions(repo_id,version,commit_sha,notes,artifacts,created_at,created_by) VALUES(?,?,?,'',?,?,'')`
	e.DB.Exec(ins, r.ID, "v1.0.0", head, "[]", "2026-01-01T00:00:00Z")
	e.DB.Exec(ins, r.ID, "v1.1.0", h2, string(art), "2026-01-02T00:00:00Z")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		io.WriteString(w, `{"group":{"occurrences":7},"sample":{"release":"app@1.1.0","exception":{"values":[{"type":"TypeError","value":"x","stacktrace":{"frames":[{"filename":"https://x.dev/assets/app.js","lineno":1,"colno":12,"function":"t"}]}}]},"breadcrumbs":{"values":[{"category":"nav","message":"home"}]}}}`)
	}))
	defer s.Close()
	r.Cfg.Ingest.Endpoint = "revlock://" + strings.TrimPrefix(s.URL, "http://") + "/1234567890"
	g := CrashGroup{Fingerprint: strings.Repeat("a", 64), Title: "TypeError: x", FirstRelease: "app@1.1.0", LastRelease: "app@1.1.0", Occurrences: 7, Environment: "prod"}
	o := must[*Object](t)(e.IssueFromCrash(ctx, r, g, false))
	if o2 := must[*Object](t)(e.IssueFromCrash(ctx, r, g, false)); o2.ID != o.ID {
		t.Fatal("the same crash was filed twice")
	}
	c := must[*IssueContext](t)(e.IssueContext(ctx, r, o.ID, 0))
	f := c.Stack[0]
	if f.File != "code.txt" || f.Line != 3 || f.Function != "boom" || f.Source != "boom()" {
		t.Fatalf("source map: %+v", f)
	}
	if c.DiffRange != "v1.0.0..v1.1.0" || !strings.Contains(c.Diff, "+good crash") || len(c.Breadcrumbs) != 1 {
		t.Fatalf("%+v", c)
	}
}

func TestCrypto(t *testing.T) {
	var c remote.Creds
	c.TeamKey, c.KeyID = remote.NewTeamKey()
	b := must[[]byte](t)(remote.Seal(c, "app", "bundle", []byte("secret")))
	if p := must[[]byte](t)(remote.Unseal(c, "app", "bundle", b)); string(p) != "secret" {
		t.Fatal()
	}
	for _, f := range []func() ([]byte, error){
		func() ([]byte, error) { return remote.Unseal(c, "other", "bundle", b) },
		func() ([]byte, error) { return remote.Unseal(c, "app", "manifest", b) },
		func() ([]byte, error) {
			x := append([]byte{}, b...)
			x[len(x)-1] ^= 1
			return remote.Unseal(c, "app", "bundle", x)
		},
		func() ([]byte, error) { return remote.Unseal(c, "app", "bundle", b[:9]) },
	} {
		if _, err := f(); err == nil {
			t.Fatal("accepted")
		}
	}
}

func TestExtractError(t *testing.T) {
	var l []string
	for i := range 5000 {
		l = append(l, fmt.Sprintf("ok line %d", i))
	}
	l[2500] = "--- FAIL: TestToken"
	x := runner.ExtractError(l)
	if !strings.Contains(x, "TestToken") || strings.Count(x, "\n") > 45 {
		t.Fatal(x)
	}
}

func TestMirror(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := project(t, e, "", "[mirror.github]\nenabled = true\nrequire_attestation = true\n")
	bare := t.TempDir()
	sh(t, bare, "git init -q --bare")
	sh(t, r.Path, "git remote add origin "+bare)
	if _, err := e.MirrorPush(ctx, r, ""); err == nil {
		t.Fatal("mirrored main without a check")
	}
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	must[string](t)(e.MirrorPush(ctx, r, ""))
	if must[string](t)(gitx.Git{Dir: bare}.Commit(ctx, "main")) != must[string](t)(r.G.Commit(ctx, "HEAD")) {
		t.Fatal("not pushed")
	}
}
