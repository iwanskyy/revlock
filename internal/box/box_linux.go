package box

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"revlock/internal/gitx"
)

// On Linux the box is made by bubblewrap, a small program that Flatpak uses too. Whatever is not listed is not there at
// all: the agent sees the system's programs, its own folder, and nothing of the home folder, of other processes or of
// the network. The one way out is a door that leads to Revlock's proxy.

func init() { gitx.Guard = guard }

const helper = "revlock-box-door"

var probed struct {
	sync.Mutex
	at  time.Time
	err error
}

// Available tries a box. Some systems do not let ordinary users make one, which only a try can tell.
func Available() error {
	probed.Lock()
	defer probed.Unlock()
	if time.Since(probed.at) < time.Minute {
		return probed.err
	}
	probed.at, probed.err = time.Now(), nil
	p, err := exec.LookPath("bwrap")
	if err != nil {
		probed.err = errors.New("to start agents safely, Revlock needs bubblewrap. Install it with your package manager, for example: sudo apt install bubblewrap")
		return probed.err
	}
	c := exec.Command(p, "--unshare-all", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--", "true")
	if b, err := c.CombinedOutput(); err != nil {
		probed.err = fmt.Errorf("bubblewrap is here, but the system does not let it make a sandbox: %s. On Ubuntu this is usually the setting kernel.apparmor_restrict_unprivileged_userns", strings.TrimSpace(string(b)))
	}
	return probed.err
}

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

func under(p, dir string) bool {
	return dir != "" && (p == dir || strings.HasPrefix(p, strings.TrimRight(dir, "/")+"/"))
}

type cell struct {
	o       Options
	private string // what the agent sees as the repository's own folder
	last    string // the branch as it was when both sides agreed
	pid     int
	mu      sync.Mutex
	users   int
}

var cells struct {
	sync.Mutex
	m map[string]*cell
}

// Command prepares a program in the box. The function it returns has to be called when the program has ended.
func Command(ctx context.Context, o Options, args ...string) (*exec.Cmd, func(), error) {
	if err := Available(); err != nil {
		return nil, nil, err
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	o.Dir, o.Home, o.Common = real(o.Dir), real(o.Home), realOr(o.Common)
	tmp, err := os.MkdirTemp("", "revlock-box-")
	if err != nil {
		return nil, nil, err
	}
	door := filepath.Join(tmp, "door")
	l, err := net.Listen("unix", door)
	if err != nil {
		os.RemoveAll(tmp)
		return nil, nil, err
	}
	go pipe(l, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(o.Proxy)))
	b := &cell{o: o}
	done := func() {
		l.Close()
		b.end()
		os.RemoveAll(tmp)
	}
	a := []string{"--unshare-all", "--die-with-parent", "--new-session", "--cap-drop", "ALL", "--hostname", "revlock", "--json-status-fd", "3"}
	add := func(s ...string) { a = append(a, s...) }
	for _, p := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/etc", "/opt", "/nix", "/home/linuxbrew"} {
		if to, err := os.Readlink(p); err == nil {
			add("--symlink", to, p)
		} else if exists(p) {
			add("--ro-bind", p, p)
		}
	}
	add("--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--tmpfs", "/run", "--symlink", "/run", "/var/run", "--dir", "/var/tmp", "--tmpfs", o.Home)
	bind := func(how, p string) {
		if p = real(p); !under(p, o.Common) { // the repository's own folder is put together below
			add(how, p, p)
		}
	}
	for _, p := range o.Read {
		if exists(p) {
			bind("--ro-bind", p)
		}
	}
	if o.Common != "" {
		if err := b.copyCommon(tmp); err != nil {
			done()
			return nil, nil, err
		}
		add("--bind", b.private, o.Common, "--bind", filepath.Join(o.Common, "objects"), filepath.Join(o.Common, "objects"))
		for _, p := range o.Write {
			if q := real(p); under(q, filepath.Join(o.Common, "worktrees")) && isDir(q) {
				add("--bind", q, q)
			}
		}
	}
	bind("--bind", o.Dir)
	for _, p := range o.Write {
		if exists(p) {
			bind("--bind", p)
		}
	}
	empty := filepath.Join(tmp, "empty")
	if err := os.WriteFile(empty, nil, 0o400); err != nil {
		done()
		return nil, nil, err
	}
	// What must not change is bound over itself: a mount can neither be written to nor renamed or replaced.
	for _, p := range append([]string{filepath.Join(o.Dir, ".git")}, o.Keep...) {
		if p = real(p); exists(p) {
			add("--ro-bind", p, p)
		} else if p != filepath.Join(o.Dir, ".git") && exists(filepath.Dir(p)) {
			add("--ro-bind", empty, p)
		}
	}
	writable := append([]string{o.Dir}, o.Write...)
	for _, p := range o.Deny {
		p = real(p)
		seen := exists(p)
		if !seen {
			for _, w := range writable {
				seen = seen || under(p, real(w))
			}
		}
		switch {
		case !seen:
		case exists(p) && !isDir(p):
			add("--ro-bind", empty, p)
		default:
			add("--tmpfs", p, "--remount-ro", p)
		}
	}
	if o.Socket != "" && exists(o.Socket) {
		s := real(o.Socket)
		add("--bind", s, s)
	}
	add("--ro-bind", real(self), "/run/revlock/program", "--bind", door, "/run/revlock/door", "--chdir", o.Dir, "--",
		"/run/revlock/program", helper, strconv.Itoa(o.Proxy), "/run/revlock/door")
	status, tell, err := os.Pipe()
	if err != nil {
		done()
		return nil, nil, err
	}
	c := exec.CommandContext(ctx, bwrap, append(a, args...)...)
	c.Dir, c.ExtraFiles = o.Dir, []*os.File{tell}
	cells.Lock()
	if cells.m == nil {
		cells.m = map[string]*cell{}
	}
	cells.m[o.Dir] = b
	cells.Unlock()
	go b.watch(status)
	return c, func() { tell.Close(); done() }, nil
}

