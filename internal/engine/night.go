package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"revlock/internal/config"
	"revlock/internal/gitx"
	"revlock/internal/runner"
	"revlock/internal/store"
)

// The night watch lets small repairs into the main code without asking, where a person switched that on. What counts as
// small, and as proven, is decided here and never by an AI. Everything else waits, with the reason in words.

const (
	nightFiles = 4  // that are no tests
	nightLines = 60 // added and removed in them
	nightHour  = 7  // when the report is ready
)

// Watched is what the night watch did with one repair.
type Watched struct {
	Lane  string `json:"lane"`
	Head  string `json:"head"`
	State string `json:"state"` // proven, waits or landed
	Note  string `json:"note"`
	Title string `json:"title"`
	At    int64  `json:"at"`
}

func (e *Engine) WatchedLane(ctx context.Context, r *Repo, lane string) (w Watched) {
	e.DB.QueryRowContext(ctx, `SELECT lane,head,state,note,title,at FROM watched WHERE repo_id=? AND lane=?`, r.ID, lane).Scan(&w.Lane, &w.Head, &w.State, &w.Note, &w.Title, &w.At)
	return
}

func (e *Engine) Watch(ctx context.Context, r *Repo, w Watched) error {
	_, err := e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO watched(repo_id,lane,head,state,note,title,at,told) VALUES(?,?,?,?,?,?,?,0)`, r.ID, w.Lane, w.Head, w.State, w.Note, w.Title, time.Now().Unix())
	e.publish("lane.changed", map[string]string{"repo_id": r.ID, "id": w.Lane})
	return err
}

// ByWatch says whether Revlock itself started this work because something broke. Only its own records count, since what
// is written on an issue can come from anybody.
func (e *Engine) ByWatch(ctx context.Context, r *Repo, lane string) bool {
	l, err := e.AgentRuns(ctx, r.ID, "lane=? AND by_whom IN ('crash','night')", lane)
	return err == nil && len(l) > 0
}

var (
	touchyPath = regexp.MustCompile(`(?i)(^|[/_.-])(auth|login|signin|signup|session|password|passwd|secrets?|credentials?|crypto|vault|payments?|billing|checkout|invoices?|stripe|paypal|permissions?|roles?|security|oauth|admin|migrations?|\.github|\.gitlab-ci|\.circleci|deploy)([/_.-]|$)`)
	touchyFile = regexp.MustCompile(`(?i)(^|/)(package\.json|package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.yaml|bun\.lockb?|deno\.(json|lock)|go\.(mod|sum|work)|cargo\.(toml|lock)|requirements[^/]*\.txt|pyproject\.toml|poetry\.lock|uv\.lock|pipfile(\.lock)?|gemfile(\.lock)?|composer\.(json|lock)|podfile(\.lock)?|dockerfile[^/]*|makefile|procfile|\.env[^/]*|\.git[^/]*|[^/]+\.(toml|ya?ml|sql|prisma|sh|lock|config\.[cm]?[jt]s|gradle|tf))$`)
	touchyText = regexp.MustCompile(`(?i)\b(passwords?|passwd|secrets?|api[_-]?keys?|private[_-]?keys?|credentials?|payments?|refunds?|charge|permissions?|is_?admin|eval|exec|child_process|subprocess|os\.system|drop\s+table|delete\s+from|truncate|rm\s+-rf|unsafe|dangerouslySetInnerHTML)\b`)
)

// Risk says why a repair is not small enough to go in by itself. An empty answer means that it is.
func (e *Engine) Risk(ctx context.Context, r *Repo, l *Lane) (string, error) {
	_, m := l.Proven()
	if m == "" {
		return "it is not proven yet", nil
	}
	db, err := e.LaneDB(ctx, r, l)
	if err != nil {
		return "", err
	}
	if len(db) > 0 {
		return "it changes the database", nil
	}
	out, err := r.G.Out(ctx, "-c", "core.quotePath=false", "diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--numstat", m+"^1", m)
	if err != nil {
		return "", err
	}
	files, changed := 0, 0
	for _, s := range lines(out) {
		f := strings.SplitN(s, "\t", 3)
		if len(f) != 3 {
			return "", errors.New("git answered something unknown")
		}
		add, e1 := strconv.Atoi(f[0])
		del, e2 := strconv.Atoi(f[1])
		n := f[2]
		switch {
		case e1 != nil || e2 != nil:
			return "it changes a file that is no text: " + n, nil
		case touchyFile.MatchString(n):
			return "it changes packages or settings: " + n, nil
		case touchyPath.MatchString(n):
			return "it touches a part where mistakes are expensive: " + n, nil
		case isTest(n) && del > 0:
			return "it takes lines out of a test: " + n, nil
		case isTest(n):
		default:
			files++
			changed += add + del
		}
	}
	switch {
	case files == 0:
		return "it changes no code, only tests", nil
	case files > nightFiles:
		return fmt.Sprintf("it changes %d files", files), nil
	case changed > nightLines:
		return fmt.Sprintf("it changes %d lines", changed), nil
	}
	// Links and programs could reach further than their text shows.
	raw, err := r.G.Out(ctx, "diff", "--no-renames", "--raw", m+"^1", m)
	if err != nil {
		return "", err
	}
	for _, s := range lines(raw) {
		if f := strings.Fields(s); len(f) < 5 || strings.TrimPrefix(f[0], ":") != f[1] && !(f[0] == ":000000" && f[1] == "100644") && f[1] != "000000" || f[1] == "120000" || f[1] == "160000" {
			return "it changes what kind of file something is", nil
		}
	}
	text, err := r.G.Out(ctx, "diff", "--no-renames", "--no-ext-diff", "--no-textconv", "-U0", m+"^1", m)
	if err != nil {
		return "", err
	}
	for _, s := range strings.Split(text, "\n") {
		if len(s) > 1 && (s[0] == '+' || s[0] == '-') && !strings.HasPrefix(s, "+++") && !strings.HasPrefix(s, "---") {
			if w := touchyText.FindString(s); w != "" {
				return "it touches something where mistakes are expensive: “" + clip(w, 40) + "”", nil
			}
		}
	}
	return "", nil
}

// Reproduced checks that a repair repairs something: its new tests must fail with the old code. They pass with the new
// one, or the work would not be ready. why is empty when that is so.
func (e *Engine) Reproduced(ctx context.Context, r *Repo, l *Lane) (why string, err error) {
	_, m := l.Proven()
	if m == "" {
		return "it is not proven yet", nil
	}
	old, err := r.G.Commit(ctx, m+"^1")
	if err != nil {
		return "", err
	}
	if e.checkState(ctx, r, old) == "FAIL" {
		return "", nil // the main code failed its check, and with this it passes
	}
	out, err := r.G.Out(ctx, "-c", "core.quotePath=false", "diff", "--no-renames", "--name-only", "--diff-filter=AM", old, m)
	if err != nil {
		return "", err
	}
	var tests []string
	for _, n := range lines(out) {
		if isTest(n) {
			tests = append(tests, n)
		}
	}
	if len(tests) == 0 {
		return "it brings no test that shows the fault", nil
	}
	with, err := e.overlay(ctx, r, old, m, tests)
	if err != nil {
		return "", err
	}
	raw, err := r.G.Run(ctx, nil, nil, "show", old+":"+config.FileName)
	if err != nil {
		return "the project has no check", nil
	}
	c := *r
	if c.Cfg, err = config.Parse(raw); err != nil {
		return "", err
	}
	if len(c.Cfg.Check) == 0 {
		return "the project has no check", nil
	}
	if x := e.Missing(&c); len(x) > 0 {
		return (&PermissionError{x}).Error(), nil
	}
	for _, x := range []struct {
		sha  string
		fail bool
	}{{old, false}, {with, true}} {
		failed, err := e.failsAt(ctx, &c, x.sha)
		switch {
		case err != nil:
			return "", err
		case failed && !x.fail:
			return "the old code fails its check too, so nothing can be told from that", nil
		case !failed && x.fail:
			return "its test passes with the old code too, so it does not show the fault", nil
		}
	}
	return "", nil
}

// overlay makes a commit of the old code with some files of the new one. No branch points to it.
func (e *Engine) overlay(ctx context.Context, r *Repo, old, now string, files []string) (string, error) {
	idx := filepath.Join(e.Home, "work", store.NewID()+".index")
	if err := os.MkdirAll(filepath.Dir(idx), 0o700); err != nil {
		return "", err
	}
	defer os.Remove(idx)
	env := []string{"GIT_INDEX_FILE=" + idx}
	run := func(in string, args ...string) (string, error) {
		b, err := r.G.Run(ctx, strings.NewReader(in), env, args...)
		return strings.TrimSpace(string(b)), err
	}
	if _, err := run("", "read-tree", old); err != nil {
		return "", err
	}
	tree, err := run("", append([]string{"ls-tree", "-r", "-z", now, "--"}, files...)...)
	if err != nil {
		return "", err
	}
	if _, err := run(tree, "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	t, err := run("", "write-tree")
	if err != nil {
		return "", err
	}
	b, err := r.G.Run(ctx, nil, r.G.Identity(ctx), "commit-tree", t, "-p", old, "-m", "The old code with the new tests")
	return strings.TrimSpace(string(b)), err
}

// failsAt runs the checks of a commit in a clean place, without keeping the result anywhere.
func (e *Engine) failsAt(ctx context.Context, r *Repo, sha string) (bool, error) {
	release, err := e.slot(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, config.Dur(r.Cfg.Runner.Timeout, 15*time.Minute))
	defer cancel()
	work := filepath.Join(e.Home, "work", store.NewID())
	defer os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return false, err
	}
	src := filepath.Join(work, "src")
	if err := r.materialize(ctx, sha, src); err != nil {
		return false, err
	}
	sb, err := runner.Start(ctx, r.Cfg, r.ID, src)
	if err != nil {
		return false, err
	}
	defer sb.Close()
	for _, s := range r.Cfg.Check {
		var out bytes.Buffer
		code, err := sb.Exec(ctx, s.Run, &out)
		if err != nil {
			return false, fmt.Errorf("%s broke off: %w", s.Name, err)
		}
		if code == 126 || code == 127 {
			return false, fmt.Errorf("%s could not be started", s.Name)
		}
		if code != 0 {
			return true, nil
		}
	}
	return false, nil
}

// Judge says what is missing before the second look counts, or nil.
func (e *Engine) Judge(l *Lane) error { return judge(l) }

// Report is what the night watch tells in the morning.
type Report struct {
	In    []Watched
	Waits []Watched
	At    int64
}

func morningOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), nightHour, 0, 0, 0, t.Location())
}

// Morning returns what happened since the last report and before this morning. It is empty until then.
func (e *Engine) Morning(ctx context.Context, r *Repo, now time.Time) (Report, error) {
	var p Report
	end := morningOf(now)
	if now.Before(end) {
		end = end.AddDate(0, 0, -1)
	}
	rows, err := e.DB.QueryContext(ctx, `SELECT lane,head,state,note,title,at FROM watched WHERE repo_id=? AND told=0 AND at<? ORDER BY at`, r.ID, end.Unix())
	if err != nil {
		return p, err
	}
	var l []Watched
	for rows.Next() {
		var w Watched
		if err := rows.Scan(&w.Lane, &w.Head, &w.State, &w.Note, &w.Title, &w.At); err != nil {
			rows.Close()
			return p, err
		}
		l = append(l, w)
	}
	rows.Close()
	for _, w := range l {
		switch w.State {
		case "landed":
			p.In = append(p.In, w)
		case "waits":
			o, err := e.Get(ctx, r, Lanes, w.Lane)
			if err != nil || o.Fields["state"] == laneLanded || o.Fields["state"] == laneDropped {
				continue // the person dealt with it meanwhile
			}
			p.Waits = append(p.Waits, w)
		default:
			continue
		}
		p.At = max(p.At, w.At)
	}
	return p, nil
}

// MorningRead puts the report away. What came later stays for the next one.
func (e *Engine) MorningRead(ctx context.Context, r *Repo, until int64) error {
	_, err := e.DB.ExecContext(ctx, `UPDATE watched SET told=1 WHERE repo_id=? AND at<=?`, r.ID, until)
	return err
}

func (p Report) title() string {
	var l []string
	if n := len(p.In); n > 0 {
		l = append(l, howMany(n, "repair", "repairs")+" went in")
	}
	if n := len(p.Waits); n > 0 {
		l = append(l, fmt.Sprintf("%d %s for you", n, map[bool]string{true: "waits", false: "wait"}[n == 1]))
	}
	return strings.Join(l, ", ")
}

func (p Report) steps() (out []string) {
	for _, w := range p.In {
		out = append(out, "Went in: "+w.Title)
	}
	for _, w := range p.Waits {
		out = append(out, "Waits for you, because "+w.Note+": "+w.Title)
	}
	return
}

// Leftovers are branches whose work is all in the main code. Nothing is lost when they go.
func (e *Engine) Leftovers(ctx context.Context, r *Repo) ([]string, error) {
	main, tip, err := r.target(ctx)
	if err != nil {
		return nil, nil
	}
	g := gitx.Git{Dir: r.Main}
	if r.Main == "" {
		g = r.G
	}
	out, err := g.Out(ctx, "for-each-ref", "--merged", tip, "--format=%(refname:short)%09%(worktreepath)", "refs/heads")
	if err != nil {
		return nil, err
	}
	all, err := e.List(ctx, r, Lanes, "", nil)
	if err != nil {
		return nil, err
	}
	busy := map[string]bool{main: true, "master": true, "main": true, "develop": true, "dev": true, "staging": true, "production": true}
	for _, o := range all {
		if s := o.Fields["state"]; s != laneLanded && s != laneDropped {
			busy[o.Fields["branch"]] = true
		}
	}
	var l []string
	for _, s := range strings.Split(out, "\n") {
		if n, where, _ := strings.Cut(s, "\t"); n != "" && where == "" && !busy[n] && !strings.HasPrefix(n, "release") {
			l = append(l, n)
		}
	}
	return l, nil
}

// ClearLeftovers removes branches that are still among them.
func (e *Engine) ClearLeftovers(ctx context.Context, r *Repo, names []string) ([]string, error) {
	have, err := e.Leftovers(ctx, r)
	if err != nil {
		return nil, err
	}
	_, tip, err := r.target(ctx)
	if err != nil {
		return nil, err
	}
	gone := []string{}
	for _, n := range names {
		sha, err := r.G.Commit(ctx, "refs/heads/"+n)
		if err != nil || !slices.Contains(have, n) || !r.G.IsAncestor(ctx, sha, tip) {
			continue
		}
		if _, err := r.G.Out(ctx, "update-ref", "-d", "refs/heads/"+n, sha); err != nil {
			return gone, err
		}
		gone = append(gone, n+" "+sha)
	}
	return gone, nil
}

func inFolder(n string, dirs ...string) bool {
	for d := path.Dir(n); d != "." && d != "/"; d = path.Dir(d) {
		if slices.Contains(dirs, path.Base(d)) {
			return true
		}
	}
	return false
}

// WatchedAll lists the last decisions of the night watch.
func (e *Engine) WatchedAll(ctx context.Context, r *Repo) ([]Watched, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT lane,head,state,note,title,at FROM watched WHERE repo_id=? AND state<>'proven' ORDER BY at DESC LIMIT 10`, r.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	l := []Watched{}
	for rows.Next() {
		var w Watched
		if err := rows.Scan(&w.Lane, &w.Head, &w.State, &w.Note, &w.Title, &w.At); err != nil {
			return nil, err
		}
		l = append(l, w)
	}
	return l, rows.Err()
}
