// Package agents connects Revlock to the AI tools on this machine by adding one entry to their own settings file.
package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"revlock/internal/engine"
)

const entry = "revlock"

// Agent is an AI tool that can use Revlock.
type Agent struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	File      string `json:"file"`
	Installed bool   `json:"installed"`
	Connected bool   `json:"connected"`
	Stale     bool   `json:"stale"` // points at a program that is gone
	Restart   bool   `json:"restart"`
	Error     string `json:"error,omitempty"`

	kind  string   // json or toml
	at    []string // where servers are listed
	signs []string // any of these means the tool is here
}

func list(home string) []*Agent {
	app := filepath.Join(home, ".config")
	if runtime.GOOS == "darwin" {
		app = filepath.Join(home, "Library", "Application Support")
	}
	j := func(p ...string) string { return filepath.Join(append([]string{home}, p...)...) }
	oc := j(".config", "opencode", "opencode.json")
	if _, err := os.Stat(oc); err != nil {
		if _, err := os.Stat(oc + "c"); err == nil {
			oc += "c"
		}
	}
	m := []string{"mcpServers"}
	return []*Agent{
		{ID: "claude", Name: "Claude Code", File: j(".claude.json"), kind: "json", at: m, signs: []string{j(".claude.json"), j(".claude")}},
		{ID: "claude-desktop", Name: "Claude Desktop", File: filepath.Join(app, "Claude", "claude_desktop_config.json"), kind: "json", at: m, signs: []string{filepath.Join(app, "Claude")}, Restart: true},
		{ID: "codex", Name: "Codex", File: j(".codex", "config.toml"), kind: "toml", at: []string{"mcp_servers"}, signs: []string{j(".codex")}},
		{ID: "cursor", Name: "Cursor", File: j(".cursor", "mcp.json"), kind: "json", at: m, signs: []string{filepath.Join(app, "Cursor"), j(".cursor")}},
		{ID: "grok", Name: "Grok Build", File: j(".grok", "config.toml"), kind: "toml", at: []string{"mcp_servers"}, signs: []string{j(".grok")}},
		{ID: "gemini", Name: "Gemini CLI", File: j(".gemini", "settings.json"), kind: "json", at: m, signs: []string{j(".gemini", "settings.json"), j(".gemini", "projects.json")}},
		{ID: "vscode", Name: "VS Code", File: filepath.Join(app, "Code", "User", "mcp.json"), kind: "json", at: []string{"servers"}, signs: []string{filepath.Join(app, "Code", "User")}},
		{ID: "windsurf", Name: "Windsurf", File: j(".codeium", "windsurf", "mcp_config.json"), kind: "json", at: m, signs: []string{j(".codeium", "windsurf")}},
		{ID: "opencode", Name: "OpenCode", File: oc, kind: "json", at: []string{"mcp"}, signs: []string{j(".config", "opencode")}},
	}
}

// List tells which tools are here and which already use Revlock.
func List() ([]*Agent, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	l := list(home)
	for _, a := range l {
		for _, s := range a.signs {
			if _, err := os.Stat(s); err == nil {
				a.Installed = true
			}
		}
		b, err := os.ReadFile(a.File)
		if err != nil {
			continue
		}
		m, err := a.parse(b)
		if err != nil {
			a.Error = "Its settings file cannot be read: " + err.Error()
			continue
		}
		if s, ok := dig(m, append(a.at, entry)...).(map[string]any); ok {
			a.Connected = true
			c, _ := s["command"].(string)
			if l, ok := s["command"].([]any); ok && len(l) > 0 {
				c, _ = l[0].(string)
			}
			if filepath.IsAbs(c) {
				if _, err := os.Stat(c); err != nil {
					a.Stale = true
				}
			}
		}
	}
	return l, nil
}

func find(id string) (*Agent, error) {
	l, err := List()
	if err != nil {
		return nil, err
	}
	for _, a := range l {
		if a.ID == id {
			return a, nil
		}
	}
	return nil, fmt.Errorf("unknown tool %q", id)
}

func (a *Agent) parse(b []byte) (map[string]any, error) {
	m := map[string]any{}
	if len(strings.TrimSpace(string(b))) == 0 {
		return m, nil
	}
	if a.kind == "toml" {
		return m, toml.Unmarshal(b, &m)
	}
	return m, json.Unmarshal(plain(b), &m)
}

func dig(m any, path ...string) any {
	for _, k := range path {
		o, ok := m.(map[string]any)
		if !ok {
			return nil
		}
		m = o[k]
	}
	return m
}