func realOr(p string) string {
	if p == "" {
		return ""
	}
	return real(p)
}

// watch learns from bubblewrap which process is the first one in the box, and when it has ended.
func (b *cell) watch(r io.ReadCloser) {
	defer r.Close()
	d := json.NewDecoder(r)
	for {
		var x struct {
			Child int  `json:"child-pid"`
			Exit  *int `json:"exit-code"`
		}
		if d.Decode(&x) != nil {
			return
		}
		b.mu.Lock()
		if x.Child > 0 {
			b.pid = x.Child
		}
		if x.Exit != nil {
			b.pid = 0 // the number may soon belong to someone else
		}
		b.mu.Unlock()
	}
}

// pipe passes every connection on to one place.
func pipe(l net.Listener, network, to string) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			d, err := net.Dial(network, to)
			if err != nil {
				return
			}
			defer d.Close()
			end := make(chan struct{}, 2)
			go func() { io.Copy(d, c); half(d); end <- struct{}{} }()
			go func() { io.Copy(c, d); half(c); end <- struct{}{} }()
			<-end
			<-end
		}()
	}
}

func half(c net.Conn) {
	if w, ok := c.(interface{ CloseWrite() error }); ok {
		w.CloseWrite()
	}
}

// Main has to run first in every program that uses this package: inside the box the same program opens the door to the
// proxy on the port that the agent was told, and then starts the agent.
func Main() {
	if len(os.Args) < 5 || os.Args[1] != helper {
		return
	}
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", os.Args[2]))
	if err != nil {
		fmt.Fprintln(os.Stderr, "the sandbox has no way to the network:", err)
		os.Exit(125)
	}
	go pipe(l, "unix", os.Args[3])
	c := exec.Command(os.Args[4], os.Args[5:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	sig := make(chan os.Signal, 8)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	if err := c.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(127)
	}
	go func() {
		for s := range sig {
			c.Process.Signal(s)
		}
	}()
	err = c.Wait()
	var x *exec.ExitError
	if errors.As(err, &x) {
		if st, ok := x.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			os.Exit(128 + int(st.Signal()))
		}
		os.Exit(x.ExitCode())
	} else if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// --- the repository ---

// copyCommon gives the agent its own copy of what git keeps beside the objects: branches, settings, hooks. Whatever it
// does to them stays there. Only the one branch it works on is carried over, by follow.
func (b *cell) copyCommon(tmp string) error {
	b.private = filepath.Join(tmp, "git")
	for _, d := range []string{"objects", "worktrees", "refs/heads", "refs/tags", "logs", "info", "hooks"} {
		if err := os.MkdirAll(filepath.Join(b.private, d), 0o700); err != nil {
			return err
		}
	}
	cp := func(rel string) error {
		c, err := os.ReadFile(filepath.Join(b.o.Common, rel))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		to := filepath.Join(b.private, rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return err
		}
		return os.WriteFile(to, c, 0o600)
	}
	for _, f := range []string{"HEAD", "config", "packed-refs", "shallow", "info/exclude", "info/attributes", "info/sparse-checkout"} {
		if err := cp(f); err != nil {
			return err
		}
	}
	err := filepath.WalkDir(filepath.Join(b.o.Common, "refs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || strings.HasSuffix(p, ".lock") {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // renamed while we looked
			}
			return err
		}
		rel, err := filepath.Rel(b.o.Common, p)
		if err != nil {
			return err
		}
		return cp(rel)
	})
	b.last = tip(b.o.Common, b.o.Branch)
	return err
}

