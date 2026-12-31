package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/mattn/go-isatty"

	"revlock/internal/box"
	"revlock/internal/config"
	"revlock/internal/daemon"
	"revlock/internal/engine"
	"revlock/internal/mcp"
	"revlock/internal/notices"
	"revlock/internal/store"
	"revlock/internal/sys"
	"revlock/internal/vault"
)

// Set by the release build.
var (
	version   = "dev"
	cloudHost = "" // a server of your own, see cloud/. REVLOCK_CLOUD names one without a new build
)

const usage = `Revlock: local CI, signed releases and an approval gate for AI agents.

Start
  add [PATH|LINK|owner/repo|FILE.zip]   bring a project in, from GitHub with its issues
  connect [NAME…|--all]      give Claude, Codex, Cursor, Grok and others access to Revlock
  projects                   projects here, and others found on this computer
  init [--mirror]            create revlock.toml for this repository
  check [step ...]           run the checks in a local container and sign the result
  ui [--local]               open the app, on this computer or through a server of your own
  status                     branch, check and sync state

Changes and issues
  pr [list]                  open changes
  pr create "title" [--from branch] [--to branch] [--issue ID]
  pr view|merge|close N
  pr comment N "text" [--file path --line N]
  issue [list] [query]       issues and production crashes
  issue create "title" [--priority urgent|high|normal|low]
  issue view|start|done ID
  issue comment ID "text"
  logs [run] [--all]         errors from the latest check, or the full log

Work side by side
  work "title" [--issue ID] [--area PATH]   your own folder and branch, from the last commit that passed
  work [list]                who does what, and where it overlaps
  work done|land|drop [N]    check the result of the merge, land it, or give it up
  now                        in one sentence: what is going on, what stands still, what needs you
  work auto on|off           let lanes that pass land without asking you
  doc [add FILE|FOLDER]      documents of the project: PDF, Word, Excel, pictures or a folder of notes
  site FOLDER                make a website from the documents, ready for any free host
  site --publish             put that website on the gh-pages branch of your server (asks first)
  ask "question"             an AI reads the project and answers with the lines it rests on
  brain "words"              search files, decisions, issues and history
  brain file PATH            what uses a file, what tests it, who is changing it
  brain tree                 what the product is for, and which features carry it
  import [--yes]                 bring in what your AI tools keep for this project
  brain note "text" [--kind decision|tried|fact] [--file PATH] [--body TEXT]
  jot "thought"              write something down, it goes to the project it belongs to
  jobs                       work that comes back by itself, and what it used
  recipes                    ways of doing something that worked here

Ship
  ship VERSION [env]         verify the signature, deploy, healthcheck, roll back on failure
  rollback [env] [VERSION]   return to an earlier release without rebuilding
  releases                   what is live where

Team
  cloud [secret|delete]      create an encrypted remote and crash reporting for this repository
  sync [--pull] [--all]      exchange branches, changes, issues and releases
  invite [--look]            print a secret that gives a teammate access, with --look only to read
  join INVITE [dir]          clone a project, or connect an existing copy
  team [revoke KEY]          machines whose signatures are trusted
  team cut-off               new access key for the cloud, everybody else is out
  team live on|off           share who does what in the background, never code
  dsn                        the Sentry-compatible address for your app
  live [logs [WORDS]]        what your running product sent: errors, slow pages, log lines
  mirror                     push to GitHub and post the check result there

Agents
  mcp                        MCP server on stdio, set up by connect
  agent [add|allow|remove|at-once]   which AI tools may work here, your own, and how many at once
  recall                     what the project remembers: rules, goal, decisions, what did not work
  connect --memory [--off]   give that to Claude Code at every start and after a shortened conversation
  approve|reject [ID] ["note"]   answer an agent's request
  leaks                      look for passwords and keys in all files and the whole history
  holes [--all] [--json] [--sarif]   look for holes in the code, the packages and the settings
  install npm NAME[@VERSION] read a package first, then install it without its own programs (also pnpm, yarn, pip, uv, crates)
  guard on|off         check every npm, pnpm, yarn, pip and uv install on this computer before it happens
  pr-look NUMBER [--send]    read what a pull request on GitHub adds; --send writes the remarks next to the lines
  laptop                     look at this computer: harmful programs and extensions, open keys, missing protection
  shield [node|python]       put a file into the project that stops attacks while your program runs
  editor [FILE.vsix]         show the holes in VS Code, Cursor, Windsurf or VSCodium
  upgrade NAME[@VERSION]     what a newer version of a package would break here
  ways                       how the holes together lead to something big, and what to close first
  report [FILE]              a security report as a page to print or send
  cloud-look aws             look at your cloud account, only reading (also google, azure)
  bases                      which base image for your Dockerfile has fewer known holes today
  server-look NAME           look at a server over ssh, only reading
  look npm NAME[@VERSION]    read the code of a package before you install it (also pypi, crates)
  parts                      list every package as CycloneDX (SBOM)
  allow [list|withdraw WHAT] let the checks do what revlock.toml asks for beyond the container
  log [verify]               everything agents did and people decided, and whether it was changed
  key [show|restore]         the master key that locks your data on this computer
  daemon [stop|status]       the background process behind the UI and the gate
  licenses                   the work of other people in this program
  version
`

func main() {
	box.Main() // inside an agent's sandbox this program is the door to the network
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Print(usage)
		return
	}
	if err := run(ctx, args[0], args[1:]); err != nil {
		if err != errSilent {
			fmt.Fprintln(os.Stderr, red("error: ")+err.Error())
		}
		os.Exit(1)
	}
}

var errSilent = errors.New("")

