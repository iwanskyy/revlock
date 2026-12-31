// Package runner executes the [[check]] steps in a throwaway container (or on the host when asked to).
package runner

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"revlock/internal/config"
	"revlock/internal/netgate"
	"revlock/internal/sys"
)

//go:embed gate
var gateFS embed.FS

type Sandbox interface {
	// Exec runs one step and streams combined output to w.
	Exec(ctx context.Context, script string, w io.Writer) (int, error)
	// Collect copies a file or directory out of the sandbox into dst.
	Collect(ctx context.Context, rel, dst string) error
	Image() string
	Digest() string
	// Blocked lists the addresses the sandbox was kept from.
	Blocked() []string
	Close()
}

var ErrNoRuntime = errors.New("no running Docker or Podman found: start it, or set engine = \"host\" under [runner] to run checks directly on this machine")

func Start(ctx context.Context, cfg *config.Config, repoID, srcDir string) (Sandbox, error) {
	if cfg.Runner.Engine == "host" {
		return &host{dir: srcDir, env: envList(cfg)}, nil
	}
	return startContainer(ctx, cfg, repoID, srcDir)
}

func envList(cfg *config.Config) []string {
	out := []string{"CI=true", "REVLOCK=1"}
	keys := make([]string, 0, len(cfg.Runner.Env))
	for k := range cfg.Runner.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, k+"="+cfg.Runner.Env[k])
	}
	return out
}

// --- host ---

type host struct {
	dir string
	env []string
}

func (h *host) Exec(ctx context.Context, script string, w io.Writer) (int, error) {
	return RunShell(ctx, h.dir, script, append(os.Environ(), h.env...), w)
}

// RunShell runs a script in its own process group so a timeout also stops its children.
func RunShell(ctx context.Context, dir, script string, env []string, w io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, sys.Shell(), "-ec", script)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, w, w
	sys.Group(cmd)
	cmd.WaitDelay = 3 * time.Second
	return exitCode(ctx, cmd.Run())
}

func exitCode(ctx context.Context, err error) (int, error) {
	if ctx.Err() != nil {
		return -1, ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return 0, nil
	}
	if err != nil {
		return -1, err
	}
	return 0, nil
}

func (h *host) Collect(_ context.Context, rel, dst string) error {
	src := filepath.Join(h.dir, filepath.FromSlash(rel))
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		r, _ := filepath.Rel(h.dir, p)
		return copyFile(p, filepath.Join(dst, r))
	})
}
func (h *host) Image() string     { return "host" }
func (h *host) Digest() string    { return "" }
func (h *host) Close()            {}
func (h *host) Blocked() []string { return nil }

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	return writeFile(dst, in, st.Mode())
}

