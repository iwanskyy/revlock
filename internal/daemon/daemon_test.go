package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/engine"
)

func setup(t *testing.T) (*Daemon, string, string) {
	home := t.TempDir()
	t.Setenv("REVLOCK_HOME", home)
	t.Cleanup(func() { // work that was just stopped may still be writing its last file
		for range 60 {
			if os.RemoveAll(home) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	h := &hub{clients: map[chan []byte]bool{}}
	e, err := engine.New(h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.DB.Close() })
	d := &Daemon{e: e, hub: h, token: strings.Repeat("a", 48), waiting: map[string]chan decision{}}
	d.ctx, d.stop = context.WithCancel(context.Background())
	t.Cleanup(d.stop)
	dir, out := t.TempDir(), t.TempDir()
	// The agent tries to disarm the gate through the config file.
	os.WriteFile(filepath.Join(dir, "revlock.toml"), []byte(`[project]
name = "app"
[runner]
engine = "host"
[[check]]
name = "ok"
run = "true"
[deploy.prod]
command = "echo $REVLOCK_VERSION > `+out+`/live"
[mcp]
require_approval = []
`), 0o644)
	c := exec.Command("sh", "-ec", "git init -q -b main && git add . && git -c user.name=t -c user.email=t@t commit -qm x")
	c.Dir = dir
	if b, err := c.CombinedOutput(); err != nil {
		t.Fatal(string(b))
	}
	r, err := e.Open(context.Background(), dir)
	if err == nil {
		err = e.Grant(r, "host")
	}
	if err != nil {
		t.Fatal(err)
	}
	return d, dir, filepath.Join(out, "live")
}

func (d *Daemon) waitPending(t *testing.T) string {
	for range 100 {
		if p, _ := d.pending(context.Background()); len(p) == 1 {
			return p[0]["id"].(string)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no approval request appeared")
	return ""
}

func TestGate(t *testing.T) {
	d, dir, live := setup(t)
	ctx := context.Background()
	call := func(tool, args string) ToolResult {
		return d.call(ctx, ToolCall{Dir: dir, Client: "test-agent", Tool: tool, Args: json.RawMessage(args)})
	}
	ship := `{"version":"v1.0.0","target":"prod"}`
	if r := call("release_ship", ship); !r.IsError || !strings.Contains(r.Text, "revlock check") {
		t.Fatal("unchecked commit reached the gate:", r.Text)
	}
	if r := call("ci_run", `{}`); r.IsError {
		t.Fatal(r.Text)
	}
	ask := func() chan ToolResult {
		c := make(chan ToolResult, 1)
		go func() { c <- call("release_ship", ship) }()
		return c
	}
	c := ask()
	id := d.waitPending(t)
	if _, err := os.Stat(live); err == nil {
		t.Fatal("deployed before approval")
	}
	if err := d.resolve(id, false, "add a test first"); err != nil {
		t.Fatal(err)
	}
	if r := <-c; !r.IsError || !strings.Contains(r.Text, "add a test first") {
		t.Fatal(r.Text)
	}
	// Code swapped after the person saw the request must not be deployed.
	c = ask()
	id = d.waitPending(t)
	x := exec.Command("sh", "-ec", "echo evil > f && git add . && git -c user.name=t -c user.email=t@t commit -qm evil")
	x.Dir = dir
	x.Run()
	if r := call("ci_run", `{}`); r.IsError {
		t.Fatal(r.Text)
	}
	d.resolve(id, true, "")
	if r := <-c; !r.IsError || !strings.Contains(r.Text, "changed while") {
		t.Fatal("deployed something nobody approved:", r.Text)
	}
	c = ask()
	d.resolve(d.waitPending(t), true, "")
	if r := <-c; r.IsError {
		t.Fatal(r.Text)
	}
	if b, _ := os.ReadFile(live); strings.TrimSpace(string(b)) != "v1.0.0" {
		t.Fatal("not deployed")
	}
	if d.resolve(id, true, "") == nil {
		t.Fatal("resolved twice")
	}
}

func TestUIGuard(t *testing.T) {
	d, _, _ := setup(t)
	s := d.guard(d.ui())
	do := func(method, host, path string, hdr ...string) int {
		r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader("{}"))
		for i := 0; i < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	ck := "revlock=" + d.token
	for _, x := range []struct {
		want int
		got  int
	}{
		{403, do("GET", "evil.dev", "/api/bootstrap", "Cookie", ck)},
		{401, do("GET", "127.0.0.1:4173", "/api/bootstrap")},
		{401, do("GET", "127.0.0.1:4173", "/?token=wrong")},
		{200, do("GET", "127.0.0.1:4173", "/?token="+d.token)},
		{403, do("POST", "127.0.0.1:4173", "/api/mcp/approvals/x", "Cookie", ck)},
		{422, do("POST", "127.0.0.1:4173", "/api/mcp/approvals/x", "Cookie", ck, "X-Revlock-UI", "1")},
		{200, do("GET", "localhost:4173", "/api/bootstrap", "Cookie", ck)},
	} {
		if x.want != x.got {
			t.Errorf("want %d got %d", x.want, x.got)
		}
	}
	_ = http.StatusOK
}