// flags splits --name value / --name=value / --bool from positional arguments.
func flags(args []string, bools ...string) (map[string]string, []string, error) {
	f, pos := map[string]string{}, []string{}
	isBool := map[string]bool{"yes": true}
	for _, b := range bools {
		isBool[b] = true
	}
	for i := 0; i < len(args); i++ {
		n, ok := strings.CutPrefix(args[i], "--")
		if !ok {
			pos = append(pos, args[i])
			continue
		}
		if n == "" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if k, v, ok := strings.Cut(n, "="); ok {
			f[k] = v
		} else if isBool[n] {
			f[n] = "1"
		} else if i+1 < len(args) {
			i++
			f[n] = args[i]
		} else {
			return nil, nil, fmt.Errorf("--%s needs a value", n)
		}
	}
	return f, pos, nil
}

// tty asks the terminal driver. /dev/null is also a character device, so the file mode is not enough.
func tty(f *os.File) bool { return isatty.IsTerminal(f.Fd()) }

var color = tty(os.Stdout) && os.Getenv("NO_COLOR") == ""

func paint(c, s string) string {
	if !color {
		return s
	}
	return "\x1b[" + c + "m" + s + "\x1b[0m"
}
func red(s string) string    { return paint("31", s) }
func green(s string) string  { return paint("32", s) }
func yellow(s string) string { return paint("33", s) }
func dim(s string) string    { return paint("2", s) }
func state(s string) string {
	switch s {
	case "PASS", "passed", "healthy", "done":
		return green(s)
	case "FAIL", "failed", "urgent":
		return red(s)
	case "rolled_back", "deploying", "triage", "canceled":
		return yellow(s)
	}
	return s
}