func writeFile(dst string, r io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// --- container ---

type container struct {
	bin, name, image, digest string
	mu                       sync.Mutex
	blocked                  []string
	stop                     func()
	helped                   bool
}

// Ready says whether checks can run in a container right now.
func Ready(ctx context.Context, want string) bool {
	_, err := findRuntime(ctx, want)
	return err == nil
}

func findRuntime(ctx context.Context, want string) (string, error) {
	c := []string{"docker", "podman"}
	if want == "docker" || want == "podman" {
		c = []string{want}
	}
	for _, b := range c {
		if _, err := exec.LookPath(b); err != nil {
			continue
		}
		tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := exec.CommandContext(tctx, b, "info").Run()
		cancel()
		if err == nil {
			return b, nil
		}
	}
	return "", ErrNoRuntime
}

func startContainer(ctx context.Context, cfg *config.Config, repoID, srcDir string) (Sandbox, error) {
	bin, err := findRuntime(ctx, cfg.Runner.Engine)
	if err != nil {
		return nil, err
	}
	var rnd [6]byte
	rand.Read(rnd[:])
	c := &container{bin: bin, image: cfg.Runner.Image, name: "revlock-" + hex.EncodeToString(rnd[:])}
	if exec.CommandContext(ctx, bin, "image", "inspect", c.image).Run() != nil {
		if out, err := exec.CommandContext(ctx, bin, "pull", "-q", c.image).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("pull %s: %s", c.image, strings.TrimSpace(string(out)))
		}
	}
	out, _ := exec.CommandContext(ctx, bin, "image", "inspect", "--format", "{{if .RepoDigests}}{{index .RepoDigests 0}}{{else}}{{.Id}}{{end}}", c.image).Output()
	c.digest = strings.TrimSpace(string(out))
	if i := strings.LastIndex(c.digest, "@"); i >= 0 {
		c.digest = c.digest[i+1:]
	}
	args := []string{"run", "-d", "--init", "--name", c.name, "--label", "dev.revlock=1", "-w", "/workspace", "--entrypoint", "sh"}
	for _, e := range envList(cfg) {
		args = append(args, "-e", e)
	}
	guarded := cfg.Guarded()
	switch {
	case guarded || cfg.Runner.Network == "none":
		args = append(args, "--network", "none")
	case cfg.Runner.Network != "open":
		args = append(args, "--network", cfg.Runner.Network)
	}
	if guarded {
		args = append(args, proxyEnv...)
		if _, own := cfg.Runner.Env["GOPROXY"]; !own {
			args = append(args, "-e", "GOPROXY="+netgate.GoProxy)
		}
	}
	args = append(args, limits(ctx, bin, cfg)...)
	for _, p := range cfg.Runner.Cache {
		target := p
		if !strings.HasPrefix(p, "/") {
			target = path.Join("/workspace", p)
		}
		h := sha256.Sum256([]byte(target))
		args = append(args, "-v", fmt.Sprintf("revlock-%s-%s:%s", repoID, hex.EncodeToString(h[:4]), target))
	}
	args = append(args, c.image, "-c", "while :; do sleep 3600; done")
	if out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput(); err != nil {
		c.Close()
		return nil, fmt.Errorf("start container: %s", strings.TrimSpace(string(out)))
	}
	// The source is streamed in rather than bind-mounted: the sandbox never touches the
	// working copy, and it behaves the same with Docker Desktop, Colima or a remote engine.
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(tarDir(srcDir, pw)) }()
	cp := exec.CommandContext(ctx, bin, "cp", "-", c.name+":/workspace")
	cp.Stdin = pr
	b, err := cp.CombinedOutput()
	pr.Close()
	if err != nil {
		c.Close()
		return nil, fmt.Errorf("copy source into container: %s", strings.TrimSpace(string(b)))
	}
	if guarded {
		if err := c.gate(ctx, cfg); err != nil {
			c.Close()
			return nil, err
		}
	}
	return c, nil
}

const helper = ".revlock-netgate"

var proxyEnv = func() (out []string) {
	const at = "http://127.0.0.1:3128"
	for _, k := range []string{"http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY"} {
		out = append(out, "-e", k+"="+at)
	}
	for _, k := range []string{"no_proxy", "NO_PROXY"} {
		out = append(out, "-e", k+"=localhost,127.0.0.1,::1")
	}
	// Java and Node's own fetch look elsewhere. New npm versions wait three days before they trust a fresh release.
	return append(out, "-e", "NODE_USE_ENV_PROXY=1", "-e", "npm_config_min_release_age=3",
		"-e", "JAVA_TOOL_OPTIONS=-Dhttp.proxyHost=127.0.0.1 -Dhttp.proxyPort=3128 -Dhttps.proxyHost=127.0.0.1 -Dhttps.proxyPort=3128")
}()

