package box

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBox(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	p := func(n string) string { return filepath.Join(home, n) }
	for _, f := range []string{"lane/a.txt", "lane/keep", ".ssh/id", ".revlock/secrets.json", "repo/.git/hooks/x", "repo/.git/objects/x", "repo/.env"} {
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
	port := func(l net.Listener) string { _, x, _ := net.SplitHostPort(l.Addr().String()); return x }
	o := Options{Dir: p("lane"), Write: []string{p("repo/.git/objects")}, Read: []string{p("repo/.git")}, Deny: []string{p("lane/.husky")}, Keep: []string{p("lane/keep")}, Home: home, Proxy: proxy.Addr().(*net.TCPAddr).Port, Socket: sockdir + "/agent.sock"}
	// A program outside must be safe from an agent that cleans up after itself.
	out := exec.Command("sleep", "30")
	if err := out.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { out.Process.Kill(); out.Wait() }()
	for s, ok := range map[string]bool{
		fmt.Sprintf("kill -0 %d", out.Process.Pid):       false,
		"sleep 9 & kill $!":                              true,
		"cat a.txt && echo x > b.txt && git --version":   true,
		"echo x > ../repo/.git/objects/y":                true,
		"cat ../repo/.git/hooks/x":                       true,
		"echo x > ../repo/.git/hooks/x":                  false,
		"cat ../repo/.env":                               false,
		"cat ../.ssh/id":                                 false,
		"cat ../.revlock/secrets.json":                   false,
		"ln -s ../.ssh/id l; cat l":                      false,
		"cp -r /bin/ls x && mv x .git":                   false,
		"mkdir -p sub/.GIT":                              false,
		"git init -q sub2":                               false,
		"mkdir .gitx && echo x > .gitignore":             true,
		"cat keep && ! echo x > keep":                    true,
		"mkdir .husky":                                   false,
		"echo x > /tmp/revlock-box-escape":               false,
		"nc -w2 127.0.0.1 " + port(proxy):                true,
		"nc -w2 127.0.0.1 " + port(other):                false,
		"nc -w2 1.1.1.1 80 </dev/null":                   false,
		"nc -w2 -U " + sockdir + "/agent.sock":           true,
		"nc -w2 -U " + sockdir + "/daemon.sock":          false,
		"osascript -e 'tell app \"Finder\" to activate'": false,
		"open -a Calculator":                             false,
		"launchctl submit -l app.revlock.t -- /bin/ls":   false,
	} {
		c, _, err := Command(context.Background(), o, "/bin/sh", "-c", s)
		if err != nil {
			t.Fatal(err)
		}
		c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
		out, err := c.CombinedOutput()
		if (err == nil) != ok {
			t.Errorf("%s: worked=%v, wanted %v: %s", s, err == nil, ok, out)
		}
	}
}