func when(sec int64) string {
	d := time.Since(time.Unix(sec, 0))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// needPerson makes sure a person decides. This computer asks for Touch ID or the password, which a program with shell
// access cannot give. Where there is nobody to ask, such as on a server, a terminal or --yes has to do.
func needPerson(ctx context.Context, f map[string]string, format string, a ...any) error {
	home, err := engine.Home()
	if err != nil {
		return err
	}
	if !vault.CanAsk(home) || !vault.Default(home) {
		if f["yes"] != "" || tty(os.Stdin) {
			return nil
		}
		return errors.New("this needs a person at a terminal. Agents: use the MCP tools, which ask for approval. Scripts: pass --yes")
	}
	if tty(os.Stderr) {
		fmt.Fprintln(os.Stderr, dim("Confirm with Touch ID or your password."))
	}
	return vault.Person(ctx, home, fmt.Sprintf(format, a...))
}

// needTTY is enough for what can be undone here.
func needTTY(f map[string]string, what string) error {
	if f["yes"] != "" || tty(os.Stdin) {
		return nil
	}
	return errors.New(what + " needs a person at a terminal. Scripts: pass --yes")
}

func confirm(q string) bool {
	fmt.Print(q + " [y/N] ")
	var s string
	fmt.Scanln(&s)
	return strings.EqualFold(s, "y") || strings.EqualFold(s, "yes")
}

func run(ctx context.Context, cmd string, args []string) error {
	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "--version":
		fmt.Printf("revlock %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	case "licenses":
		fmt.Print(notices.Text)
		return nil
	case "app":
		return appCmd(ctx)
	case "editor":
		return editorCmd(ctx, args)
	case "daemon":
		return daemonCmd(ctx, args)
	case "key":
		return keyCmd(ctx, args)
	case "mcp":
		return mcpCmd(ctx)
	case "recall":
		home, err := engine.Home()
		if err != nil {
			return err
		}
		return recallCmd(ctx, home, args)
	case "approve", "reject":
		return decide(ctx, cmd == "approve", args)
	}
	home, err := engine.Home()
	if err != nil {
		return err
	}
	pub := newForwarder(home)
	defer pub.close()
	e, err := engine.New(pub)
	if err != nil {
		return err
	}
	defer e.DB.Close()
	switch cmd {
	case "add":
		return addCmd(ctx, e, home, args)
	case "connect":
		return connectCmd(ctx, args)
	case "projects":
		return projectsCmd(ctx, e)
	case "ui":
		return openUI(ctx, home, args)
	case "jot":
		return jotCmd(ctx, e, args)
	case "agent":
		return agentCmd(e, args)
	case "guard": // also outside a project
		return guardCmd(ctx, e, args)
	}
	if cmd == "join" {
		return join(ctx, e, args)
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	if cmd == "init" {
		return initCmd(ctx, e, wd, args)
	}
	r, err := e.Open(ctx, wd)
	if err != nil {
		return err
	}
	switch cmd {
	case "ship", "rollback", "issue", "issues", "status", "releases":
		// The background process listens for crashes and carries out guard rollbacks.
		if r.Cfg != nil && r.Cfg.Ingest.Endpoint != "" {
			if _, err := ensureDaemon(ctx, home); err != nil {
				fmt.Fprintln(os.Stderr, yellow("warning:"), "crashes are not being watched:", err)
			}
		}
	}
	switch cmd {
	case "now":
		return nowCmd(ctx, e, r)
	case "status":
		return status(ctx, e, r)
	case "check":
		return check(ctx, e, r, pub, args)
	case "leaks":
		return leaks(ctx, e, r)
	case "import":
		return importCmd(ctx, e, r, args)
	case "look":
		if len(args) != 2 {
			return errors.New("usage: revlock look npm|pypi|crates NAME[@VERSION]")
		}
		x, err := e.LookInside(ctx, args[0], args[1])
		if err == nil {
			fmt.Print(x.Text())
			if x.Answer == "no" {
				return errSilent
			}
		}
		return err
	case "install":
		return installCmd(ctx, e, args)
	case "laptop":
		x, err := e.LookAtLaptop(ctx)
		if err != nil {
			return err
		}
		for _, s := range x.Spots {
			c := map[string]func(string) string{"sure": red, "look": yellow}[s.Level]
			if c == nil {
				c = dim
			}
			fmt.Printf("%s  %s\n    %s\n", c(s.Name), dim(s.Where), s.Fix)
		}
		fmt.Printf("%d programs, %d editor extensions, %d browser extensions and %d AI tools read, %d settings asked.\n", x.Programs, x.Editors, x.Browsers, x.Servers, x.Settings)
		if !x.Asked {
			fmt.Println("The programs were not compared with the list of harmful ones. Turn that on under Safety, Packages.")
		}
		return nil
	case "live":
		if len(args) > 0 && args[0] == "logs" {
			b, err := e.LiveMore(ctx, r, "logs", url.Values{"q": {strings.Join(args[1:], " ")}})
			if err != nil {
				return err
			}
			var x struct {
				Lines []struct {
					At    int64
					Level int
					Body  string
				}
			}
			if err := json.Unmarshal(b, &x); err != nil {
				return err
			}
			for i := len(x.Lines) - 1; i >= 0; i-- {
				l := x.Lines[i]
				fmt.Printf("%s %-5s %s\n", dim(time.UnixMilli(l.At).Format("15:04:05")), []string{"trace", "debug", "info", "warn", "error", "fatal"}[min(5, max(0, l.Level))], printable(l.Body))
			}
			return nil
		}
		x, err := e.Live(ctx, r, 24)
		if err != nil {
			return err
		}
		if !x.On {
			return errors.New("not switched on yet: run `revlock cloud` with a server of your own")
		}
		if x.Errors != nil {
			for i, g := range x.Errors.Groups {
				if i < 10 && g.Status != "resolved" && g.Status != "ignored" {
					fmt.Printf("%s  %s, %d times\n", printable(g.Title), dim(printable(g.Culprit)), g.Occurrences)
				}
			}
		}
		var s struct {
			Pages []struct {
				Name          string
				N, Bad        int
				P50, P95, Was float64
			}
		}
		if x.Speed != nil {
			if err := json.Unmarshal(x.Speed, &s); err != nil {
				return err
			}
		}
		for i, p := range s.Pages {
			if i < 15 {
				fmt.Printf("%8.0f ms  %6d times  %s\n", p.P95, p.N, printable(p.Name))
			}
		}
		return nil
	case "doc":
		if len(args) == 2 && args[0] == "add" {
			l, no, err := e.AddFile(ctx, r, args[1])
			for _, t := range l {
				fmt.Println(green("Added:"), printable(t))
			}
			for _, t := range no {
				fmt.Println(red("Left out:"), printable(t))
			}
			return err
		}
		if len(args) > 0 {
			return errors.New("usage: revlock doc [add FILE|FOLDER]")
		}
		l, err := e.Docs(ctx, r)
		for _, d := range l {
			fmt.Printf("%4s  %s  %s\n", d.ID, printable(d.Title), dim(fmt.Sprintf("%s, %d KB", d.Kind, (d.Size+999)/1000)))
		}
		return err
	case "site":
		if len(args) > 0 && args[0] == "--publish" {
			return publishSite(ctx, e, r, args[1:])
		}
		if len(args) != 1 {
			return errors.New("usage: revlock site FOLDER, or revlock site --publish")
		}
		n, err := e.Site(ctx, r, args[0], nil)
		if err != nil {
			return err
		}
		fmt.Printf("%s %d pages in %s. Open index.html to look at it. Any free host can serve the folder.\n", green("Written:"), n, args[0])
		return nil
	case "shield":
		if len(args) == 1 {
			x, err := e.PutShield(ctx, r, args[0])
			if err != nil {
				return err
			}
			fmt.Printf("%s %s\n\n%s\n\nIt only watches at first. REVLOCK_SHIELD=block stops attacks, REVLOCK_DSN tells it where to report.\n", green("Written:"), x.File, x.Start)
			return nil
		}
		x, err := e.ShieldState(ctx, r)
		if err != nil {
			return err
		}
		for _, s := range x.List {
			fmt.Printf("%s  %s\n", s.Kind, map[bool]string{true: green("in place"), false: "not there: revlock shield " + s.Kind}[s.Have])
		}
		for _, a := range x.Seen {
			fmt.Printf("%s  %s, %d times\n", a.Title, dim(a.Where), a.Times)
		}
		return nil
	case "pr-look":
		f, rest, err := flags(args, "send", "yes", "json")
		if err != nil {
			return err
		}
		if len(rest) != 1 {
			return errors.New("usage: revlock pr-look NUMBER [--send]")
		}
		no, _ := strconv.Atoi(strings.TrimPrefix(rest[0], "#"))
		if f["send"] != "" {
			if err := needPerson(ctx, f, "write remarks into pull request %d on GitHub", no); err != nil {
				return err
			}
		}
		x, err := e.LookAtPR(ctx, r, no, f["send"] != "")
		if err != nil {
			return err
		}
		if f["json"] != "" {
			b, _ := json.MarshalIndent(x, "", " ")
			fmt.Println(string(b))
			return nil
		}
		for _, n := range x.Notes {
			fmt.Printf("%s  %s\n    %s\n", n.Name, dim(fmt.Sprintf("%s:%d", n.Path, n.Line)), n.Fix)
		}
		fmt.Printf("%d files, %d remarks in %.1f s", x.Files, len(x.Notes), x.Took)
		if x.Sent > 0 {
			fmt.Printf(", %d written on GitHub", x.Sent)
		}
		fmt.Println()
		return nil
	case "upgrade":
		if len(args) != 1 {
			return errors.New("usage: revlock upgrade NAME[@VERSION]")
		}
		n, to := args[0], ""
		if i := strings.LastIndex(n, "@"); i > 0 {
			n, to = n[:i], n[i+1:]
		}
		x, err := e.Upgrade(ctx, r, n, to)
		if err == nil {
			fmt.Print(x.Text())
		}
		return err
	case "ways":
		x, err := e.WaysIn(ctx, r)
		if err == nil {
			fmt.Print(x.Text())
		}
		return err
	case "report":
		to := r.Name + "-security.html"
		if len(args) > 0 {
			to = args[0]
		}
		x, err := e.Paper(ctx, r)
		if err != nil {
			return err
		}
		b, err := x.HTML()
		if err == nil {
			err = os.WriteFile(to, b, 0o600)
		}
		if err == nil {
			fmt.Println("Saved: " + to)
		}
		return err
	case "cloud-look", "server-look":
		if len(args) != 1 {
			return errors.New("usage: revlock cloud-look aws|google|azure, or revlock server-look NAME")
		}
		var err error
		if cmd == "cloud-look" {
			err = e.LookAtCloud(ctx, r, args[0])
		} else {
			err = e.LookAtServer(ctx, r, args[0])
		}
		if err != nil {
			return err
		}
		return dangers(ctx, e, r, nil)
	case "bases":
		x, err := e.CompareBases(ctx, r)
		if err != nil {
			return err
		}
		for _, b := range x.List {
			fmt.Printf("%s:%d\n", b.Path, b.Line)
			if b.Ended != "" {
				fmt.Println("  This version gets no more repairs since " + b.Ended + ".")
			}
			for i, s := range append([]engine.BaseSeen{b.Now}, b.Others...) {
				say := fmt.Sprintf("%d known holes, %d packages, %d MB", s.Holes, s.Packages, s.MB)
				if s.Problem != "" {
					say = s.Problem
				} else if s.Unsure {
					say = "its packages could not be compared"
				}
				if s.Signed != "" {
					say += ", a signature is there"
				}
				mark := "  "
				if s.Name == b.Best {
					mark = green("→ ")
				} else if i == 0 {
					mark = "• "
				}
				fmt.Printf("  %s%-44s %s\n", mark, s.Name, dim(say))
			}
		}
		return nil
	case "holes":
		return dangers(ctx, e, r, args)
	case "parts":
		b, err := e.Parts(ctx, r)
		if err == nil {
			fmt.Println(string(b))
		}
		return err
	case "allow":
		return allow(ctx, e, r, args)
	case "log":
		return logCmd(ctx, e, r, args)
	case "logs":
		f, pos, err := flags(args, "all")
		if err != nil {
			return err
		}
		id := ""
		if len(pos) > 0 {
			id = pos[0]
		}
		_, l, err := e.Logs(ctx, r, id, f["all"] == "")
		if err != nil {
			return err
		}
		if len(l) == 0 {
			fmt.Println("The latest check has no failures.")
		}
		for _, s := range l {
			fmt.Printf("%s %s\n%s\n", dim("== "+s.Name), state(s.Status), s.Content)
		}
		return nil
	case "pr":
		return prCmd(ctx, e, r, args)
	case "issue", "issues":
		return issueCmd(ctx, e, r, args)
	case "work":
		return workCmd(ctx, e, r, home, args)
	case "ask":
		return askCmd(ctx, e, r, home, args)
	case "jobs":
		return jobsCmd(ctx, e, r)
	case "recipes":
		return recipesCmd(ctx, e, r)
	case "brain":
		return brainCmd(ctx, e, r, args)
	case "ship":
		return ship(ctx, e, r, pub, args)
	case "rollback":
		return rollback(ctx, e, r, pub, args)
	case "releases":
		return releases(ctx, e, r)
	case "cloud":
		return cloud(ctx, e, r, args)
	case "sync":
		f, _, err := flags(args, "pull", "all")
		if err != nil {
			return err
		}
		if f["pull"] == "" {
			if err := r.NeedCfg(); err != nil {
				return err
			}
			if g := "push " + r.Cfg.Project.Remote; !e.Granted(r, g) {
				if err := needPerson(ctx, f, "send the code of %s to %s", r.Name, r.Cfg.Project.Remote); err != nil {
					return err
				}
				if err := e.Grant(r, g); err != nil {
					return err
				}
				e.Audit(r.ID, "person", "allowed", g)
			}
		}
		s, err := e.Sync(ctx, r, engine.SyncOpts{Push: f["pull"] == "", Branch: f["branch"], All: f["all"] != ""})
		if err != nil {
			return err
		}
		return printSync(s, f["pull"] != "")
	case "invite":
		f, _, err := flags(args, "look")
		if err != nil {
			return err
		}
		if err := needPerson(ctx, f, "show the invite to %s, which gives access to its code", r.Name); err != nil {
			return err
		}
		s, err := e.Invite(ctx, r, f["look"] != "")
		if err != nil {
			return err
		}
		fmt.Println(s)
		fmt.Fprintln(os.Stderr, yellow("This contains the encryption key. Send it only through a private channel."))
		return nil
	case "team":
		return team(ctx, e, r, home, args)
	case "dsn":
		if err := r.NeedCfg(); err != nil {
			return err
		}
		d := e.Creds(r.Cfg.Ingest.Endpoint).DSN
		if d == "" {
			return errors.New("crash reporting is not set up here: run `revlock cloud` with a server of your own")
		}
		fmt.Println(d)
		return nil
	case "mirror":
		f, pos, err := flags(args)
		if err != nil {
			return err
		}
		if err := needPerson(ctx, f, "push %s to GitHub", r.Name); err != nil {
			return err
		}
		b := ""
		if len(pos) > 0 {
			b = pos[0]
		}
		s, err := e.MirrorPush(ctx, r, b)
		if s != "" {
			fmt.Println(s)
		}
		return err
	}
	return fmt.Errorf("unknown command %q, see `revlock help`", cmd)
}

func printSync(s *engine.SyncResult, pull bool) error {
	for _, b := range s.Pulled {
		fmt.Println("pulled  " + b)
	}
	for _, b := range s.Pushed {
		fmt.Println("pushed  " + b)
	}
	if s.Mirror != "" {
		fmt.Println("mirror  " + s.Mirror)
	}
	if s.MirrorError != "" {
		fmt.Println(yellow("mirror  " + s.MirrorError))
	}
	for _, b := range s.Diverged {
		fmt.Println(yellow("diverged") + " " + b + ": run `git merge revlock/" + b + "`, then sync again")
	}
	if len(s.Diverged) > 0 {
		return errSilent
	}
	fmt.Println(green("In sync") + dim(fmt.Sprintf(" (revision %d, %d KB sent)", s.Seq, (s.Bytes+1023)/1024)))
	return nil
}

func status(ctx context.Context, e *engine.Engine, r *engine.Repo) error {
	s, err := e.Status(ctx, r)
	if err != nil {
		return err
	}
	c := s.Commit
	if len(c) > 10 {
		c = c[:10]
	}
	fmt.Printf("%s  %s %s %s\n", s.Repo, s.Branch, dim(c), s.Subject)
	fmt.Printf("check   %s", state(s.Check))
	if s.Signer != "" {
		fmt.Print(dim("  signed " + s.Signer))
	}
	if s.Ran != nil && s.Ran.Dirty {
		fmt.Print(dim("  the last one " + s.Ran.Status + ", with files that were not in the commit"))
	}
	fmt.Println()
	if s.Dirty {
		fmt.Printf("changes %d uncommitted\n", len(s.Changes))
	}
	switch {
	case !s.Configured:
		fmt.Println("config  no revlock.toml, run `revlock init`")
	case s.Remote == "":
		fmt.Println("sync    local only")
	default:
		fmt.Printf("sync    %d to push, %d to pull", s.Unpushed, s.Behind)
		if s.LastSyncedAt != nil {
			fmt.Print(dim("  last " + when(*s.LastSyncedAt)))
		}
		fmt.Println()
	}
	x, err := e.Releases(ctx, r)
	if err != nil {
		return err
	}
	for _, v := range x["environments"].([]map[string]any) {
		fmt.Printf("live    %s %s\n", v["name"], green(v["active"].(string)))
	}
	return nil
}

func check(ctx context.Context, e *engine.Engine, r *engine.Repo, pub *forwarder, args []string) error {
	f, pos, err := flags(args, "verbose")
	if err != nil {
		return err
	}
	pub.verbose = f["verbose"] != ""
	pub.steps = true
	res, err := e.Check(ctx, r, "cli", pos, nil)
	if err != nil {
		return err
	}
	for _, s := range res.Steps {
		if s.Status == "failed" {
			fmt.Printf("\n%s\n\n", s.Error)
		}
	}
	sec := fmt.Sprintf("%.1fs", float64(res.DurationMS)/1000)
	if res.Status != "passed" {
		fmt.Println(red(strings.ToUpper(res.Status)) + " in " + sec)
		if res.Note != "" {
			fmt.Println(res.Note)
		}
		if len(res.Steps) > 0 {
			fmt.Println(dim("Full log: revlock logs --all"))
		}
		return errSilent
	}
	fmt.Println(green("PASS") + " in " + sec)
	if res.Attestation != "" {
		fmt.Println(dim("Signed by " + e.KeyID + " for commit " + res.Commit[:10]))
	}
	if res.Note != "" {
		fmt.Println(yellow(res.Note))
	}
	return nil
}

func ship(ctx context.Context, e *engine.Engine, r *engine.Repo, pub *forwarder, args []string) error {
	f, pos, err := flags(args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: revlock ship VERSION [env]")
	}
	env, err := pickEnv(r, pos[1:])
	if err != nil {
		return err
	}
	p, err := e.PlanShip(ctx, r, pos[0], env, f["notes"])
	if err != nil {
		return err
	}
	fmt.Printf("Ship %s to %s: %s %s\n", p.Version, env, dim(p.Commit[:10]), p.Subject)
	if f["yes"] == "" && tty(os.Stdin) && !confirm("Deploy?") {
		return errSilent
	}
	say := fmt.Sprintf("deploy %s of %s to %s (commit %.10s)", p.Version, r.Name, env, p.Commit)
	if err := needPerson(ctx, f, "%s", say); err != nil {
		return err
	}
	e.Audit(r.ID, "person", "deploy", say)
	pub.deploys = true
	res, err := e.Ship(ctx, r, pos[0], env, f["notes"])
	if err != nil {
		return err
	}
	if g, ok := r.Cfg.Guard[env]; ok && res.Status == "healthy" && res.Warning == "" && r.Cfg.Ingest.Endpoint != "" && g.OnBreach != "triage_only" && e.Environment(ctx, r, env).Previous != "" {
		w := g.WatchWindow
		if w == "" {
			w = "15m"
		}
		note := "Crash guard is on for " + w + "."
		if g.EdgeRollbackWebhook == "" {
			note += " Keep this computer awake, or set edge_rollback_webhook so the cloud can roll back without it."
		}
		defer fmt.Println(note)
	}
	return printRelease(res)
}

func pickEnv(r *engine.Repo, pos []string) (string, error) {
	if err := r.NeedCfg(); err != nil {
		return "", err
	}
	if len(pos) > 0 {
		return pos[0], nil
	}
	if len(r.Cfg.Deploy) == 1 {
		for n := range r.Cfg.Deploy {
			return n, nil
		}
	}
	if len(r.Cfg.Deploy) == 0 {
		return "", errors.New("add a [deploy.prod] section with a command to revlock.toml first")
	}
	var l []string
	for n := range r.Cfg.Deploy {
		l = append(l, n)
	}
	sort.Strings(l)
	return "", errors.New("choose an environment: " + strings.Join(l, ", "))
}

func printRelease(x *engine.ReleaseResult) error {
	if x.Warning != "" {
		fmt.Println(yellow(x.Warning))
	}
	if len(x.Closed) > 0 {
		fmt.Println("closed " + strings.Join(x.Closed, ", "))
	}
	switch x.Status {
	case "healthy":
		fmt.Println(green(x.Version+" is live") + " on " + x.Env)
		return nil
	case "rolled_back":
		fmt.Println(red(x.Version+" failed: ") + x.Error)
		fmt.Println(yellow(x.Env + " was rolled back to " + x.RolledBackTo))
	default:
		fmt.Println(red(x.Version+" failed: ") + x.Error)
	}
	return errSilent
}

func rollback(ctx context.Context, e *engine.Engine, r *engine.Repo, pub *forwarder, args []string) error {
	f, pos, err := flags(args)
	if err != nil {
		return err
	}
	to := ""
	var envs []string
	for _, p := range pos {
		if _, ok := map[bool]int{true: 1}[len(p) > 1 && (p[0] == 'v' || p[0] >= '0' && p[0] <= '9') && strings.Count(p, ".") >= 2]; ok {
			to = p
		} else {
			envs = append(envs, p)
		}
	}
	env, err := pickEnv(r, envs)
	if err != nil {
		return err
	}
	if to, err = e.RollbackTarget(ctx, r, env, to); err != nil {
		return err
	}
	if f["yes"] == "" && tty(os.Stdin) && !confirm(fmt.Sprintf("Roll %s back from %s to %s?", env, e.Environment(ctx, r, env).Active, to)) {
		return errSilent
	}
	if err := needPerson(ctx, f, "take %s on %s back to %s", r.Name, env, to); err != nil {
		return err
	}
	e.Audit(r.ID, "person", "rollback", env+" to "+to)
	pub.deploys = true
	res, err := e.Rollback(ctx, r, env, to, "Rolled back from the command line")
	if err != nil {
		return err
	}
	return printRelease(res)
}

func releases(ctx context.Context, e *engine.Engine, r *engine.Repo) error {
	x, err := e.Releases(ctx, r)
	if err != nil {
		return err
	}
	for _, v := range x["environments"].([]map[string]any) {
		fmt.Printf("%-10s %s  previous %v\n", v["name"], green(v["active"].(string)), v["previous"])
	}
	l := x["releases"].([]map[string]any)
	if len(l) == 0 {
		fmt.Println("Nothing has been shipped yet.")
	}
	for i, v := range l {
		if i == 15 {
			break
		}
		fmt.Printf("%-9s %-10s %-9s %-12s %s\n", when(v["started_at"].(int64)), v["version"], v["env"], state(v["status"].(string)), v["action"])
	}
	return nil
}

func text(f map[string]string, pos []string, i int) string {
	if f["body"] != "" {
		return f["body"]
	}
	if len(pos) > i {
		return strings.Join(pos[i:], " ")
	}
	return ""
}

func prCmd(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	f, pos, err := flags(args, "all")
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		pos = []string{"list"}
	}
	need := func() error {
		if len(pos) < 2 {
			return fmt.Errorf("usage: revlock pr %s N", pos[0])
		}
		return nil
	}
	switch pos[0] {
	case "list":
		want := map[string]string{"state": "open"}
		if f["all"] != "" {
			want = nil
		}
		l, err := e.List(ctx, r, engine.PRs, "", want)
		if err != nil {
			return err
		}
		if len(l) == 0 {
			fmt.Println("No open changes.")
		}
		for _, o := range l {
			fmt.Printf("#%-4s %-7s %s %s\n", o.ID, o.Fields["state"], o.Fields["title"], dim(o.Fields["source"]+" -> "+o.Fields["target"]))
		}
		return nil
	case "create":
		o, err := e.PRCreate(ctx, r, "", text(map[string]string{}, pos, 1), f["from"], f["to"], f["body"], f["issue"])
		if err != nil {
			return err
		}
		fmt.Println("Opened #" + o.ID)
		return nil
	case "view":
		if err := need(); err != nil {
			return err
		}
		v, err := e.PRRead(ctx, r, pos[1], 0)
		if err != nil {
			return err
		}
		fmt.Printf("#%s %s\n%s -> %s, %s, check %s\n", v.PR.ID, v.PR.Fields["title"], v.PR.Fields["source"], v.PR.Fields["target"], v.PR.Fields["state"], state(v.Check))
		if s := v.PR.Fields["summary"]; s != "" {
			fmt.Println("\n" + s)
		}
		for _, c := range v.PR.Comments {
			at := ""
			if c.File != "" {
				at = fmt.Sprintf(" %s:%d", c.File, c.Line)
			}
			fmt.Printf("\n%s\n%s\n", dim(c.Author+at), c.Body)
		}
		fmt.Println("\n" + v.Diff)
		return nil
	case "comment":
		if err := need(); err != nil {
			return err
		}
		n, _ := strconv.Atoi(f["line"])
		_, err := e.PRComment(ctx, r, "", pos[1], f["file"], n, text(f, pos, 2))
		return err
	case "merge", "close":
		if err := need(); err != nil {
			return err
		}
		if pos[0] == "close" {
			_, err = e.PRClose(ctx, r, "", pos[1])
		} else {
			if err = e.Gate(ctx, r, pos[1]); err == nil {
				_, err = e.PRMerge(ctx, r, "", pos[1])
			}
		}
		if err == nil {
			fmt.Printf("#%s %sd\n", strings.TrimPrefix(pos[1], "#"), pos[0])
		}
		return err
	}
	return fmt.Errorf("unknown: pr %s", pos[0])
}

func issueCmd(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	f, pos, err := flags(args, "all")
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		pos = []string{"list"}
	}
	if pos[0] != "list" && pos[0] != "create" && len(pos) < 2 {
		return fmt.Errorf("usage: revlock issue %s ID", pos[0])
	}
	switch pos[0] {
	case "list":
		l, err := e.List(ctx, r, engine.Issues, text(map[string]string{}, pos, 1), map[string]string{"state": f["state"]})
		if err != nil {
			return err
		}
		n := 0
		for _, o := range l {
			if o.Fields["state"] == "done" && f["all"] == "" && f["state"] == "" {
				continue
			}
			n++
			extra := ""
			if o.Fields["occurrences"] != "" {
				extra = dim(" " + o.Fields["occurrences"] + "x in " + o.Fields["introduced_in_release"])
			}
			fmt.Printf("%-9s %-12s %-7s %s%s\n", o.ID, state(o.Fields["state"]), state(o.Fields["priority"]), o.Fields["title"], extra)
		}
		if n == 0 {
			fmt.Println("No open issues.")
		}
		return nil
	case "create":
		o, err := e.IssueCreate(ctx, r, "", text(map[string]string{}, pos, 1), f["body"], f["priority"], "manual")
		if err != nil {
			return err
		}
		fmt.Println("Created " + o.ID)
		return nil
	case "view":
		c, err := e.IssueContext(ctx, r, pos[1], 0)
		if err != nil {
			return err
		}
		o := c.Issue
		fmt.Printf("%s %s\n%s, %s\n", o.ID, o.Fields["title"], state(o.Fields["state"]), state(o.Fields["priority"]))
		if b := o.Fields["body"]; b != "" {
			fmt.Println("\n" + b)
		}
		for _, w := range c.Warnings {
			fmt.Println(yellow(w))
		}
		if len(c.Stack) > 0 {
			fmt.Println("\n" + red(c.Error))
			for _, s := range c.Stack {
				fmt.Printf("  %s %s\n", s.Function, dim(fmt.Sprintf("%s:%d", s.File, s.Line)))
			}
		}
		for _, m := range o.Comments {
			fmt.Printf("\n%s\n%s\n", dim(m.Author), m.Body)
		}
		if c.Diff != "" {
			fmt.Printf("\n%s\n%s\n", dim("Changed in "+c.DiffRange), c.Diff)
		}
		return nil
	case "start":
		o, sw, err := e.IssueStart(ctx, r, "", pos[1])
		if err != nil {
			return err
		}
		if sw {
			fmt.Println("Now on " + o.Fields["branch"])
		} else {
			fmt.Println("Created " + o.Fields["branch"] + ". Commit your changes, then switch to it.")
		}
		return nil
	case "done":
		_, err := e.IssueUpdate(ctx, r, "", pos[1], map[string]string{"state": "done"}, "")
		return err
	case "comment":
		_, err := e.IssueUpdate(ctx, r, "", pos[1], nil, text(f, pos, 2))
		return err
	}
	return fmt.Errorf("unknown: issue %s", pos[0])
}

