package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"revlock/internal/config"
	"revlock/internal/gitx"
)

// Chats in a browser reach this machine through the cloud, so they get far less than an agent in a terminal: only
// projects a person switched on, only files git tracks, and every change to an existing project waits for a person.

type ChatCall struct {
	Tool   string `json:"tool"`
	Args   string `json:"args"`
	Client string `json:"client"`
	Grant  string `json:"grant"`
}

type chatFile struct {
	Path     string  `json:"path"`
	Content  *string `json:"content"`
	Encoding string  `json:"encoding"`
	Find     string  `json:"find"`
	Replace  string  `json:"replace"`
	Delete   bool    `json:"delete"`
}

type chatArgs struct {
	Project string     `json:"project"`
	Name    string     `json:"name"`
	Message string     `json:"message"`
	Files   []chatFile `json:"files"`
	Done    bool       `json:"done"`
	Folder  string     `json:"folder"`
	Paths   []string   `json:"paths"`
	Title   string     `json:"title"`
	Body    string     `json:"body"`
}

const chatText = 600 << 10 // what one answer may hold

var chatMu sync.Mutex // sent files are put in place one call at a time

// Chat carries out one call. later runs after the answer is on its way.
func (e *Engine) Chat(ctx context.Context, c ChatCall) (out string, later func(context.Context), err error) {
	var a chatArgs
	if err := json.Unmarshal([]byte(c.Args), &a); err != nil {
		return "", nil, errors.New("invalid arguments")
	}
	c.Client = clip(or(strings.ReplaceAll(c.Client, "\n", " "), "chat"), 60)
	switch c.Tool {
	case "project_list":
		out, err = e.chatList(ctx, c)
	case "project_files":
		out, err = e.chatFiles(ctx, c, a)
	case "project_read":
		out, err = e.chatRead(ctx, c, a)
	case "issue_create":
		r, err := e.chatRepo(ctx, a.Project)
		if err != nil {
			return "", nil, err
		}
		o, err := e.IssueCreate(ctx, r, c.Client, a.Title, a.Body, "", "chat")
		if err != nil {
			return "", nil, err
		}
		return "Created " + o.ID, nil, nil
	case "project_send":
		chatMu.Lock()
		defer chatMu.Unlock()
		return e.chatSend(ctx, c, a)
	default:
		err = errors.New("unknown tool")
	}
	return out, nil, err
}

