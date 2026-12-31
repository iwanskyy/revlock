package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"revlock/internal/agents"
	"revlock/internal/engine"
)

func openUI(ctx context.Context, home string, args []string) error {
	f, _, err := flags(args, "local", "open")
	if err != nil {
		return err
	}
	i, err := ensureDaemon(ctx, home)
	if err != nil {
		return err
	}
	u, at := i.UI+"/?token="+i.Token, i.UI
	if f["local"] == "" && (cloudHost != "" || os.Getenv("REVLOCK_CLOUD") != "") {
		var r struct{ URL string }
		if err := ipc(ctx, home, "POST", "/web", nil, &r); err != nil {
			fmt.Fprintln(os.Stderr, yellow("warning:"), "the app on the web is not available, opening the one on this computer:", err)
		} else {
			u = r.URL
			at, _, _ = strings.Cut(u, "#")
		}
	}
	op := "xdg-open"
	if runtime.GOOS == "darwin" {
		op = "open"
	}
	if runtime.GOOS == "windows" {
		op = "explorer"
	}
	if !tty(os.Stdout) && f["open"] == "" || os.Getenv("REVLOCK_NO_OPEN") != "" || exec.Command(op, u).Start() != nil {
		fmt.Println(u)
		return nil
	}
	fmt.Println("Opening " + at)
	return nil
}

func addCmd(ctx context.Context, e *engine.Engine, home string, args []string) error {
	f, pos, err := flags(args, "no-check")
	if err != nil {
		return err
	}
	src := "."
	if len(pos) > 0 {
		src = pos[0]
	}
	if _, err := os.Stat(src); err == nil {
		if src, err = filepath.Abs(src); err != nil {
			return err
		}
	}
	im, err := e.Import(ctx, src, engine.Choice{Name: f["name"]}, func(s string) { fmt.Println(dim(s + " …")) })
	if im == nil {
		return err
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, yellow("warning:"), err)
	}
	if im.Known {
		fmt.Printf("%s is already in Revlock.\n", im.Name)
	} else {
		fmt.Printf("%s %s, in %s\n", green("Added"), im.Name, im.Path)
	}
	if im.Issues+im.PRs > 0 {
		fmt.Printf("%d issues and %d pull requests came along.\n", im.Issues, im.PRs)
	}
	if len(im.LeftOut) > 0 {
		fmt.Println("Kept out of the first commit: " + strings.Join(im.LeftOut, ", "))
	}
	for _, n := range im.Notes {
		fmt.Println(n)
	}
	if im.Wrote && f["no-check"] == "" {
		fmt.Println(dim("Next: `revlock check` in that folder, or `revlock ui`."))
	}
	return nil
}

func projectsCmd(ctx context.Context, e *engine.Engine) error {
	l, err := e.Discover(ctx)
	if err != nil {
		return err
	}
	n := 0
	for _, f := range l {
		if f.Repo != "" {
			fmt.Printf("%-24s %s\n", f.Name, dim(f.Path))
			n++
		}
	}
	if n < len(l) {
		fmt.Println(dim("\nFound on this computer, add one with `revlock add PATH`:"))
		for _, f := range l {
			if f.Repo == "" {
				fmt.Printf("%-24s %s\n", f.Name, dim(f.Path+"  "+strings.Join(f.By, ", ")))
			}
		}
	}
	return nil
}

func connectCmd(ctx context.Context, args []string) error {
	f, pos, err := flags(args, "off", "all", "memory")
	if err != nil {
		return err
	}
	if f["memory"] != "" {
		if err := needTTY(f, "Changing the settings of Claude Code"); err != nil {
			return err
		}
		p, err := os.Executable()
		if err != nil {
			return err
		}
		if err := agents.Remember(p, f["off"] == ""); err != nil {
			return err
		}
		if f["off"] != "" {
			fmt.Println("Claude Code no longer gets the project's memory on its own.")
		} else {
			fmt.Println("Claude Code gets the project's memory at every start and after every shortened conversation.")
		}
		return nil
	}
	l, err := agents.List()
	if err != nil {
		return err
	}
	if len(pos) == 0 && f["all"] == "" {
		for _, a := range l {
			s := dim("not on this computer")
			switch {
			case a.Error != "":
				s = red(a.Error)
			case a.Stale:
				s = yellow("points at an old copy of Revlock, connect it again")
			case a.Connected:
				s = green("connected")
			case a.Installed:
				s = "ready to connect"
			}
			fmt.Printf("%-16s %-16s %s\n", a.ID, a.Name, s)
		}
		fmt.Println(dim("\nrevlock connect NAME…   or   revlock connect --all\nChatGPT, Claude and Grok in a browser: `revlock ui`, Add project, then Add to Claude, ChatGPT or Grok"))
		return nil
	}
	if err := needTTY(f, "Changing the settings of your AI tools"); err != nil {
		return err
	}
	p, err := os.Executable()
	if err != nil {
		return err
	}
	bad := false
	for _, a := range l {
		want := f["all"] != "" && a.Installed
		for _, x := range pos {
			want = want || x == a.ID
		}
		if !want {
			continue
		}
		do := func() (*agents.Agent, error) { return agents.Connect(ctx, a.ID, p) }
		word := "connected"
		if f["off"] != "" {
			do, word = func() (*agents.Agent, error) { return agents.Disconnect(ctx, a.ID) }, "disconnected"
		}
		if _, err := do(); err != nil {
			fmt.Printf("%-16s %s\n", a.Name, red(err.Error()))
			bad = true
			continue
		}
		if a.Restart {
			word += ", restart it to see the change"
		}
		fmt.Printf("%-16s %s\n", a.Name, green(word))
	}
	for _, x := range pos {
		if !func() bool {
			for _, a := range l {
				if a.ID == x {
					return true
				}
			}
			return false
		}() {
			return errors.New("unknown tool " + x + ": see `revlock connect`")
		}
	}
	if bad {
		return errSilent
	}
	return nil
}