func cloud(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	f, pos, err := flags(args)
	if err != nil {
		return err
	}
	if err := r.NeedCfg(); err != nil {
		return err
	}
	if len(pos) > 0 && pos[0] == "delete" {
		if err := needPerson(ctx, f, "delete the cloud project of %s", r.Name); err != nil {
			return err
		}
		if f["yes"] == "" && !confirm("Permanently delete the encrypted remote, its releases and all crash data?") {
			return errSilent
		}
		if err := e.API(ctx, r, "DELETE", "", nil, nil); err != nil {
			return err
		}
		fmt.Println("Deleted. Remove `remote` and [ingest] from revlock.toml. Your local repository is untouched.")
		return nil
	}
	if len(pos) > 0 && pos[0] == "secret" {
		if err := needPerson(ctx, nil, "show the webhook secret of %s", r.Name); err != nil {
			return err
		}
		x := e.Creds(r.Cfg.Ingest.Endpoint).WebhookSecret
		if x == "" {
			return errors.New("crash reporting is not set up here: run `revlock cloud` with a server of your own")
		}
		fmt.Println(x)
		return nil
	}
	if r.Cfg.Ingest.Endpoint == "" {
		host := cloudHost
		if h := os.Getenv("REVLOCK_CLOUD"); h != "" {
			host = h
		}
		if host == "" {
			return errors.New("this needs a server of your own: put its address into REVLOCK_CLOUD and try again. The docs say how to run one. For a copy your team shares, a bucket is enough: set [project] remote")
		}
		if _, err := e.CloudCreate(ctx, r, host); err != nil {
			return err
		}
		if r, err = e.Open(ctx, r.Path); err != nil {
			return err
		}
		fmt.Println(green("Connected.") + " Commit revlock.toml, then run `revlock sync`.")
		fmt.Println("Code, issues and builds are encrypted on this machine before upload. If you lose the key in ~/.revlock, nobody can recover them.\nCrash reports are the exception: the server has to read those to group them.")
	}
	var u struct {
		Bytes int64 `json:"bytes"`
		Quota int64 `json:"quota"`
	}
	if err := e.API(ctx, r, "GET", "", nil, &u); err != nil {
		return err
	}
	fmt.Printf("remote  %s\nused    %.1f of %d MB\ndsn     %s\n", r.Cfg.Ingest.Endpoint, float64(u.Bytes)/(1<<20), u.Quota>>20, e.Creds(r.Cfg.Ingest.Endpoint).DSN)
	return nil
}

