package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"revlock/internal/attest"
	"revlock/internal/config"
	"revlock/internal/runner"
	"revlock/internal/store"
)

type StepResult struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
}

type RunResult struct {
	RunID       string            `json:"run_id"`
	Commit      string            `json:"commit"`
	Status      string            `json:"status"`
	Dirty       bool              `json:"dirty"`
	DurationMS  int64             `json:"duration_ms"`
	Steps       []StepResult      `json:"steps"`
	Attestation string            `json:"attestation,omitempty"`
	Note        string            `json:"note,omitempty"`
	Blocked     []string          `json:"blocked,omitempty"`
	Artifacts   []attest.Artifact `json:"artifacts,omitempty"`
}

// materialize writes a clean copy of commit into dir, without touching the working copy.
func (r *Repo) materialize(ctx context.Context, commit, dir string) error {
	idx := dir + ".index"
	defer os.Remove(idx)
	env := []string{"GIT_INDEX_FILE=" + idx}
	if _, err := r.G.Run(ctx, nil, env, "read-tree", commit); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_, err := r.G.Run(ctx, nil, env, "checkout-index", "-a", "-f", "--prefix="+dir+"/")
	return err
}

// copyWorktree copies tracked and untracked (not ignored) files as they are on disk.
func (r *Repo) copyWorktree(ctx context.Context, dir string) error {
	b, err := r.G.Run(ctx, nil, nil, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, f := range strings.Split(string(b), "\x00") {
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		src, dst := filepath.Join(r.Path, f), filepath.Join(dir, f)
		st, err := os.Lstat(src)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && st.IsDir()) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			l, err := os.Readlink(src)
			if err != nil {
				return err
			}
			if err := os.Symlink(l, dst); err != nil {
				return err
			}
			continue
		}
		if err := copyTo(src, dst, st.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

func copyTo(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

const maxStoredLog = 8 << 20

// stepLog fans container output out to live subscribers, SQLite (every 500 ms) and a hash.
type stepLog struct {
	mu          sync.Mutex
	e           *Engine
	repo, run   string
	step, name  string
	partial     []byte
	pending     strings.Builder
	stored, seq int
	lines       []string
	sum         hash.Hash
}

func (l *stepLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sum.Write(p)
	l.partial = append(l.partial, p...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			if len(l.partial) > 64<<10 {
				l.line(string(l.partial))
				l.partial = nil
			}
			return len(p), nil
		}
		l.line(string(l.partial[:i]))
		l.partial = l.partial[i+1:]
	}
}

func (l *stepLog) line(s string) {
	s = strings.ToValidUTF8(strings.TrimRight(runner.StripANSI(s), "\r"), "�")
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	l.lines = append(l.lines, s)
	if len(l.lines) > 20000 {
		l.lines = append([]string{}, l.lines[10000:]...)
	}
	if l.stored < maxStoredLog {
		l.stored += len(s) + 1
		l.pending.WriteString(s + "\n")
		if l.stored >= maxStoredLog {
			l.pending.WriteString("… log truncated at 8 MB\n")
		}
	}
	l.e.publish("ci.log", map[string]string{"repo_id": l.repo, "run_id": l.run, "step": l.name, "line": s})
}

func (l *stepLog) flush(final bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if final && len(l.partial) > 0 {
		l.line(string(l.partial))
		l.partial = nil
	}
	if l.pending.Len() == 0 {
		return
	}
	if _, err := l.e.DB.Exec(`INSERT INTO ci_step_logs(step_id,seq,content) VALUES(?,?,?)`, l.step, l.seq, l.pending.String()); err == nil {
		l.seq++
		l.pending.Reset()
	}
}

// Check runs the pipeline. A signed attestation is produced only for a clean commit with every step passing.
func (e *Engine) Check(ctx context.Context, r *Repo, trigger string, only []string, started func(runID string)) (*RunResult, error) {
	if err := r.NeedCfg(); err != nil {
		return nil, err
	}
	ch, err := r.G.Status(ctx)
	if err != nil {
		return nil, err
	}
	commit, err := r.G.Commit(ctx, "HEAD")
	if err != nil {
		if len(ch) == 0 {
			return nil, errors.New("the repository has no commits yet")
		}
		commit = ""
	}
	return e.check(ctx, r, commit, r.G.Branch(ctx), len(ch) > 0, trigger, only, started)
}

func (e *Engine) check(ctx context.Context, r *Repo, commit, branch string, dirty bool, trigger string, only []string, started func(runID string)) (*RunResult, error) {
	if len(r.Cfg.Check) == 0 {
		return nil, errors.New("revlock.toml defines no [[check]] steps")
	}
	if m := e.Missing(r); len(m) > 0 {
		return nil, &PermissionError{m}
	}
	steps := r.Cfg.Check
	if len(only) > 0 {
		steps = nil
		for _, n := range only {
			ok := false
			for _, s := range r.Cfg.Check {
				if s.Name == n {
					steps, ok = append(steps, s), true
				}
			}
			if !ok {
				return nil, fmt.Errorf("no check named %q", n)
			}
		}
	}
	res := &RunResult{RunID: store.NewID(), Commit: commit, Dirty: dirty, Status: "running"}
	image := r.Cfg.Runner.Image
	if r.Cfg.Runner.Engine == "host" {
		image = "host"
	}
	begin := time.Now()
	switch trigger { // the table knows three
	case "agent":
		trigger = "mcp"
	case "anyway":
		trigger = "ui"
	}
	if _, err := e.DB.Exec(`INSERT INTO ci_runs(id,repo_id,commit_sha,branch,dirty,image,status,triggered_by,pid,started_at) VALUES(?,?,?,?,?,?,'running',?,?,?)`,
		res.RunID, r.ID, commit, branch, dirty, image, trigger, os.Getpid(), begin.Unix()); err != nil {
		return nil, err
	}
	ids := make([]string, len(steps))
	for i, s := range steps {
		ids[i] = store.NewID()
		if _, err := e.DB.Exec(`INSERT INTO ci_steps(id,run_id,idx,name,command,status) VALUES(?,?,?,?,?,'pending')`, ids[i], res.RunID, i, s.Name, s.Run); err != nil {
			return nil, err
		}
	}
	e.publish("ci.status", map[string]any{"repo_id": r.ID, "run_id": res.RunID, "status": "running"})
	if started != nil {
		started(res.RunID)
	}
	release, err := e.slot(ctx)
	if err == nil {
		defer release()
		begin = time.Now()
		tctx, cancel := context.WithTimeout(ctx, config.Dur(r.Cfg.Runner.Timeout, 15*time.Minute))
		defer cancel()
		err = e.runSteps(tctx, r, res, steps, ids, begin, len(only) == 0)
	}
	res.DurationMS = time.Since(begin).Milliseconds()
	msg := ""
	if err != nil {
		res.Status, msg = "failed", err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			msg = "timed out after " + config.Dur(r.Cfg.Runner.Timeout, 15*time.Minute).String()
		} else if errors.Is(err, context.Canceled) {
			res.Status, msg = "canceled", "canceled"
		}
		res.Note = msg
	}
	var att any
	if res.Attestation != "" {
		att = res.Attestation
	}
	if _, derr := e.DB.Exec(`UPDATE ci_runs SET status=?, attestation_id=?, error=?, finished_at=?, duration_ms=? WHERE id=?`, res.Status, att, msg, time.Now().Unix(), res.DurationMS, res.RunID); derr != nil {
		return nil, derr
	}
	e.DB.Exec(`UPDATE ci_steps SET status='skipped' WHERE run_id=? AND status IN ('pending','running')`, res.RunID)
	e.publish("ci.status", map[string]any{"repo_id": r.ID, "run_id": res.RunID, "status": res.Status, "attestation_id": res.Attestation})
	return res, nil
}

func (e *Engine) runSteps(ctx context.Context, r *Repo, res *RunResult, steps []config.Check, ids []string, begin time.Time, full bool) error {
	work := filepath.Join(e.Home, "work", res.RunID)
	defer os.RemoveAll(work)
	src := filepath.Join(work, "src")
	os.MkdirAll(work, 0o700)
	var err error
	if res.Dirty {
		err = r.copyWorktree(ctx, src)
	} else {
		err = r.materialize(ctx, res.Commit, src)
	}
	if err != nil {
		return err
	}
	var notes []string
	if !res.Dirty {
		if notes, err = e.scanCheck(ctx, r, res.Commit, src); err != nil {
			return err
		}
		res.Note = strings.Join(notes, " ")
	}
	sb, err := runner.Start(ctx, r.Cfg, r.ID, src)
	if err != nil {
		return err
	}
	defer sb.Close()
	var att []attest.Step
	out := filepath.Join(work, "out")
	collected := false
	res.Status = "passed"
	for i, s := range steps {
		e.DB.Exec(`UPDATE ci_steps SET status='running' WHERE id=?`, ids[i])
		e.publish("ci.step", map[string]any{"repo_id": r.ID, "run_id": res.RunID, "step": s.Name, "status": "running"})
		lg := &stepLog{e: e, repo: r.ID, run: res.RunID, step: ids[i], name: s.Name, sum: sha256.New()}
		stop, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			t := time.NewTicker(500 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					lg.flush(false)
				case <-stop:
					return
				}
			}
		}()
		t0 := time.Now()
		code, xerr := sb.Exec(ctx, s.Run, lg)
		close(stop)
		<-done
		if xerr == nil && code == 0 {
			for _, a := range s.Artifacts {
				if cerr := sb.Collect(ctx, a, out); cerr != nil {
					fmt.Fprintf(lg, "error: artifact %s: %v\n", a, cerr)
					code = 1
					break
				}
				collected = true
			}
		}
		lg.flush(true)
		sr := StepResult{Name: s.Name, Status: "passed", ExitCode: code, DurationMS: time.Since(t0).Milliseconds()}
		if xerr != nil || code != 0 {
			sr.Status, sr.Error = "failed", runner.ExtractError(lg.lines)
			if b := sb.Blocked(); len(b) > 0 {
				res.Blocked = b
				for _, h := range b {
					e.Guarded(ctx, r.ID, "host", h, "a check wanted to reach "+h)
				}
				sr.Error += "\nRevlock kept the checks from reaching " + strings.Join(b, ", ") + ". If they need it, add it to revlock.toml: allow = [\"" + strings.Join(b, "\", \"") + "\"] under [runner]. A person then confirms it once."
			}
			res.Status = "failed"
		}
		res.Steps = append(res.Steps, sr)
		e.DB.Exec(`UPDATE ci_steps SET status=?, exit_code=?, error_extract=?, duration_ms=? WHERE id=?`, sr.Status, code, sr.Error, sr.DurationMS, ids[i])
		e.publish("ci.step", map[string]any{"repo_id": r.ID, "run_id": res.RunID, "step": s.Name, "status": sr.Status, "duration_ms": sr.DurationMS})
		if xerr != nil {
			return xerr
		}
		if code != 0 {
			for _, rest := range steps[i+1:] {
				res.Steps = append(res.Steps, StepResult{Name: rest.Name, Status: "skipped"})
			}
			return nil
		}
		att = append(att, attest.Step{Name: s.Name, ExitCode: 0, DurationMS: sr.DurationMS, LogSHA256: hex.EncodeToString(lg.sum.Sum(nil))})
	}
	if collected {
		if res.Artifacts, err = e.storeArtifacts(out); err != nil {
			return err
		}
	}
	switch {
	case !full:
		res.Note = strings.TrimSpace("Partial run: no attestation. " + res.Note)
		return nil
	case res.Dirty:
		res.Note = "Uncommitted changes: tests ran on your working copy, so no attestation was signed. Commit and run again to ship."
		return nil
	}
	p := attest.Payload{Version: 1, Project: r.Cfg.Project.Name, CommitSHA: res.Commit, ConfigSHA256: r.Cfg.SHA256, Status: "passed", Timestamp: nowISO(), Steps: att, Artifacts: res.Artifacts}
	if p.TreeSHA, err = r.G.Out(ctx, "rev-parse", res.Commit+"^{tree}"); err != nil {
		return err
	}
	p.Environment.RunnerImage, p.Environment.RunnerImageDigest = sb.Image(), sb.Digest()
	p.Environment.HostOS, p.Environment.HostArch = runtime.GOOS, runtime.GOARCH
	env, err := attest.Sign(p, e.Key)
	if err != nil {
		return err
	}
	res.Attestation, err = e.saveAttestation(ctx, r, res.Commit, env)
	return err
}

