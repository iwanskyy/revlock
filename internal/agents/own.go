// The person's own agents, and how many may work at once. It lives in Revlock's folder, never in a repository:
// a project somebody sends you must not be able to say what runs on your computer.
package agents

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Own is one agent the person added.
type Own struct {
	Name    string   `toml:"name"`
	Like    string   `toml:"like,omitempty"` // the same tool as this one, with another model
	Model   string   `toml:"model,omitempty"`
	Command []string `toml:"command,omitempty"` // or any program, with {prompt} where the task goes
	Hosts   []string `toml:"hosts,omitempty"`
	Dirs    []string `toml:"dirs,omitempty"` // of its settings and sign-in, inside the home folder
	Env     []string `toml:"env,omitempty"`  // passed on when set
}

type Setup struct {
	AtOnce int                 `toml:"at_once,omitempty"`
	Agent  []Own               `toml:"agent,omitempty"`
	Allow  map[string][]string `toml:"allow,omitempty"` // more hosts for an agent by name
}

const (
	AtOnce = 10 // how many a person can have at work, unless they say otherwise
	Most   = 50
)

var (
	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,29}$`)
	hostRe = regexp.MustCompile(`^(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)+$`)
	envRe  = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	// Folders that open other doors than the agent's own.
	closed = []string{".ssh", ".aws", ".gnupg", ".kube", ".docker", ".config/revlock", ".revlock", ".netrc", ".npmrc", ".config/gh", ".config/gcloud", "library"}
)

func file(home string) string { return filepath.Join(home, "agents.toml") }

// Read returns what is in the file. A file that is not there is an empty setup.
func Read(home string) (Setup, error) {
	var s Setup
	_, err := toml.DecodeFile(file(home), &s)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err == nil {
		err = s.check()
	}
	if s.AtOnce == 0 {
		s.AtOnce = AtOnce
	}
	return s, err
}

func Write(home string, s Setup) error {
	if err := s.check(); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Your own agents, and how many may work at once. See: revlock agent\n")
	if err := toml.NewEncoder(&b).Encode(s); err != nil {
		return err
	}
	return os.WriteFile(file(home), []byte(b.String()), 0o600)
}

func host(h string) error {
	if !hostRe.MatchString(h) || strings.HasPrefix(h, "*.") && strings.Count(h, ".") < 2 {
		return fmt.Errorf("%q is not a host name such as api.example.com", h)
	}
	return nil
}

func (s Setup) check() error {
	if s.AtOnce < 0 || s.AtOnce > Most {
		return fmt.Errorf("at once: from 1 to %d", Most)
	}
	seen := map[string]bool{}
	for _, a := range s.Agent {
		if !nameRe.MatchString(a.Name) || seen[a.Name] {
			return fmt.Errorf("the name %q: small letters, digits and dashes, each name once", a.Name)
		}
		seen[a.Name] = true
		if (a.Like == "") == (len(a.Command) == 0) {
			return fmt.Errorf("%s needs either like, or command", a.Name)
		}
		if len(a.Command) > 0 && !slices.ContainsFunc(a.Command[1:], func(x string) bool { return strings.Contains(x, "{prompt}") }) {
			return fmt.Errorf("%s: put {prompt} where the task goes, after the program's name", a.Name)
		}
		if strings.HasPrefix(a.Model, "-") {
			return fmt.Errorf("%s: %q is not a model", a.Name, a.Model)
		}
		for _, h := range a.Hosts {
			if err := host(h); err != nil {
				return err
			}
		}
		for _, d := range a.Dirs {
			c := strings.ToLower(filepath.ToSlash(filepath.Clean(d)))
			if !filepath.IsLocal(d) || c == "." || c == ".config" || c == ".local" || c == ".local/share" || slices.ContainsFunc(closed, func(x string) bool { return c == x || strings.HasPrefix(c, x+"/") }) {
				return fmt.Errorf("%s may not be given the folder %q", a.Name, d)
			}
		}
		for _, e := range a.Env {
			if !envRe.MatchString(e) {
				return fmt.Errorf("%q is not the name of a variable", e)
			}
		}
	}
	for _, l := range s.Allow {
		for _, h := range l {
			if err := host(h); err != nil {
				return err
			}
		}
	}
	return nil
}
