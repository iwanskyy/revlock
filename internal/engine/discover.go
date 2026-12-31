package engine

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"revlock/internal/gitx"
)

// Found is a project folder an AI tool or an editor on this machine has worked in.
type Found struct {
	Path   string   `json:"path"`
	Name   string   `json:"name"`
	By     []string `json:"by"`
	Last   int64    `json:"last"`
	Git    bool     `json:"git"`
	GitHub string   `json:"github,omitempty"` // owner/name
	Repo   string   `json:"repo,omitempty"`   // its id when it is already here
	Broken string   `json:"broken,omitempty"`
}

// ProjectsDir is where projects land that did not live on this machine before.
func (e *Engine) ProjectsDir() string {
	if d := os.Getenv("REVLOCK_PROJECTS"); d != "" {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Revlock")
}

// Discover lists project folders the tools on this machine know about. It reads only the folder names out of
// their session files, never what was said in them, and it opens no folder that is not a project.
func (e *Engine) Discover(ctx context.Context) ([]*Found, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	seen := map[string]*Found{}
	add := func(dir, by string, last time.Time) {
		dir = filepath.Clean(dir)
		if f := e.place(ctx, home, dir); f != nil {
			if o := seen[f.Path]; o != nil {
				f = o
			} else {
				seen[f.Path] = f
			}
			if t := last.Unix(); t > f.Last {
				f.Last = t
			}
			for _, b := range f.By {
				if b == by {
					return
				}
			}
			f.By = append(f.By, by)
		}
	}
	folders(home, add)
	rows, err := e.DB.Rows(ctx, `SELECT id,name,local_path FROM repos`)
	if err != nil {
		return nil, err
	}
	for _, x := range rows {
		p := x["local_path"].(string)
		if !Present(p) {
			continue
		}
		f := seen[p]
		if f == nil {
			f = &Found{Path: p, By: []string{}, Git: true}
			seen[p] = f
		}
		f.Repo, f.Name = x["id"].(string), x["name"].(string)
	}
	out := make([]*Found, 0, len(seen))
	for _, f := range seen {
		if f.Git {
			if u, err := (gitx.Git{Dir: f.Path}).Out(ctx, "config", "--get", "remote.origin.url"); err == nil {
				if g := ghURL.FindStringSubmatch(u); g != nil {
					f.GitHub = g[1] + "/" + g[2]
				}
			}
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Last != out[j].Last {
			return out[i].Last > out[j].Last
		}
		return out[i].Path < out[j].Path
	})
	return out, ctx.Err()
}

// place turns a folder a tool ran in into the project it belongs to, or nil when it is none.
func (e *Engine) place(ctx context.Context, home, dir string) *Found {
	if !filepath.IsAbs(dir) || tooWide(home, dir) || inside(e.Home, dir) || inside(os.TempDir(), dir) || inside("/tmp", dir) && !inside("/tmp", home) {
		return nil
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil
	}
	// Look for the repository by hand: starting git for hundreds of folders would take seconds.
	for d := dir; !tooWide(home, d); d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err != nil {
			continue
		}
		if !Present(d) { // a worktree: the project is its main folder
			m := gitx.MainWorktree(ctx, d)
			if m == d || tooWide(home, m) || inside(e.Home, m) {
				return nil
			}
			d = m
		}
		return &Found{Path: d, Name: filepath.Base(d), By: []string{}, Git: true}
	}
	if !looksLikeProject(dir) {
		return nil
	}
	return &Found{Path: dir, Name: filepath.Base(dir), By: []string{}}
}

// tooWide is true for folders that hold everything a person has, which must never become one project.
func tooWide(home, dir string) bool {
	if dir == "/" || dir == "." || dir == home || !strings.HasPrefix(dir, "/") || strings.HasPrefix(home, dir+"/") {
		return true
	}
	rel, err := filepath.Rel(home, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return strings.Count(dir, "/") < 2
	}
	switch rel {
	case "Desktop", "Documents", "Downloads", "Library", "Movies", "Music", "Pictures", "Public", "Applications", "Library/Mobile Documents", "Library/Mobile Documents/com~apple~CloudDocs", "Revlock":
		return true
	}
	return strings.HasPrefix(rel, ".") || strings.HasPrefix(rel, "Library/") && !strings.HasPrefix(rel, "Library/Mobile Documents/")
}

var projectFiles = []string{"package.json", "go.mod", "Cargo.toml", "pyproject.toml", "requirements.txt", "index.html", "Package.swift", "pom.xml", "build.gradle", "build.gradle.kts", "Gemfile", "composer.json", "pubspec.yaml", "CMakeLists.txt", "Makefile", "Dockerfile", "deno.json", "mix.exs", "CLAUDE.md", "AGENTS.md", "README.md", "main.py", "app.py"}

func looksLikeProject(dir string) bool {
	for _, n := range projectFiles {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return true
		}
	}
	m, _ := filepath.Glob(filepath.Join(globSafe(dir), "*.xcodeproj"))
	return len(m) > 0
}