func join(ctx context.Context, e *engine.Engine, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: revlock join INVITE [dir]")
	}
	inv, err := engine.ParseInvite(args[0])
	if err != nil {
		return err
	}
	wd, _ := os.Getwd()
	if len(args) == 1 {
		if r, err := e.Open(ctx, wd); err == nil && r.Cfg != nil && r.Cfg.Project.Remote == inv.Remote {
			if err := e.SaveCreds(inv.Remote, inv.Creds); err != nil {
				return err
			}
			fmt.Println("This copy is connected. Run `revlock sync`.")
			return nil
		}
	}
	dir := filepath.Join(wd, inv.Name)
	if len(args) > 1 {
		if dir, err = filepath.Abs(args[1]); err != nil {
			return err
		}
	}
	if err := e.Clone(ctx, inv, dir); err != nil {
		return err
	}
	fmt.Println("Cloned into " + dir)
	return nil
}

func team(ctx context.Context, e *engine.Engine, r *engine.Repo, home string, args []string) error {
	if len(args) == 2 && args[0] == "live" {
		return setPref(ctx, e, r, home, args[1], "Sharing with the team", func(p *engine.Prefs, v bool) { p.Live = v })
	}
	if len(args) == 2 && args[0] == "revoke" {
		if err := needPerson(ctx, nil, "take the trust away from key %s", args[1]); err != nil {
			return err
		}
		if err := e.RevokeKey(ctx, r, args[1]); err != nil {
			return err
		}
		fmt.Println("Revoked. Its signatures no longer count. To end its access to the code too, run `revlock team cut-off`.")
		return nil
	}
	f, args, err := flags(args)
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "cut-off" {
		if err := needPerson(ctx, f, "end everybody else's access to %s", r.Name); err != nil {
			return err
		}
		if err := e.CutOff(ctx, r); err != nil {
			return err
		}
		e.Audit(r.ID, "person", "cut_off", "")
		fmt.Println("Only this computer has access now. Send new invites to the people who stay: `revlock invite`. What others already copied stays with them.")
		return nil
	}
	if len(args) > 0 {
		return errors.New("usage: revlock team [live on|off | revoke KEY | cut-off]")
	}
	l, err := e.DB.Rows(ctx, `SELECT key_id,owner,role,revoked_at FROM trusted_keys WHERE repo_id=? ORDER BY added_at`, r.ID)
	if err != nil {
		return err
	}
	if len(l) == 0 {
		fmt.Println("Only this machine: " + e.KeyID)
	}
	for _, k := range l {
		s := k["role"].(string)
		if k["revoked_at"] != "" {
			s = red("revoked")
		}
		fmt.Printf("%s  %-24s %s\n", k["key_id"], k["owner"], s)
	}
	return nil
}

