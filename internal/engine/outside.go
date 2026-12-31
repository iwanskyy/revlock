package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"revlock/internal/scan"
)

// OutsideSeen is the last look at something that does not lie in the project: the account at a cloud, or a server.
type OutsideSeen struct {
	Name     string   `json:"name"`
	At       int64    `json:"at"`
	About    string   `json:"about"`
	Asked    int      `json:"asked"`
	Packages int      `json:"packages,omitempty"`
	Refused  []string `json:"refused,omitempty"`
	Problem  string   `json:"problem,omitempty"`
	Raw      []Danger `json:"raw,omitempty"`
}

// tool finds a program of the person. A daemon that the system starts knows fewer folders than their terminal.
func tool(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	for _, d := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", filepath.Join(home, "google-cloud-sdk/bin"), filepath.Join(home, ".local/bin")} {
		if st, err := os.Stat(filepath.Join(d, name)); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return filepath.Join(d, name), nil
		}
	}
	return "", fmt.Errorf("the program %s is not on this computer", name)
}

func ask(ctx context.Context, name string, args ...string) ([]byte, error) {
	p, err := tool(name)
	if err != nil {
		return nil, err
	}
	c := exec.CommandContext(ctx, p, args...)
	c.Env = append(os.Environ(), "PATH="+filepath.Dir(p)+string(os.PathListSeparator)+os.Getenv("PATH"), "AWS_PAGER=", "CLOUDSDK_CORE_DISABLE_PROMPTS=1")
	c.WaitDelay = 2 * time.Second
	var out, bad bytes.Buffer
	c.Stdout, c.Stderr = &full{&out, 256 << 20}, &full{&bad, 64 << 10}
	if err := c.Run(); err != nil {
		if s := strings.TrimSpace(bad.String()); s != "" {
			return out.Bytes(), errors.New(Clip(s, 300))
		}
		return out.Bytes(), err
	}
	return out.Bytes(), nil
}

// full stops a program that never ends to talk.
type full struct {
	b    *bytes.Buffer
	most int
}

func (f *full) Write(p []byte) (int, error) {
	if f.b.Len()+len(p) > f.most {
		return 0, errors.New("the answer is too long")
	}
	return f.b.Write(p)
}

// CloudTools says which clouds can be looked at from this computer.
func CloudTools() (out []string) {
	out = []string{}
	for k, n := range scan.Clouds {
		if _, err := tool(n); err == nil {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return
}

func (e *Engine) forgetOutside(ctx context.Context, r *Repo, group string) error {
	_, err := e.DB.ExecContext(ctx, `DELETE FROM advice WHERE id=?`, group+" "+r.ID)
	return err
}

// LookAtCloud asks the account of the person questions that only read, with the tool they are signed in to.
func (e *Engine) LookAtCloud(ctx context.Context, r *Repo, which string) error {
	if which == "" {
		return e.forgetOutside(ctx, r, "cloud")
	}
	return e.lookAtCloud(ctx, r, which, ask)
}

func (e *Engine) lookAtCloud(ctx context.Context, r *Repo, which string, run scan.Tool) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	c, err := scan.LookAtCloud(ctx, which, run)
	if err != nil {
		return err
	}
	s := OutsideSeen{Name: which, At: time.Now().Unix(), About: strings.TrimSpace(c.Account + " " + c.Place), Asked: c.Asked, Refused: c.Refused, Raw: []Danger{}}
	for _, f := range c.Flaws {
		s.Raw = append(s.Raw, Danger{ID: dangerID("cloud", which, c.Account, f.Kind, f.At, f.Text), Group: "cloud", Level: f.Level, Kind: f.Kind, Name: f.Name, Fix: f.Fix, Path: f.At, Text: clip(f.Text, 240), CWE: f.CWE})
	}
	e.noteAdvice(ctx, "cloud "+r.ID, s)
	return nil
}

// LookAtServer asks one server over SSH, with the keys and names the person already uses in their terminal.
func (e *Engine) LookAtServer(ctx context.Context, r *Repo, host string) error {
	if host == "" {
		return e.forgetOutside(ctx, r, "server")
	}
	if !scan.HostName.MatchString(host) {
		return fmt.Errorf("write the name of the server the way you write it after ssh, for example me@example.com")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	b, err := ask(ctx, "ssh", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=10", "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes", "-o", "PermitLocalCommand=no", "-T", "--", host, scan.Ask)
	if err != nil && !bytes.Contains(b, []byte("@@ end")) {
		return fmt.Errorf("the server did not let Revlock in: %w. Sign in once with ssh %s in a terminal, then look again", err, host)
	}
	return e.sawServer(ctx, r, host, b)
}

func (e *Engine) sawServer(ctx context.Context, r *Repo, host string, b []byte) error {
	x, err := scan.ReadServer(b)
	if err != nil {
		return err
	}
	s := OutsideSeen{Name: host, At: time.Now().Unix(), About: strings.TrimSpace(x.OS + " " + x.Release), Asked: 8, Packages: len(x.Packages), Raw: []Danger{}}
	add := func(kind, level, name, fix, text string, cwe int) {
		s.Raw = append(s.Raw, Danger{ID: dangerID("server", host, kind, text), Group: "server", Level: level, Kind: kind, Name: name, Fix: fix, Path: host, Text: text, CWE: cwe})
	}
	for _, p := range x.Open {
		if n := scan.PortName(p); n != "" {
			add("serverport", "look", "A database listens on every address of the server", "Let it listen on 127.0.0.1 only, or close the port in the firewall.", n+", port "+p, 668)
		}
	}
	if x.Root {
		add("sshroot", "look", "The main account can sign in from outside", "Write PermitRootLogin no into the settings of SSH, after you made sure that another account gets in.", "PermitRootLogin yes", 250)
	}
	if x.Password {
		add("sshpassword", "look", "Passwords can be tried out from outside", "Write PasswordAuthentication no into the settings of SSH, after you made sure that your key gets in.", "PasswordAuthentication yes", 307)
	}
	if x.Restart {
		add("restart", "look", "A repair waits for a restart", "Restart the server at a quiet time.", "Kernel "+x.Kernel, 1104)
	}
	t, _ := e.Trust()
	if t.Packages != "online" {
		s.Problem = "The packages were not compared with the public list of holes. Turn that on under Packages."
	} else if len(x.Packages) == 0 {
		s.Problem = "The packages of this system are not in the public list, so nobody could say which have holes."
	} else {
		where, base := map[string]string{}, map[string]bool{}
		for _, p := range x.Packages {
			where[p.String()], base[p.String()] = host, true
		}
		l, err := e.known(ctx, x.Packages, where, nil, nil)
		if err != nil {
			s.Problem = err.Error()
		}
		for _, d := range sorted(l, base) {
			d.Group, d.Path, d.ID = "server", host, dangerID("server", host, d.ID)
			switch d.Kind {
			case "imagebase":
				d.Name, d.Fix = "The system of the server has known holes that are repaired by now", "Update the system, for example with apt upgrade or dnf upgrade. That closes them all at once."
			case "imageopen":
				d.Name, d.Fix = "Known holes in the system that nobody has repaired yet", "Nothing to do now. Look again in a few days."
			}
			s.Raw = append(s.Raw, d)
		}
	}
	e.noteAdvice(ctx, "server "+r.ID, s)
	return nil
}
