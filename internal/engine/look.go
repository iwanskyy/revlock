package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"revlock/internal/config"
	"revlock/internal/gitx"
)

// Choice is what the person decided before a project comes in.
type Choice struct {
	Name     string
	Skip     []string // folders and files Revlock leaves alone
	CodeOnly bool     // no issues and pull requests from GitHub
}

// Item is one folder or file of a project, with a plain word for what it holds.
type Item struct {
	Path   string  `json:"path"`
	Dir    bool    `json:"dir"`
	Files  int     `json:"files"`
	Bytes  int64   `json:"bytes"` // -1 when unknown
	What   string  `json:"what"`
	Hidden bool    `json:"hidden,omitempty"`
	Inside []*Item `json:"inside,omitempty"`
	kinds  map[string]int
}

// Out is something that stays out on its own, and why.
type Out struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// Preview shows what adding a project would do. Nothing is written to make one.
type Preview struct {
	Source  string   `json:"source"`
	Kind    string   `json:"kind"` // folder, git, zip, github, link, invite
	Name    string   `json:"name"`
	Path    string   `json:"path"`
	Repo    string   `json:"repo,omitempty"` // its id when it is here already
	GitHub  string   `json:"github,omitempty"`
	About   string   `json:"about,omitempty"`
	First   bool     `json:"first"`   // there is no history yet, Revlock starts it
	Toml    bool     `json:"toml"`    // it has a revlock.toml
	Commits int      `json:"commits"` // -1 when unknown
	Changed int      `json:"changed"` // files changed since the last commit
	Open    int      `json:"open"`    // open issues and pull requests on GitHub, -1 when unknown
	Files   int      `json:"files"`
	Bytes   int64    `json:"bytes"`
	Items   []*Item  `json:"items"`
	Out     []Out    `json:"out"`
	Notes   []string `json:"notes"`
}