func decide(ctx context.Context, ok bool, args []string) error {
	// Without a terminal this is most likely the agent itself trying to answer its own request.
	if !tty(os.Stdin) {
		return errors.New("only a person at a terminal, or in the UI, can answer requests")
	}
	home, err := engine.Home()
	if err != nil {
		return err
	}
	var l []struct {
		ID     string `json:"id"`
		Repo   string `json:"repo"`
		Client string `json:"client"`
		Impact string `json:"impact"`
	}
	if err := ipc(ctx, home, "GET", "/pending", nil, &l); err != nil {
		return errors.New("the daemon is not running, so nothing is waiting")
	}
	if len(l) == 0 {
		fmt.Println("Nothing is waiting for approval.")
		return nil
	}
	i, note := 0, strings.Join(args, " ")
	if len(args) > 0 {
		for j, x := range l {
			if x.ID == args[0] {
				i, note = j, strings.Join(args[1:], " ")
			}
		}
	}
	if len(l) > 1 && (len(args) == 0 || l[i].ID != args[0]) {
		for _, x := range l {
			fmt.Printf("%s  %s in %s: %s\n", x.ID, x.Client, x.Repo, strings.SplitN(x.Impact, "\n", 2)[0])
		}
		return errors.New("several requests are waiting, pass the ID of one")
	}
	x := l[i]
	fmt.Printf("%s in %s\n\n%s\n\n", x.Client, x.Repo, x.Impact)
	if ok && !confirm("Approve?") {
		return errSilent
	}
	if err := ipc(ctx, home, "POST", "/approve", map[string]any{"id": x.ID, "approved": ok, "note": note}, nil); err != nil {
		return err
	}
	fmt.Println(map[bool]string{true: green("Approved"), false: red("Rejected")}[ok])
	return nil
}

