package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func home(t *testing.T) string {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("PATH", "/usr/bin:/bin") // never the real claude
	return h
}

func TestConnectKeepsEverythingElse(t *testing.T) {
	h := home(t)
	l := list(h)
	files := map[string][]string{
		"claude": {"", "{}", `{"mcpServers":{}}`, "{\n  \"numStartups\": 5,\n  \"mcpServers\": {\n    \"other\": { \"command\": \"x\" }\n  }\n}\n", `{"a":{"mcpServers":{"revlock":1}},"b":"}{\"/*"}`},
		"cursor": {"{\n  // mine\n  \"mcpServers\": {\n    /* one */ \"a\": {\"url\": \"https://x.y/z\"}, // two\n  },\n}\n", "\xEF\xBB\xBF{\"x\": [1, {\"y\": []}]}"},
		"vscode": {"{\n\t\"inputs\": [],\n\t\"servers\": {}\n}"}, "opencode": {"{\"$schema\":\"https://opencode.ai/config.json\"}"}, "gemini": {"{\"theme\":\"x\"}"}, "windsurf": {"{}"}, "claude-desktop": {"{\"preferences\":{\"a\":true}}"},
		"codex": {"", "model = \"x\"\n\n[mcp_servers.node]\ncommand = \"n\"\n\n[projects.\"/a\"]\ntrust_level = \"trusted\"\n", "# note\r\nx = 1\r\n"}, "grok": {"[mcp_servers]\n[mcp_servers.a]\ncommand = \"a\"\n"},
	}
	for _, a := range l {
		for _, s := range files[a.ID] {
			os.MkdirAll(filepath.Dir(a.File), 0o755)
			os.WriteFile(a.File, []byte(s), 0o640)
			got, err := Connect(context.Background(), a.ID, `/Apps/my "x"/revlock`)
			if err != nil || !got.Connected || !got.Stale {
				t.Errorf("%s %q: %v %+v", a.ID, s, err, got)
				continue
			}
			b, _ := os.ReadFile(a.File)
			if a.ID == "cursor" && strings.Contains(s, "mine") && (!strings.Contains(string(b), "// mine") || !strings.Contains(string(b), "// two")) {
				t.Errorf("comments were lost: %s", b)
			}
			if st, _ := os.Stat(a.File); st.Mode().Perm() != 0o640 {
				t.Errorf("%s: mode %v", a.ID, st.Mode())
			}
			if _, err := Connect(context.Background(), a.ID, "/bin/sh"); err != nil { // moved program
				t.Errorf("%s again: %v", a.ID, err)
			}
			b, _ = os.ReadFile(a.File)
			if got, _ := find(a.ID); got.Stale || strings.Count(string(b), "/bin/sh") != 1 {
				t.Errorf("%s: not updated: %s", a.ID, b)
			}
			if got, err := Disconnect(context.Background(), a.ID); err != nil || got.Connected {
				t.Errorf("%s off: %v", a.ID, err)
			}
			b, _ = os.ReadFile(a.File)
			x, _ := a.parse([]byte(s))
			y, err := a.parse(b)
			if o, _ := dig(y, a.at...).(map[string]any); len(o) == 0 {
				delete(y, a.at[0])
			}
			if o, _ := dig(x, a.at...).(map[string]any); len(o) == 0 {
				delete(x, a.at[0])
			}
			if err != nil || len(x) != len(y) {
				t.Errorf("%s: %q became %q", a.ID, s, b)
			}
		}
	}
}

func TestBrokenSettingsAreLeftAlone(t *testing.T) {
	h := home(t)
	for id, s := range map[string]string{"cursor": "{ not json", "codex": "= nope", "gemini": `{"mcpServers": []}`, "windsurf": `[]`} {
		for _, a := range list(h) {
			if a.ID != id {
				continue
			}
			os.MkdirAll(filepath.Dir(a.File), 0o755)
			os.WriteFile(a.File, []byte(s), 0o644)
			if _, err := Connect(context.Background(), id, "/bin/sh"); err == nil {
				t.Errorf("%s: %q was edited", id, s)
			}
			if b, _ := os.ReadFile(a.File); string(b) != s {
				t.Errorf("%s: %q became %q", id, s, b)
			}
		}
	}
}

func TestMemoryHooksKeepTheRest(t *testing.T) {
	h := home(t)
	p := filepath.Join(h, ".claude", "settings.json")
	for _, s := range []string{"", "{}\n", "{\n  \"model\": \"opus\"\n}\n", "{\n  // mine\n  \"hooks\": {\n    \"SessionStart\": [ { \"hooks\": [ { \"type\": \"command\", \"command\": \"echo hi\" } ] } ],\n    \"Stop\": []\n  },\n  \"x\": 1\n}\n", `{"hooks":{"PreCompact":[]}}`} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o640)
		for range 2 {
			if err := Remember("/a b/revlock", true); err != nil || !Remembers() {
				t.Fatalf("%q: %v", s, err)
			}
		}
		b, _ := os.ReadFile(p)
		if strings.Count(string(b), "recall --hook") != 1 || strings.Count(string(b), "recall --before") != 1 || strings.Contains(s, "echo hi") && !strings.Contains(string(b), "echo hi") || strings.Contains(s, "// mine") && !strings.Contains(string(b), "// mine") {
			t.Fatalf("%s", b)
		}
		if err := Remember("/a b/revlock", false); err != nil || Remembers() {
			t.Fatalf("%q: %v", s, err)
		}
		if b, _ = os.ReadFile(p); strings.Contains(s, "echo hi") && !strings.Contains(string(b), "echo hi") || strings.Contains(string(b), "revlock") {
			t.Fatalf("%s", b)
		}
	}
	os.WriteFile(p, []byte(`{"hooks": 5}`), 0o640)
	if err := Remember("/r", true); err == nil {
		t.Fatal("changed settings it does not understand")
	}
}
