package runner

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"revlock/internal/config"
)

// TestGuardedContainer needs Docker or Podman and the image, and is skipped without them.
func TestGuardedContainer(t *testing.T) {
	if os.Getenv("REVLOCK_DOCKER_TEST") == "" {
		t.Skip("set REVLOCK_DOCKER_TEST=1 to try it with a real container")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cfg, err := config.Parse([]byte("[project]\nname='x'\n[runner]\nimage='golang:1-alpine'\n[[check]]\nname='a'\nrun='true'\n"))
	if err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "f"), []byte("x"), 0o644)
	sb, err := Start(ctx, cfg, "test", src)
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Close()
	run := func(s string) (int, string) {
		var b bytes.Buffer
		c, err := sb.Exec(ctx, s, &b)
		if err != nil {
			t.Fatal(err)
		}
		return c, b.String()
	}
	if c, out := run("apk add --no-cache git && go install golang.org/x/tools/cmd/stringer@latest"); c != 0 {
		t.Fatal("packages do not install:", out)
	}
	for _, u := range []string{"http://example.com", "https://example.org"} {
		c, out := run("wget -T5 -O- " + u)
		if c == 0 {
			t.Fatal("reached a host that is not allowed:", out)
		}
		t.Log(u, out)
	}
	if c, out := run("printf 'machine' | git clone -q https://github.com/octocat/Hello-World /tmp/x"); c == 0 {
		t.Fatal("reached a code host:", out)
	}
	if c, out := run("unset http_proxy https_proxy; wget -T5 -qO- http://1.1.1.1"); c == 0 {
		t.Fatal("got around the proxy:", out)
	}
	if !slices.Contains(sb.Blocked(), "example.com") || !slices.Contains(sb.Blocked(), "github.com") {
		t.Fatal(sb.Blocked())
	}
	_, out := run("grep -E 'NoNewPrivs|CapEff' /proc/1/status; cat /sys/fs/cgroup/memory.max /sys/fs/cgroup/pids.max; mount -t tmpfs x /mnt 2>&1 || true")
	if !strings.Contains(out, "NoNewPrivs:\t1") || !strings.Contains(out, "4096") || strings.HasPrefix(out, "max") {
		t.Fatal(out)
	}
	t.Log(out)
}
