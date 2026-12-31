package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Memory, instructions, skills and servers of the tools on this computer come into a project only when the person
// says so, and a password in any of them keeps that file out.
func TestImportsComeInWhenKept(t *testing.T) {
	ctx := context.Background()
	e := machine(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	sh(t, dir, "git init -q && echo a > README && git add -A && git commit -qm init")
	r := must[*Repo](t)(e.Open(ctx, dir))

	write := func(p, s string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mem := filepath.Join(home, ".claude", "projects", claudeFolder(r.Path), "memory")
	write(filepath.Join(mem, "MEMORY.md"), "- [Rule](rule.md)\n")
	write(filepath.Join(mem, "rule.md"), "---\nname: Keep each issue short\ndescription: under 300 words\ntype: feedback\n---\nWrite the why too.\n")
	write(filepath.Join(mem, "who.md"), "---\nname: Who reads\ntype: user\n---\nIndie founders.\n")
	write(filepath.Join(mem, "leak.md"), "---\nname: Token\ntype: reference\n---\nGITHUB_TOKEN=\"ghp_"+strings.Repeat("aB3", 12)+"\"\n")
	write(filepath.Join(home, ".claude", "CLAUDE.md"), "Answer in Polish.\n")
	write(filepath.Join(home, ".claude", "skills", "deploy", "SKILL.md"), "---\nname: deploy\ndescription: ship it\n---\nRun the checks first.\n")
	write(filepath.Join(home, ".claude.json"), `{"projects":{"`+r.Path+`":{"mcpServers":{"github":{"command":"/usr/bin/npx","args":["x","--token=TOPSECRET"],"env":{"K":"TOPSECRET"}}}}}}`)

	f, err := e.FindImports(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]string{}
	for _, it := range f.Items {
		titles[it.Title] = it.Kind
	}
	want := map[string]string{"Keep each issue short": "decision", "Who reads": "fact", "Claude Code: your instructions": "document", "Claude Code skill: deploy": "document"}
	for k, v := range want {
		if titles[k] != v {
			t.Fatalf("%q: kind %q, want %q; got %v", k, titles[k], v, titles)
		}
	}
	if _, ok := titles["Token"]; ok {
		t.Fatal("a note with a key was offered")
	}
	if len(f.Left) == 0 {
		t.Fatal("the note with a key was not named as left out")
	}
	if len(f.Servers) != 1 || f.Servers[0].Name != "github" || f.Servers[0].Program != "npx" {
		t.Fatalf("servers: %+v", f.Servers)
	}
	if b, _ := json.Marshal(f); strings.Contains(string(b), "TOPSECRET") {
		t.Fatal("a server's arguments or variables were read")
	}

	n, err := e.KeepImports(ctx, r, "person", f.Items)
	if err != nil || n != len(f.Items) {
		t.Fatalf("kept %d of %d: %v", n, len(f.Items), err)
	}
	if again, _ := e.KeepImports(ctx, r, "person", f.Items); again != 0 {
		t.Fatalf("saved %d items twice", again)
	}
	notes, _ := e.List(ctx, r, Notes, "", map[string]string{"state": "kept"})
	docs, _ := e.List(ctx, r, Docs, "", map[string]string{"state": "kept"})
	if len(notes) != 2 || len(docs) != 2 {
		t.Fatalf("%d notes and %d documents kept", len(notes), len(docs))
	}
}