var globRe = regexp.MustCompile(`[*?\[\\]`)

func globSafe(s string) string {
	return globRe.ReplaceAllStringFunc(s, func(c string) string { return `\` + c })
}

func folders(home string, add func(dir, by string, last time.Time)) {
	g := func(p ...string) []string {
		m, _ := filepath.Glob(filepath.Join(append([]string{globSafe(home)}, p...)...))
		return m
	}
	type file struct {
		p string
		t time.Time
	}
	newest := func(l []string, n int) []file {
		fs := []file{}
		for _, p := range l {
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
				fs = append(fs, file{p, st.ModTime()})
			}
		}
		sort.Slice(fs, func(i, j int) bool { return fs[i].t.After(fs[j].t) })
		return fs[:min(n, len(fs))]
	}
	// Claude Code keeps one folder per project, with a file per session.
	for _, d := range g(".claude", "projects", "*") {
		l, _ := filepath.Glob(filepath.Join(globSafe(d), "*.jsonl"))
		for _, f := range newest(l, 1) {
			if c := cwdIn(f.p); c != "" {
				add(c, "Claude Code", f.t)
			}
		}
	}
	// Codex files sessions by day; its IDE extension and desktop app share them.
	var l []string
	filepath.WalkDir(filepath.Join(home, ".codex", "sessions"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(p, ".jsonl") {
			l = append(l, p)
		}
		return nil
	})
	for _, f := range newest(append(l, g(".codex", "archived_sessions", "*.jsonl")...), 400) {
		if c := cwdIn(f.p); c != "" {
			add(c, "Codex", f.t)
		}
	}
	var cx struct {
		Projects map[string]any `toml:"projects"`
	}
	if b, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); err == nil && toml.Unmarshal(b, &cx) == nil {
		for p := range cx.Projects {
			add(p, "Codex", time.Time{})
		}
	}
	// Grok Build names the session folder after the working directory.
	for _, d := range g(".grok", "sessions", "*") {
		if p, err := url.PathUnescape(filepath.Base(d)); err == nil && filepath.IsAbs(p) {
			if st, err := os.Stat(d); err == nil {
				add(p, "Grok Build", st.ModTime())
			}
		}
	}
	var gm struct {
		Projects map[string]any `json:"projects"`
	}
	if b, err := os.ReadFile(filepath.Join(home, ".gemini", "projects.json")); err == nil && json.Unmarshal(b, &gm) == nil {
		for p := range gm.Projects {
			add(p, "Gemini CLI", time.Time{})
		}
	}
	for _, f := range newest(g(".local", "share", "opencode", "storage", "project", "*.json"), 200) {
		var o struct{ Worktree string }
		if b, err := os.ReadFile(f.p); err == nil && json.Unmarshal(b, &o) == nil && o.Worktree != "" {
			add(o.Worktree, "OpenCode", f.t)
		}
	}
	if p := filepath.Join(home, ".local", "share", "opencode", "opencode.db"); fileThere(p) {
		if db, err := sql.Open("sqlite", "file:"+url.PathEscape(p)+"?mode=ro&_pragma=busy_timeout(500)"); err == nil {
			if rows, err := db.Query(`SELECT worktree FROM project LIMIT 500`); err == nil {
				for rows.Next() {
					var w string
					if rows.Scan(&w) == nil {
						add(w, "OpenCode", time.Time{})
					}
				}
				rows.Close()
			}
			db.Close()
		}
	}
	// Editors built on VS Code remember every folder that was open.
	for _, ed := range [][2]string{{"Cursor", "Cursor"}, {"Code", "VS Code"}, {"Windsurf", "Windsurf"}, {"Antigravity", "Antigravity"}} {
		for _, f := range newest(g(append(appData(), ed[0], "User", "workspaceStorage", "*", "workspace.json")...), 200) {
			var o struct{ Folder string }
			if b, err := os.ReadFile(f.p); err != nil || json.Unmarshal(b, &o) != nil {
				continue
			}
			if u, err := url.Parse(o.Folder); err == nil && u.Scheme == "file" {
				last := f.t
				if st, err := os.Stat(filepath.Join(filepath.Dir(f.p), "state.vscdb")); err == nil {
					last = st.ModTime()
				}
				add(u.Path, ed[1], last)
			}
		}
	}
}

func fileThere(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }

func appData() []string {
	if runtime.GOOS == "darwin" {
		return []string{"Library", "Application Support"}
	}
	return []string{".config"}
}

var cwdRe = regexp.MustCompile(`"cwd"\s*:\s*("(?:[^"\\]|\\.)*")`)

// cwdIn finds the working directory near the start of a session file without parsing the conversation.
func cwdIn(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, _ := io.ReadAll(bufio.NewReader(io.LimitReader(f, 256<<10)))
	m := cwdRe.FindSubmatch(b)
	var s string
	if m == nil || json.Unmarshal(m[1], &s) != nil {
		return ""
	}
	return s
}
