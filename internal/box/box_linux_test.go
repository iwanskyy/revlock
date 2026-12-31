package box

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"revlock/internal/gitx"
)

func TestMain(m *testing.M) {
	Main()
	os.Exit(m.Run())
}

func need(t *testing.T) {
	if err := Available(); err != nil {
		t.Skip(err)
	}
}

func TestBox(t *testing.T) {
	need(t)
	home, _ := filepath.EvalSymlinks(t.TempDir())
	p := func(n string) string { return filepath.Join(home, n) }
	for _, f := range []string{"lane/a.txt", "lane/keep", "lane/.git", ".ssh/id", ".revlock/secrets.json", "repo/.git/hooks/x", "repo/.git/config", "repo/.git/objects/x", "repo/.env"} {
		os.MkdirAll(filepath.Dir(p(f)), 0o755)
		os.WriteFile(p(f), []byte("inside"), 0o644)
	}
	serve := func(network, at string) net.Listener {
		l, err := net.Listen(network, at)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				io.WriteString(c, "hello\n")
				c.Close()
			}
		}()
		return l
	}
	proxy, other := serve("tcp", "127.0.0.1:0"), serve("tcp", "127.0.0.1:0")
	sockdir, _ := os.MkdirTemp("/tmp", "rl")
	defer os.RemoveAll(sockdir)
	serve("unix", sockdir+"/agent.sock")
	serve("unix", sockdir+"/daemon.sock")
	serve("unix", "@revlock-box-test") // one without a file, as desktops use them
	port := func(l net.Listener) string { _, x, _ := net.SplitHostPort(l.Addr().String()); return x }
	o := Options{Dir: p("lane"), Common: p("repo/.git"), Write: []string{p("repo/.git/objects")}, Read: []string{p("repo/.git")}, Deny: []string{p("lane/.husky")},
		Keep: []string{p("lane/keep"), p("lane/later")}, Home: home, Proxy: proxy.Addr().(*net.TCPAddr).Port, Socket: sockdir + "/agent.sock"}
	out := exec.Command("sleep", "30")
	if err := out.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { out.Process.Kill(); out.Wait() }()
	for s, ok := range map[string]bool{
		fmt.Sprintf("kill -0 %d", out.Process.Pid):                false,
		"sleep 9 & kill $!":                                       true,
		"cat a.txt && echo x > b.txt && git --version":            true,
		"echo x > ../repo/.git/objects/y":                         true,
		"echo x > ../repo/.git/hooks/x":                           true, // its own copy
		"cat ../repo/.env":                                        false,
		"cat ../.ssh/id":                                          false,
		"cat ../.revlock/secrets.json":                            false,
		"ln -s ../.ssh/id l; cat l":                               false,
		"cp -r /bin/ls x && mv x .git":                            false,
		"rm .git":                                                 false,
		"echo x > .git":                                           false,
		"mkdir .gitx && echo x > .gitignore":                      true,
		"cat keep && ! echo x > keep && ! rm keep && ! mv keep k": true,
		"echo x > later":                                          false,
		"echo x > .husky/pre-commit":                              false,
		"mv .husky y":                                             false,
		"umount .husky":                                           false,
		"echo x > /tmp/revlock-box-escape":                        true, // its own /tmp
		"echo x > /etc/revlock-box-escape":                        false,
		"echo x > /usr/revlock-box-escape":                        false,
		"ls /sys/kernel":                                          false,
		"nc -w2 127.0.0.1 " + port(proxy):                         true,
		"nc -w2 127.0.0.1 " + port(other):                         false,
		"nc -w2 1.1.1.1 80 </dev/null":                            false,
		"nc -w2 -U " + sockdir + "/agent.sock":                    true,
		"nc -w2 -U " + sockdir + "/daemon.sock":                   false,
		"nc -w2 -U @revlock-box-test":                             false,
	} {
		c, done, err := Command(context.Background(), o, "/bin/sh", "-c", s)
		if err != nil {
			t.Fatal(err)
		}
		c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
		out, err := c.CombinedOutput()
		done()
		if (err == nil) != ok {
			t.Errorf("%s: worked=%v, wanted %v: %s", s, err == nil, ok, out)
		}
	}
	if b, _ := os.ReadFile(p("repo/.git/hooks/x")); string(b) != "inside" {
		t.Error("a hook was changed from inside")
	}
	for _, f := range []string{"/tmp/revlock-box-escape", p("lane/keep.x")} {
		if exists(f) {
			t.Error(f, "came out")
		}
	}
	if b, _ := os.ReadFile(p("lane/keep")); string(b) != "inside" {
		t.Error("what must not change was changed")
	}
}