var sha = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// tip reads a branch by hand. Git itself would obey the settings beside it, which the agent may have written.
func tip(common, branch string) string {
	if branch == "" {
		return ""
	}
	name := "refs/heads/" + branch
	r, err := os.OpenRoot(common) // a link must not lead out
	if err != nil {
		return ""
	}
	defer r.Close()
	if c, err := r.ReadFile(name); err == nil && len(c) < 100 {
		if s := strings.TrimSpace(string(c)); sha.MatchString(s) {
			return s
		}
	}
	c, _ := r.ReadFile("packed-refs")
	for _, l := range strings.Split(string(c), "\n") {
		if s, n, ok := strings.Cut(l, " "); ok && n == name && sha.MatchString(s) {
			return s
		}
	}
	return ""
}

// follow carries the branch from the side that moved to the other.
func (b *cell) follow() {
	if b.private == "" || b.o.Branch == "" {
		return
	}
	in, out := tip(b.private, b.o.Branch), tip(b.o.Common, b.o.Branch)
	switch {
	case in == out:
		b.last = in
	case out == b.last && in != "":
		c := exec.Command("git", "--git-dir="+b.o.Common, "-c", "core.hooksPath=/dev/null", "update-ref", "-m", "agent", "refs/heads/"+b.o.Branch, in, out)
		if c.Run() == nil {
			b.last = in
		}
	case out != "": // Revlock or the person moved it, which counts more
		p := filepath.Join("refs", "heads", filepath.FromSlash(b.o.Branch))
		if r, err := os.OpenRoot(b.private); err == nil {
			r.MkdirAll(filepath.Dir(p), 0o700)
			if r.WriteFile(p, []byte(out+"\n"), 0o600) == nil {
				b.last = out
			}
			r.Close()
		}
	}
}

// sweep removes repositories inside the folder. Git started by Revlock would look into them and run what they name.
func (b *cell) sweep(all bool) {
	r, err := os.OpenRoot(b.o.Dir)
	if err != nil {
		return
	}
	defer r.Close()
	if all {
		fs.WalkDir(r.FS(), ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.Name() == ".git" && p != ".git" {
				r.RemoveAll(p)
				if d.IsDir() {
					return fs.SkipDir
				}
			}
			return nil
		})
		return
	}
	// Git only enters those that are in its list.
	c := exec.Command("git", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "ls-files", "-s", "-z")
	c.Dir = b.o.Dir
	l, _ := c.Output()
	for _, x := range strings.Split(string(l), "\x00") {
		if m, p, ok := strings.Cut(x, "\t"); ok && strings.HasPrefix(m, "160000 ") {
			r.RemoveAll(filepath.Join(p, ".git"))
		}
	}
}

// guard is asked before Revlock's git looks into a folder. The agent stands still until that is over, so nothing it
// does can come between the look and the use.
func guard(dir string) func() {
	cells.Lock()
	var b *cell
	for d, x := range cells.m {
		if under(real(dir), d) {
			b = x
		}
	}
	cells.Unlock()
	if b == nil {
		return func() {}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.users++; b.users == 1 {
		if !b.freeze() && b.pid > 0 {
			syscall.Kill(b.pid, syscall.SIGKILL)
		}
		b.follow()
		b.sweep(false)
	}
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.users--; b.users == 0 {
			b.follow()
			b.signal(syscall.SIGCONT)
		}
	}
}

func (b *cell) end() {
	cells.Lock()
	if cells.m[b.o.Dir] == b {
		delete(cells.m, b.o.Dir)
	}
	cells.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.follow()
	if b.o.Dir != "" {
		b.sweep(true)
	}
}

// family lists every process in the box with its state. Whoever loses its parent there belongs to the box's first one.
func (b *cell) family() map[int]byte {
	if b.pid == 0 {
		return nil
	}
	kids, state := map[int][]int{}, map[int]byte{}
	l, _ := os.ReadDir("/proc")
	for _, d := range l {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		s, err := os.ReadFile("/proc/" + d.Name() + "/stat")
		if err != nil {
			continue
		}
		f := strings.Fields(string(s[strings.LastIndexByte(string(s), ')')+1:]))
		if len(f) < 2 {
			continue
		}
		up, _ := strconv.Atoi(f[1])
		kids[up], state[pid] = append(kids[up], pid), f[0][0]
	}
	out := map[int]byte{b.pid: state[b.pid]}
	for todo := kids[b.pid]; len(todo) > 0; {
		p := todo[0]
		todo = append(todo[1:], kids[p]...)
		out[p] = state[p]
	}
	return out
}

func (b *cell) signal(s syscall.Signal) {
	for p := range b.family() {
		syscall.Kill(p, s)
	}
}

func (b *cell) freeze() bool {
	for range 400 {
		still := true
		for p, s := range b.family() {
			if s != 'T' && s != 't' && s != 'Z' && s != 'X' && s != 0 {
				still = false
				syscall.Kill(p, syscall.SIGSTOP)
			}
		}
		if still {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return false
}
