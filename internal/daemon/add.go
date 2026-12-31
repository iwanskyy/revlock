package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"revlock/internal/agents"
	"revlock/internal/engine"
	"revlock/internal/mcp"
	"revlock/internal/runner"
)

const maxUpload = 1 << 30

// Import brings a project in and starts its first check.
func (d *Daemon) importProject(ctx context.Context, src string, c engine.Choice, check bool) (*engine.Imported, error) {
	im, err := d.e.Import(ctx, src, c, d.step)
	return d.finishImport(im, err, check)
}

func (d *Daemon) step(text string) {
	d.hub.Publish("import.step", map[string]string{"text": text})
}

func (d *Daemon) finishImport(im *engine.Imported, err error, check bool) (*engine.Imported, error) {
	if im == nil {
		return nil, err
	}
	if err != nil { // the project is here, only something around it is missing
		im.Notes = append(im.Notes, err.Error())
	}
	if check && im.Wrote && im.Commits > 0 {
		if im.Checks = runner.Ready(d.ctx, ""); im.Checks {
			go d.e.FirstCheck(d.ctx, im.ID)
		} else {
			im.Notes = append(im.Notes, "Checks run in a container. Start Docker, Colima or Podman, then press Run check.")
		}
	}
	return im, nil
}

type addView struct {
	Dir    string          `json:"dir"`
	Agents []*agents.Agent `json:"agents"`
	Memory bool            `json:"memory"` // Claude Code asks for the project's memory
}

type lookView struct {
	*engine.Preview
	Runner bool `json:"runner"` // a container program is ready to run the checks
}

// dropUpload removes the last ZIP file that was sent here. With a source it does so only if that is the one.
func (d *Daemon) dropUpload(src string) {
	if p, ok := d.upload.Load().(string); ok && p != "" && (src == "" || src == p) {
		os.RemoveAll(filepath.Dir(p))
		d.upload.Store("")
	}
}

type chatView struct {
	Server string   `json:"server"` // where chats knock, empty when there is no server
	On     bool     `json:"on"`
	Online bool     `json:"online"`
	URL    string   `json:"url"`
	Grants []grant  `json:"grants"`
	Open   []string `json:"open"` // projects chats may use
	Error  string   `json:"error,omitempty"`
}

func (d *Daemon) chatView(ctx context.Context) chatView {
	v := chatView{Server: serverOrigin(), Grants: []grant{}, Open: []string{}}
	l, _ := d.e.ChatProjects(ctx)
	for _, r := range l {
		v.Open = append(v.Open, r.ID)
	}
	if k := d.link(); k != nil && !k.NoChat {
		v.On, v.Online, v.URL = true, d.linked.Load(), k.URL
		if err := k.api(ctx, "GET", "/grants", nil, &v.Grants); err != nil {
			v.Error = err.Error()
		}
	}
	return v
}

