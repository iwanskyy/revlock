package engine

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"revlock/internal/config"
	"revlock/internal/gitx"
)

// Imported sums up what arrived with a project.
type Imported struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Path    string   `json:"path"`
	Known   bool     `json:"known"`   // it was here already
	Checks  bool     `json:"checks"`  // the first check is on its way
	Wrote   bool     `json:"wrote"`   // revlock.toml is new
	Commits int      `json:"commits"` // how much history came along
	Issues  int      `json:"issues"`
	PRs     int      `json:"prs"`
	LeftOut []string `json:"left_out"` // files kept out of the first commit
	Notes   []string `json:"notes"`
}

type Step func(text string)

var (
	ghShort  = regexp.MustCompile(`^[A-Za-z0-9][\w-]*/[\w.-]+$`)
	remoteRe = regexp.MustCompile(`^(https://|ssh://|git@[\w.-]+:)`)
)

// source is what a person typed, understood.
type source struct {
	kind string // invite, folder, zip, remote
	src  string
	gh   string // owner/name when it lives on GitHub
	inv  *Invite
}

func parseSource(src string) (s source, err error) {
	src = strings.TrimSpace(src)
	home, _ := os.UserHomeDir()
	if src == "~" || strings.HasPrefix(src, "~/") {
		src = filepath.Join(home, src[1:])
	}
	if u, err := url.Parse(src); err == nil && u.Scheme == "file" {
		src = u.Path
	}
	switch {
	case src == "":
		return s, errors.New("say what to add: a folder, a ZIP file, a link or an invite")
	case strings.HasPrefix(src, invitePrefix):
		inv, err := ParseInvite(src)
		if err != nil {
			return s, err
		}
		return source{kind: "invite", src: src, inv: inv}, nil
	case filepath.IsAbs(src):
		src = filepath.Clean(src)
		st, err := os.Stat(src)
		if err != nil {
			return s, fmt.Errorf("there is nothing at %s", src)
		}
		if !st.IsDir() {
			if strings.EqualFold(filepath.Ext(src), ".zip") {
				return source{kind: "zip", src: src}, nil
			}
			return s, errors.New("only folders and ZIP files can be added")
		}
		if tooWide(home, src) {
			return s, errors.New("this folder holds much more than one project: pick the project's own folder")
		}
		return source{kind: "folder", src: src}, nil
	}
	if ghShort.MatchString(src) {
		src = "https://github.com/" + src
	}
	if strings.HasPrefix(src, "github.com/") {
		src = "https://" + src
	}
	if !remoteRe.MatchString(src) {
		return s, errors.New("this is not a folder, a ZIP file, a link to a git project or an invite")
	}
	if u, err := url.Parse(src); err == nil && u.Scheme == "https" && u.Host == "github.com" {
		// A link copied from a page inside the project, such as /tree/main, still means the project.
		if p := strings.Split(strings.Trim(u.Path, "/"), "/"); len(p) >= 2 {
			src = "https://github.com/" + p[0] + "/" + strings.TrimSuffix(p[1], ".git")
		}
	}
	s = source{kind: "remote", src: src}
	if g := ghURL.FindStringSubmatch(src); g != nil {
		s.gh = g[1] + "/" + g[2]
	}
	return s, nil
}

func remoteName(src string) string {
	return strings.TrimSuffix(path.Base(strings.ReplaceAll(src, ":", "/")), ".git")
}

// fetchRemote clones into an empty folder that exists.
func fetchRemote(ctx context.Context, s source, dir string, flags ...string) error {
	env := []string{"GIT_ALLOW_PROTOCOL=https:ssh"}
	if s.gh != "" {
		env = append(env, ghEnv(ctx)...)
	}
	args := append(append([]string{"clone", "--quiet"}, flags...), "--", s.src, dir)
	_, err := (gitx.Git{Dir: filepath.Dir(dir)}).Run(ctx, nil, env, args...)
	if err == nil || s.gh == "" {
		return err
	}
	if t := err.Error(); strings.Contains(t, "could not read Username") || strings.Contains(t, "not found") {
		if ghToken(ctx) == "" {
			return fmt.Errorf("GitHub shows no public project %s. Check the name. If it is private, sign in with `gh auth login` first", s.gh)
		}
		return fmt.Errorf("GitHub shows you no project %s. Check the name and whether your login may see it", s.gh)
	}
	return err
}

