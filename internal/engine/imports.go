package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"revlock/internal/scan"
)

// Import is something an AI tool on this computer already keeps for the person, which Revlock keeps too once the
// person says so: a note of the tool's memory, or a document such as its instructions or a skill.
type Import struct {
	ID     string `json:"id"`     // stands for this item in the list
	Source string `json:"source"` // the tool it comes from, such as "Claude Code"
	Path   string `json:"path"`   // the file it was read from
	Kind   string `json:"kind"`   // decision, fact, or document
	Title  string `json:"title"`
	Body   string `json:"body"`
}

// Server is an MCP server a tool on this computer starts. Only its name and program are read, never its arguments
// or variables, because those often hold keys.
type Server struct {
	Source  string `json:"source"`
	Name    string `json:"name"`
	Program string `json:"program"`
}

// Haul is what FindImports gives back: what would come in, what was left out and why, and the servers seen.
type Haul struct {
	Items   []Import `json:"items"`
	Left    []string `json:"left"`
	Servers []Server `json:"servers"`
}

const (
	importMax = 60_000 // a larger file is not kept whole, it is named and left out
)

var frontmatter = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n?`)

// claudeFolder is the name Claude Code gives the folder of a project's memory: every character but letters and digits
// becomes a dash.
func claudeFolder(dir string) string {
	var b strings.Builder
	for _, c := range dir {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// fields reads the simple "key: value" lines of a file's front matter.
func frontFields(text string) (map[string]string, string) {
	out := map[string]string{}
	m := frontmatter.FindStringSubmatchIndex(text)
	if m == nil {
		return out, strings.TrimSpace(text)
	}
	sc := bufio.NewScanner(strings.NewReader(text[m[2]:m[3]]))
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), ":"); ok {
			out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out, strings.TrimSpace(text[m[1]:])
}

// FindImports looks in the places the AI tools of this computer keep their memory, instructions and skills. It reads
// the project's own memory and the global files of each tool, and it names every MCP server without reading more than
// its name and program. Nothing is saved: KeepImports does that.
func (e *Engine) FindImports(ctx context.Context, r *Repo) (*Haul, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	f := &Haul{Items: []Import{}, Left: []string{}, Servers: []Server{}}
	add := func(it Import) {
		if len(it.Body) > importMax {
			f.Left = append(f.Left, it.Path+": too long to keep whole, split it into parts first")
			return
		}
		// Anything that looks like a password or a key keeps the whole file where it is, sure or not.
		if len(scan.Secrets(it.Path, []byte(it.Body))) > 0 {
			f.Left = append(f.Left, it.Path+": looks like it holds a password or key, so it stays where it is")
			return
		}
		it.ID = fmt.Sprint(len(f.Items) + 1)
		f.Items = append(f.Items, it)
	}
	read := func(p string) (string, bool) {
		b, err := os.ReadFile(p)
		if err != nil || len(b) == 0 {
			return "", false
		}
		return string(b), true
	}

	// The memory Claude Code keeps for this project, one note per file. The index file is only a list of them.
	mem, _ := filepath.Glob(filepath.Join(globSafe(home), ".claude", "projects", claudeFolder(r.Path), "memory", "*.md"))
	sort.Strings(mem)
	for _, p := range mem {
		if filepath.Base(p) == "MEMORY.md" {
			continue
		}
		text, ok := read(p)
		if !ok {
			continue
		}
		fm, body := frontFields(text)
		title := fm["name"]
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(p), ".md")
		}
		kind := "fact"
		switch fm["type"] {
		case "feedback", "project":
			kind = "decision"
		}
		if d := fm["description"]; d != "" {
			body = d + "\n\n" + body
		}
		add(Import{Source: "Claude Code memory", Path: p, Kind: kind, Title: title, Body: body})
	}

	// Instructions and skills of each tool, kept as documents the agents see by name.
	type doc struct{ source, path, title string }
	docs := []doc{
		{"Claude Code", filepath.Join(home, ".claude", "CLAUDE.md"), "Claude Code: your instructions"},
		{"Codex", filepath.Join(home, ".codex", "AGENTS.md"), "Codex: your instructions"},
	}
	skills, _ := filepath.Glob(filepath.Join(globSafe(home), ".claude", "skills", "*", "SKILL.md"))
	agents, _ := filepath.Glob(filepath.Join(globSafe(home), ".claude", "agents", "*.md"))
	sort.Strings(skills)
	sort.Strings(agents)
	for _, p := range skills {
		docs = append(docs, doc{"Claude Code skill", p, ""})
	}
	for _, p := range agents {
		docs = append(docs, doc{"Claude Code agent", p, ""})
	}
	for _, d := range docs {
		text, ok := read(d.path)
		if !ok {
			continue
		}
		fm, body := frontFields(text)
		title := d.title
		if title == "" {
			name := fm["name"]
			if name == "" {
				name = filepath.Base(filepath.Dir(d.path))
				if filepath.Base(d.path) != "SKILL.md" {
					name = strings.TrimSuffix(filepath.Base(d.path), ".md")
				}
			}
			title = d.source + ": " + name
		}
		if d := fm["description"]; d != "" {
			body = d + "\n\n" + body
		}
		add(Import{Source: d.source, Path: d.path, Kind: "document", Title: title, Body: body})
	}

	// MCP servers: names and programs only.
	f.Servers = append(f.Servers, mcpServers("Claude Code", filepath.Join(home, ".claude.json"), home, r.Path)...)
	f.Servers = append(f.Servers, mcpServers("Cursor", filepath.Join(home, ".cursor", "mcp.json"), home, r.Path)...)
	f.Servers = append(f.Servers, mcpServers("Claude Desktop", desktopConfig(home), home, r.Path)...)
	return f, ctx.Err()
}

func desktopConfig(home string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	}
	return filepath.Join(home, ".config", "Claude", "claude_desktop_config.json")
}

// mcpServers reads the mcpServers of one tool's settings: the global ones and those of this project.
func mcpServers(source, file, home, project string) []Server {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var cfg struct {
		MCP      map[string]json.RawMessage `json:"mcpServers"`
		Projects map[string]struct {
			MCP map[string]json.RawMessage `json:"mcpServers"`
		} `json:"projects"`
	}
	if json.Unmarshal(b, &cfg) != nil {
		return nil
	}
	all := map[string]json.RawMessage{}
	for k, v := range cfg.MCP {
		all[k] = v
	}
	if p, ok := cfg.Projects[project]; ok {
		for k, v := range p.MCP {
			all[k] = v
		}
	}
	var out []Server
	for name, raw := range all {
		var s struct {
			Command string `json:"command"`
			URL     string `json:"url"`
		}
		json.Unmarshal(raw, &s)
		prog := filepath.Base(s.Command)
		if prog == "." || prog == "" {
			prog = "web address"
		}
		out = append(out, Server{Source: source, Name: name, Program: prog})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// KeepImports saves the items the person chose: notes into Brain and documents into Documents. An item that is kept
// already is not saved twice. It returns how many were new.
func (e *Engine) KeepImports(ctx context.Context, r *Repo, author string, items []Import) (int, error) {
	kept := 0
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return kept, err
		}
		if it.Kind == "document" {
			same, err := e.List(ctx, r, Docs, "", map[string]string{"title": it.Title, "state": "kept"})
			if err != nil {
				return kept, err
			}
			if len(same) > 0 {
				continue
			}
			if _, err := e.SaveDoc(ctx, r, "", it.Title, it.Body); err != nil {
				return kept, fmt.Errorf("%s: %w", it.Title, err)
			}
			kept++
			continue
		}
		same, err := e.List(ctx, r, Notes, "", map[string]string{"title": it.Title, "state": "kept"})
		if err != nil {
			return kept, err
		}
		if len(same) > 0 {
			continue
		}
		if _, err := e.Remember(ctx, r, author, it.Kind, it.Title, it.Body, nil); err != nil {
			return kept, fmt.Errorf("%s: %w", it.Title, err)
		}
		kept++
	}
	return kept, nil
}
