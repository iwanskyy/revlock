package engine

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// A start for somebody who has an idea and no project yet: few files, nothing to install, and tests that pass.

//go:embed starters
var starters embed.FS

type starter struct{ run, image, check string }

var starts = map[string]starter{
	"site":  {"Open index.html in a browser.", "node:24-slim", "npm test"},
	"app":   {"Run `npm start`, then open http://localhost:3000.", "node:24-slim", "npm test"},
	"tool":  {"Run `python3 main.py README.md`.", "python:3-slim", "python -m unittest"},
	"api":   {"Run `go run .`, then open http://localhost:3000/hello/you.", "golang:1-alpine", "go vet ./... && go test ./..."},
	"empty": {},
}

// Begin makes a new project of one kind and saves its first version. The idea goes into README.md, where people and
// AI tools read it first.
func (e *Engine) Begin(ctx context.Context, kind, name, idea string, step Step) (*Imported, error) {
	s, ok := starts[kind]
	if !ok {
		return nil, errors.New("choose what kind of project it is")
	}
	if name = strings.Join(strings.Fields(name), " "); name == "" {
		return nil, errors.New("give the project a name")
	}
	if len([]rune(name)) > 60 {
		return nil, errors.New("choose a shorter name, up to 60 characters")
	}
	if step == nil {
		step = func(string) {}
	}
	step("Making the first files")
	dir, err := e.newDir(name)
	if err != nil {
		return nil, err
	}
	im, err := e.fill(ctx, dir, kind, name, idea, s, step)
	if err != nil {
		os.RemoveAll(dir) // made above
		return nil, err
	}
	return im, nil
}

func (e *Engine) fill(ctx context.Context, dir, kind, name, idea string, s starter, step Step) (*Imported, error) {
	slug := strings.ToLower(filepath.Base(dir))
	if slug[0] < 'a' || slug[0] > 'z' {
		slug = "app-" + slug
	}
	put := func(p, text string) error {
		at := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			return err
		}
		return os.WriteFile(at, []byte(text), 0o644)
	}
	if kind != "empty" {
		root := path.Join("starters", kind)
		err := fs.WalkDir(starters, root, func(p string, x fs.DirEntry, err error) error {
			if err != nil || x.IsDir() {
				return err
			}
			b, err := starters.ReadFile(p)
			if err != nil {
				return err
			}
			var safe string
			if strings.HasSuffix(p, ".html") {
				safe = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(name)
			} else {
				safe = strings.NewReplacer(`"`, "", `\`, "").Replace(name)
			}
			// Go files carry .txt here, so that they are not part of Revlock itself.
			return put(strings.TrimSuffix(strings.TrimPrefix(p, root+"/"), ".txt"), strings.NewReplacer("{{name}}", safe, "{{slug}}", slug).Replace(string(b)))
		})
		if err != nil {
			return nil, err
		}
		q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
		if err := put("revlock.toml", fmt.Sprintf("[project]\nname = %s\ndefault_branch = \"main\"\n\n[runner]\nimage = %s\ntimeout = \"10m\"\n\n[[check]]\nname = \"test\"\nrun = %s\n", q(filepath.Base(dir)), q(s.image), q(s.check))); err != nil {
			return nil, err
		}
	}
	about := strings.TrimSpace(idea)
	if about == "" {
		about = "Say here in a few sentences what this is and who it is for."
	}
	text := "# " + name + "\n\n" + about + "\n"
	if s.run != "" {
		text += "\n## See it\n\n" + s.run + "\n\n## Test it\n\n" + "Run `" + s.check + "`. Revlock does the same for every change.\n"
	}
	if err := put("README.md", text); err != nil {
		return nil, err
	}
	im, err := e.setUp(ctx, dir, true, nil, step)
	if im != nil {
		im.Wrote = true // there is something to check
	}
	return im, err
}