func (d *Daemon) addRoutes(m *http.ServeMux) {
	on := func(pat string, f func(ctx context.Context, r *http.Request) (any, error)) {
		m.HandleFunc(pat, func(w http.ResponseWriter, r *http.Request) { v, err := f(r.Context(), r); write(w, v, err) })
	}
	on("GET /api/add", func(ctx context.Context, r *http.Request) (any, error) {
		v := addView{Dir: d.e.ProjectsDir(), Memory: agents.Remembers()}
		var err error
		v.Agents, err = agents.List()
		return v, err
	})
	// Looking through folders and asking the cloud can take a while, so the screen does not wait for either.
	on("GET /api/add/found", func(ctx context.Context, r *http.Request) (any, error) { return d.e.Discover(ctx) })
	on("GET /api/add/chat", func(ctx context.Context, r *http.Request) (any, error) { return d.chatView(ctx), nil })
	on("GET /api/add/github", func(ctx context.Context, r *http.Request) (any, error) {
		l, signed, err := d.e.GitHubRepos(ctx)
		return map[string]any{"signed": signed, "repos": l}, err
	})
	on("POST /api/github/signin", func(ctx context.Context, r *http.Request) (any, error) {
		code, err := d.github.start(d.ctx) // it goes on after this answer, until the person has typed the code
		return map[string]string{"code": code, "url": deviceURL}, err
	})
	on("POST /api/import", func(ctx context.Context, r *http.Request) (any, error) {
		var b struct {
			Source, Name string
			Skip         []string
			CodeOnly     bool `json:"code_only"`
			Check        bool
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		im, err := d.importProject(d.ctx, b.Source, engine.Choice{Name: b.Name, Skip: b.Skip, CodeOnly: b.CodeOnly}, b.Check) // closing the window must not leave half a project
		if err == nil {
			d.dropUpload(b.Source)
		}
		return im, err
	})
	on("POST /api/begin", func(ctx context.Context, r *http.Request) (any, error) {
		var b struct{ Kind, Name, Idea string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		im, err := d.e.Begin(d.ctx, b.Kind, b.Name, b.Idea, d.step)
		return d.finishImport(im, err, b.Kind != "empty")
	})
	// Looking writes nothing. The person sees what a project holds and decides before it comes in.
	look := func(ctx context.Context, src string) (any, error) {
		p, err := d.e.Look(ctx, src)
		if err != nil {
			return nil, err
		}
		return lookView{p, runner.Ready(ctx, "")}, nil
	}
	on("POST /api/look", func(ctx context.Context, r *http.Request) (any, error) {
		var b struct{ Source string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return look(ctx, b.Source)
	})
	on("POST /api/remove", func(ctx context.Context, r *http.Request) (any, error) {
		var b struct{ Repo string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return nil, d.e.Remove(ctx, b.Repo)
	})
	on("POST /api/look/zip", func(ctx context.Context, r *http.Request) (any, error) {
		dir, err := os.MkdirTemp("", "revlock-zip-")
		if err != nil {
			return nil, err
		}
		keep := false
		defer func() {
			if !keep {
				os.RemoveAll(dir)
			}
		}()
		n := strings.Trim(filepath.Base(r.URL.Query().Get("name")), ". /")
		if n == "" {
			n = "project.zip"
		}
		f, err := os.Create(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		c, err := io.Copy(f, io.LimitReader(r.Body, maxUpload+1))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, err
		}
		if c > maxUpload {
			return nil, errors.New("this ZIP file is larger than 1 GB")
		}
		v, err := look(ctx, f.Name())
		if err != nil {
			return nil, err
		}
		keep = true // until it is added, or another one is dropped
		d.dropUpload("")
		d.upload.Store(f.Name())
		return v, nil
	})
	on("POST /api/update", func(ctx context.Context, r *http.Request) (any, error) {
		var b struct{ Repo string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		im := &engine.Imported{ID: b.Repo, Notes: []string{}, LeftOut: []string{}}
		return im, d.e.Update(d.ctx, im, d.step)
	})
	on("POST /api/pick", func(ctx context.Context, r *http.Request) (any, error) {
		p, err := pickFolder(ctx)
		return map[string]string{"path": p}, err
	})
	on("POST /api/memory", func(ctx context.Context, r *http.Request) (any, error) {
		var b struct{ On bool }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		p, err := os.Executable()
		if err != nil {
			return nil, err
		}
		if err := agents.Remember(p, b.On); err != nil {
			return nil, err
		}
		return map[string]bool{"on": agents.Remembers()}, nil
	})
	on("POST /api/agents/{id}/{act}", func(ctx context.Context, r *http.Request) (any, error) {
		if r.PathValue("act") == "off" {
			return agents.Disconnect(ctx, r.PathValue("id"))
		}
		p, err := os.Executable()
		if err != nil {
			return nil, err
		}
		return agents.Connect(ctx, r.PathValue("id"), p)
	})
	on("POST /api/chat/{act}", func(ctx context.Context, r *http.Request) (any, error) {
		var b struct {
			ID string
			On bool
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		switch r.PathValue("act") {
		case "code":
			l, err := d.linkOn(ctx, true)
			if err != nil {
				return nil, err
			}
			var c struct {
				Code string `json:"code"`
				TTL  int    `json:"expires_in"`
				URL  string `json:"url"`
			}
			err = l.api(ctx, "POST", "/code", map[string]string{}, &c)
			if errors.Is(err, errUnlinked) { // switched off from the other side: start over
				d.dropLink()
				if l, err = d.linkOn(ctx, true); err == nil {
					err = l.api(ctx, "POST", "/code", map[string]string{}, &c)
				}
			}
			c.URL = l.URL
			return c, err
		case "off":
			if err := d.linkOff(ctx); err != nil {
				return nil, err
			}
		case "revoke":
			if l := d.link(); l != nil {
				if err := l.api(ctx, "DELETE", "/grants/"+strings.Trim(b.ID, "/."), nil, nil); err != nil {
					return nil, err
				}
			}
		case "allow":
			p, err := d.e.ByID(ctx, b.ID)
			if err != nil {
				return nil, err
			}
			if err := d.e.SetChat(ctx, p, b.On); err != nil {
				return nil, err
			}
		default:
			return nil, errors.New("unknown action")
		}
		return d.chatView(ctx), nil
	})
}

// pickFolder shows the system's own folder dialog. A web page cannot learn a folder's path by itself.
func pickFolder(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var out []byte
	var err error
	if runtime.GOOS == "darwin" {
		out, err = exec.CommandContext(ctx, "osascript", "-e", "tell current application to activate", "-e", `POSIX path of (choose folder with prompt "Which project should Revlock look after?")`).Output()
	} else if z, e := exec.LookPath("zenity"); e == nil {
		out, err = exec.CommandContext(ctx, z, "--file-selection", "--directory", "--title=Choose a project").Output()
	} else {
		return "", errors.New("type the folder's path instead: this system has no folder dialog Revlock can open")
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return "", nil // closed without choosing
	}
	return strings.TrimSuffix(strings.TrimSpace(string(out)), "/"), err
}

var errAssignedProject = errors.New("Revlock started you for this project only. Do your assigned task; only the agent talking with the person can add or choose projects")

// projectTool runs only after the common role, permission and logging checks.
// Outside agents can choose projects; Revlock's own runs keep their assignment.
func (d *Daemon) projectTool(ctx context.Context, c ToolCall, r *engine.Repo) (string, error) {
	if d.ours(c.Session) {
		if c.Tool != "project_list" {
			return "", errAssignedProject
		}
		return fmt.Sprintf("Your assigned project in Revlock:\n%s  %s", r.Name, r.Main), nil
	}
	var a mcp.Args
	json.Unmarshal(c.Args, &a)
	open := func(r *engine.Repo) string {
		if c.Session != "" {
			d.chosen.Store(c.Session, r.Main)
		}
		return fmt.Sprintf("You now work on %s, in %s. Every Revlock tool acts on it from here on. Begin with work_start.", r.Name, r.Main)
	}
	switch c.Tool {
	case "project_list":
		l, err := d.e.Discover(ctx)
		if err != nil {
			return "", err
		}
		var here, other strings.Builder
		n := 0
		for _, f := range l {
			if f.Repo != "" {
				fmt.Fprintf(&here, "%s  %s\n", f.Name, f.Path)
			} else if n++; n <= 25 {
				fmt.Fprintf(&other, "%s  %s  (%s)\n", f.Name, f.Path, strings.Join(f.By, ", "))
			}
		}
		s := "In Revlock, open one with project_open:\n" + here.String()
		if here.Len() == 0 {
			s = "No projects are in Revlock yet.\n"
		}
		if other.Len() > 0 {
			s += "\nFound on this computer, add one with project_add:\n" + other.String()
		}
		return s, nil
	case "project_open":
		l, err := d.e.DB.Rows(ctx, `SELECT id,name,local_path FROM repos`)
		if err != nil {
			return "", err
		}
		hit := []string{}
		for _, x := range l {
			p := x["local_path"].(string)
			if engine.Present(p) && (strings.EqualFold(x["name"].(string), a.Project) || p == strings.TrimSuffix(a.Project, "/") || x["id"] == a.Project) {
				hit = append(hit, x["id"].(string), p)
			}
		}
		switch len(hit) {
		case 0:
			return "", fmt.Errorf("no project %q in Revlock: see project_list", a.Project)
		case 2:
			r, err := d.e.ByID(ctx, hit[0])
			if err != nil {
				return "", err
			}
			return open(r), nil
		}
		return "", fmt.Errorf("several projects have this name, use the path: %s", strings.Join(hit, " "))
	case "project_add":
		src := a.Source
		if src == "" {
			src = c.Dir
		} else if strings.HasPrefix(src, "./") || src == "." || strings.HasPrefix(src, "../") {
			src = filepath.Join(c.Dir, src)
		}
		im, err := d.importProject(ctx, src, engine.Choice{Name: a.Name}, true)
		if err != nil {
			return "", err
		}
		r, err := d.e.ByID(ctx, im.ID)
		if err != nil {
			return "", err
		}
		s := fmt.Sprintf("%s is in Revlock. Commits: %d, issues: %d, changes: %d.\n", im.Name, im.Commits, im.Issues, im.PRs)
		if im.Known {
			s = im.Name + " is already in Revlock.\n"
		}
		if len(im.LeftOut) > 0 {
			s += "Kept out of the first commit: " + strings.Join(im.LeftOut, ", ") + "\n"
		}
		for _, n := range im.Notes {
			s += n + "\n"
		}
		return s + open(r) + "\nLook at brain_tree next. If the features are only guessed from folders, name them with brain_feature, the core first.", nil
	}
	return "", errors.New("unknown tool")
}
