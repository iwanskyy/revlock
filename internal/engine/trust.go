package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"revlock/internal/config"
	"revlock/internal/scan"
	"revlock/internal/vault"
)

// Everything in this file is decided by a person, never by an agent: what checks may do outside their container, which
// phones and browsers may approve, what each agent may do. It is sealed, so a program that edits files cannot add to it.

const trustFile = "trust.json"

type Passkey struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Key     []byte `json:"key"` // public, PKIX
	Count   uint32 `json:"count"`
	Created int64  `json:"created_at"`
}

type Trust struct {
	Grants   map[string]map[string]int64  `json:"grants"` // project -> what -> when
	Prefs    map[string]Prefs             `json:"prefs"`
	Passkeys []Passkey                    `json:"passkeys"`
	Rules    map[string]map[string]string `json:"rules"` // agent -> kind of tool -> allow, ask or deny
	Push     json.RawMessage              `json:"push,omitempty"`
	LetIn    map[string]bool              `json:"let_in,omitempty"`   // work that a person let in although it does not fit the structure
	Goals    map[string]GoalGo            `json:"goals,omitempty"`    // project/goal -> what may be spent on it
	Jobs     map[string][]Job             `json:"jobs,omitempty"`     // project -> work that comes back
	Checkups map[string]Checkup           `json:"checkups,omitempty"` // project -> reading all of it
	Sites    map[string]string            `json:"sites,omitempty"`    // project -> the address of its running page, typed in by the person
	Read     map[string]bool              `json:"read,omitempty"`     // packages whose code looked harmful and that a person read and let in
	Images   map[string]string            `json:"images,omitempty"`   // project -> its finished container image, picked by the person
	Lessons  map[string][]scan.Lesson     `json:"lessons,omitempty"`  // project -> what a person said about findings
	Ripe     bool                         `json:"ripe,omitempty"`     // new versions of packages have to be a few days old
	Packages string                       `json:"packages,omitempty"` // "online" once the person agreed to look versions up on osv.dev
}

func (e *Engine) Trust() (Trust, error) {
	var t Trust
	b, err := e.Vault.Read(trustFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return t, err
	}
	if err == nil {
		err = json.Unmarshal(b, &t)
	} else {
		err = nil
	}
	if t.Grants == nil {
		t.Grants = map[string]map[string]int64{}
	}
	if t.Prefs == nil {
		t.Prefs = map[string]Prefs{}
	}
	if t.Rules == nil {
		t.Rules = map[string]map[string]string{}
	}
	return t, err
}

// EditTrust changes the decisions. Callers have asked the person first.
func (e *Engine) EditTrust(f func(*Trust) error) error {
	unlock, err := e.lock(context.Background(), &Repo{ID: "all"}, "trust")
	if err != nil {
		return err
	}
	defer unlock()
	t, err := e.Trust()
	if err != nil {
		return err
	}
	if err := f(&t); err != nil {
		return err
	}
	b, _ := json.Marshal(t)
	return e.Vault.Write(trustFile, b)
}

func (e *Engine) Prefs(_ context.Context, r *Repo) Prefs {
	t, _ := e.Trust()
	return t.Prefs[r.ID]
}

func (e *Engine) SetPrefs(_ context.Context, r *Repo, p Prefs) error {
	return e.EditTrust(func(t *Trust) error { t.Prefs[r.ID] = p; return nil })
}

// movePrefs brings over what was chosen before 0.8, once.
func (e *Engine) movePrefs() {
	if _, err := os.Stat(filepath.Join(e.Home, trustFile)); err == nil {
		return
	}
	rows, err := e.DB.Rows(context.Background(), `SELECT p.repo_id,p.autoland,p.live,r.local_path FROM repo_prefs p JOIN repos r ON r.id=p.repo_id`)
	if err != nil {
		return
	}
	e.EditTrust(func(t *Trust) error {
		for _, x := range rows {
			on := func(k string) bool { n, _ := x[k].(int64); return n != 0 }
			id := x["repo_id"].(string)
			t.Prefs[id] = Prefs{Autoland: on("autoland"), Live: on("live")}
			b, _ := os.ReadFile(filepath.Join(x["local_path"].(string), config.FileName))
			if c, err := config.Parse(b); err == nil && c.Project.Remote != "" && on("live") {
				t.Grants[id] = map[string]int64{"push " + c.Project.Remote: time.Now().Unix()} // it was sharing there already
			}
		}
		return nil
	})
}

// wants lists what a project's settings ask for beyond a guarded container.
func wants(c *config.Config) []string {
	if c == nil {
		return nil
	}
	var out []string
	switch {
	case c.Runner.Engine == "host":
		return []string{"host"}
	case c.Runner.Network == "open":
		out = append(out, "internet")
	case !c.Guarded() && c.Runner.Network != "none":
		out = append(out, "network "+c.Runner.Network)
	}
	if c.Guarded() {
		for _, h := range c.Runner.Allow {
			out = append(out, "reach "+strings.ToLower(h))
		}
	}
	return out
}

// Plain says in words what a permission lets checks do.
func Plain(what string) string {
	switch k, v, _ := strings.Cut(what, " "); k {
	case "host":
		return "run directly on this computer, outside a container, with everything your account can reach"
	case "internet":
		return "reach the whole internet"
	case "network":
		return "use the Docker network " + v
	case "reach":
		return "reach " + v
	case "push":
		return "send the code to " + v
	case "danger":
		return "treat a place that was pointed out as harmless"
	case "secret":
		return "treat a value in " + v + " as harmless"
	}
	return what
}

// Missing lists what the settings want and nobody has allowed yet.
func (e *Engine) Missing(r *Repo) []string {
	w := wants(r.Cfg)
	if len(w) == 0 {
		return nil
	}
	t, err := e.Trust()
	return slices.DeleteFunc(w, func(x string) bool { return err == nil && t.Grants[r.ID][x] != 0 })
}

func (e *Engine) Granted(r *Repo, what string) bool {
	t, err := e.Trust()
	return err == nil && t.Grants[r.ID][what] != 0
}

func (e *Engine) Grant(r *Repo, what ...string) error {
	return e.EditTrust(func(t *Trust) error {
		if t.Grants[r.ID] == nil {
			t.Grants[r.ID] = map[string]int64{}
		}
		for _, w := range what {
			t.Grants[r.ID][w] = time.Now().Unix()
		}
		return nil
	})
}

func (e *Engine) Withdraw(r *Repo, what string) error {
	return e.EditTrust(func(t *Trust) error {
		delete(t.Grants[r.ID], what)
		if s, ok := strings.CutPrefix(what, "secret "); ok && len(t.Lessons[r.ID]) > 0 {
			t.Lessons[r.ID] = without(t.Lessons[r.ID], s)
		}
		return nil
	})
}

// PermissionError is returned instead of running checks with rights nobody gave.
type PermissionError struct{ Wants []string }

func (p *PermissionError) Error() string {
	l := make([]string, len(p.Wants))
	for i, w := range p.Wants {
		l[i] = Plain(w)
	}
	return "revlock.toml wants the checks to " + strings.Join(l, " and to ") + ". A person has to allow that once: run `revlock allow`, or press Allow in the app"
}

// Person asks the person at this computer to confirm. See package vault.
func (e *Engine) Person(ctx context.Context, format string, a ...any) error {
	return vault.Person(ctx, e.Home, fmt.Sprintf(format, a...))
}