func (e *Engine) blob(sha string) string { return filepath.Join(e.Home, "blobs", sha) }

func (e *Engine) storeArtifacts(dir string) ([]attest.Artifact, error) {
	var out []attest.Artifact
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		sha, err := hashFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if _, err := os.Stat(e.blob(sha)); err != nil {
			tmp := e.blob(sha) + "." + store.NewID()
			if err := copyTo(p, tmp, 0o600); err != nil {
				return err
			}
			if err := os.Rename(tmp, e.blob(sha)); err != nil {
				return err
			}
		}
		out = append(out, attest.Artifact{Name: filepath.ToSlash(rel), SHA256: sha, Size: st.Size(), Exec: st.Mode()&0o111 != 0})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (e *Engine) Runs(ctx context.Context, r *Repo, limit int) ([]map[string]any, error) {
	runs, err := e.DB.Rows(ctx, `SELECT id,commit_sha,branch,dirty,image,status,triggered_by,attestation_id,error,started_at,finished_at,duration_ms FROM ci_runs WHERE repo_id=? ORDER BY started_at DESC, id DESC LIMIT ?`, r.ID, limit)
	if err != nil {
		return nil, err
	}
	for _, x := range runs {
		if x["steps"], err = e.DB.Rows(ctx, `SELECT name,command,status,exit_code,duration_ms FROM ci_steps WHERE run_id=? ORDER BY idx`, x["id"]); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

type StepLog struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Content string `json:"content"`
}

// Logs returns step logs; run "" means the latest. onlyErrors returns just the condensed failure.
func (e *Engine) Logs(ctx context.Context, r *Repo, run string, onlyErrors bool) (string, []StepLog, error) {
	q, args := `SELECT id FROM ci_runs WHERE repo_id=? ORDER BY started_at DESC, id DESC LIMIT 1`, []any{r.ID}
	if run != "" {
		q, args = `SELECT id FROM ci_runs WHERE repo_id=? AND id=?`, []any{r.ID, run}
	}
	if err := e.DB.QueryRowContext(ctx, q, args...).Scan(&run); err != nil {
		return "", nil, errors.New("no such CI run")
	}
	q = `SELECT name,status,COALESCE((SELECT group_concat(content,'') FROM (SELECT content FROM ci_step_logs WHERE step_id=s.id ORDER BY seq)),'') FROM ci_steps s WHERE run_id=? ORDER BY idx`
	if onlyErrors {
		q = `SELECT name,status,error_extract FROM ci_steps WHERE run_id=? AND status='failed' ORDER BY idx`
	}
	rows, err := e.DB.QueryContext(ctx, q, run)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	out := []StepLog{}
	for rows.Next() {
		var l StepLog
		if err := rows.Scan(&l.Name, &l.Status, &l.Content); err != nil {
			return "", nil, err
		}
		out = append(out, l)
	}
	if len(out) == 0 {
		var msg string
		e.DB.QueryRowContext(ctx, `SELECT error FROM ci_runs WHERE id=?`, run).Scan(&msg)
		if msg != "" {
			out = append(out, StepLog{"setup", "failed", msg})
		}
	}
	return run, out, rows.Err()
}
