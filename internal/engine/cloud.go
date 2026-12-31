package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"revlock/internal/config"
	"revlock/internal/remote"
)

type CrashGroup struct {
	Fingerprint  string `json:"fingerprint"`
	Title        string `json:"title"`
	Culprit      string `json:"culprit"`
	Environment  string `json:"environment"`
	Status       string `json:"status"`
	FirstRelease string `json:"first_release"`
	LastRelease  string `json:"last_release"`
	Occurrences  int64  `json:"occurrences"`
	FirstSeen    int64  `json:"first_seen_at"`
	LastSeen     int64  `json:"last_seen_at"`
}

type RollbackEvent struct {
	ID             string `json:"id"`
	Environment    string `json:"environment"`
	BadRelease     string `json:"bad_release"`
	RollbackTo     string `json:"rollback_to"`
	Reason         string `json:"reason"`
	TopFingerprint string `json:"top_fingerprint"`
	Status         string `json:"status"`
	CreatedAt      int64  `json:"created_at"`
}

type CrashReport struct {
	Groups    []CrashGroup    `json:"groups"`
	Last15Min int64           `json:"errors_last_15_min"`
	Rollbacks []RollbackEvent `json:"rollbacks"`
	Guards    []struct {
		Environment string `json:"environment"`
		Release     string `json:"release"`
		WatchUntil  int64  `json:"watch_until"`
		Max         int    `json:"max_new_crashes"`
		Count       int    `json:"count"`
	} `json:"guards"`
}

var apiClient = &http.Client{Timeout: 20 * time.Second}

// API calls the project's cloud endpoint. The address comes from [ingest] endpoint.
func (e *Engine) API(ctx context.Context, r *Repo, method, path string, in, out any) error {
	if err := r.NeedCfg(); err != nil {
		return err
	}
	ep := r.Cfg.Ingest.Endpoint
	if ep == "" {
		return errors.New("crash reporting is not set up: run `revlock cloud` with a server of your own")
	}
	base, err := remote.Base(ep)
	if err != nil {
		return err
	}
	return apiCall(ctx, method, base+path, e.Creds(ep).Token, in, out)
}