// ChatProjects lists the projects chats may use.
func (e *Engine) ChatProjects(ctx context.Context) ([]*Repo, error) {
	rows, err := e.DB.Rows(ctx, `SELECT c.repo_id,r.local_path FROM chat_projects c JOIN repos r ON r.id=c.repo_id ORDER BY r.name`)
	if err != nil {
		return nil, err
	}
	out := []*Repo{}
	for _, x := range rows {
		if !Present(x["local_path"].(string)) {
			continue
		}
		if r, err := e.ByID(ctx, x["repo_id"].(string)); err == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

func (e *Engine) SetChat(ctx context.Context, r *Repo, on bool) error {
	q := `DELETE FROM chat_projects WHERE repo_id=?`
	if on {
		q = `INSERT OR IGNORE INTO chat_projects(repo_id) VALUES(?)`
	}
	_, err := e.DB.ExecContext(ctx, q, r.ID)
	return err
}

func (e *Engine) chatRepo(ctx context.Context, name string) (*Repo, error) {
	l, err := e.ChatProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range l {
		if r.ID == name || strings.EqualFold(r.Name, name) {
			return r, nil
		}
	}
	return nil, fmt.Errorf("there is no project %q that chats may use. The person can allow it in Revlock: Add project, Chats in the browser", name)
}

func (e *Engine) chatList(ctx context.Context, c ChatCall) (string, error) {
	l, err := e.ChatProjects(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, r := range l {
		fmt.Fprintf(&b, "%s", r.Name)
		if _, tip, err := r.target(ctx); err == nil {
			fmt.Fprintf(&b, "  %s", map[string]string{"PASS": "check passed", "FAIL": "check failed", "NONE": "not checked yet"}[e.checkState(ctx, r, tip)])
		}
		b.WriteString("\n")
		lanes, _ := e.Lanes(ctx, r)
		for _, x := range lanes {
			if x.Active() || x.fields["session"] == chatSession(c, r) {
				fmt.Fprintf(&b, "  - %s: %s, %s\n", x.Title, x.Who(), x.State)
				if x.fields["session"] == chatSession(c, r) && x.Message != "" {
					fmt.Fprintf(&b, "    %s\n", clip(x.Message, 2000))
				}
			}
		}
	}
	var n int
	e.DB.QueryRowContext(ctx, `SELECT count(*) FROM repos`).Scan(&n)
	if len(l) == 0 {
		b.WriteString("No project is open to chats yet. Make one with project_send, or ask the person to allow one in Revlock: Add project, Chats in the browser.\n")
	} else if n > len(l) {
		b.WriteString("Other projects are not open to chats. The person can allow them in Revlock.\n")
	}
	return b.String(), nil
}

func chatSession(c ChatCall, r *Repo) string { return "chat:" + c.Grant + ":" + r.ID }

// chatHead is what the chat should see: its own unfinished work if it has some, the main branch otherwise.
func (e *Engine) chatHead(ctx context.Context, c ChatCall, r *Repo) (string, error) {
	if l := e.chatLane(ctx, c, r); l != nil {
		return r.G.Commit(ctx, "refs/heads/"+l.Branch)
	}
	_, tip, err := r.target(ctx)
	return tip, err
}

func (e *Engine) chatLane(ctx context.Context, c ChatCall, r *Repo) *Lane {
	l, _ := e.Lanes(ctx, r)
	for _, x := range l {
		if x.Active() && x.Local && x.fields["session"] == chatSession(c, r) {
			return x
		}
	}
	return nil
}

func (e *Engine) chatFiles(ctx context.Context, c ChatCall, a chatArgs) (string, error) {
	r, err := e.chatRepo(ctx, a.Project)
	if err != nil {
		return "", err
	}
	head, err := e.chatHead(ctx, c, r)
	if err != nil {
		return "", errors.New("the project has no commits yet")
	}
	args := []string{"ls-tree", "-r", "-l", "-z", "--full-tree", head}
	if f := strings.Trim(path.Clean("/"+a.Folder), "/"); f != "" {
		args = append(args, "--", ":(literal)"+f)
	}
	out, err := r.G.Run(ctx, nil, []string{"GIT_LITERAL_PATHSPECS=0"}, args...)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	n := 0
	for _, l := range strings.Split(string(out), "\x00") {
		meta, name, ok := strings.Cut(l, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 || f[1] != "blob" {
			continue
		}
		if n++; n > 3000 {
			b.WriteString("More files exist: ask for one folder at a time.\n")
			break
		}
		fmt.Fprintf(&b, "%s  %s B\n", name, f[3])
	}
	if n == 0 {
		return "No files there.", nil
	}
	return b.String(), nil
}

func (e *Engine) chatRead(ctx context.Context, c ChatCall, a chatArgs) (string, error) {
	r, err := e.chatRepo(ctx, a.Project)
	if err != nil {
		return "", err
	}
	head, err := e.chatHead(ctx, c, r)
	if err != nil {
		return "", errors.New("the project has no commits yet")
	}
	var b strings.Builder
	for _, p := range a.Paths[:min(20, len(a.Paths))] {
		p = path.Clean("/" + p)[1:]
		fmt.Fprintf(&b, "=== %s\n", p)
		s, err := r.G.Run(ctx, nil, nil, "cat-file", "blob", head+":"+p)
		switch {
		case err != nil:
			b.WriteString("(there is no such file)\n")
		case bytes.IndexByte(s, 0) >= 0 || !utf8.Valid(s):
			fmt.Fprintf(&b, "(binary, %d bytes)\n", len(s))
		case b.Len()+len(s) > chatText:
			b.WriteString("(too long for this answer: read it in a separate call)\n")
			if len(s) > chatText {
				b.WriteString(strings.ToValidUTF8(string(s[:chatText/2]), "") + "\n(cut)\n")
			}
		default:
			b.Write(s)
			b.WriteString("\n")
		}
	}
	return b.String(), nil
}

// chatPath accepts a path only if it is an ordinary file of the project.
func chatPath(p string) (string, error) {
	c := path.Clean("/" + strings.ReplaceAll(p, `\`, "/"))[1:]
	if c == "" || len(c) > 500 || strings.HasSuffix(p, "/") || !utf8.ValidString(c) {
		return "", fmt.Errorf("%q is not a file path", p)
	}
	for _, x := range strings.Split(c, "/") {
		ascii := strings.Map(func(r rune) rune {
			if r < 0x20 || r > 0x7e {
				return -1
			}
			return r
		}, x)
		if t := strings.TrimRight(ascii, ". "); strings.EqualFold(t, ".git") || strings.EqualFold(t, "git~1") || strings.ContainsAny(x, "\x00\n\r") {
			return "", fmt.Errorf("%q cannot be changed from a chat", p)
		}
	}
	if strings.EqualFold(c, config.FileName) {
		return "", errors.New("revlock.toml decides which commands run on the person's computer, so a chat cannot change it")
	}
	return c, nil
}

func chatWrite(dir string, files []chatFile) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	type out struct {
		path string
		data []byte
		gone bool
	}
	// Work everything out first, so a mistake in the last file does not leave half of them written.
	l := []out{}
	for _, f := range files {
		p, err := chatPath(f.Path)
		if err != nil {
			return err
		}
		for d := p; d != "."; d = path.Dir(d) { // never write through a link
			if st, err := root.Lstat(d); err == nil && st.Mode()&fs.ModeSymlink != 0 {
				return fmt.Errorf("%s is a link and cannot be changed from a chat", d)
			}
		}
		x := out{path: p, gone: f.Delete}
		switch {
		case f.Delete:
		case f.Find != "":
			b, err := root.ReadFile(p)
			for i := len(l) - 1; i >= 0; i-- { // an earlier edit in the same call counts
				if l[i].path == p {
					b, err = l[i].data, nil
					break
				}
			}
			if err != nil {
				return fmt.Errorf("%s does not exist yet: send its content", p)
			}
			if n := strings.Count(string(b), f.Find); n != 1 {
				return fmt.Errorf("the text to find occurs %d times in %s, it has to occur once. Read the file again", n, p)
			}
			x.data = []byte(strings.Replace(string(b), f.Find, f.Replace, 1))
		case f.Content == nil:
			return fmt.Errorf("%s has no content", p)
		case f.Encoding == "base64":
			if x.data, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(*f.Content), "")); err != nil {
				return fmt.Errorf("%s is not valid base64", p)
			}
		default:
			x.data = []byte(*f.Content)
		}
		l = append(l, x)
	}
	for _, x := range l {
		if x.gone {
			if err := root.Remove(x.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		if d := path.Dir(x.path); d != "." {
			if err := root.MkdirAll(d, 0o755); err != nil {
				return err
			}
		}
		mode := fs.FileMode(0o644)
		if st, err := root.Stat(x.path); err == nil {
			mode = st.Mode().Perm()
		}
		if err := root.WriteFile(x.path, x.data, mode); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) chatSend(ctx context.Context, c ChatCall, a chatArgs) (string, func(context.Context), error) {
	if len(a.Files) == 0 && !a.Done {
		return "", nil, errors.New("send at least one file")
	}
	msg := clip(strings.ReplaceAll(a.Message, "\n", " "), 200)
	if a.Project == "" {
		name := strings.Trim(badName.ReplaceAllString(a.Name, "-"), "-._")
		if name == "" {
			return "", nil, errors.New("say a name for the new project, or the project these files belong to")
		}
		return e.chatNew(ctx, c, a, name, msg)
	}
	r, err := e.chatRepo(ctx, a.Project)
	if err != nil {
		return "", nil, err
	}
	if e.draft(ctx, r) == c.Grant {
		return e.chatDraft(ctx, c, r, a, msg)
	}
	l := e.chatLane(ctx, c, r)
	if l == nil {
		if l, _, err = e.WorkStart(ctx, r, WorkOpts{Agent: c.Client, Session: chatSession(c, r), Title: or(msg, "Changes from "+c.Client)}); err != nil {
			return "", nil, err
		}
		if _, err := e.setLane(ctx, r, l, map[string]string{"via": "chat"}); err != nil {
			return "", nil, err
		}
	}
	if err := chatWrite(l.Path, a.Files); err != nil {
		return "", nil, err
	}
	if _, err := chatCommit(ctx, gitx.Git{Dir: l.Path}, or(msg, "Changes from "+c.Client)); err != nil {
		return "", nil, err
	}
	e.touchLane(ctx, r, l, chatSession(c, r))
	e.laneChanged(r, l.ID)
	if !a.Done {
		return fmt.Sprintf("Saved %s next to %s. Send the rest, and set done on the last call.", count(len(a.Files), "file"), r.Name), nil, nil
	}
	if r.Cfg == nil || r.Cfg.Runner.Engine == "host" {
		// Without a container the tests would run code from the internet right on this machine.
		return "Everything is saved. The person starts the test in Revlock, on the Team screen, and decides whether it goes in.", nil, nil
	}
	return "Everything is saved and being tested now. project_list shows how it went. Once it passes, the person decides in Revlock whether it goes in.", func(ctx context.Context) {
		if l, err := e.Lane(ctx, r, l.ID); err == nil {
			if _, err := e.WorkFinish(ctx, r, l, a.Message, "mcp"); err != nil {
				e.setLane(ctx, r, l, map[string]string{"message": err.Error()})
			}
		}
	}, nil
}

func chatCommit(ctx context.Context, g gitx.Git, msg string) (bool, error) {
	if _, err := g.Out(ctx, "add", "--all"); err != nil {
		return false, err
	}
	if _, err := g.Out(ctx, "diff", "--cached", "--quiet"); err == nil {
		return false, nil
	}
	_, err := g.Run(ctx, nil, g.Identity(ctx), "commit", "--quiet", "--no-verify", "--no-gpg-sign", "-m", msg)
	return err == nil, err
}

func (e *Engine) draft(ctx context.Context, r *Repo) (grant string) {
	e.DB.QueryRowContext(ctx, `SELECT draft FROM chat_projects WHERE repo_id=?`, r.ID).Scan(&grant)
	return
}

// chatNew makes a project out of the first files. Until the chat says it is done, more files go straight into it.
func (e *Engine) chatNew(ctx context.Context, c ChatCall, a chatArgs, name, msg string) (string, func(context.Context), error) {
	l, err := e.ChatProjects(ctx)
	if err != nil {
		return "", nil, err
	}
	for _, r := range l {
		if e.draft(ctx, r) == c.Grant && (strings.EqualFold(r.Name, name) || strings.EqualFold(filepath.Base(r.Path), name)) {
			return e.chatDraft(ctx, c, r, a, msg)
		}
	}
	var n int
	e.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_projects WHERE draft<>''`).Scan(&n)
	if n >= 20 {
		return "", nil, errors.New("too many unfinished projects: finish one with done first")
	}
	for _, r := range l {
		if strings.EqualFold(r.Name, name) {
			return "", nil, fmt.Errorf("%s exists already. To change it, pass it as project instead of name. To make another one, use a different name", r.Name)
		}
	}
	dir, err := e.newDir(name)
	if err != nil {
		return "", nil, err
	}
	if err := chatWrite(dir, a.Files); err != nil {
		os.RemoveAll(dir) // made above
		return "", nil, err
	}
	im, err := e.setUp(ctx, dir, true, nil, func(string) {})
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	if _, err := e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO chat_projects(repo_id,draft) VALUES(?,?)`, im.ID, c.Grant); err != nil {
		return "", nil, err
	}
	if !a.Done {
		return fmt.Sprintf("Made the project %s with %s. Send the rest with the same name, and set done on the last call.", im.Name, count(len(a.Files), "file")), nil, nil
	}
	r, err := e.ByID(ctx, im.ID)
	if err != nil {
		return "", nil, err
	}
	a.Files = nil
	return e.chatDraft(ctx, c, r, a, msg)
}

func (e *Engine) chatDraft(ctx context.Context, c ChatCall, r *Repo, a chatArgs, msg string) (string, func(context.Context), error) {
	if ch, err := r.G.Status(ctx); err != nil {
		return "", nil, err
	} else if len(ch) > 0 || r.G.Branch(ctx) != r.defaultBranch() {
		return "", nil, fmt.Errorf("the person is working in %s right now. Ask them to save their changes, then send this again", r.Name)
	}
	if err := chatWrite(r.Path, a.Files); err != nil {
		return "", nil, err
	}
	if a.Done {
		// Only now is it clear what kind of project this is.
		b, _ := os.ReadFile(filepath.Join(r.Path, config.FileName))
		if s := Template(r, false, false); s != string(b) && r.Cfg != nil && r.Cfg.Project.Remote == "" {
			if err := os.WriteFile(filepath.Join(r.Path, config.FileName), []byte(s), 0o644); err != nil {
				return "", nil, err
			}
		}
	}
	if _, err := chatCommit(ctx, r.G, or(msg, "More files from "+c.Client)); err != nil {
		return "", nil, err
	}
	e.publish("repo.synced", map[string]string{"repo_id": r.ID})
	if !a.Done {
		return fmt.Sprintf("Saved %s in %s. Set done on the last call.", count(len(a.Files), "more file"), r.Name), nil, nil
	}
	if _, err := e.DB.ExecContext(ctx, `UPDATE chat_projects SET draft='' WHERE repo_id=?`, r.ID); err != nil {
		return "", nil, err
	}
	return r.Name + " is in Revlock with everything in it, and its first test is starting. Later changes go in the same way: send them with project set to " + r.Name + ".",
		func(ctx context.Context) { e.FirstCheck(ctx, r.ID) }, nil
}

// FirstCheck tries the checks Revlock worked out for a new project. It never runs them outside a container.
func (e *Engine) FirstCheck(ctx context.Context, id string) {
	r, err := e.ByID(ctx, id)
	if err != nil || r.Cfg == nil || r.Cfg.Runner.Engine == "host" {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if _, err := e.Check(cctx, r, "ui", nil, nil); err != nil {
		e.publish("import.failed", map[string]string{"repo_id": r.ID, "error": "The first check of " + r.Name + " could not run: " + err.Error()})
	}
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprint(n, " ", what)
}