func daemonCmd(ctx context.Context, args []string) error {
	f, pos, err := flags(args)
	if err != nil {
		return err
	}
	home, err := engine.Home()
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		ui := f["ui"]
		if ui == "" {
			ui = "127.0.0.1:4173"
		}
		if !strings.HasPrefix(ui, "127.0.0.1:") && !strings.HasPrefix(ui, "localhost:") {
			return errors.New("the UI only listens on this machine: use 127.0.0.1:PORT")
		}
		daemon.CloudHost = cloudHost
		return daemon.Run(ctx, ui, version)
	}
	var i daemon.Info
	err = ipc(ctx, home, "GET", "/info", nil, &i)
	switch pos[0] {
	case "status":
		if err != nil {
			if f, ferr := os.OpenFile(filepath.Join(home, "locks", "vault"), os.O_RDWR, 0o600); ferr == nil {
				free := sys.TryLock(f)
				f.Close()
				if !free {
					fmt.Println("starting, and waiting for you: answer the macOS window that asks about the keychain")
					return nil
				}
			}
			fmt.Println("not running")
			return nil
		}
		fmt.Printf("running, pid %d, %s, version %s\n", i.PID, i.UI, i.Version)
		return nil
	case "stop":
		if err != nil {
			fmt.Println("not running")
			return nil
		}
		return ipc(ctx, home, "POST", "/stop", nil, nil)
	}
	return fmt.Errorf("unknown: daemon %s", pos[0])
}