// limits keep a check from taking more of the machine, or more rights in the container, than installing and building need.
func limits(ctx context.Context, bin string, cfg *config.Config) []string {
	a := []string{"--security-opt", "no-new-privileges", "--pids-limit", "4096", "--cap-drop", "ALL"}
	for _, c := range []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "SETGID", "SETUID"} {
		a = append(a, "--cap-add", c)
	}
	mem := cfg.Runner.Memory
	if mem == "" {
		// Leave the engine a fifth, so a leak ends the check and not the engine.
		f := "{{.MemTotal}}"
		if strings.HasSuffix(bin, "podman") {
			f = "{{.Host.MemTotal}}"
		}
		b, _ := exec.CommandContext(ctx, bin, "info", "--format", f).Output()
		if n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); n > 1<<30 {
			mem = strconv.FormatInt(n/5*4, 10)
		}
	}
	if mem != "" {
		a = append(a, "--memory", mem)
	}
	if rt := map[string]string{"gvisor": "runsc", "kata": "kata"}[cfg.Runner.Isolation]; rt != "" {
		a = append(a, "--runtime", rt)
	}
	return a
}

// helper puts the small program into the container that carries connections, see package netgate.
func (c *container) helper(ctx context.Context) error {
	if c.helped {
		return nil
	}
	arch, _ := exec.CommandContext(ctx, c.bin, "image", "inspect", "--format", "{{.Architecture}}", c.image).Output()
	z, err := gateFS.Open("gate/netgate-" + strings.TrimSpace(string(arch)) + ".gz")
	if err != nil {
		return fmt.Errorf("images for %s have no guarded network, set network = \"none\" or \"open\" under [runner]", strings.TrimSpace(string(arch)))
	}
	defer z.Close()
	r, err := gzip.NewReader(z)
	if err != nil {
		return err
	}
	prog, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	var tb bytes.Buffer
	tw := tar.NewWriter(&tb)
	tw.WriteHeader(&tar.Header{Name: helper, Mode: 0o555, Size: int64(len(prog)), Typeflag: tar.TypeReg})
	tw.Write(prog)
	tw.Close()
	cp := exec.CommandContext(ctx, c.bin, "cp", "-", c.name+":/")
	cp.Stdin = &tb
	if out, err := cp.CombinedOutput(); err != nil {
		return fmt.Errorf("copy the network helper: %s", strings.TrimSpace(string(out)))
	}
	c.helped = true
	return nil
}

// gate gives the container its only way out.
func (c *container) gate(ctx context.Context, cfg *config.Config) error {
	if err := c.helper(ctx); err != nil {
		return err
	}
	cmd := exec.Command(c.bin, "exec", "-i", c.name, "/"+helper)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	say, _ := cmd.StderrPipe()
	if err := cmd.Start(); err != nil {
		return err
	}
	c.stop = func() { in.Close(); cmd.Process.Kill(); cmd.Wait() }
	line, _ := bufio.NewReader(say).ReadString('\n')
	if strings.TrimSpace(line) != "ready" {
		return fmt.Errorf("the guarded network did not start: %s", strings.TrimSpace(line))
	}
	p := &netgate.Proxy{Allow: append(slices.Clone(netgate.Packages), cfg.Runner.Allow...), Blocked: func(h string) {
		c.mu.Lock()
		c.blocked = append(c.blocked, h)
		c.mu.Unlock()
	}}
	go p.Serve(netgate.New(out, in))
	return nil
}

func (c *container) Blocked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.blocked)
}

func tarDir(root string, w io.Writer) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(p); err != nil {
				return err
			}
		} else if !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		h, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		h.Name = filepath.ToSlash(rel)
		h.Uid, h.Gid, h.Uname, h.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(tw, f)
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

func (c *container) Exec(ctx context.Context, script string, w io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, c.bin, "exec", "-w", "/workspace", c.name, "sh", "-ec", script)
	cmd.Stdout, cmd.Stderr = w, w
	cmd.WaitDelay = 3 * time.Second
	return exitCode(ctx, cmd.Run())
}

