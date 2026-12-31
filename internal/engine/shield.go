package engine

import (
	"context"
	"embed"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

//go:embed shield
var shields embed.FS

// Shield is a file for the user's own program. It watches what each request does in there.
type Shield struct {
	Kind  string   `json:"kind"` // node, python, ruby
	File  string   `json:"file"`
	Have  bool     `json:"have"`
	Old   bool     `json:"old,omitempty"` // it is there, but not the newest
	Start string   `json:"start"`
	Seen  []Attack `json:"seen,omitempty"`
}

type Attack struct {
	Title string `json:"title"`
	Where string `json:"where"`
	Times int64  `json:"times"`
	Last  int64  `json:"last"`
	Done  bool   `json:"done"` // stopped, not only seen
}

type ShieldState struct {
	List []Shield `json:"list"`
	Seen []Attack `json:"seen"`
	DSN  bool     `json:"dsn"` // reports have somewhere to go
}

func shieldKinds(r *Repo) []Shield {
	out := []Shield{}
	has := func(l ...string) bool {
		for _, n := range l {
			if m, _ := filepath.Glob(filepath.Join(r.Path, n)); len(m) > 0 {
				return true
			}
		}
		return false
	}
	add := func(kind, file, start string) {
		x := Shield{Kind: kind, File: file, Start: start}
		want, _ := shields.ReadFile("shield/" + file)
		if b, err := os.ReadFile(filepath.Join(r.Path, file)); err == nil {
			x.Have, x.Old = true, string(b) != string(want)
		}
		out = append(out, x)
	}
	if has("package.json") {
		add("node", "revlock-shield.cjs", "node -r ./revlock-shield.cjs server.js")
	}
	if has("requirements*.txt", "pyproject.toml", "Pipfile", "manage.py", "*.py") {
		add("python", "revlock_shield.py", "import revlock_shield\napp = revlock_shield.protect(app)")
	}
	if has("Gemfile", "config.ru", "*.rb") {
		add("ruby", "revlock_shield.rb", "require_relative 'revlock_shield'\nconfig.middleware.use RevlockShield")
	}
	return out
}

func (e *Engine) ShieldState(ctx context.Context, r *Repo) (*ShieldState, error) {
	x := &ShieldState{List: shieldKinds(r), Seen: []Attack{}}
	if r.Cfg == nil || r.Cfg.Ingest.Endpoint == "" {
		return x, nil
	}
	x.DSN = e.Creds(r.Cfg.Ingest.Endpoint).DSN != ""
	rep, err := e.Crashes(ctx, r)
	if err != nil {
		return x, nil // without a connection the rest is still worth showing
	}
	for _, g := range rep.Groups {
		if t, ok := strings.CutPrefix(g.Title, "Shield: "); ok {
			x.Seen = append(x.Seen, Attack{t, g.Culprit, int64(g.Occurrences), g.LastSeen, strings.HasPrefix(t, "Attack stopped")})
		}
	}
	return x, nil
}

// PutShield writes the file into the project. How the program starts stays with the user.
func (e *Engine) PutShield(ctx context.Context, r *Repo, kind string) (*Shield, error) {
	for _, x := range shieldKinds(r) {
		if x.Kind != kind {
			continue
		}
		b, err := shields.ReadFile("shield/" + x.File)
		if err != nil {
			return nil, err
		}
		p := filepath.Join(r.Path, x.File)
		if s, err := os.Lstat(p); err == nil && !s.Mode().IsRegular() {
			return nil, errors.New(x.File + " is there already, and it is not a plain file")
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			return nil, err
		}
		x.Have, x.Old = true, false
		return &x, nil
	}
	return nil, errors.New("the shield is there for programs in Node, Python and Ruby")
}
