package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChat(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("REVLOCK_HOME", filepath.Join(home, ".revlock"))
	t.Setenv("REVLOCK_PROJECTS", filepath.Join(home, "Revlock"))
	ctx := context.Background()
	e, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.DB.Close()
	call := func(grant, tool string, args map[string]any) (string, error) {
		b, _ := json.Marshal(args)
		s, _, err := e.Chat(ctx, ChatCall{Tool: tool, Args: string(b), Client: "ChatGPT", Grant: grant})
		return s, err
	}
	ok := func(grant, tool string, args map[string]any) string {
		t.Helper()
		s, err := call(grant, tool, args)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	refuse := func(why, grant, tool string, args map[string]any) {
		t.Helper()
		if s, err := call(grant, tool, args); err == nil {
			t.Fatalf("%s was accepted: %s", why, s)
		}
	}
	type m = map[string]any
	file := func(p, c string) []m { return []m{{"path": p, "content": c}} }

	for _, p := range []string{".git/config", "a/.GIT/x", ".git./x", "GIT~1/x", "revlock.toml", "Revlock.TOML", "", "a/"} {
		refuse("path "+p, "g1", "project_send", m{"name": "bad", "files": file(p, "x")})
	}
	if l, _ := os.ReadDir(filepath.Join(home, "Revlock")); len(l) != 0 {
		t.Fatal("a refused call left a folder behind")
	}
	ok("g1", "project_send", m{"name": "todo", "files": file("a.js", "one\n")})
	refuse("the same name from another chat", "g2", "project_send", m{"name": "todo", "files": file("b.js", "x")})
	ok("g1", "project_send", m{"name": "todo", "files": file("../../b.js", "two\n"), "done": true})
	dir := filepath.Join(home, "Revlock", "todo")
	if b, _ := os.ReadFile(filepath.Join(dir, "b.js")); string(b) != "two\n" {
		t.Fatal("a path left the project folder or got lost")
	}

	// From here on the project is a normal one: changes go next to it, not into it.
	ok("g1", "project_send", m{"project": "todo", "files": []m{{"path": "a.js", "find": "one", "replace": "1"}}})
	if b, _ := os.ReadFile(filepath.Join(dir, "a.js")); string(b) != "one\n" {
		t.Fatal("a chat changed the main folder")
	}
	if s := ok("g1", "project_read", m{"project": "todo", "paths": []string{"a.js"}}); !strings.Contains(s, "1\n") {
		t.Fatal("the chat does not see its own work: " + s)
	}
	if s := ok("g2", "project_read", m{"project": "todo", "paths": []string{"a.js"}}); !strings.Contains(s, "one") {
		t.Fatal("another chat sees unfinished work: " + s)
	}
	refuse("text that is not there", "g1", "project_send", m{"project": "todo", "files": []m{{"path": "a.js", "find": "one", "replace": "2"}}})

	// Links must not lead out of the project, and files outside git stay private.
	os.WriteFile(filepath.Join(home, "secret"), []byte("s3cret"), 0o600)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("KEY=s3cret"), 0o600)
	os.Symlink(home, filepath.Join(dir, "out"))
	if err := chatWrite(dir, []chatFile{{Path: "out/secret", Delete: true}}); err == nil {
		t.Fatal("wrote through a link")
	}
	if s := ok("g1", "project_read", m{"project": "todo", "paths": []string{".env", "out/secret", "../../secret"}}); strings.Contains(s, "s3cret") {
		t.Fatal("read a private file")
	}

	r, err := e.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetChat(ctx, r, false); err != nil {
		t.Fatal(err)
	}
	refuse("a project that is switched off", "g1", "project_files", m{"project": "todo"})
	refuse("a project that is switched off", "g1", "issue_create", m{"project": "todo", "title": "x"})
	refuse("an unknown tool", "g1", "release_ship", m{})
}

// Finished work from a chat waits for a person even when everything else goes in by itself.
func TestChatWorkNeverLandsAlone(t *testing.T) {
	e := machine(t)
	r := laneProject(t, e)
	ctx := context.Background()
	if err := e.SetPrefs(ctx, r, Prefs{Autoland: true}); err != nil {
		t.Fatal(err)
	}
	for _, via := range []string{"chat", ""} {
		l, _, err := e.WorkStart(ctx, r, WorkOpts{Agent: "a", Session: "s" + via, Title: "Add file " + via})
		if err != nil {
			t.Fatal(err)
		}
		e.setLane(ctx, r, l, map[string]string{"via": via})
		os.WriteFile(filepath.Join(l.Path, "new"+via+".txt"), []byte("x"), 0o644)
		lr, err := e.Open(ctx, l.Path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := chatCommit(ctx, lr.G, "x"); err != nil {
			t.Fatal(err)
		}
		if l, err = e.Lane(ctx, r, l.ID); err != nil {
			t.Fatal(err)
		}
		if l, err = e.WorkFinish(ctx, r, l, "", "mcp"); err != nil || l.State != laneReady {
			t.Fatal(l.State, l.Message, err)
		}
		for range 3 {
			if err := e.Tend(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		if l, err = e.Lane(ctx, r, l.ID); err != nil || (l.State == laneReady) != (via == "chat") {
			t.Fatalf("via %q ended as %s, %v", via, l.State, err)
		}
	}
}

func TestFirstCheckRuns(t *testing.T) {
	e := machine(t)
	r := laneProject(t, e)
	// FirstCheck itself refuses to work outside a container, so this uses the same call with the test's runner.
	if _, err := e.Check(context.Background(), r, "ui", nil, nil); err != nil {
		t.Fatal(err)
	}
}
