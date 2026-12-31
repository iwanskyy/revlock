package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var ghURL = regexp.MustCompile(`github\.com[:/]([\w.-]+)/([\w.-]+?)(\.git)?/?$`)

var githubAPI = "https://api.github.com"

// MirrorPush sends a branch to the existing GitHub remote and posts the local CI result as a commit status.
func (e *Engine) MirrorPush(ctx context.Context, r *Repo, branch string) (string, error) {
	if err := r.NeedCfg(); err != nil {
		return "", err
	}
	m, ok := r.Cfg.Mirror["github"]
	if !ok || !m.Enabled {
		return "", errors.New("the GitHub mirror is off: add [mirror.github] enabled = true to revlock.toml")
	}
	rem := m.Remote
	if rem == "" {
		rem = "origin"
	}
	if branch == "" {
		branch = r.G.Branch(ctx)
	}
	sha, err := r.G.Commit(ctx, "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	p, _, aerr := e.Attestation(ctx, r, sha)
	if aerr != nil && m.RequireAttestation && branch == r.Cfg.Project.DefaultBranch {
		return "", fmt.Errorf("%s was not mirrored: %w", branch, aerr)
	}
	u, err := r.G.Out(ctx, "remote", "get-url", rem)
	if err != nil {
		return "", fmt.Errorf("git remote %q does not exist", rem)
	}
	if err := e.scanPush(ctx, r, "refs/heads/"+branch, "--not", "--remotes="+rem); err != nil {
		return "", err
	}
	if _, err := r.G.Out(ctx, "push", rem, "refs/heads/"+branch+":refs/heads/"+branch); err != nil {
		return "", err
	}
	msg := "pushed " + branch + " to " + rem
	if !m.PostCommitStatus {
		return msg, nil
	}
	g := ghURL.FindStringSubmatch(u)
	if g == nil {
		return msg + " (no commit status: not a GitHub remote)", nil
	}
	state, desc := "success", ""
	if aerr == nil {
		var ms int64
		for _, s := range p.Steps {
			ms += s.DurationMS
		}
		desc = fmt.Sprintf("%d checks passed locally in %.1fs, signed %s", len(p.Steps), float64(ms)/1000, e.KeyID)
	} else if e.checkState(ctx, r, sha) == "FAIL" {
		state, desc = "failure", "Local checks failed"
	} else {
		return msg + " (no commit status: no check has run)", nil
	}
	return msg + ", status " + state, postStatus(ctx, g[1], g[2], sha, state, desc)
}

func ghToken(ctx context.Context) string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if t := os.Getenv(k); t != "" {
			return t
		}
	}
	if gh := Tool("gh"); gh != "" {
		if b, err := exec.CommandContext(ctx, gh, "auth", "token", "--hostname", "github.com").Output(); err == nil {
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

// Tool finds a program. Started from a desktop app, this process may not have the PATH a terminal has.
func Tool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, d := range []string{"/opt/homebrew/bin", "/usr/local/bin", filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local")} {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func postStatus(ctx context.Context, owner, repo, sha, state, desc string) error {
	tok := ghToken(ctx)
	if tok == "" {
		return errors.New("set GITHUB_TOKEN or run `gh auth login` to post commit statuses")
	}
	b, _ := json.Marshal(map[string]string{"state": state, "context": "revlock/local-ci", "description": clip(desc, 140)})
	req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("%s/repos/%s/%s/statuses/%s", githubAPI, owner, repo, sha), bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 201 {
		return fmt.Errorf("GitHub refused the commit status: %s", resp.Status)
	}
	return nil
}
