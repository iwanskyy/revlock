// Package config parses and validates revlock.toml, the only file Revlock adds to a repository.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const FileName = "revlock.toml"

type Config struct {
	Project struct {
		Name          string `toml:"name"`
		Key           string `toml:"key"`
		DefaultBranch string `toml:"default_branch"`
		Remote        string `toml:"remote"`
		CycleWeeks    int    `toml:"cycle_weeks"` // how long a stretch of planned work is, 1 to 4
	} `toml:"project"`
	Runner struct {
		Engine    string            `toml:"engine"`
		Image     string            `toml:"image"`
		Cache     []string          `toml:"cache"`
		Timeout   string            `toml:"timeout"`
		Network   string            `toml:"network"` // "" for package registries and Allow only, "none", "open", or a Docker network
		Allow     []string          `toml:"allow"`   // more hosts the checks may reach
		Memory    string            `toml:"memory"`
		Isolation string            `toml:"isolation"` // "gvisor" or "kata": a kernel of its own for code from strangers
		Env       map[string]string `toml:"env"`
	} `toml:"runner"`
	Check   []Check `toml:"check"`
	Release struct {
		RequireAttestation *bool `toml:"require_attestation"`
	} `toml:"release"`
	Deploy map[string]Deploy `toml:"deploy"`
	MCP    struct {
		RequireApproval []string `toml:"require_approval"`
		IgnoreDiffPaths []string `toml:"ignore_diff_paths"`
	} `toml:"mcp"`
	Work struct {
		Setup string   `toml:"setup"`
		Copy  []string `toml:"copy"`
	} `toml:"work"`
	Preview struct { // how to start the site for pictures of a change
		Command string   `toml:"command"`
		Port    int      `toml:"port"`
		Pages   []string `toml:"pages"` // to look at before and after a change, next to those a second AI names
	} `toml:"preview"`
	Ingest struct {
		Endpoint string `toml:"endpoint"`
	} `toml:"ingest"`
	Guard  map[string]Guard  `toml:"guard"`
	Mirror map[string]Mirror `toml:"mirror"`

	SHA256 string `toml:"-"`
}

type Check struct {
	Name      string   `toml:"name"`
	Run       string   `toml:"run"`
	Artifacts []string `toml:"artifacts"`
}

type Deploy struct {
	Command             string `toml:"command"`
	Timeout             string `toml:"timeout"`
	Healthcheck         string `toml:"healthcheck"`
	HealthcheckContains string `toml:"healthcheck_contains"`
	HealthcheckTimeout  string `toml:"healthcheck_timeout"`
	AutoRollback        *bool  `toml:"auto_rollback"`
}

type Guard struct {
	WatchWindow         string `toml:"watch_window"`
	MaxNewCrashes       int    `toml:"max_new_crashes"`
	RollingWindow       string `toml:"rolling_window"`
	OnBreach            string `toml:"on_breach"`
	EdgeRollbackWebhook string `toml:"edge_rollback_webhook"`
}

type Mirror struct {
	Enabled            bool   `toml:"enabled"`
	Remote             string `toml:"remote"`
	PushOnSync         bool   `toml:"push_on_sync"`
	PostCommitStatus   bool   `toml:"post_commit_status"`
	RequireAttestation bool   `toml:"require_attestation"`
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var keyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,7}$`)
var hostRe = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+$`)
var memRe = regexp.MustCompile(`^[1-9][0-9]*[mg]$`)
var nonKey = regexp.MustCompile(`[^A-Z0-9]`)