func (c *container) Collect(ctx context.Context, rel, dst string) error {
	cmd := exec.CommandContext(ctx, c.bin, "cp", c.name+":"+path.Join("/workspace", rel), "-")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var eb strings.Builder
	cmd.Stderr = &eb
	if err := cmd.Start(); err != nil {
		return err
	}
	parent := path.Dir(path.Clean(rel))
	tr := tar.NewReader(out)
	var rerr error
	for {
		h, err := tr.Next()
		if err != nil {
			if err != io.EOF {
				rerr = err
			}
			break
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Join(parent, h.Name)
		if !config.SafeRel(name) {
			rerr = fmt.Errorf("artifact %q escapes the workspace", name)
			break
		}
		if rerr = writeFile(filepath.Join(dst, filepath.FromSlash(name)), tr, fs.FileMode(h.Mode)); rerr != nil {
			break
		}
	}
	io.Copy(io.Discard, out)
	if err := cmd.Wait(); err != nil {
		return errors.New(strings.TrimSpace(eb.String()))
	}
	return rerr
}

func (c *container) Image() string  { return c.image }
func (c *container) Digest() string { return c.digest }
func (c *container) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if c.stop != nil {
		c.stop()
	}
	exec.CommandContext(ctx, c.bin, "rm", "-f", "-v", c.name).Run()
}

// --- error extraction ---

var errLine = regexp.MustCompile(`(?i)(\berror\b|\bfail(ed|ure)?\b|^--- FAIL|\bpanic:|\bexception\b|traceback|assert|expected|not ok|✗|✖|✕|×|cannot find|undefined:|:\d+:\d+: )`)
var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// ExtractError condenses a failing log to about 40 useful lines: matches with context, else the tail.
func ExtractError(lines []string) string {
	const max = 40
	keep := map[int]bool{}
	for i, l := range lines {
		if len(keep) >= max {
			break
		}
		if errLine.MatchString(l) {
			for j := i - 1; j <= i+4 && len(keep) < max; j++ {
				if j >= 0 && j < len(lines) {
					keep[j] = true
				}
			}
		}
	}
	if len(keep) == 0 {
		if len(lines) > max {
			lines = lines[len(lines)-max:]
		}
		return strings.Join(lines, "\n")
	}
	idx := make([]int, 0, len(keep))
	for i := range keep {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	var b strings.Builder
	prev := idx[0] - 1
	for _, i := range idx {
		if i != prev+1 {
			b.WriteString("…\n")
		}
		b.WriteString(lines[i] + "\n")
		prev = i
	}
	return strings.TrimRight(b.String(), "\n")
}

// Images names the container images on this computer.
func Images(ctx context.Context) ([]string, error) {
	bin, err := findRuntime(ctx, "")
	if err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(ctx, bin, "image", "ls", "--format", "{{.Repository}}:{{.Tag}}").Output()
	if err != nil {
		return nil, fmt.Errorf("%s does not say which images there are", bin)
	}
	l := []string{}
	for _, s := range strings.Fields(string(out)) {
		if !strings.Contains(s, "<none>") && !strings.HasPrefix(s, "-") && !slices.Contains(l, s) {
			l = append(l, s)
		}
	}
	return l, nil
}

// SaveImage hands out all files of an image without starting it. wait has to be called after the reader is closed.
func SaveImage(ctx context.Context, name string) (io.ReadCloser, func() error, error) {
	bin, err := findRuntime(ctx, "")
	if err != nil {
		return nil, nil, err
	}
	args := []string{"image", "save", name}
	if bin == "podman" {
		args = []string{"image", "save", "--format", "docker-archive", name}
	}
	c := exec.CommandContext(ctx, bin, args...)
	var bad strings.Builder
	c.Stderr = &bad
	r, err := c.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := c.Start(); err != nil {
		return nil, nil, err
	}
	return r, func() error {
		if err := c.Wait(); err != nil {
			return fmt.Errorf("%s: %s", bin, strings.TrimSpace(bad.String()))
		}
		return nil
	}, nil
}