// Look opens a source without adding it.
func (e *Engine) Look(ctx context.Context, src string) (*Preview, error) {
	s, err := parseSource(src)
	if err != nil {
		return nil, err
	}
	p := &Preview{Source: s.src, Commits: -1, Open: -1, Items: []*Item{}, Out: []Out{}, Notes: []string{}}
	switch s.kind {
	case "invite":
		p.Kind, p.Name = "invite", s.inv.Name
		p.Notes = append(p.Notes, "A team's project is encrypted. Its files can be shown only after it has been fetched.")
	case "folder":
		err = e.lookFolder(ctx, s.src, p)
	case "zip":
		dir, terr := os.MkdirTemp("", "revlock-look-")
		if terr != nil {
			return nil, terr
		}
		defer os.RemoveAll(dir)
		var root string
		if root, err = unzip(ctx, s.src, dir); err == nil {
			err = lookFresh(ctx, dir, p)
		}
		p.Kind, p.Path, p.Name = "zip", "", or(root, strings.TrimSuffix(filepath.Base(s.src), filepath.Ext(s.src)))
	default:
		err = e.lookRemote(ctx, s, p)
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (e *Engine) lookFolder(ctx context.Context, dir string, p *Preview) error {
	p.Kind, p.Path, p.Name = "folder", dir, filepath.Base(dir)
	top, err := gitx.Toplevel(ctx, dir)
	if err != nil {
		return lookFresh(ctx, dir, p)
	}
	main := gitx.MainWorktree(ctx, top)
	if real, err := filepath.EvalSymlinks(dir); main != dir && (err != nil || real != main) {
		p.Notes = append(p.Notes, "The folder you chose is a part of "+filepath.Base(main)+". Revlock adds the whole project.")
	}
	g := gitx.Git{Dir: main}
	p.Kind, p.Path, p.Name = "git", main, filepath.Base(main)
	var n int
	if e.DB.QueryRowContext(ctx, `SELECT count(*) FROM repos WHERE id=?`, repoID(main)).Scan(&n); n > 0 {
		p.Repo = repoID(main)
	}
	if b, err := os.ReadFile(filepath.Join(main, config.FileName)); err == nil {
		c, err := config.Parse(b)
		if err != nil {
			return err
		}
		p.Toml, p.Name = true, c.Project.Name
	}
	p.GitHub = (&Repo{G: g}).gitHub(ctx)
	ch, err := g.Status(ctx)
	if err != nil {
		return err
	}
	p.Changed = len(ch)
	var l []sized
	if _, herr := g.Commit(ctx, "HEAD"); herr == nil {
		if s, err := g.Out(ctx, "rev-list", "--count", "HEAD"); err == nil {
			fmt.Sscan(s, &p.Commits)
		}
		l, err = committed(ctx, g, true)
	} else {
		p.Commits, p.Changed = 0, 0
		p.Notes = append(p.Notes, "It is a git project without a first commit. Revlock leaves that commit to you.")
		l, err = onDisk(ctx, g, main, "ls-files", "-z", "-co", "--exclude-standard")
	}
	if err != nil {
		return err
	}
	p.fill(l)
	return nil
}

// lookFresh lists what a first commit of a folder without history would hold. The rules are tried in an empty
// repository somewhere else, so the folder itself is not touched.
func lookFresh(ctx context.Context, dir string, p *Preview) error {
	p.First, p.Commits = true, 0
	tmp, err := os.MkdirTemp("", "revlock-git-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	g := gitx.Git{Dir: dir}
	if _, err := g.Out(ctx, "init", "--quiet", "--bare", tmp); err != nil {
		return err
	}
	r, err := rules(ctx, dir, nil)
	if err != nil {
		return err
	}
	os.MkdirAll(filepath.Join(tmp, "info"), 0o755)
	if err := os.WriteFile(filepath.Join(tmp, "info", "exclude"), []byte(r), 0o644); err != nil {
		return err
	}
	at := []string{"--git-dir=" + tmp, "--work-tree=" + dir, "ls-files", "-z", "--others"}
	l, err := onDisk(ctx, g, dir, append(at, "--exclude-standard")...)
	if err != nil {
		return err
	}
	p.fill(l)
	b, err := g.Run(ctx, nil, nil, append(at, "--ignored", "--exclude-standard", "--directory")...)
	for _, f := range strings.Split(string(b), "\x00") {
		if f != "" && path.Base(f) != ".DS_Store" && len(p.Out) < 200 {
			p.Out = append(p.Out, Out{f, whyOut(dir, f)})
		}
	}
	return err
}

func (e *Engine) lookRemote(ctx context.Context, s source, p *Preview) error {
	p.Kind, p.Name = "link", remoteName(s.src)
	if s.gh != "" {
		p.Kind, p.GitHub = "github", s.gh
		if r := e.byGitHub(ctx, s.gh); r != nil {
			p.Repo, p.Path = r.ID, r.Main
			return nil
		}
		ghList(ctx, "/repos/"+s.gh, 1, func(b []byte) (int, error) {
			var o struct {
				About string `json:"description"`
				Open  int    `json:"open_issues_count"`
			}
			if json.Unmarshal(b, &o) == nil {
				p.About, p.Open = o.About, o.Open
			}
			return 1, nil
		})
	}
	tmp, err := os.MkdirTemp("", "revlock-look-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// Only the names of the newest version are fetched, not the files.
	if err := fetchRemote(ctx, s, tmp, "--bare", "--depth", "1", "--filter=blob:none"); err != nil {
		return err
	}
	g := gitx.Git{Dir: tmp}
	if _, err := g.Commit(ctx, "HEAD"); err != nil {
		p.Commits = 0
		p.Notes = append(p.Notes, "This project is empty.")
		return nil
	}
	l, err := committed(ctx, g, false)
	if err != nil {
		return err
	}
	p.fill(l)
	return nil
}

type sized struct {
	path  string
	bytes int64
}

func committed(ctx context.Context, g gitx.Git, sizes bool) ([]sized, error) {
	args := []string{"ls-tree", "-r", "-z"}
	if sizes {
		args = append(args, "-l")
	}
	b, err := g.Run(ctx, nil, nil, append(args, "HEAD")...)
	if err != nil {
		return nil, err
	}
	var out []sized
	for _, x := range strings.Split(string(b), "\x00") {
		meta, name, ok := strings.Cut(x, "\t")
		if !ok {
			continue
		}
		s := sized{name, -1}
		if f := strings.Fields(meta); sizes && len(f) == 4 {
			s.bytes = 0
			fmt.Sscan(f[3], &s.bytes)
		}
		out = append(out, s)
	}
	return out, nil
}

func onDisk(ctx context.Context, g gitx.Git, dir string, args ...string) ([]sized, error) {
	b, err := g.Run(ctx, nil, nil, args...)
	if err != nil {
		return nil, err
	}
	var out []sized
	for _, n := range strings.Split(string(b), "\x00") {
		if n == "" {
			continue
		}
		s := sized{path: n}
		if st, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(n))); err == nil && st.Mode().IsRegular() {
			s.bytes = st.Size()
		}
		out = append(out, s)
	}
	return out, nil
}

func (p *Preview) fill(l []sized) {
	p.Files = len(l)
	for _, f := range l {
		if f.path == config.FileName {
			p.Toml = true
		}
		if f.bytes < 0 || p.Bytes < 0 {
			p.Bytes = -1
		} else {
			p.Bytes += f.bytes
		}
	}
	p.Items = group(l)
}

const maxInside = 300

// group sums files up by their folder, two levels deep: enough to recognise a project and to choose from it.
func group(l []sized) []*Item {
	tops := map[string]*Item{}
	subs := map[string]*Item{}
	put := func(m map[string]*Item, name string, dir bool, f sized) (*Item, bool) {
		it, old := m[name]
		if !old {
			it = &Item{Path: name, Dir: dir, kinds: map[string]int{}}
			m[name] = it
		}
		it.Files++
		if f.bytes < 0 {
			it.Bytes = -1
		} else {
			it.Bytes += f.bytes
		}
		it.kinds[kindOf(f.path)]++
		return it, !old
	}
	for _, f := range l {
		s := strings.SplitN(f.path, "/", 3)
		t, _ := put(tops, s[0], len(s) > 1, f)
		if len(s) > 1 && s[1] != "" {
			if sub, fresh := put(subs, s[0]+"/"+s[1], len(s) > 2, f); fresh {
				t.Inside = append(t.Inside, sub)
			}
		}
	}
	out := []*Item{}
	for _, t := range tops {
		out = append(out, t)
		for _, x := range t.Inside {
			x.name()
		}
		tidy(t.Inside)
		t.Inside = t.Inside[:min(len(t.Inside), maxInside)]
		t.name()
	}
	tidy(out)
	return out
}

func tidy(l []*Item) {
	sort.Slice(l, func(i, j int) bool {
		if l[i].Dir != l[j].Dir {
			return l[i].Dir
		}
		return strings.ToLower(l[i].Path) < strings.ToLower(l[j].Path)
	})
}

var known = map[string]string{
	"test": "Tests", "tests": "Tests", "__tests__": "Tests", "spec": "Tests", "e2e": "Tests", "docs": "Documentation", "doc": "Documentation", ".github": "GitHub settings", ".gitlab": "GitLab settings",
	".claude": "AI tool settings", ".cursor": "AI tool settings", ".codex": "AI tool settings", ".agents": "AI tool settings", ".gemini": "AI tool settings", ".vscode": "Editor settings", ".idea": "Editor settings", "migrations": "Database changes",
	"claude.md": "Instructions for AI tools", "agents.md": "Instructions for AI tools", "gemini.md": "Instructions for AI tools", ".cursorrules": "Instructions for AI tools",
	".gitignore": "What git leaves out", ".gitattributes": "Git settings", "revlock.toml": "Revlock's settings", "dockerfile": "How to build its container",
	"package-lock.json": "Exact package versions", "pnpm-lock.yaml": "Exact package versions", "yarn.lock": "Exact package versions", "bun.lock": "Exact package versions", "bun.lockb": "Exact package versions", "go.sum": "Exact package versions", "cargo.lock": "Exact package versions", "uv.lock": "Exact package versions", "poetry.lock": "Exact package versions",
	"package.json": "Packages and commands", "go.mod": "Packages it uses", "cargo.toml": "Packages it uses", "requirements.txt": "Packages it uses", "pyproject.toml": "Packages and settings", "makefile": "Commands",
}

var byExt = map[string]string{}

func init() {
	for k, l := range map[string]string{
		"JavaScript code": "js jsx mjs cjs", "TypeScript code": "ts tsx mts cts", "Python code": "py", "Go code": "go", "Rust code": "rs", "Swift code": "swift", "Kotlin code": "kt kts", "Java code": "java", "C and C++ code": "c h cc cpp hpp m mm",
		"PHP code": "php", "Ruby code": "rb", "C# code": "cs", "Dart code": "dart", "Components": "vue svelte astro", "Web pages and styles": "html htm css scss sass less", "Database queries": "sql", "Scripts": "sh bash zsh ps1 bat",
		"Texts": "md mdx txt rst pdf doc docx rtf tex", "Pictures": "png jpg jpeg gif svg webp ico avif heic icns psd", "Sound and video": "mp3 wav ogg m4a mp4 mov webm", "Fonts": "woff woff2 ttf otf",
		"Data and settings": "json jsonc yaml yml toml xml csv tsv ini cfg conf plist xlsx", "Archives": "zip gz tar tgz rar 7z",
	} {
		for _, x := range strings.Fields(l) {
			byExt["."+x] = k
		}
	}
}

func kindOf(p string) string {
	return or(byExt[strings.ToLower(path.Ext(p))], "Other files")
}

func (it *Item) name() {
	b := strings.ToLower(path.Base(it.Path))
	if it.What = known[b]; it.What != "" {
		return
	}
	if strings.HasPrefix(b, "readme") {
		it.What = "Introduction to the project"
		return
	}
	if strings.HasPrefix(b, "license") || strings.HasPrefix(b, "licence") {
		it.What = "Licence"
		return
	}
	if strings.Contains(b, ".example") || strings.Contains(b, ".sample") || strings.Contains(b, ".template") {
		it.What = "Example settings, without passwords"
		return
	}
	var l []string
	for k := range it.kinds {
		l = append(l, k)
	}
	sort.Slice(l, func(i, j int) bool {
		if it.kinds[l[i]] != it.kinds[l[j]] {
			return it.kinds[l[i]] > it.kinds[l[j]]
		}
		return l[i] < l[j]
	})
	it.What = l[0]
	if len(l) > 1 && it.kinds[l[1]]*4 >= it.Files {
		it.What += ", " + strings.ToLower(l[1][:1]) + l[1][1:]
	}
}

func whyOut(dir, f string) string {
	b := strings.ToLower(path.Base(f))
	switch path.Ext(b) {
	case ".pem", ".key", ".p12", ".pfx", ".p8", ".keystore", ".jks":
		return "may hold a private key"
	}
	switch {
	case strings.HasPrefix(b, ".env"), b == ".dev.vars", b == "credentials.json", strings.HasPrefix(b, "service-account"):
		return "may hold passwords"
	case strings.HasPrefix(b, "id_rsa"), strings.HasPrefix(b, "id_ed25519"):
		return "may hold a private key"
	}
	switch b {
	case "node_modules", ".venv", "venv", "pods", "vendor":
		return "installed packages, can be fetched again"
	case ".next", ".nuxt", ".turbo", ".gradle", "deriveddata", "target", "__pycache__", "dist", "build", "out", ".wrangler", "coverage":
		return "made by building, can be made again"
	}
	if st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err == nil && st.Mode().IsRegular() && st.Size() > bigFile {
		return "larger than 50 MB"
	}
	return "the project's own .gitignore says so"
}

// cleanPaths accepts only plain paths inside a project.
func cleanPaths(l []string) ([]string, error) {
	out := []string{}
	if len(l) > 5000 {
		return nil, errors.New("too many folders are left out: choose a smaller folder instead")
	}
	for _, p := range l {
		if p == "" || strings.ContainsAny(p, "\n\r\x00") || path.IsAbs(p) || path.Clean(p) != p || p == "." || p == ".." || strings.HasPrefix(p, "../") {
			return nil, fmt.Errorf("%q is not a folder in this project", p)
		}
		if p != config.FileName && !has(out, p) {
			out = append(out, p)
		}
	}
	return out, nil
}

// --- what Revlock shows of a project ---

// Folders lists a project's folders and files, and which of them the person does not want to see on the map.
func (e *Engine) Folders(ctx context.Context, r *Repo) ([]*Item, error) {
	l, err := onDisk(ctx, r.G, r.Path, "ls-files", "-z", "-co", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	hid, err := e.hidden(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	out := group(l)
	for _, t := range out {
		t.Hidden = covers(hid, t.Path)
		for _, x := range t.Inside {
			x.Hidden = covers(hid, x.Path)
		}
	}
	return out, nil
}

// Hide keeps folders off the map and the feature tree. The files, the history and the checks stay as they are.
func (e *Engine) Hide(ctx context.Context, id string, l []string) error {
	l, err := cleanPaths(l)
	if err != nil {
		return err
	}
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM hidden WHERE repo_id=?`, id); err != nil {
		return err
	}
	for _, p := range l {
		if _, err := tx.ExecContext(ctx, `INSERT INTO hidden(repo_id,path) VALUES(?,?)`, id, p); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (e *Engine) hidden(ctx context.Context, id string) ([]string, error) {
	rows, err := e.DB.Rows(ctx, `SELECT path FROM hidden WHERE repo_id=?`, id)
	out := []string{}
	for _, x := range rows {
		out = append(out, x["path"].(string))
	}
	return out, err
}

// shown is the part of the project the person wants to look at.
func (e *Engine) shown(ctx context.Context, r *Repo) (*Brain, error) {
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil, err
	}
	hid, err := e.hidden(ctx, r.ID)
	if err != nil || len(hid) == 0 {
		return b, err
	}
	v := &Brain{Files: map[string]*BrainFile{}, Truncated: b.Truncated, pairs: b.pairs}
	keep := func(l []string) []string {
		out := []string{}
		for _, p := range l {
			if !covers(hid, p) {
				out = append(out, p)
			}
		}
		return out
	}
	for n, f := range b.Files {
		if !covers(hid, n) {
			c := *f
			c.Uses, c.UsedBy = keep(f.Uses), keep(f.UsedBy)
			v.Files[n] = &c
		}
	}
	return v, nil
}

// --- taking a project out ---

// ErrLetGo is returned for a project the person took out of Revlock.
var ErrLetGo = errors.New("this project was taken out of Revlock. To bring it back, use Add project or run `revlock add .`")

// Remove takes a project out of Revlock. Its folder, git history and revlock.toml stay where they are.
func (e *Engine) Remove(ctx context.Context, id string) error {
	r, err := e.ByID(ctx, id)
	if err != nil {
		return err
	}
	rows, err := e.DB.Rows(ctx, `SELECT path FROM lanes WHERE repo_id=?`, r.ID)
	if err != nil {
		return err
	}
	for _, x := range rows {
		if _, err := os.Stat(x["path"].(string)); err == nil {
			return errors.New("someone is still working on this project. Finish or give up that work on the Team screen first")
		}
	}
	var busy int
	if err := e.DB.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM ci_runs WHERE repo_id=? AND status='running')+(SELECT count(*) FROM releases WHERE repo_id=? AND status='deploying')`, r.ID, r.ID).Scan(&busy); err != nil {
		return err
	}
	if busy > 0 {
		return errors.New("a check or a release is running. Try again when it is done")
	}
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{`DELETE FROM objects_fts WHERE repo_id=?`, `DELETE FROM repos WHERE id=?`, `INSERT OR IGNORE INTO let_go(repo_id) VALUES(?)`} {
		if _, err := tx.ExecContext(ctx, q, r.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// welcome lets a folder in again that was taken out before.
func (e *Engine) welcome(ctx context.Context, dir string) error {
	if top, err := gitx.Toplevel(ctx, dir); err == nil {
		dir = gitx.MainWorktree(ctx, top)
	}
	_, err := e.DB.ExecContext(ctx, `DELETE FROM let_go WHERE repo_id=?`, repoID(dir))
	return err
}

// Has tells whether a folder belongs to a project the person brought into Revlock. It fails outside of git.
func (e *Engine) Has(ctx context.Context, dir string) (bool, error) {
	top, err := gitx.Toplevel(ctx, dir)
	if err != nil {
		return false, err
	}
	main := gitx.MainWorktree(ctx, top)
	var n int
	if err := e.DB.QueryRowContext(ctx, `SELECT count(*) FROM repos WHERE id=?`, repoID(main)).Scan(&n); err != nil || n > 0 {
		return n > 0, err
	}
	return fileThere(filepath.Join(main, config.FileName)), nil
}
