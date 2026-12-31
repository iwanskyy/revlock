package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var badName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Template detects the stack and writes a config that should pass as is.
func Template(r *Repo, mirror, host bool) string {
	has := func(n string) bool { _, err := os.Stat(filepath.Join(r.Path, n)); return err == nil }
	image, cache, steps := "alpine:3", []string{}, [][2]string{{"hello", "echo 'Replace this with your real checks'"}}
	switch {
	case has("go.mod"):
		image, cache = "golang:1-alpine", []string{"/go/pkg/mod", "/root/.cache/go-build"}
		steps = [][2]string{{"vet", "go vet ./..."}, {"test", "go test ./..."}, {"build", "go build ./..."}}
	case has("package.json"):
		// Debian, because many packages ship programs that do not run on Alpine, and some then hang without a word.
		image = "node:24-slim"
		cache = []string{"/root/.npm"}
		inst, runp := "npm install", "npm run "
		switch {
		case has("package-lock.json"):
			inst = "npm ci"
		case has("pnpm-lock.yaml"):
			inst, runp, cache = "npm install -g pnpm && pnpm install --frozen-lockfile", "pnpm run ", []string{"/root/.npm", "/root/.local/share/pnpm/store"}
		case has("yarn.lock"):
			inst, runp, cache = "yarn install --frozen-lockfile", "yarn run ", []string{"/usr/local/share/.cache/yarn"}
		case has("bun.lock") || has("bun.lockb"):
			image, inst, runp, cache = "oven/bun:1-slim", "bun install --frozen-lockfile", "bun run ", []string{"/root/.bun/install/cache"}
		}
		steps = [][2]string{{"install", inst}}
		if !host && usesWorkerd(r.Path) {
			steps = append([][2]string{{"certificates", "apt-get update -qq && apt-get install -y -qq --no-install-recommends ca-certificates"}}, steps...)
		}
		var p struct{ Scripts map[string]string }
		b, _ := os.ReadFile(filepath.Join(r.Path, "package.json"))
		json.Unmarshal(b, &p)
		for _, n := range []string{"lint", "typecheck", "test", "build"} {
			if s := p.Scripts[n]; s != "" && !strings.Contains(s, "no test specified") {
				steps = append(steps, [2]string{n, runp + n})
			}
		}
	case has("Cargo.toml"):
		image, cache = "rust:1-slim", []string{"/usr/local/cargo/registry", "target"}
		steps = [][2]string{{"test", "cargo test"}, {"build", "cargo build --release"}}
	case has("pyproject.toml") || has("requirements.txt"):
		image, cache = "python:3-slim", []string{"/root/.cache/pip"}
		inst := "pip install ."
		if has("requirements.txt") {
			inst = "pip install -r requirements.txt"
		}
		steps = [][2]string{{"install", inst + " pytest"}, {"test", "python -m pytest"}}
	}
	name := strings.Trim(badName.ReplaceAllString(filepath.Base(r.Path), "-"), "-._")
	if name == "" {
		name = "app"
	}
	branch := "main"
	ctx := context.Background()
	if h, err := r.G.Out(ctx, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil && strings.HasPrefix(h, "origin/") {
		branch = strings.TrimPrefix(h, "origin/")
	} else if _, err := r.G.Commit(ctx, "refs/heads/main"); err != nil {
		if b := r.G.Branch(ctx); b != "" {
			branch = b
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[project]\nname = %q\ndefault_branch = %q\n\n[runner]\n", name, branch)
	if host {
		b.WriteString("# Checks run directly on this machine, without isolation.\nengine = \"host\"\n")
	} else {
		fmt.Fprintf(&b, "image = %q\n", image)
		if len(cache) > 0 {
			q, _ := json.Marshal(cache)
			fmt.Fprintf(&b, "cache = %s\n", strings.ReplaceAll(string(q), ",", ", "))
		}
	}
	b.WriteString("timeout = \"10m\"\n")
	for _, s := range steps {
		fmt.Fprintf(&b, "\n[[check]]\nname = %q\nrun = %q\n", s[0], s[1])
	}
	b.WriteString(`
# Files built by a check can be kept for deploys and rollbacks:
# artifacts = ["dist/app"]

# [deploy.prod]
# command = "npx wrangler deploy"
# healthcheck = "https://example.com/health"
# healthcheck_timeout = "30s"

[mcp]
# Agents always need your approval to push, ship or roll back. Add more tools here if you like.
require_approval = []
ignore_diff_paths = ["*.lock", "package-lock.json", "pnpm-lock.yaml", "go.sum", "dist/*"]
`)
	if mirror {
		b.WriteString("\n[mirror.github]\nenabled = true\nremote = \"origin\"\npush_on_sync = true\npost_commit_status = true\nrequire_attestation = true\n")
	}
	return b.String()
}

// usesWorkerd tells whether the project brings Cloudflare's local runtime, which does not start without system certificates.
func usesWorkerd(dir string) bool {
	for _, f := range []string{"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			continue
		}
		for _, n := range []string{"workerd", "wrangler", "miniflare", "@cloudflare/vite-plugin"} {
			if bytes.Contains(b, []byte(n)) {
				return true
			}
		}
	}
	return false
}
