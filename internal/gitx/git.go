// Package gitx wraps the native git binary.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

type Git struct{ Dir string }

// Guard is asked before git looks into a folder. The box for agents sets it where the folder is not safe by itself.
var Guard func(dir string) (release func())

func guard(dir string) func() {
	if Guard == nil {
		return func() {}
	}
	return Guard(dir)
}

type Error struct {
	Args   []string
	Stderr string
	Code   int
}

func (e *Error) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = fmt.Sprintf("exit code %d", e.Code)
	}
	a := e.Args
	if a[0] == "-c" {
		a = a[2:]
	}
	return "git " + a[0] + ": " + msg
}

func (g Git) Run(ctx context.Context, stdin io.Reader, env []string, args ...string) ([]byte, error) {
	if args[0] != "push" { // Git LFS uploads from its push hook
		args = append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...) // hooks can live in the project, where an agent may write
	}
	cmd := exec.CommandContext(ctx, program(), args...)
	cmd.Dir = g.Dir
	cmd.Stdin = stdin
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0")
	if os.Getenv("EMAIL") == "" {
		// Someone who never told git their address gets one made of the computer's full name. Looking that up without a
		// network holds every command that writes history for 15 seconds.
		cmd.Env = append(cmd.Env, "EMAIL=revlock@localhost")
	}
	cmd.Env = append(cmd.Env, env...)
	defer guard(g.Dir)()
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return out.Bytes(), &Error{Args: args, Stderr: errb.String(), Code: ee.ExitCode()}
		}
		return nil, fmt.Errorf("git: %w", err)
	}
	return out.Bytes(), nil
}

// Stream runs git and writes its output to w as it comes.
func (g Git) Stream(ctx context.Context, stdin io.Reader, w io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, program(), args...)
	cmd.Dir = g.Dir
	cmd.Stdin, cmd.Stdout = stdin, w
	defer guard(g.Dir)()
	return cmd.Run()
}

func (g Git) Out(ctx context.Context, args ...string) (string, error) {
	b, err := g.Run(ctx, nil, nil, args...)
	return strings.TrimRight(string(b), "\n"), err
}

func Toplevel(ctx context.Context, dir string) (string, error) {
	s, err := Git{dir}.Out(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%s is not inside a git repository", dir)
	}
	return s, nil
}

// MainWorktree returns the folder a linked worktree belongs to, or dir itself.
func MainWorktree(ctx context.Context, dir string) string {
	s, err := Git{dir}.Out(ctx, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	own, common, ok := strings.Cut(s, "\n")
	if err != nil || !ok || own == common || filepath.Base(common) != ".git" {
		return dir
	}
	if top, err := Toplevel(ctx, filepath.Dir(common)); err == nil {
		return top
	}
	return dir
}

// Worktrees maps each checked-out branch to the folder it is checked out in.
func (g Git) Worktrees(ctx context.Context) (map[string]string, error) {
	s, err := g.Out(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	m, at := map[string]string{}, ""
	for _, l := range strings.Split(s, "\n") {
		if p, ok := strings.CutPrefix(l, "worktree "); ok {
			at = p
		} else if b, ok := strings.CutPrefix(l, "branch refs/heads/"); ok {
			m[b] = at
		}
	}
	return m, nil
}

// Commit resolves a user-supplied revision to a commit SHA; it never lets the value be read as a flag.
func (g Git) Commit(ctx context.Context, rev string) (string, error) {
	s, err := g.Out(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("unknown revision %q", rev)
	}
	return s, nil
}

func (g Git) Has(ctx context.Context, sha string) bool {
	_, err := g.Out(ctx, "cat-file", "-e", sha)
	return err == nil
}

func (g Git) IsAncestor(ctx context.Context, a, b string) bool {
	_, err := g.Out(ctx, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

func (g Git) Refs(ctx context.Context, prefixes ...string) (map[string]string, error) {
	args := append([]string{"for-each-ref", "--format=%(objectname) %(refname)"}, prefixes...)
	s, err := g.Out(ctx, args...)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		if sha, ref, ok := strings.Cut(l, " "); ok {
			m[ref] = sha
		}
	}
	return m, nil
}

const Zero = "0000000000000000000000000000000000000000"

// UpdateRef moves ref only when it still points at old (Zero = must not exist).
func (g Git) UpdateRef(ctx context.Context, ref, sha, old string) error {
	_, err := g.Out(ctx, "update-ref", ref, sha, old)
	return err
}

func (g Git) Branch(ctx context.Context) string {
	s, err := g.Out(ctx, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return s
}

type Change struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

func (g Git) Status(ctx context.Context) ([]Change, error) {
	b, err := g.Run(ctx, nil, nil, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	out := []Change{}
	parts := strings.Split(string(b), "\x00")
	for i := 0; i < len(parts); i++ {
		if len(parts[i]) < 4 {
			continue
		}
		st := strings.TrimSpace(parts[i][:2])
		out = append(out, Change{st, parts[i][3:]})
		if strings.ContainsAny(st, "RC") {
			i++
		}
	}
	return out, nil
}

// Identity returns env vars that let commits be created even when user.name is unset.
func (g Git) Identity(ctx context.Context) []string {
	n, _ := g.Out(ctx, "config", "user.name")
	e, _ := g.Out(ctx, "config", "user.email")
	if n != "" && e != "" {
		return nil
	}
	return []string{"GIT_AUTHOR_NAME=revlock", "GIT_AUTHOR_EMAIL=revlock@localhost", "GIT_COMMITTER_NAME=revlock", "GIT_COMMITTER_EMAIL=revlock@localhost"}
}

// program finds git. On a Mac /usr/bin/git only looks up the real one, and doing that each time takes longer than most commands.
var program = sync.OnceValue(func() string {
	p, err := exec.LookPath("git")
	if err != nil || p != "/usr/bin/git" || runtime.GOOS != "darwin" || os.Getenv("DEVELOPER_DIR") != "" {
		return "git"
	}
	dir, err := os.Readlink("/var/db/xcode_select_link")
	if err != nil {
		dir = "/Library/Developer/CommandLineTools"
	}
	if real := filepath.Join(dir, "usr/bin/git"); exec.Command(real, "--version").Run() == nil {
		return real
	}
	return "git"
})