func apiCall(ctx context.Context, method, u, token string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode/100 != 2 {
		var x struct{ Error string }
		if json.Unmarshal(b, &x) == nil && x.Error != "" {
			return errors.New(x.Error)
		}
		return fmt.Errorf("%s returned %s", req.URL.Host, resp.Status)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// CloudCreate provisions a project and stores its secrets on this machine only.
func (e *Engine) CloudCreate(ctx context.Context, r *Repo, host string) (string, error) {
	if err := r.NeedCfg(); err != nil {
		return "", err
	}
	if r.Cfg.Ingest.Endpoint != "" {
		return "", errors.New("this repository is already connected to " + r.Cfg.Ingest.Endpoint)
	}
	var x struct {
		ID            string `json:"project_id"`
		Token         string `json:"token"`
		DSN           string `json:"dsn"`
		WebhookSecret string `json:"webhook_secret"`
	}
	// Only a generic label leaves the machine; the real name stays inside encrypted objects.
	if err := apiCall(ctx, "POST", remote.HTTPOrigin(host)+"/api/v1/projects", "", map[string]string{}, &x); err != nil {
		return "", err
	}
	rem := "revlock://" + host + "/" + x.ID
	c := remote.Creds{Token: x.Token, DSN: x.DSN, WebhookSecret: x.WebhookSecret}
	c.TeamKey, c.KeyID = remote.NewTeamKey()
	if err := e.SaveCreds(rem, c); err != nil {
		return "", err
	}
	p := filepath.Join(r.Path, config.FileName)
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	s := string(b)
	if r.Cfg.Project.Remote == "" {
		s = setRemote(s, rem)
	}
	s = strings.TrimRight(s, "\n") + "\n\n[ingest]\nendpoint = \"" + rem + "\"\n"
	if _, err := config.Parse([]byte(s)); err != nil {
		return "", err
	}
	return rem, os.WriteFile(p, []byte(s), 0o644)
}

var projectHdr = regexp.MustCompile(`(?m)^\[project\][ \t]*$`)
var remoteLine = regexp.MustCompile(`(?m)^remote[ \t]*=.*$`)

func setRemote(s, rem string) string {
	if remoteLine.MatchString(s) {
		return remoteLine.ReplaceAllString(s, `remote = "`+rem+`"`)
	}
	return projectHdr.ReplaceAllString(s, "[project]\nremote = \""+rem+"\"")
}

func (e *Engine) GuardRegister(ctx context.Context, r *Repo, env, active, previous string, until int64, g config.Guard) error {
	max := g.MaxNewCrashes
	if max <= 0 {
		max = 10
	}
	on := g.OnBreach
	if on == "" {
		on = "auto_rollback"
	}
	return e.API(ctx, r, "POST", "/guard", map[string]any{
		"environment": env, "active_release": active, "previous_release": previous, "watch_until": until,
		"max_new_crashes": max, "rolling_window_sec": int(config.Dur(g.RollingWindow, 3*time.Minute).Seconds()),
		"on_breach": on, "webhook": g.EdgeRollbackWebhook}, nil)
}

func (e *Engine) CloudResolve(ctx context.Context, r *Repo, fp string) error {
	return e.API(ctx, r, "POST", "/crashes/"+url.PathEscape(fp)+"/resolve", nil, nil)
}

func (e *Engine) Crashes(ctx context.Context, r *Repo) (*CrashReport, error) {
	var x CrashReport
	return &x, e.API(ctx, r, "GET", "/crashes", nil, &x)
}

// matchRelease maps an SDK release string ("app@1.4.2", "1.4.2", a commit SHA) to a known version.
func matchRelease(vs map[string]Version, s string) string {
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if _, ok := vs[s]; ok {
		return s
	}
	if _, ok := vs["v"+s]; ok {
		return "v" + s
	}
	if len(s) >= 7 {
		for v, x := range vs {
			if strings.HasPrefix(x.Commit, s) {
				return v
			}
		}
	}
	return ""
}

// IssueFromCrash files (or reopens) the issue for a crash group. The shared uid keeps teammates'
// machines from filing the same crash twice.
func (e *Engine) IssueFromCrash(ctx context.Context, r *Repo, g CrashGroup, regressed bool) (*Object, error) {
	unlock, err := e.lock(ctx, r, "crash")
	if err != nil {
		return nil, err
	}
	defer unlock()
	uid := "crash:" + g.Fingerprint
	l, err := e.List(ctx, r, Issues, "", map[string]string{"uid": uid})
	if err != nil {
		return nil, err
	}
	n := fmt.Sprint(g.Occurrences)
	if len(l) > 0 {
		o := l[0]
		if regressed && o.Fields["state"] == "done" {
			return e.IssueUpdate(ctx, r, "revlock", o.ID, map[string]string{"state": "triage", "priority": "urgent", "regressed": "true", "introduced_in_release": g.LastRelease, "occurrences": n}, "Seen again in "+g.LastRelease+" after it was fixed.")
		}
		return o, nil
	}
	vs, _ := e.versions(ctx, r)
	set := map[string]string{"title": clip(strings.ReplaceAll(g.Title, "\n", " "), 200), "state": "triage", "priority": "high", "source": "crash",
		"crash_fingerprint": g.Fingerprint, "introduced_in_release": g.FirstRelease, "culprit": clip(g.Culprit, 300), "environment": g.Environment, "occurrences": n}
	if v := matchRelease(vs, g.FirstRelease); v != "" {
		set["introduced_in_release"], set["introduced_in_commit"] = v, vs[v].Commit
		if p := e.versionBefore(r, g.Environment, v); p != "" {
			set["previous_healthy_release"] = p
		}
	}
	o, err := e.Create(ctx, r, Issues, "revlock", uid, set)
	if err == nil {
		e.publish("crash.detected", map[string]any{"repo_id": r.ID, "id": o.ID, "title": o.Fields["title"], "release": g.FirstRelease})
	}
	return o, err
}

func (e *Engine) versionBefore(r *Repo, env, v string) string {
	var p string
	e.DB.QueryRow(`SELECT version FROM releases WHERE repo_id=? AND env=? AND action='ship' AND status IN ('healthy') AND version<>? AND id <
		(SELECT min(id) FROM releases WHERE repo_id=? AND env=? AND version=?) ORDER BY id DESC LIMIT 1`, r.ID, env, v, r.ID, env, v).Scan(&p)
	if p == "" {
		e.DB.QueryRow(`SELECT version FROM versions WHERE repo_id=? AND created_at < (SELECT created_at FROM versions WHERE repo_id=? AND version=?) ORDER BY created_at DESC LIMIT 1`, r.ID, r.ID, v).Scan(&p)
	}
	return p
}

// GuardRollback reacts to a rollback request from the edge. It returns false when this machine
// did not ship the release, so another machine or the webhook can take it.
func (e *Engine) GuardRollback(ctx context.Context, r *Repo, ev RollbackEvent) (bool, error) {
	vs, err := e.versions(ctx, r)
	if err != nil {
		return false, err
	}
	bad := matchRelease(vs, ev.BadRelease)
	var n int
	e.DB.QueryRow(`SELECT count(*) FROM releases WHERE repo_id=? AND env=? AND version=? AND action='ship' AND status='healthy'`, r.ID, ev.Environment, bad).Scan(&n)
	if bad == "" || n == 0 || e.Environment(ctx, r, ev.Environment).Active != bad {
		return false, nil
	}
	var ack struct {
		Accepted bool `json:"accepted"`
	}
	if err := e.API(ctx, r, "POST", "/rollback/"+url.PathEscape(ev.ID), map[string]string{"status": "dispatched"}, &ack); err != nil {
		return false, err
	}
	if !ack.Accepted {
		return false, nil
	}
	res, err := e.Rollback(ctx, r, ev.Environment, ev.RollbackTo, "Crash guard: "+ev.Reason)
	st := "completed"
	if err == nil && res.Status != "healthy" {
		err = errors.New(res.Error)
	}
	if err != nil {
		st = "failed"
	}
	e.API(context.WithoutCancel(ctx), r, "POST", "/rollback/"+url.PathEscape(ev.ID), map[string]string{"status": st}, nil)
	e.noteRollback(ctx, r, ev, st, err)
	return true, err
}

func (e *Engine) noteRollback(ctx context.Context, r *Repo, ev RollbackEvent, st string, err error) {
	rep, cerr := e.Crashes(ctx, r)
	if cerr != nil {
		return
	}
	for _, g := range rep.Groups {
		if g.Fingerprint != ev.TopFingerprint {
			continue
		}
		o, ierr := e.IssueFromCrash(ctx, r, g, false)
		if ierr != nil {
			return
		}
		msg := fmt.Sprintf("Crash guard rolled %s back from %s to %s (%s).", ev.Environment, ev.BadRelease, ev.RollbackTo, ev.Reason)
		if err != nil {
			msg = fmt.Sprintf("Crash guard tried to roll %s back from %s to %s but it failed: %v", ev.Environment, ev.BadRelease, ev.RollbackTo, err)
		}
		e.IssueUpdate(ctx, r, "revlock", o.ID, map[string]string{"priority": "urgent", "occurrences": fmt.Sprint(g.Occurrences)}, msg)
	}
}

// NoteMissedRollback reports, once, a guard that tripped while nobody could act on it.
func (e *Engine) NoteMissedRollback(ctx context.Context, r *Repo, ev RollbackEvent) error {
	vs, err := e.versions(ctx, r)
	if err != nil {
		return err
	}
	cur := e.Environment(ctx, r, ev.Environment)
	at, _ := time.Parse(time.RFC3339Nano, cur.DeployedAt)
	if bad := matchRelease(vs, ev.BadRelease); bad == "" || cur.Active != bad || at.Unix() > ev.CreatedAt {
		return nil
	}
	l, err := e.List(ctx, r, Issues, "", map[string]string{"uid": "crash:" + ev.TopFingerprint})
	if err != nil || len(l) == 0 || l[0].Fields["guard_missed"] == ev.ID {
		return err
	}
	o, err := e.IssueUpdate(ctx, r, "revlock", l[0].ID, map[string]string{"priority": "urgent", "guard_missed": ev.ID},
		fmt.Sprintf("The crash guard tripped (%s) but could not roll %s back: no computer was online and no working webhook is set. %s is still live. Run `revlock rollback %s`.", ev.Reason, ev.Environment, ev.BadRelease, ev.Environment))
	if err == nil {
		e.publish("crash.detected", map[string]any{"repo_id": r.ID, "id": o.ID, "title": o.Fields["title"], "release": ev.BadRelease})
	}
	return err
}

// ApplyEdgeRollback records a rollback the edge webhook performed while this machine was offline.
func (e *Engine) ApplyEdgeRollback(ctx context.Context, r *Repo, ev RollbackEvent) error {
	vs, err := e.versions(ctx, r)
	if err != nil {
		return err
	}
	bad, to := matchRelease(vs, ev.BadRelease), matchRelease(vs, ev.RollbackTo)
	cur := e.Environment(ctx, r, ev.Environment)
	at, _ := time.Parse(time.RFC3339Nano, cur.DeployedAt)
	if bad == "" || to == "" || cur.Active != bad || at.Unix() > ev.CreatedAt {
		return nil
	}
	if err := e.setEnv(r, ev.Environment, to, "", vs[to].Commit); err != nil {
		return err
	}
	e.DB.Exec(`UPDATE releases SET status='rolled_back' WHERE repo_id=? AND env=? AND version=? AND action='ship' AND status='healthy'`, r.ID, ev.Environment, bad)
	e.noteRollback(ctx, r, ev, "completed", nil)
	return nil
}
