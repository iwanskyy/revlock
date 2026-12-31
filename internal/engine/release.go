package engine

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"revlock/internal/config"
	"revlock/internal/gitx"
	"revlock/internal/runner"
	"revlock/internal/store"
)

var semver = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

type ReleaseResult struct {
	ID           string   `json:"id"`
	Version      string   `json:"version"`
	Env          string   `json:"env"`
	Status       string   `json:"status"`
	Commit       string   `json:"commit"`
	Healthcheck  int      `json:"healthcheck_code,omitempty"`
	Error        string   `json:"error,omitempty"`
	RolledBackTo string   `json:"rolled_back_to,omitempty"`
	Closed       []string `json:"issues_closed,omitempty"`
	Warning      string   `json:"warning,omitempty"`
}

func (e *Engine) versions(ctx context.Context, r *Repo) (map[string]Version, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT version,commit_sha,notes,artifacts,created_at,created_by FROM versions WHERE repo_id=?`, r.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Version{}
	for rows.Next() {
		var v, art string
		var x Version
		if err := rows.Scan(&v, &x.Commit, &x.Notes, &art, &x.CreatedAt, &x.CreatedBy); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(art), &x.Artifacts)
		out[v] = x
	}
	return out, rows.Err()
}

func (e *Engine) Environment(ctx context.Context, r *Repo, env string) Environment {
	var x Environment
	e.DB.QueryRowContext(ctx, `SELECT active,previous,commit_sha,deployed_at,deployed_by FROM environments WHERE repo_id=? AND name=?`, r.ID, env).
		Scan(&x.Active, &x.Previous, &x.Commit, &x.DeployedAt, &x.DeployedBy)
	return x
}

type ShipPlan struct {
	Version  string `json:"version"`
	Env      string `json:"env"`
	Commit   string `json:"commit"`
	Subject  string `json:"subject"`
	Signer   string `json:"signer"`
	Command  string `json:"command"`
	Previous string `json:"previous"`
	DiffStat string `json:"diff_stat"`
	Assured  string `json:"assured"` // how the changes in it were looked at
	ver      Version
}

func normVersion(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v != "" && !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	if !semver.MatchString(v) {
		return "", errors.New("version must look like v1.4.2")
	}
	return v, nil
}

func (r *Repo) deployCfg(env string) (config.Deploy, error) {
	if err := r.NeedCfg(); err != nil {
		return config.Deploy{}, err
	}
	d, ok := r.Cfg.Deploy[env]
	if !ok {
		return d, fmt.Errorf("no [deploy.%s] in %s", env, config.FileName)
	}
	return d, nil
}

// PlanShip runs the whole gate without deploying anything. The four conditions are: a trusted
// signature, a clean HEAD at the signed commit, an unchanged config, and bit-identical artifacts.
func (e *Engine) PlanShip(ctx context.Context, r *Repo, version, env, notes string) (*ShipPlan, error) {
	version, err := normVersion(version)
	if err != nil {
		return nil, err
	}
	d, err := r.deployCfg(env)
	if err != nil {
		return nil, err
	}
	ch, err := r.G.Status(ctx)
	if err != nil {
		return nil, err
	}
	if len(ch) > 0 {
		return nil, errors.New("commit your changes first: only committed code can ship")
	}
	head, err := r.G.Commit(ctx, "HEAD")
	if err != nil {
		return nil, err
	}
	p := &ShipPlan{Version: version, Env: env, Commit: head, Command: d.Command, Previous: e.Environment(ctx, r, env).Active,
		ver: Version{Commit: head, Notes: clip(notes, 4000), CreatedAt: nowISO(), CreatedBy: e.KeyID}}
	p.Subject, _ = r.G.Out(ctx, "log", "-1", "--format=%s", head)
	pay, sig, err := e.Attestation(ctx, r, head)
	if err != nil {
		if r.Cfg.RequireAttestation() {
			return nil, err
		}
	} else {
		if pay.ConfigSHA256 != r.Cfg.SHA256 {
			return nil, errors.New("revlock.toml differs from the one that was tested")
		}
		p.Signer, p.ver.Artifacts = sig.Signature.KeyID, pay.Artifacts
		for _, a := range pay.Artifacts {
			if err := e.fetchArtifact(ctx, r, a); err != nil {
				return nil, err
			}
		}
	}
	vs, err := e.versions(ctx, r)
	if err != nil {
		return nil, err
	}
	if x, ok := vs[version]; ok {
		if x.Commit != head {
			return nil, fmt.Errorf("%s already exists for commit %s, pick a new version", version, short(x.Commit))
		}
		p.ver = x
	} else if c, err := r.G.Commit(ctx, "refs/tags/"+version); err == nil && c != head {
		return nil, fmt.Errorf("tag %s already points at commit %s", version, short(c))
	}
	p.Assured = e.Assured(ctx, r, vs[p.Previous].Commit, head)
	if old := vs[p.Previous]; old.Commit != "" && r.G.Has(ctx, old.Commit) {
		p.DiffStat, _ = r.G.Out(ctx, "diff", "--stat=100", old.Commit, head)
	}
	return p, nil
}

func (e *Engine) Ship(ctx context.Context, r *Repo, version, env, notes string) (*ReleaseResult, error) {
	// Hold the environment lock through planning, deploy, automatic rollback and
	// finalization. The CLI and daemon must observe the same deployment order.
	unlock, err := e.lock(ctx, r, "deploy-"+repoID(env))
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, err := e.PlanShip(ctx, r, version, env, notes)
	if err != nil {
		return nil, err
	}
	d, _ := r.deployCfg(env)
	prev := e.Environment(ctx, r, env)
	res, err := e.deploy(ctx, r, p.ver, p.Version, env, "ship", d, clip(notes, 4000), prev.Active)
	if err != nil {
		return nil, err
	}
	if res.Status != "healthy" {
		if d.Rollback() && prev.Active != "" && prev.Active != p.Version {
			if rb, rerr := e.redeploy(context.WithoutCancel(ctx), r, prev.Active, env, "Automatic rollback: "+p.Version+" failed", p.Version); rerr != nil {
				res.Error += "; automatic rollback failed: " + rerr.Error()
			} else if rb.Status != "healthy" {
				res.Error += "; automatic rollback failed: " + rb.Error
			} else {
				res.Status, res.RolledBackTo = "rolled_back", prev.Active
				e.DB.Exec(`UPDATE releases SET status='rolled_back' WHERE id=?`, res.ID)
				e.publish("release.status", map[string]any{"repo_id": r.ID, "release_id": res.ID, "env": env, "version": p.Version, "status": "rolled_back"})
			}
		}
		return res, nil
	}
	// The version and environment were committed with the healthy release,
	// before any subscriber could observe its completion.
	if _, err := r.G.Commit(ctx, "refs/tags/"+p.Version); err != nil {
		r.G.UpdateRef(ctx, "refs/tags/"+p.Version, p.Commit, gitx.Zero)
	}
	previous := e.Environment(ctx, r, env).Previous
	if g, ok := r.Cfg.Guard[env]; ok && r.Cfg.Ingest.Endpoint != "" {
		until := time.Now().Add(config.Dur(g.WatchWindow, 15*time.Minute)).Unix()
		if err := e.GuardRegister(ctx, r, env, p.Version, previous, until, g); err != nil {
			res.Warning = "the crash guard is not watching this release: " + err.Error()
		} else {
			e.DB.Exec(`UPDATE environments SET watch_until=? WHERE repo_id=? AND name=?`, until, r.ID, env)
		}
	}
	if r.isProd(env) {
		res.Closed = e.closeShipped(ctx, r, p.Version, p.Commit)
	}
	e.pushState(ctx, r, res)
	return res, nil
}

func (r *Repo) isProd(env string) bool {
	return env == "prod" || env == "production" || len(r.Cfg.Deploy) == 1
}

// pushState shares the release with the team; being offline must not fail a finished deploy.
func (e *Engine) pushState(ctx context.Context, r *Repo, res *ReleaseResult) {
	if r.Cfg.Project.Remote == "" {
		return
	}
	if s, err := e.Sync(ctx, r, SyncOpts{Push: true}); err != nil {
		res.Warning = strings.TrimPrefix(res.Warning+"; ", "; ") + "deployed, but not synced to the team yet: " + err.Error()
	} else if s.MirrorError != "" {
		res.Warning = strings.TrimPrefix(res.Warning+"; ", "; ") + "GitHub mirror: " + s.MirrorError
	}
}

func (e *Engine) setEnv(r *Repo, env, active, previous, commit string) error {
	_, err := e.DB.Exec(`INSERT INTO environments(repo_id,name,active,previous,commit_sha,deployed_at,deployed_by,dirty) VALUES(?,?,?,?,?,?,?,1)
		ON CONFLICT(repo_id,name) DO UPDATE SET active=excluded.active, previous=excluded.previous, commit_sha=excluded.commit_sha, deployed_at=excluded.deployed_at, deployed_by=excluded.deployed_by, watch_until=0, dirty=1`,
		r.ID, env, active, previous, commit, time.Now().UTC().Format(time.RFC3339Nano), e.KeyID)
	return err
}

// closeShipped moves issues whose fix is contained in the shipped commit to done.
func (e *Engine) closeShipped(ctx context.Context, r *Repo, version, commit string) []string {
	var out []string
	for _, st := range []string{"in_review", "in_progress"} {
		l, _ := e.List(ctx, r, Issues, "", map[string]string{"state": st})
		for _, o := range l {
			tip := ""
			if pr := o.Fields["pr"]; pr != "" {
				if p, err := e.Get(ctx, r, PRs, pr); err == nil && p.Fields["state"] == "merged" {
					tip = p.Fields["head_sha"]
				}
			} else if b := o.Fields["branch"]; b != "" {
				// Without a PR the branch must hold at least one commit made after the issue was started.
				if t, err := r.G.Commit(ctx, "refs/heads/"+b); err == nil {
					ct, _ := r.G.Out(ctx, "log", "-1", "--format=%cI", t)
					c, e1 := time.Parse(time.RFC3339, ct)
					s, e2 := time.Parse(time.RFC3339, o.CreatedAt)
					if e1 == nil && e2 == nil && !c.Before(s) {
						tip = t
					}
				}
			}
			if tip == "" || !r.G.IsAncestor(ctx, tip, commit) {
				continue
			}
			if _, err := e.IssueUpdate(ctx, r, "revlock", o.ID, map[string]string{"state": "done", "fixed_in_release": version}, "Shipped in "+version+"."); err == nil {
				out = append(out, o.ID)
			}
		}
	}
	return out
}

// RollbackTarget picks the version to return to; to == "" means the previous healthy one.
func (e *Engine) RollbackTarget(ctx context.Context, r *Repo, env, to string) (string, error) {
	cur := e.Environment(ctx, r, env)
	if cur.Active == "" {
		return "", fmt.Errorf("nothing has been shipped to %s yet", env)
	}
	if to == "" {
		if to = cur.Previous; to == "" {
			return "", errors.New("there is no earlier release to go back to")
		}
	}
	to, err := normVersion(to)
	if err != nil {
		return "", err
	}
	if to == cur.Active {
		return "", fmt.Errorf("%s is already live on %s", to, env)
	}
	vs, err := e.versions(ctx, r)
	if err != nil {
		return "", err
	}
	if _, ok := vs[to]; !ok {
		return "", fmt.Errorf("unknown version %s", to)
	}
	return to, nil
}

func (e *Engine) Rollback(ctx context.Context, r *Repo, env, to, reason string) (*ReleaseResult, error) {
	unlock, err := e.lock(ctx, r, "deploy-"+repoID(env))
	if err != nil {
		return nil, err
	}
	defer unlock()
	if _, err := r.deployCfg(env); err != nil {
		return nil, err
	}
	to, err = e.RollbackTarget(ctx, r, env, to)
	if err != nil {
		return nil, err
	}
	cur := e.Environment(ctx, r, env)
	res, err := e.redeploy(ctx, r, to, env, reason, cur.Active)
	if err != nil || res.Status != "healthy" {
		return res, err
	}
	e.pushState(ctx, r, res)
	return res, nil
}

// redeploy ships stored artifacts again, without rebuilding.
func (e *Engine) redeploy(ctx context.Context, r *Repo, version, env, notes, from string) (*ReleaseResult, error) {
	vs, err := e.versions(ctx, r)
	if err != nil {
		return nil, err
	}
	v, ok := vs[version]
	if !ok {
		return nil, fmt.Errorf("unknown version %s", version)
	}
	for _, a := range v.Artifacts {
		if err := e.fetchArtifact(ctx, r, a); err != nil {
			return nil, err
		}
	}
	// Prefer the deploy command that shipped that version in the first place.
	d, err := r.deployCfg(env)
	if b, gerr := r.G.Out(ctx, "show", v.Commit+":"+config.FileName); gerr == nil {
		if old, perr := config.Parse([]byte(b + "\n")); perr == nil {
			if od, ok := old.Deploy[env]; ok {
				d, err = od, nil
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return e.deploy(ctx, r, v, version, env, "rollback", d, notes, from)
}

func (e *Engine) deploy(ctx context.Context, r *Repo, v Version, version, env, action string, d config.Deploy, notes, from string) (*ReleaseResult, error) {
	res := &ReleaseResult{ID: store.NewID(), Version: version, Env: env, Commit: v.Commit, Status: "deploying"}
	if _, err := e.DB.Exec(`INSERT INTO releases(id,repo_id,version,env,action,commit_sha,status,notes,pid,started_at) VALUES(?,?,?,?,?,?,'deploying',?,?,?)`,
		res.ID, r.ID, version, env, action, v.Commit, notes, os.Getpid(), time.Now().Unix()); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, fmt.Errorf("another deploy to %s is already running", env)
		}
		return nil, err
	}
	pub := func(status, line string) {
		e.publish("release.status", map[string]any{"repo_id": r.ID, "release_id": res.ID, "env": env, "version": version, "action": action, "status": status, "line": line})
	}
	pub("deploying", "")
	var log bytes.Buffer
	var mu sync.Mutex
	emit := func(line string) {
		mu.Lock()
		if log.Len() < 1<<20 {
			log.WriteString(line + "\n")
		}
		mu.Unlock()
		pub("deploying", line)
	}
	err := e.runDeploy(ctx, r, v, version, env, action, d, from, emit, res)
	res.Status = "healthy"
	if err != nil {
		res.Status, res.Error = "failed", err.Error()
		emit("error: " + err.Error())
	}
	mu.Lock()
	text := log.String()
	mu.Unlock()
	if err := e.finishDeploy(r, v, res, action, text); err != nil {
		return nil, err
	}
	pub(res.Status, "")
	return res, nil
}

// finishDeploy makes "healthy" a commit record, not an intermediate state.
// Keeping the deploying row until this transaction commits also keeps the
// database's cross-process deploy lock held until the rollback target is safe.
func (e *Engine) finishDeploy(r *Repo, v Version, res *ReleaseResult, action, log string) error {
	// A canceled request must not discard a deploy that already succeeded.
	tx, err := e.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if res.Status == "healthy" {
		var active, previous string
		if err := tx.QueryRow(`SELECT active,previous FROM environments WHERE repo_id=? AND name=?`, r.ID, res.Env).
			Scan(&active, &previous); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if action == "ship" {
			art, err := json.Marshal(v.Artifacts)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO versions(repo_id,version,commit_sha,notes,artifacts,created_at,created_by) VALUES(?,?,?,?,?,?,?)`,
				r.ID, res.Version, v.Commit, v.Notes, string(art), v.CreatedAt, v.CreatedBy); err != nil {
				return err
			}
			if active != res.Version {
				previous = active
			}
		} else if active != res.Version {
			// The next one-click rollback goes before the version we returned to.
			previous = ""
			err := tx.QueryRow(`SELECT version FROM releases WHERE repo_id=? AND env=? AND action='ship' AND status='healthy' AND version<>? AND id <
				(SELECT min(id) FROM releases WHERE repo_id=? AND env=? AND version=? AND status='healthy') ORDER BY id DESC LIMIT 1`,
				r.ID, res.Env, res.Version, r.ID, res.Env, res.Version).Scan(&previous)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if _, err := tx.Exec(`UPDATE releases SET status='rolled_back' WHERE repo_id=? AND env=? AND version=? AND action='ship' AND status='healthy'`,
				r.ID, res.Env, active); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`INSERT INTO environments(repo_id,name,active,previous,commit_sha,deployed_at,deployed_by,dirty) VALUES(?,?,?,?,?,?,?,1)
			ON CONFLICT(repo_id,name) DO UPDATE SET active=excluded.active, previous=excluded.previous, commit_sha=excluded.commit_sha, deployed_at=excluded.deployed_at, deployed_by=excluded.deployed_by, watch_until=0, dirty=1`,
			r.ID, res.Env, res.Version, previous, res.Commit, time.Now().UTC().Format(time.RFC3339Nano), e.KeyID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE releases SET status=?, healthcheck_code=?, error=?, log=?, finished_at=? WHERE id=?`,
		res.Status, res.Healthcheck, res.Error, log, time.Now().Unix(), res.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (e *Engine) runDeploy(ctx context.Context, r *Repo, v Version, version, env, action string, d config.Deploy, from string, emit func(string), res *ReleaseResult) error {
	work := filepath.Join(e.Home, "work", res.ID)
	defer os.RemoveAll(work)
	dir := filepath.Join(work, "src")
	os.MkdirAll(work, 0o700)
	// Deploys run from a clean checkout of the release plus its stored artifacts,
	// so a rollback is exact and the working copy is never involved.
	if err := r.materialize(ctx, v.Commit, dir); err != nil {
		return err
	}
	for _, a := range v.Artifacts {
		if !config.SafeRel(a.Name) {
			return fmt.Errorf("bad artifact path %q", a.Name)
		}
		mode := os.FileMode(0o644)
		if a.Exec {
			mode = 0o755
		}
		dst := filepath.Join(dir, filepath.FromSlash(a.Name))
		os.Remove(dst)
		if err := copyTo(e.blob(a.SHA256), dst, mode); err != nil {
			return err
		}
		if h, err := hashFile(dst); err != nil || h != a.SHA256 {
			return fmt.Errorf("artifact %s does not match its attested hash", a.Name)
		}
	}
	emit("$ " + d.Command)
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		var buf []byte
		b := make([]byte, 32<<10)
		for {
			n, err := pr.Read(b)
			buf = append(buf, b[:n]...)
			for {
				i := bytes.IndexByte(buf, '\n')
				if i < 0 {
					break
				}
				emit(strings.ToValidUTF8(runner.StripANSI(strings.TrimRight(string(buf[:i]), "\r")), "�"))
				buf = buf[i+1:]
			}
			if err != nil {
				if len(buf) > 0 {
					emit(strings.ToValidUTF8(runner.StripANSI(string(buf)), "�"))
				}
				return
			}
		}
	}()
	dctx, cancel := context.WithTimeout(ctx, config.Dur(d.Timeout, 15*time.Minute))
	code, err := runner.RunShell(dctx, dir, d.Command, append(os.Environ(),
		"REVLOCK_ACTION="+action, "REVLOCK_VERSION="+version, "REVLOCK_ENV="+env, "REVLOCK_COMMIT="+v.Commit, "REVLOCK_PREVIOUS_VERSION="+from, "REVLOCK_REPO="+r.Path), pw)
	cancel()
	pw.Close()
	<-done
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("deploy command timed out")
	}
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("deploy command exited with code %d", code)
	}
	if d.Healthcheck == "" {
		return nil
	}
	sub := strings.NewReplacer("{version}", version, "{commit}", v.Commit)
	url, want := sub.Replace(d.Healthcheck), sub.Replace(d.HealthcheckContains)
	emit("healthcheck " + url)
	res.Healthcheck, err = healthcheck(ctx, url, want, config.Dur(d.HealthcheckTimeout, 30*time.Second))
	if err == nil {
		emit(fmt.Sprintf("healthy (HTTP %d)", res.Healthcheck))
	}
	return err
}

func healthcheck(ctx context.Context, url, contains string, timeout time.Duration) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	hc := &http.Client{Timeout: 10 * time.Second}
	code, last := 0, "no response"
	for {
		if req, err := http.NewRequestWithContext(ctx, "GET", url, nil); err != nil {
			return 0, err
		} else if resp, err := hc.Do(req); err == nil {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			code = resp.StatusCode
			switch {
			case code < 200 || code > 299:
				last = fmt.Sprintf("HTTP %d", code)
			case contains != "" && !strings.Contains(string(b), contains):
				last = fmt.Sprintf("HTTP %d but the body does not contain %q", code, contains)
			default:
				return code, nil
			}
		} else if ctx.Err() == nil {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			return code, fmt.Errorf("healthcheck failed after %s: %s", timeout, last)
		case <-time.After(time.Second):
		}
	}
}

func (e *Engine) Releases(ctx context.Context, r *Repo) (map[string]any, error) {
	rel, err := e.DB.Rows(ctx, `SELECT id,version,env,action,commit_sha,status,healthcheck_code,notes,error,log,started_at,finished_at FROM releases WHERE repo_id=? ORDER BY id DESC LIMIT 50`, r.ID)
	if err != nil {
		return nil, err
	}
	env, err := e.DB.Rows(ctx, `SELECT name,active,previous,commit_sha,deployed_at,watch_until FROM environments WHERE repo_id=? ORDER BY name`, r.ID)
	if err != nil {
		return nil, err
	}
	ver, err := e.DB.Rows(ctx, `SELECT version,commit_sha,notes,artifacts,created_at FROM versions WHERE repo_id=? ORDER BY created_at DESC LIMIT 50`, r.ID)
	if err != nil {
		return nil, err
	}
	for _, v := range ver {
		if s, ok := v["artifacts"].(string); ok {
			v["artifacts"] = json.RawMessage(s)
		}
	}
	return map[string]any{"releases": rel, "environments": env, "versions": ver}, nil
}