func Parse(data []byte) (*Config, error) {
	var c Config
	md, err := toml.Decode(string(data), &c)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", FileName, err)
	}
	if un := md.Undecoded(); len(un) > 0 {
		return nil, fmt.Errorf("%s: unknown key %q", FileName, un[0].String())
	}
	sum := sha256.Sum256(data)
	c.SHA256 = hex.EncodeToString(sum[:])
	if !nameRe.MatchString(c.Project.Name) {
		return nil, fmt.Errorf("%s: [project] name must be 1-64 letters, digits, '.', '_' or '-'", FileName)
	}
	if c.Project.DefaultBranch == "" {
		c.Project.DefaultBranch = "main"
	}
	if c.Project.Key == "" {
		k := nonKey.ReplaceAllString(strings.ToUpper(c.Project.Name), "")
		k = strings.TrimLeft(k, "0123456789")
		if len(k) > 3 {
			k = k[:3]
		}
		if k == "" {
			k = "REV"
		}
		c.Project.Key = k
	}
	if !keyRe.MatchString(c.Project.Key) {
		return nil, fmt.Errorf("%s: [project] key must be 1-8 capital letters or digits", FileName)
	}
	switch c.Runner.Engine {
	case "":
		c.Runner.Engine = "container"
	case "container", "docker", "podman", "host":
	default:
		return nil, fmt.Errorf("%s: [runner] engine must be container, docker, podman or host", FileName)
	}
	for _, h := range c.Runner.Allow {
		if !hostRe.MatchString(h) {
			return nil, fmt.Errorf("%s: [runner] allow takes host names such as github.com or *.example.com, not %q", FileName, h)
		}
	}
	if c.Runner.Network != "" && !nameRe.MatchString(c.Runner.Network) {
		return nil, fmt.Errorf("%s: [runner] network must be packages, none, open or the name of a Docker network", FileName)
	}
	if i := c.Runner.Isolation; i != "" && i != "gvisor" && i != "kata" {
		return nil, errors.New(`[runner] isolation can be "gvisor" or "kata"`)
	}
	if c.Runner.Memory != "" && !memRe.MatchString(c.Runner.Memory) {
		return nil, fmt.Errorf("%s: [runner] memory looks like 4g or 800m", FileName)
	}
	if len(c.Check) > 0 && c.Runner.Engine != "host" && c.Runner.Image == "" {
		return nil, fmt.Errorf("%s: [runner] image is required (or set engine = \"host\")", FileName)
	}
	for _, p := range c.Preview.Pages {
		if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, " \n\t") {
			return nil, fmt.Errorf("%s: [preview] pages are paths that start with /", FileName)
		}
	}
	if (c.Preview.Command == "") != (c.Preview.Port == 0) || c.Preview.Port < 0 || c.Preview.Port > 65535 {
		return nil, fmt.Errorf("%s: [preview] needs both command and port", FileName)
	}
	seen := map[string]bool{}
	for i, s := range c.Check {
		if s.Name == "" || strings.TrimSpace(s.Run) == "" {
			return nil, fmt.Errorf("%s: [[check]] #%d needs both name and run", FileName, i+1)
		}
		if seen[s.Name] {
			return nil, fmt.Errorf("%s: duplicate check name %q", FileName, s.Name)
		}
		seen[s.Name] = true
		for _, a := range s.Artifacts {
			if !SafeRel(a) {
				return nil, fmt.Errorf("%s: artifact path %q must stay inside the repository", FileName, a)
			}
		}
	}
	for _, p := range c.Work.Copy {
		if !SafeRel(p) {
			return nil, fmt.Errorf("%s: [work] copy path %q must stay inside the repository", FileName, p)
		}
	}
	for _, p := range c.Runner.Cache {
		if !strings.HasPrefix(p, "/") && !SafeRel(p) {
			return nil, fmt.Errorf("%s: cache path %q is not valid", FileName, p)
		}
		if strings.Contains(p, ":") {
			return nil, fmt.Errorf("%s: cache path %q must not contain ':'", FileName, p)
		}
	}
	durs := map[string]string{"[runner] timeout": c.Runner.Timeout}
	for n, d := range c.Deploy {
		if !nameRe.MatchString(n) {
			return nil, fmt.Errorf("%s: invalid environment name %q", FileName, n)
		}
		if strings.TrimSpace(d.Command) == "" {
			return nil, fmt.Errorf("%s: [deploy.%s] needs a command", FileName, n)
		}
		if d.Healthcheck != "" {
			u, err := url.Parse(d.Healthcheck)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, fmt.Errorf("%s: [deploy.%s] healthcheck must be an http(s) URL", FileName, n)
			}
		}
		durs["[deploy."+n+"] timeout"] = d.Timeout
		durs["[deploy."+n+"] healthcheck_timeout"] = d.HealthcheckTimeout
	}
	for n, g := range c.Guard {
		if _, ok := c.Deploy[n]; !ok {
			return nil, fmt.Errorf("%s: [guard.%s] has no matching [deploy.%s]", FileName, n, n)
		}
		if g.OnBreach != "" && g.OnBreach != "auto_rollback" && g.OnBreach != "triage_only" {
			return nil, fmt.Errorf("%s: [guard.%s] on_breach must be auto_rollback or triage_only", FileName, n)
		}
		if g.EdgeRollbackWebhook != "" && !strings.HasPrefix(g.EdgeRollbackWebhook, "https://") {
			return nil, fmt.Errorf("%s: [guard.%s] edge_rollback_webhook must be https", FileName, n)
		}
		durs["[guard."+n+"] watch_window"] = g.WatchWindow
		durs["[guard."+n+"] rolling_window"] = g.RollingWindow
	}
	for k, v := range durs {
		if v == "" {
			continue
		}
		if d, err := time.ParseDuration(v); err != nil || d <= 0 {
			return nil, fmt.Errorf("%s: %s is not a valid duration: %q", FileName, k, v)
		}
	}
	return &c, nil
}

var ErrMissing = errors.New("no revlock.toml here, run `revlock init` first")

func SafeRel(p string) bool {
	c := path.Clean(p)
	return p != "" && c != "." && c != ".." && !strings.HasPrefix(c, "../") && !strings.HasPrefix(c, "/")
}

func Dur(s string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return d
	}
	return def
}

// Guarded says whether checks reach only package registries and the hosts in allow.
func (c *Config) Guarded() bool {
	return c.Runner.Engine != "host" && (c.Runner.Network == "" || c.Runner.Network == "packages")
}

func (c *Config) RequireAttestation() bool {
	return c.Release.RequireAttestation == nil || *c.Release.RequireAttestation
}

func (d Deploy) Rollback() bool { return d.AutoRollback == nil || *d.AutoRollback }

// alwaysGated can be extended by [mcp] require_approval but never shortened:
// an agent can edit revlock.toml, so the file must not be able to disarm the gate.
var alwaysGated = []string{"repo_sync", "release_ship", "release_rollback"}

func (c *Config) NeedsApproval(tool string) bool {
	for _, t := range append(append([]string{}, alwaysGated...), c.MCP.RequireApproval...) {
		if t == tool {
			return true
		}
	}
	return false
}

func (c *Config) IgnorePaths() []string {
	if c.MCP.IgnoreDiffPaths != nil {
		return c.MCP.IgnoreDiffPaths
	}
	return []string{"*.lock", "package-lock.json", "pnpm-lock.yaml", "go.sum", "dist/*"}
}