// Import takes in a folder, a ZIP file, a git address, a GitHub project or an invite, and sets it up.
// Nothing is moved or deleted: a folder stays where it is, everything else lands in the projects folder.
func (e *Engine) Import(ctx context.Context, src string, c Choice, step Step) (*Imported, error) {
	if step == nil {
		step = func(string) {}
	}
	var err error
	if c.Skip, err = cleanPaths(c.Skip); err != nil {
		return nil, err
	}
	s, err := parseSource(src)
	if err != nil {
		return nil, err
	}
	switch s.kind {
	case "invite":
		dir, err := e.newDir(or(c.Name, s.inv.Name))
		if err != nil {
			return nil, err
		}
		step("Fetching and decrypting the team's project")
		if err := e.Clone(ctx, s.inv, dir); err != nil {
			os.Remove(dir) // only when nothing arrived
			return nil, err
		}
		return e.setUp(ctx, dir, false, c.Skip, step)
	case "zip":
		return e.ImportZip(ctx, s.src, c, step)
	case "folder":
		return e.setUp(ctx, s.src, false, c.Skip, step)
	}
	if s.gh != "" {
		if r := e.byGitHub(ctx, s.gh); r != nil {
			im, err := e.setUp(ctx, r.Path, false, c.Skip, step)
			if err != nil || c.CodeOnly {
				return im, err
			}
			return im, e.Update(ctx, im, step)
		}
	}
	dir, err := e.newDir(or(c.Name, remoteName(s.src)))
	if err != nil {
		return nil, err
	}
	step("Copying the code with its whole history")
	if err := fetchRemote(ctx, s, dir); err != nil {
		os.Remove(dir)
		return nil, err
	}
	im, err := e.setUp(ctx, dir, false, c.Skip, step)
	if err != nil || s.gh == "" || c.CodeOnly {
		return im, err
	}
	if _, err := e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO moves(repo_id,github) VALUES(?,?)`, im.ID, s.gh); err != nil {
		return nil, err
	}
	return im, e.Update(ctx, im, step)
}

func or(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// byGitHub finds a project on this machine that came from there.
func (e *Engine) byGitHub(ctx context.Context, name string) *Repo {
	rows, _ := e.DB.Rows(ctx, `SELECT id,local_path FROM repos`)
	for _, x := range rows {
		if !Present(x["local_path"].(string)) {
			continue
		}
		r, err := e.ByID(ctx, x["id"].(string))
		if err == nil && strings.EqualFold(r.gitHub(ctx), name) {
			return r
		}
	}
	return nil
}

func (r *Repo) gitHub(ctx context.Context) string {
	if u, err := r.G.Out(ctx, "config", "--get", "remote.origin.url"); err == nil {
		if g := ghURL.FindStringSubmatch(u); g != nil {
			return g[1] + "/" + g[2]
		}
	}
	return ""
}

// newDir makes an empty folder for a new project.
func (e *Engine) newDir(name string) (string, error) {
	name = strings.Trim(badName.ReplaceAllString(name, "-"), "-._")
	if len(name) > 60 {
		name = strings.Trim(name[:60], "-._")
	}
	if name == "" {
		name = "project"
	}
	base := e.ProjectsDir()
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	for i := 1; i < 1000; i++ {
		d := filepath.Join(base, name)
		if i > 1 {
			d = fmt.Sprintf("%s-%d", d, i)
		}
		err := os.Mkdir(d, 0o755)
		if err == nil {
			return d, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("too many projects with this name")
}

// private are files that must not slip into a first commit nobody looked at. Files git already tracks are not affected.
const private = `
# Added by Revlock: secrets, dependencies and build output stay out of commits.
.env
.env.*
!.env.example
!.env.sample
!.env.template
.dev.vars
*.pem
*.key
*.p12
*.pfx
*.p8
*.keystore
*.jks
id_rsa*
id_ed25519*
credentials.json
service-account*.json
node_modules/
.venv/
venv/
__pycache__/
.next/
.nuxt/
.turbo/
.gradle/
Pods/
DerivedData/
.DS_Store
Thumbs.db
`

const bigFile = 50 << 20

// setUp turns a folder into a Revlock project: git, a first commit if there is none, and revlock.toml.
// What was not chosen stays out of a first commit. In a project with a history it only stays off the map.
func (e *Engine) setUp(ctx context.Context, dir string, fresh bool, skip []string, step Step) (*Imported, error) {
	im := &Imported{LeftOut: []string{}, Notes: []string{}}
	g := gitx.Git{Dir: dir}
	top, err := gitx.Toplevel(ctx, dir)
	if err == nil {
		dir = gitx.MainWorktree(ctx, top)
		g.Dir = dir
	} else {
		step("Starting its history")
		if _, err := g.Out(ctx, "init", "--quiet", "--initial-branch=main"); err != nil {
			return nil, err
		}
		fresh = true
	}
	if err := e.welcome(ctx, dir); err != nil {
		return nil, err
	}
	_, herr := g.Commit(ctx, "HEAD")
	if herr != nil && fresh {
		if err := keepOut(ctx, g, skip); err != nil {
			return nil, err
		}
	}
	r, err := e.Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	im.Known = r.Cfg != nil
	if r.Cfg == nil {
		step("Working out how to test it")
		s := Template(r, false, false)
		if _, err := config.Parse([]byte(s)); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(s), 0o644); err != nil {
			return nil, err
		}
		im.Wrote = true
	}
	switch {
	case herr != nil && fresh:
		step("Saving the first version")
		if im.LeftOut, err = leftOut(ctx, g); err != nil {
			return nil, err
		}
		if _, err := g.Out(ctx, "add", "--all"); err != nil {
			return nil, err
		}
		for _, p := range skip { // a .gitignore can bring back what the rules above keep out
			if _, err := g.Out(ctx, "rm", "--cached", "-r", "--quiet", "--ignore-unmatch", "--", ":(literal)"+p); err != nil {
				return nil, err
			}
		}
		if _, err := g.Run(ctx, nil, g.Identity(ctx), "commit", "--quiet", "--no-verify", "--no-gpg-sign", "-m", "First version"); err != nil {
			return nil, err
		}
	case herr != nil:
		im.Notes = append(im.Notes, "It has no commits yet. Make the first one and Revlock can check it.")
	case im.Wrote:
		// Only this one file is committed. Whatever the person was in the middle of stays as it is.
		if note := commitConfig(ctx, g); note != "" {
			im.Notes = append(im.Notes, note)
		}
	}
	if r, err = e.Open(ctx, dir); err != nil {
		return nil, err
	}
	im.ID, im.Name, im.Path = r.ID, r.Name, r.Path
	if len(skip) > 0 && (herr == nil || !fresh) {
		if err := e.Hide(ctx, r.ID, skip); err != nil {
			return nil, err
		}
	}
	if n, err := g.Out(ctx, "rev-list", "--count", "HEAD"); err == nil {
		fmt.Sscan(n, &im.Commits)
	}
	e.publish("project.added", map[string]string{"repo_id": r.ID, "name": r.Name})
	return im, nil
}

func commitConfig(ctx context.Context, g gitx.Git) string {
	manual := "revlock.toml is new. Commit it when you are ready."
	if g.Branch(ctx) == "" {
		return manual
	}
	for _, f := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		if p, err := g.Out(ctx, "rev-parse", "--path-format=absolute", "--git-path", f); err != nil {
			return manual
		} else if _, err := os.Stat(p); err == nil {
			return manual
		}
	}
	if _, err := g.Out(ctx, "add", "--force", "--", config.FileName); err != nil {
		return manual
	}
	if _, err := g.Run(ctx, nil, g.Identity(ctx), "commit", "--quiet", "--no-verify", "--no-gpg-sign", "-m", "Add revlock.toml", "--only", "--", config.FileName); err != nil {
		g.Out(ctx, "reset", "--quiet", "--", config.FileName)
		return manual
	}
	return ""
}

// rules lists what stays out of a first commit of this folder.
func rules(ctx context.Context, dir string, skip []string) (string, error) {
	add := private
	if _, err := os.Stat(filepath.Join(dir, "Cargo.toml")); err == nil {
		add += "target/\n"
	}
	big := []string{}
	n := 0
	err := filepath.WalkDir(dir, func(f string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", ".venv", "venv", "target", ".next", "Pods":
				return filepath.SkipDir
			}
			return nil
		}
		if n++; n > 200_000 {
			return errors.New("this folder has more than 200,000 files: pick the project's own folder")
		}
		if i, err := d.Info(); err == nil && i.Mode().IsRegular() && i.Size() > bigFile {
			if rel, err := filepath.Rel(dir, f); err == nil {
				big = append(big, "/"+globSafe(filepath.ToSlash(rel)))
			}
		}
		return ctx.Err()
	})
	if err != nil {
		return "", err
	}
	if len(big) > 0 {
		add += "# Larger than 50 MB\n" + strings.Join(big, "\n") + "\n"
	}
	if len(skip) > 0 {
		add += "# Not chosen when the project was added\n"
		for _, p := range skip {
			p = globSafe(p)
			if t := strings.TrimRight(p, " "); t != p {
				p = t + strings.Repeat(`\ `, len(p)-len(t))
			}
			add += "/" + p + "\n"
		}
	}
	return add, nil
}

// keepOut writes the rules to .git/info/exclude, so the project's own .gitignore is left alone.
func keepOut(ctx context.Context, g gitx.Git, skip []string) error {
	p, err := g.Out(ctx, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	os.MkdirAll(filepath.Dir(p), 0o755)
	add, err := rules(ctx, g.Dir, skip)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(add)
	return err
}

func leftOut(ctx context.Context, g gitx.Git) ([]string, error) {
	b, err := g.Run(ctx, nil, nil, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	out := []string{}
	for _, f := range strings.Split(string(b), "\x00") {
		if f != "" && path.Base(f) != ".DS_Store" && len(out) < 50 {
			out = append(out, f)
		}
	}
	return out, err
}

const (
	zipFiles = 200_000
	zipBytes = 2 << 30
)

// ImportZip unpacks an archive, for example one downloaded from a chat, into a new project.
func (e *Engine) ImportZip(ctx context.Context, file string, c Choice, step Step) (*Imported, error) {
	step("Unpacking")
	tmp, err := e.newDir(".unpacking")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp) // made above, holds nothing but what was unpacked
	root, err := unzip(ctx, file, tmp)
	if err != nil {
		return nil, err
	}
	dir, err := e.newDir(or(c.Name, or(root, strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)))))
	if err != nil {
		return nil, err
	}
	os.Remove(dir) // empty, it only held the name
	if err := os.Rename(tmp, dir); err != nil {
		return nil, err
	}
	im, err := e.setUp(ctx, dir, true, c.Skip, step)
	if err != nil {
		os.RemoveAll(dir)
	}
	return im, err
}

// unzip unpacks an archive into an empty folder and returns the name of the single folder it held, if it did.
func unzip(ctx context.Context, file, dir string) (string, error) {
	z, err := zip.OpenReader(file)
	if err != nil {
		return "", errors.New("this ZIP file is damaged or not a ZIP file")
	}
	defer z.Close()
	// Most archives hold a single folder with everything inside. Its name is better than the file's.
	root := ""
	files := 0
	for _, f := range z.File {
		n := zipName(f.Name)
		if n == "" {
			continue
		}
		top, rest, _ := strings.Cut(n, "/")
		if rest == "" && !f.FileInfo().IsDir() || files > 0 && top != root {
			root = ""
			break
		}
		root = top
		files++
	}
	jail, err := os.OpenRoot(dir) // no name in the archive can lead outside
	if err != nil {
		return "", err
	}
	defer jail.Close()
	var total int64
	n := 0
	for _, f := range z.File {
		p := zipName(f.Name)
		if root != "" {
			p = strings.TrimPrefix(strings.TrimPrefix(p, root), "/")
		}
		if p == "" || f.FileInfo().IsDir() || !f.Mode().IsRegular() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if n++; n > zipFiles {
			return "", errors.New("this ZIP file holds too many files")
		}
		if d := path.Dir(p); d != "." {
			if err := jail.MkdirAll(d, 0o755); err != nil {
				return "", err
			}
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		in, err := f.Open()
		if err != nil {
			return "", err
		}
		out, err := jail.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			in.Close()
			return "", err
		}
		c, err := io.Copy(out, io.LimitReader(in, zipBytes-total+1))
		in.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return "", err
		}
		if total += c; total > zipBytes {
			return "", errors.New("this ZIP file is larger than 2 GB when unpacked")
		}
	}
	if n == 0 {
		return "", errors.New("this ZIP file is empty")
	}
	return root, nil
}

// zipName cleans a name, or returns "" for what must stay out. A .git folder could carry settings that run
// programs, so history comes only with a real clone.
func zipName(s string) string {
	s = strings.ReplaceAll(s, `\`, "/")
	p := path.Clean("/" + s)[1:]
	for _, x := range strings.Split(p, "/") {
		if strings.EqualFold(x, ".git") || x == "__MACOSX" || x == ".DS_Store" {
			return ""
		}
	}
	return p
}

// Update brings in what is new on GitHub since the last time: issues, changes, comments, and commits when that is safe.
func (e *Engine) Update(ctx context.Context, im *Imported, step Step) error {
	r, err := e.ByID(ctx, im.ID)
	if err != nil {
		return err
	}
	gh := r.gitHub(ctx)
	if gh == "" {
		return errors.New("this project has no GitHub address")
	}
	if _, err := e.DB.ExecContext(ctx, `INSERT OR IGNORE INTO moves(repo_id,github) VALUES(?,?)`, r.ID, gh); err != nil {
		return err
	}
	unlock, err := e.lock(ctx, r, "import")
	if err != nil {
		return err
	}
	defer unlock()
	start := time.Now().UTC()
	step("Fetching new commits")
	if _, err := r.G.Run(ctx, nil, ghEnv(ctx), "fetch", "--quiet", "--tags", "origin"); err != nil {
		return err
	}
	if n := e.catchUp(ctx, r); n != "" {
		im.Notes = append(im.Notes, n)
	}
	var since string
	e.DB.QueryRowContext(ctx, `SELECT seen_at FROM moves WHERE repo_id=?`, r.ID).Scan(&since)
	if err := e.gitHubItems(ctx, r, gh, since, im, step); err != nil {
		return fmt.Errorf("the code is here, but the issues are not: %w", err)
	}
	_, err = e.DB.ExecContext(ctx, `UPDATE moves SET seen_at=? WHERE repo_id=?`, start.Add(-time.Minute).Format(time.RFC3339), r.ID)
	return err
}

// catchUp moves the main branch forward when nothing here would be lost or overwritten.
func (e *Engine) catchUp(ctx context.Context, r *Repo) string {
	b := r.defaultBranch()
	there, err := r.G.Commit(ctx, "refs/remotes/origin/"+b)
	if err != nil {
		return ""
	}
	here, err := r.G.Commit(ctx, "refs/heads/"+b)
	if err != nil || r.G.IsAncestor(ctx, there, here) {
		return ""
	}
	if !r.G.IsAncestor(ctx, here, there) {
		// The only commit of ours may be the one that added revlock.toml. Merging it is always clean.
		tree, files, err := mergeTree(ctx, r.G, here, there)
		if err != nil || len(files) > 0 {
			return "GitHub has commits that clash with yours on " + b + ". Merge origin/" + b + " yourself."
		}
		c, err := r.G.Run(ctx, nil, r.G.Identity(ctx), "commit-tree", tree, "-p", here, "-p", there, "-m", "Merge "+b+" from GitHub")
		if err != nil {
			return "The new commits from GitHub could not be merged: " + err.Error()
		}
		there = strings.TrimSpace(string(c))
	}
	if err := r.moveBranch(ctx, b, there, here); err != nil {
		return "New commits are waiting in origin/" + b + ": " + err.Error()
	}
	e.publish("repo.synced", map[string]string{"repo_id": r.ID})
	return ""
}
