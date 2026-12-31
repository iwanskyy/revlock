package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"revlock/internal/scan"
)

// The guard stands before the tools that install packages on this computer. Before npm or pip puts anything here, it asks
// the public list of harmful packages about everything that would come in, also what only comes along. A person turns it
// on; nothing is changed on the computer until then.

// GuardTools are the commands the guard stands before.
var GuardTools = []string{"npm", "npx", "pnpm", "yarn", "pip", "pip3", "uv"}

// GuardSaid is what the guard found before an install.
type GuardSaid struct {
	Bad     []string // harmful: stop
	Trap    []string // a name one letter away from a known one
	Checked int
	Whole   bool // also what comes along was checked, not only what was named
}

// guardNamed reads the command line: which packages does it name, and does it install at all.
func guardNamed(tool string, args []string) (names []string, installs bool, files []string) {
	verb, rest := "", []string{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-r" || a == "--requirement":
			if i+1 < len(args) {
				files = append(files, args[i+1])
				i++
			}
		case takesValue(tool, a):
			i++ // what follows belongs to the flag, it is no package
		case strings.HasPrefix(a, "-"):
		case verb == "":
			verb = a
		default:
			rest = append(rest, a)
		}
	}
	switch tool {
	case "npx":
		if verb != "" {
			return []string{verb}, true, nil
		}
	case "npm", "pnpm":
		if slices.Contains([]string{"install", "i", "add", "ci", "update", "up", "exec", "x", "dlx"}, verb) {
			if slices.Contains([]string{"exec", "x", "dlx"}, verb) && len(rest) > 1 {
				rest = rest[:1]
			}
			return rest, true, nil
		}
	case "yarn":
		if verb == "global" && len(rest) > 0 && rest[0] == "add" {
			return rest[1:], true, nil
		}
		if verb == "" || slices.Contains([]string{"add", "install", "up", "upgrade", "dlx"}, verb) {
			return rest, true, nil
		}
	case "pip", "pip3":
		if verb == "install" || verb == "download" {
			return rest, true, files
		}
	case "uv":
		if verb == "add" || verb == "sync" {
			return rest, true, files
		}
		if verb == "pip" && len(rest) > 0 && (rest[0] == "install" || rest[0] == "sync") {
			return rest[1:], true, files
		}
	}
	return nil, false, nil
}

func takesValue(tool, flag string) bool {
	switch flag {
	case "--registry", "--prefix", "--cache", "--userconfig", "--workspace", "--tag", "--location",
		"--index-url", "--extra-index-url", "--find-links", "--constraint", "--target", "--python", "--dir":
		return true
	case "-w":
		return tool == "npm"
	case "-C":
		return tool == "pnpm"
	case "-t", "-i", "-f", "-c":
		return tool == "pip" || tool == "pip3" || tool == "uv"
	}
	return false
}

// mayWorkOut says whether npm can be asked for the new lock file without doing anything else. Only for an install into
// this folder: "npm exec" would run the program, and an install for the whole computer would install it.
func mayWorkOut(args []string) bool {
	verb := ""
	for _, a := range args {
		switch {
		case a == "--", a == "--global", a == "--package-lock-only=false",
			strings.HasPrefix(a, "--location"), strings.HasPrefix(a, "--prefix"), strings.HasPrefix(a, "--global="):
			return false
		case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsAny(a, "gC"):
			return false
		case !strings.HasPrefix(a, "-") && verb == "":
			verb = a
		}
	}
	return slices.Contains([]string{"install", "i", "add", "update", "up", "ci"}, verb)
}

