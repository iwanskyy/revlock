package engine

import (
	"strings"
	"testing"

	"revlock/internal/config"
)

func TestTemplateNode(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
		host  bool
		image string
		steps string
	}{
		{"plain", map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`, "package-lock.json": "{}"}, false, "node:24-slim", "install test"},
		{"workerd in the lock file", map[string]string{"package.json": `{"scripts":{"build":"vite build"}}`, "package-lock.json": `{"packages":{"node_modules/workerd":{}}}`}, false, "node:24-slim", "certificates install build"},
		{"wrangler without a lock file", map[string]string{"package.json": `{"devDependencies":{"wrangler":"4"}}`}, false, "node:24-slim", "certificates install"},
		{"bun", map[string]string{"package.json": `{}`, "bun.lock": `"workerd"`}, false, "oven/bun:1-slim", "certificates install"},
		{"never touches the person's own system", map[string]string{"package.json": `{"devDependencies":{"wrangler":"4"}}`}, true, "", "install"},
	} {
		dir := t.TempDir()
		write(t, dir, c.files)
		s := Template(&Repo{Path: dir}, false, c.host)
		cfg, err := config.Parse([]byte(s))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := []string{}
		for _, x := range cfg.Check {
			got = append(got, x.Name)
		}
		if strings.Join(got, " ") != c.steps || c.image != "" && cfg.Runner.Image != c.image {
			t.Fatalf("%s: %q %v", c.name, cfg.Runner.Image, got)
		}
	}
}