// Connect adds Revlock to the tool's settings. Everything else in the file stays byte for byte.
func Connect(ctx context.Context, id, program string) (*Agent, error) {
	a, err := find(id)
	if err != nil {
		return nil, err
	}
	if a.Error != "" {
		return nil, errors.New(a.Error)
	}
	if a.Connected {
		if err := a.change(ctx, ""); err != nil {
			return nil, err
		}
	}
	if err := a.change(ctx, program); err != nil {
		return nil, err
	}
	return find(id)
}

func Disconnect(ctx context.Context, id string) (*Agent, error) {
	a, err := find(id)
	if err != nil {
		return nil, err
	}
	if a.Error != "" {
		return nil, errors.New(a.Error)
	}
	if a.Connected {
		if err := a.change(ctx, ""); err != nil {
			return nil, err
		}
	}
	return find(id)
}

// change adds the entry, or removes it when program is empty.
func (a *Agent) change(ctx context.Context, program string) error {
	if a.ID == "claude" {
		// Claude Code rewrites its file all the time while it runs, so let it make the change itself.
		if c := engine.Tool("claude"); c != "" {
			args := []string{"mcp", "remove", "--scope", "user", entry}
			if program != "" {
				args = []string{"mcp", "add", "--scope", "user", entry, "--", program, "mcp"}
			}
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(cctx, c, args...)
			cmd.Dir, _ = os.UserHomeDir()
			if cmd.Run() == nil {
				if n, err := find(a.ID); err == nil && n.Connected == (program != "") {
					return nil
				}
			}
		}
	}
	file := a.File
	if p, err := filepath.EvalSymlinks(file); err == nil {
		file = p // settings kept in a dotfiles folder stay a link
	}
	old, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	before, err := a.parse(old)
	if err != nil {
		return err
	}
	var next string
	switch {
	case a.kind == "toml" && program != "":
		next = strings.TrimRight(string(old), "\n")
		if next != "" {
			next += "\n\n"
		}
		next += fmt.Sprintf("[%s.%s]\ncommand = %s\nargs = [\"mcp\"]\ntool_timeout_sec = 3600\n", a.at[0], entry, quote(program))
	case a.kind == "toml":
		next = dropTable(string(old), a.at[0]+"."+entry)
	case program != "":
		next, err = addKey(string(old), a.at, entry, a.value(program))
	default:
		next, err = dropKey(string(old), a.at, entry)
	}
	if err != nil {
		return err
	}
	// The edit is textual, so prove that it did exactly one thing before anything is written.
	after, err := a.parse([]byte(next))
	if err != nil {
		return errors.New("the settings file has an unusual layout, so it was left alone")
	}
	has := dig(after, append(a.at, entry)...) != nil
	for _, m := range []map[string]any{before, after} {
		if o, ok := dig(m, a.at...).(map[string]any); ok {
			delete(o, entry)
			if len(o) == 0 {
				delete(m, a.at[0])
			}
		}
	}
	if has != (program != "") || !reflect.DeepEqual(before, after) {
		return errors.New("the settings file has an unusual layout, so it was left alone")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(file); err == nil {
		mode = st.Mode().Perm()
		if err := os.WriteFile(file+".before-revlock", old, mode); err != nil {
			return err
		}
	}
	if now, _ := os.ReadFile(file); string(now) != string(old) {
		return fmt.Errorf("%s changed its settings at the same moment: try again", a.Name)
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".revlock-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(next)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

func (a *Agent) value(program string) string {
	p := quote(program)
	switch a.ID {
	case "opencode":
		return `{ "type": "local", "command": [` + p + `, "mcp"], "enabled": true }`
	case "claude", "vscode":
		return `{ "type": "stdio", "command": ` + p + `, "args": ["mcp"] }`
	case "gemini": // checks and approvals may take a while
		return `{ "command": ` + p + `, "args": ["mcp"], "timeout": 3600000 }`
	}
	return `{ "command": ` + p + `, "args": ["mcp"] }`
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// dropTable removes one [table] and the tables under it.
func dropTable(s, name string) string {
	out, skip := []string{}, false
	for _, l := range strings.SplitAfter(s, "\n") {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "[") {
			h := strings.TrimSpace(strings.Trim(strings.SplitN(t, "]", 2)[0], "["))
			skip = h == name || strings.HasPrefix(h, name+".")
		}
		if !skip {
			out = append(out, l)
		}
	}
	s = strings.TrimRight(strings.Join(out, ""), "\n")
	if s != "" {
		s += "\n"
	}
	return s
}
