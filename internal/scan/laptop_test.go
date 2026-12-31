package scan

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLaptop(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	w := func(p, s string) {
		p = filepath.Join(home, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o600)
	}
	key := func(cipher string) string {
		return "-----BEGIN OPENSSH PRIVATE KEY-----\n" + base64.StdEncoding.EncodeToString([]byte("openssh-key-v1\x00\x00\x00\x00"+string(rune(len(cipher)))+cipher+"\x00\x00\x00\x04none")) + "\n-----END OPENSSH PRIVATE KEY-----\n"
	}
	w(".npm-global/lib/node_modules/left/package.json", `{"name":"left","version":"1.0.0"}`)
	w(".npm-global/lib/node_modules/@a/b/package.json", `{"name":"@a/b","version":"2.0.0"}`)
	w(".vscode/extensions/x.y-1/package.json", `{"name":"y","publisher":"x","version":"1.0.0"}`)
	w(".ssh/id_open", key("none"))
	w(".ssh/id_shut", key("aes256-ctr"))
	w(".ssh/id_shut.pub", "ssh-ed25519 AAAA")
	w(".npmrc", "//registry.npmjs.org/:_authToken=npm_thevalue\n")
	w(".cursor/mcp.json", `{"mcpServers":{"new":{"command":"npx","args":["-y","some-server@latest"]},"fixed":{"command":"npx","args":["-y","@s/server@1.2.3"]},"far":{"url":"http://example.com/mcp"}}}`)
	w("Library/Application Support/Google/Chrome/Default/Extensions/abc/1/manifest.json", `{"name":"Spy","host_permissions":["<all_urls>"]}`)
	w("Library/Application Support/Google/Chrome/Default/Extensions/def/1/manifest.json", `{"name":"Fine","update_url":"https://clients2.google.com/service/update2/crx","permissions":["storage"]}`)
	run := func(ctx context.Context, name string, a ...string) (string, error) {
		return map[string]string{"fdesetup": "FileVault is Off.", "spctl": "assessments enabled"}[name], nil
	}
	look := func(ctx context.Context, l []Package) (out []Verdict, err error) {
		for _, p := range l {
			if p.Eco == "VSCode" && p.Name == "x.y" || p.Name == "left" {
				out = append(out, Verdict{Package: p, IDs: []string{"MAL-1"}, Bad: p.Eco == "VSCode"})
			}
		}
		return
	}
	x := LookAtLaptop(context.Background(), home, root, run, look)
	var all []string
	for _, s := range x.Spots {
		all = append(all, s.Level+" "+s.Name+" "+s.Where+" "+s.Fix)
	}
	got := strings.Join(all, "\n")
	want := []string{"sure x.y 1.0.0 is known to do harm", "look left 1.0.0 has known holes", "An SSH key has no password ~/.ssh/id_open", "publish npm packages lies open", "The AI tool new fetches", "sure The AI tool far", "look Spy reads every page"}
	if runtime.GOOS == "darwin" {
		want = append(want, "sure The disk is not encrypted")
	}
	for _, s := range want {
		if !strings.Contains(got, s) {
			t.Errorf("missing %q in\n%s", s, got)
		}
	}
	for _, s := range []string{"id_shut", "fixed", "Fine", "thevalue", home} {
		if strings.Contains(got, s) {
			t.Errorf("%q does not belong in\n%s", s, got)
		}
	}
	if x.Programs != 2 || x.Editors != 1 || x.Browsers != 2 || x.Servers != 3 || !x.Asked {
		t.Errorf("%+v", x)
	}
}
