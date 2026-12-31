package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"revlock/internal/engine"
)

// wake tells the background process that somebody works here now. It does the sharing and the landing, so it has to run.
func wake(ctx context.Context, e *engine.Engine, r *engine.Repo, home string) {
	if p := e.Prefs(ctx, r); !p.Live && !p.Autoland {
		return
	}
	_, err := ensureDaemon(ctx, home)
	if err == nil {
		err = ipc(ctx, home, "POST", "/awake", map[string]string{"repo_id": r.ID}, nil)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, yellow("warning:"), err)
	}
}

func setPref(ctx context.Context, e *engine.Engine, r *engine.Repo, home, v, what string, set func(*engine.Prefs, bool)) error {
	if v != "on" && v != "off" {
		return errors.New("say on or off")
	}
	if v == "on" {
		if err := needPerson(ctx, nil, "switch on for %s: %s", r.Name, strings.ToLower(what)); err != nil {
			return err
		}
	}
	p := e.Prefs(ctx, r)
	set(&p, v == "on")
	if err := e.SetPrefs(ctx, r, p); err != nil {
		return err
	}
	wake(ctx, e, r, home)
	fmt.Println(what + " is " + v + ".")
	return nil
}

func workCmd(ctx context.Context, e *engine.Engine, r *engine.Repo, home string, args []string) error {
	f, pos, err := flags(args)
	if err != nil {
		return err
	}
	defer wake(ctx, e, r, home)
	cmd := ""
	if len(pos) > 0 {
		cmd = pos[0]
	}
	lane := func() (*engine.Lane, error) {
		if len(pos) > 1 {
			return e.Lane(ctx, r, pos[1])
		}
		return e.LaneAt(ctx, r)
	}
	switch cmd {
	case "", "list":
		if cmd == "" && f["issue"] != "" {
			break
		}
		l, err := e.Lanes(ctx, r)
		if err != nil {
			return err
		}
		n := 0
		for _, x := range l {
			if !x.Active() {
				continue
			}
			n++
			fmt.Printf("%-3s %-9s %s  %s\n", x.ID, laneState(x.State), x.Title, dim(x.Who()+", "+x.Branch))
			if x.Message != "" {
				fmt.Println("    " + strings.SplitN(x.Message, "\n", 2)[0])
			}
			for _, o := range x.Overlaps {
				s := o.Text()
				if o.Kind == "conflict" {
					s = red(s)
				}
				fmt.Println("    " + s)
			}
		}
		if n == 0 {
			fmt.Println("Nobody is working on anything right now.")
		}
		return nil
	case "auto":
		if len(pos) != 2 {
			return errors.New("usage: revlock work auto on|off")
		}
		return setPref(ctx, e, r, home, pos[1], "Landing by itself", func(p *engine.Prefs, v bool) { p.Autoland = v })
	case "done":
		l, err := lane()
		if err != nil {
			return err
		}
		if _, err := ensureDaemon(ctx, home); err != nil { // it checks the lane again whenever the main branch moves
			fmt.Fprintln(os.Stderr, yellow("warning:"), err)
		}
		fmt.Println(dim("Merging with the newest main branch in a test copy and checking that …"))
		if l, err = e.WorkFinish(ctx, r, l, f["body"], "cli"); err != nil {
			return err
		}
		fmt.Printf("lane %s %s\n", l.ID, laneState(l.State))
		if l.Message != "" {
			fmt.Println(l.Message)
		}
		if l.State != "ready" {
			return errSilent
		}
		fmt.Println(dim("Land it with `revlock work land " + l.ID + "`."))
		return nil
	case "land":
		if err := needTTY(f, "Landing"); err != nil {
			return err
		}
		l, err := lane()
		if err != nil {
			return err
		}
		if l, err = e.Land(ctx, r, "", l.ID, "cli"); err != nil {
			return err
		}
		fmt.Println(green("Landed") + " " + l.Title)
		return nil
	case "drop":
		l, err := lane()
		if err != nil {
			return err
		}
		if l, err = e.Drop(ctx, r, "", l.ID); err != nil {
			return err
		}
		fmt.Println(strings.TrimSpace("Dropped. " + l.Message))
		return nil
	}
	var areas []string
	if f["area"] != "" {
		areas = strings.Split(f["area"], ",")
	}
	l, hints, err := e.WorkStart(ctx, r, engine.WorkOpts{Title: strings.Join(pos, " "), Issue: f["issue"], Areas: areas})
	if err != nil {
		return err
	}
	fmt.Printf("lane %s  %s\n", l.ID, l.Branch)
	for _, h := range hints {
		fmt.Println(yellow(h))
	}
	fmt.Printf("\ncd %q\n", l.Path)
	return nil
}

func laneState(s string) string {
	switch s {
	case "ready", "landed":
		return green(s)
	case "failed", "conflict":
		return red(s)
	}
	return s
}

func brainCmd(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	f, pos, err := flags(args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return errors.New("usage: revlock brain \"words\"")
	}
	switch {
	case pos[0] == "tree" && len(pos) == 1:
		t, err := e.Tree(ctx, r)
		if err != nil {
			return err
		}
		fmt.Print(t.Text())
	case pos[0] == "file" && len(pos) == 2:
		v, err := e.BrainFile(ctx, r, pos[1])
		if err != nil {
			return err
		}
		fmt.Print(v.Text())
	case pos[0] == "note" && len(pos) > 1:
		var files []string
		if f["file"] != "" {
			files = strings.Split(f["file"], ",")
		}
		o, err := e.Remember(ctx, r, "", f["kind"], strings.Join(pos[1:], " "), f["body"], files)
		if err != nil {
			return err
		}
		fmt.Println("Kept as note " + o.ID)
	default:
		a, err := e.Ask(ctx, r, strings.Join(pos, " "))
		if err != nil {
			return err
		}
		fmt.Print(a.Text())
	}
	return nil
}