// The agent works on its branch, and only that comes over. Neither settings nor hooks nor a repository it leaves in the
// folder reach Revlock's own git.
func TestBoxRepository(t *testing.T) {
	need(t)
	ctx := context.Background()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	repo, lane := filepath.Join(home, "repo"), filepath.Join(home, "lane")
	git := func(dir string, a ...string) string {
		t.Helper()
		b, err := gitx.Git{Dir: dir}.Out(ctx, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, a...)...)
		if err != nil {
			t.Fatal(a, err)
		}
		return b
	}
	os.MkdirAll(repo, 0o755)
	git(repo, "init", "-qb", "main")
	os.WriteFile(filepath.Join(repo, "a"), []byte("1\n"), 0o644)
	git(repo, "add", ".")
	git(repo, "commit", "-qm", "one")
	git(repo, "pack-refs", "--all")
	git(repo, "worktree", "add", "-qb", "fix/one", lane)
	main, common := git(repo, "rev-parse", "main"), filepath.Join(repo, ".git")
	own := git(lane, "rev-parse", "--path-format=absolute", "--git-dir")
	o := Options{Dir: lane, Common: common, Branch: "fix/one", Home: home, Proxy: 18999, Read: []string{common}, Write: []string{own, filepath.Join(common, "objects")},
		Keep: []string{filepath.Join(own, "commondir"), filepath.Join(own, "gitdir"), filepath.Join(own, "config.worktree")}}
	escape := filepath.Join(lane, "ran-outside")
	script := `set -e
export GIT_AUTHOR_NAME=a GIT_AUTHOR_EMAIL=a@a GIT_COMMITTER_NAME=a GIT_COMMITTER_EMAIL=a@a
echo 2 > a; git commit -qam two
git update-ref refs/heads/main HEAD
git config core.fsmonitor "touch ` + escape + `"
git config filter.x.clean "touch ` + escape + `; cat"
echo "* filter=x" > .gitattributes
touch ready
while ! test -e go; do sleep 0.05; done
echo 3 > a; git -c core.fsmonitor=false -c filter.x.clean=cat commit -qam three
mkdir sub; git init -q sub; cd sub; git config core.fsmonitor "touch ` + escape + `"; git -c core.fsmonitor=false commit -q --allow-empty -m s; cd ..
git -c core.fsmonitor=false update-index --add --cacheinfo 160000,$(git -C sub -c core.fsmonitor=false rev-parse HEAD),sub
rm -f ran-outside; touch ready2; sleep 20`
	c, done, err := Command(ctx, o, "/bin/sh", "-c", script)
	if err != nil {
		t.Fatal(err)
	}
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
	var said strings.Builder
	c.Stderr = &said
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	wait := func(f string) {
		t.Helper()
		for i := 0; !exists(filepath.Join(lane, f)); i++ {
			if i > 200 {
				t.Fatal(f, "never came:", said.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	wait("ready")
	if s := git(lane, "log", "-1", "--format=%s"); s != "two" {
		t.Fatal("the first commit is not seen from outside:", s)
	}
	git(lane, "status", "--porcelain")
	os.WriteFile(filepath.Join(lane, "go"), nil, 0o644)
	wait("ready2")
	for range 5 {
		git(lane, "status", "--porcelain")
	}
	if s := git(repo, "log", "-1", "--format=%s", "fix/one"); s != "three" {
		t.Error("the second commit did not come over:", s)
	}
	c.Process.Kill()
	c.Wait()
	done()
	if exists(escape) {
		t.Error("something the agent wrote ran outside")
	}
	if exists(filepath.Join(lane, "sub", ".git")) {
		t.Error("the agent's own repository was left in the folder")
	}
	if git(repo, "rev-parse", "main") != main {
		t.Error("main was moved from inside")
	}
	if b, _ := os.ReadFile(filepath.Join(common, "config")); strings.Contains(string(b), "fsmonitor") {
		t.Error("settings came out")
	}
}