func mcpCmd(ctx context.Context) error {
	home, err := engine.Home()
	if err != nil {
		return err
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	session := os.Getenv("REVLOCK_SESSION") // set by Revlock for an agent it started itself
	boxed := session != ""
	if !boxed {
		session = store.NewID()
	}
	return mcp.Serve(ctx, os.Stdin, os.Stdout, version, boxed, func(ctx context.Context, client, tool string, args json.RawMessage) (string, bool) {
		if !boxed { // in a sandbox only the agents' socket can be reached
			if _, err := ensureDaemon(ctx, home); err != nil {
				return err.Error(), true
			}
		}
		var res daemon.ToolResult
		if err := ipcAt(ctx, daemon.AgentSocket(home), "POST", "/tool", daemon.ToolCall{Dir: wd, Client: client, Tool: tool, Args: args, Session: session}, &res); err != nil {
			return "revlock daemon: " + err.Error(), true
		}
		return res.Text, res.IsError
	})
}

func initCmd(ctx context.Context, e *engine.Engine, wd string, args []string) error {
	f, _, err := flags(args, "mirror", "host")
	if err != nil {
		return err
	}
	r, err := e.Open(ctx, wd)
	if err != nil {
		return err
	}
	p := filepath.Join(r.Path, config.FileName)
	if _, err := os.Stat(p); err == nil {
		return errors.New("revlock.toml already exists")
	}
	s := engine.Template(r, f["mirror"] != "", f["host"] != "")
	if _, err := config.Parse([]byte(s)); err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		return err
	}
	if r, err = e.Open(ctx, r.Path); err != nil {
		return err
	}
	fmt.Println("Created revlock.toml. Look it over, commit it, then run `revlock check`.")
	fmt.Println(dim("For agents: revlock connect"))
	return nil
}

// printable keeps text from strangers from steering the terminal.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
