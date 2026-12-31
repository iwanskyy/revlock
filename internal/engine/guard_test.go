package engine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"revlock/internal/scan"
)

func TestGuardReadsTheCommand(t *testing.T) {
	for _, c := range []struct {
		line     string
		names    string
		installs bool
	}{
		{"npm install left-pad@1.3.0 -D", "left-pad@1.3.0", true},
		{"npm i", "", true},
		{"npm run build", "", false},
		{"npx --yes cowsay moo", "cowsay", true},
		{"pnpm dlx create-app x", "create-app", true},
		{"yarn", "", true},
		{"yarn test", "", false},
		{"pip install -U requests==2.0", "requests==2.0", true},
		{"uv pip install flask", "flask", true},
		{"pip list", "", false},
		{"pip install -t vendor --index-url https://x.example/s flask", "flask", true},
		{"npm --prefix web install left-pad", "left-pad", true},
	} {
		f := strings.Fields(c.line)
		n, ok, _ := guardNamed(f[0], f[1:])
		if ok != c.installs || strings.Join(n, " ") != c.names {
			t.Error(c.line, n, ok)
		}
	}
	if p, ok := spec("npm", "@a/b@npm:real-one@2.0.0"); !ok || p.Name != "real-one" || p.Version != "2.0.0" {
		t.Error(p, ok)
	}
	if _, ok := spec("npm", "./local"); ok {
		t.Error("a folder is not on any list")
	}
}

// The dry look must never run or install anything by itself.
func TestGuardOnlyLooksWhereThatIsSafe(t *testing.T) {
	for line, want := range map[string]bool{
		"install left-pad": true, "i -D x": true, "ci": true,
		"exec cowsay": false, "x cowsay": false, "dlx a": false, "install -g x": false, "i -Dg x": false,
		"install --global x": false, "install --location=global x": false, "install --prefix /tmp x": false, "install x -- --y": false,
	} {
		if mayWorkOut(strings.Fields(line)) != want {
			t.Error(line)
		}
	}
}

func TestGuard(t *testing.T) {
	e, _, _ := two(t)
	was, wasLatest, wasAlong := lookUp, latest, comesAlong
	defer func() { lookUp, latest, comesAlong = was, wasLatest, wasAlong }()
	lookUp = func(_ context.Context, l []scan.Package) (v []scan.Verdict, _ error) {
		for _, p := range l {
			if p.Name == "deep-evil" {
				v = append(v, scan.Verdict{Package: p, Bad: true})
			}
		}
		return
	}
	latest = func(context.Context, string, string) (string, error) { return "1.0.0", nil }
	comesAlong = func(context.Context, string, string, string, []string) ([]scan.Package, bool) {
		return []scan.Package{{Eco: "npm", Name: "deep-evil", Version: "6.6.6"}}, true
	}
	x, err := e.Guard(t.Context(), "npm", "npm", t.TempDir(), []string{"install", "nice"})
	if err != nil || !slices.Equal(x.Bad, []string{"deep-evil@6.6.6"}) || x.Checked != 2 {
		t.Fatal(x, err)
	}
	if x, _ := e.Guard(t.Context(), "npm", "npm", t.TempDir(), []string{"test"}); x.Checked != 0 {
		t.Fatal(x)
	}
}

func TestGuardOnOff(t *testing.T) {
	e, _, _ := two(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	rc := filepath.Join(home, ".zshrc")
	os.WriteFile(rc, []byte("alias a=b\n"), 0o644)
	if _, err := e.SetGuard(true, "/opt/revlock"); err != nil || !e.GuardOn() {
		t.Fatal(err)
	}
	if _, err := e.SetGuard(true, "/opt/revlock"); err != nil { // twice adds one line
		t.Fatal(err)
	}
	b, _ := os.ReadFile(rc)
	if strings.Count(string(b), guardMark) != 1 || !strings.HasPrefix(string(b), "alias a=b\n") {
		t.Fatal(string(b))
	}
	// A second guard, of another data folder, is not taken for the tool itself.
	other, real := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(other, "npm"), []byte(guardHead+"exit 1\n"), 0o755)
	os.WriteFile(filepath.Join(real, "npm"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", e.guardDir()+string(os.PathListSeparator)+other+string(os.PathListSeparator)+real)
	if p, err := e.RealTool("npm"); err != nil || p != filepath.Join(real, "npm") {
		t.Fatal(p, err)
	}
	if _, err := e.SetGuard(false, ""); err != nil || e.GuardOn() {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(rc); string(b) != "alias a=b\n" {
		t.Fatalf("%q", b)
	}
}