// spec is one package as written on the command line. Paths, addresses and git sources are not on any list.
func spec(eco, s string) (scan.Package, bool) {
	p := scan.Package{Eco: eco, Name: s}
	if strings.Contains(s, "://") || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "git+") || strings.HasPrefix(s, "file:") {
		return p, false
	}
	if eco == "npm" {
		if _, a, ok := strings.Cut(s, "@npm:"); ok { // another package under this name: that one is what comes in
			return spec(eco, a)
		}
		if i := strings.LastIndex(s, "@"); i > 0 {
			p.Name, p.Version = s[:i], s[i+1:]
		}
	} else {
		if i := strings.IndexAny(s, "=<>!~;[ "); i > 0 {
			p.Name = s[:i]
			if v, ok := strings.CutPrefix(s[i:], "=="); ok {
				p.Version = strings.TrimSpace(v)
			}
		}
	}
	if !rePkg.MatchString(p.Name) || strings.Contains(p.Name, "..") {
		return p, false
	}
	if p.Version != "" && (!reVer.MatchString(p.Version) || p.Version == "latest" || p.Version[0] < '0' || p.Version[0] > '9') {
		p.Version = ""
	}
	return p, true
}

// Guard looks at one install before it happens. real is the tool itself, not the guard's own file.
func (e *Engine) Guard(ctx context.Context, tool, real, dir string, args []string) (*GuardSaid, error) {
	names, installs, files := guardNamed(tool, args)
	out := &GuardSaid{}
	if !installs {
		return out, nil
	}
	eco := "npm"
	if tool == "pip" || tool == "pip3" || tool == "uv" {
		eco = "PyPI"
	}
	for _, f := range files {
		if !filepath.IsAbs(f) {
			f = filepath.Join(dir, f)
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue // the tool itself says so
		}
		for _, l := range strings.Split(string(b), "\n") {
			l, _, _ = strings.Cut(strings.TrimSpace(l), " #")
			if l != "" && l[0] != '#' && l[0] != '-' {
				names = append(names, l)
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var l []scan.Package
	for _, n := range names {
		p, ok := spec(eco, n)
		if !ok {
			continue
		}
		if f := scan.Pretends(p); f != "" {
			out.Trap = append(out.Trap, p.Name+" (did you mean "+f+"?)")
		}
		if p.Version == "" {
			v, err := latest(ctx, eco, p.Name)
			if err != nil {
				return nil, fmt.Errorf("%s could not be looked up: %w", p.Name, err)
			}
			p.Version = v
		}
		l = append(l, p)
	}
	all, whole := comesAlong(ctx, tool, real, dir, args)
	l = once(append(l, all...))
	out.Whole, out.Checked = whole, len(l)
	for i := 0; i < len(l); i += 500 {
		v, err := lookUp(ctx, l[i:min(i+500, len(l))])
		if err != nil {
			return nil, errors.New("the list of harmful packages did not answer: " + err.Error())
		}
		for _, x := range v {
			if x.Bad {
				out.Bad = append(out.Bad, x.Package.Name+"@"+x.Package.Version)
			}
		}
	}
	slices.Sort(out.Bad)
	return out, nil
}

// comesAlong finds everything an install would bring, without installing it or running any of it.
var comesAlong = func(ctx context.Context, tool, real, dir string, args []string) ([]scan.Package, bool) {
	lockOf := func(d string) []scan.Package {
		for _, n := range []string{"package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "yarn.lock", "uv.lock", "poetry.lock"} {
			if b, err := os.ReadFile(filepath.Join(d, n)); err == nil {
				return scan.Packages(n, b)
			}
		}
		return nil
	}
	if tool != "npm" {
		l := lockOf(dir)
		return l, false
	}
	if !mayWorkOut(args) {
		return lockOf(dir), false
	}
	// npm works the new lock file out in a folder of its own. Nothing is fetched but the descriptions.
	tmp, err := os.MkdirTemp("", "revlock-guard-")
	if err != nil {
		return lockOf(dir), false
	}
	defer os.RemoveAll(tmp)
	for _, n := range []string{"package.json", "package-lock.json", "npm-shrinkwrap.json", ".npmrc"} {
		if b, err := os.ReadFile(filepath.Join(dir, n)); err == nil {
			if err := os.WriteFile(filepath.Join(tmp, n), b, 0o600); err != nil {
				return lockOf(dir), false
			}
		}
	}
	if slices.Contains(args, "ci") {
		return lockOf(dir), true
	}
	c := exec.CommandContext(ctx, real, append(slices.Clone(args), "--global=false", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund")...)
	c.Dir, c.Env = tmp, append(os.Environ(), "REVLOCK_GUARD_IN=1")
	if err := c.Run(); err != nil {
		return lockOf(dir), false
	}
	l := lockOf(tmp)
	return l, len(l) > 0
}

// --- turning it on and off ---

const guardMark = "# revlock guard"

// guardHead is how every file of a guard begins.
const guardHead = "#!/bin/sh\n" + guardMark + "\n"

func isGuard(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, len(guardHead))
	_, err = io.ReadFull(f, b)
	return err == nil && string(b) == guardHead
}

func (e *Engine) guardDir() string { return filepath.Join(e.Home, "guard") }

// GuardOn says whether the guard's files lie there and the shell is told to use them.
func (e *Engine) GuardOn() bool {
	if _, err := os.Stat(filepath.Join(e.guardDir(), "npm")); err != nil {
		return false
	}
	for _, f := range shellFiles() {
		if b, err := os.ReadFile(f); err == nil && strings.Contains(string(b), guardMark) {
			return true
		}
	}
	return false
}

func shellFiles() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	l := []string{filepath.Join(home, ".zshrc")}
	for _, n := range []string{".bashrc", ".bash_profile"} {
		if _, err := os.Stat(filepath.Join(home, n)); err == nil {
			l = append(l, filepath.Join(home, n))
		}
	}
	return l
}

// SetGuard writes a small file for each tool into Revlock's own folder and puts that folder first in the shell's path.
// Off takes both away again. exe is Revlock itself.
func (e *Engine) SetGuard(on bool, exe string) ([]string, error) {
	var changed []string
	for _, f := range shellFiles() {
		b, err := os.ReadFile(f)
		if err != nil && !os.IsNotExist(err) {
			return changed, err
		}
		keep := slices.DeleteFunc(strings.Split(string(b), "\n"), func(l string) bool { return strings.HasSuffix(l, guardMark) })
		s := strings.Join(keep, "\n")
		if on {
			if s != "" && !strings.HasSuffix(s, "\n") {
				s += "\n"
			}
			s += `export PATH=` + shellQuote(e.guardDir()) + `:"$PATH" ` + guardMark + "\n"
		}
		if s == string(b) {
			continue
		}
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			return changed, err
		}
		changed = append(changed, f)
	}
	if !on {
		return changed, os.RemoveAll(e.guardDir())
	}
	if err := os.MkdirAll(e.guardDir(), 0o755); err != nil {
		return changed, err
	}
	for _, t := range GuardTools {
		// Should Revlock be gone one day, the tool works as before.
		s := guardHead + "if [ -x " + shellQuote(exe) + " ]; then REVLOCK_HOME=" + shellQuote(e.Home) + " exec " + shellQuote(exe) + " guard run " + t + " \"$@\"; fi\n" +
			"PATH=$(printf %s \"$PATH\" | tr : '\\n' | grep -vxF " + shellQuote(e.guardDir()) + " | paste -sd : -) exec " + t + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(e.guardDir(), t), []byte(s), 0o755); err != nil {
			return changed, err
		}
	}
	return changed, nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// RealTool finds the tool itself, past the guard's file of the same name.
func (e *Engine) RealTool(name string) (string, error) {
	if !slices.Contains(GuardTools, name) {
		return "", errors.New("the guard does not stand before " + name)
	}
	own, _ := os.Stat(e.guardDir())
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if st, err := os.Stat(d); err != nil || own != nil && os.SameFile(st, own) {
			continue
		}
		p := filepath.Join(d, name)
		// Also not a guard that belongs to another data folder: the two would call each other for ever.
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 && !isGuard(p) {
			return p, nil
		}
	}
	return "", errors.New(name + " is not installed")
}
