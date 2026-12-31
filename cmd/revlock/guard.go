package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"revlock/internal/engine"
)

// guardCmd turns the guard on and off, and is what its files call.
func guardCmd(ctx context.Context, e *engine.Engine, args []string) error {
	what := ""
	if len(args) > 0 {
		what = args[0]
	}
	switch what {
	case "on", "off":
		if what == "on" && runtime.GOOS == "windows" {
			return errors.New("the guard works on macOS and Linux only for now")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		l, err := e.SetGuard(what == "on", exe)
		for _, f := range l {
			fmt.Println("Changed " + f)
		}
		if err == nil && what == "on" {
			fmt.Println("The guard is on. It asks osv.dev about the names and versions of packages before they are installed. Open a new terminal window.")
		} else if err == nil {
			fmt.Println("The guard is off.")
		}
		return err
	case "", "status":
		if e.GuardOn() {
			fmt.Println("The guard is on. Turn it off with: revlock guard off")
		} else {
			fmt.Println("The guard is off. Turn it on with: revlock guard on")
		}
		return nil
	case "run":
		if len(args) < 2 {
			return errors.New("usage: revlock guard run TOOL ...")
		}
		return guardRun(ctx, e, args[1], args[2:])
	}
	return errors.New("usage: revlock guard on|off|status")
}

func guardRun(ctx context.Context, e *engine.Engine, tool string, args []string) error {
	real, err := e.RealTool(tool)
	if err != nil {
		return err
	}
	if os.Getenv("REVLOCK_GUARD_IN") == "" && os.Getenv("REVLOCK_GUARD") != "off" {
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		x, err := e.Guard(ctx, tool, real, dir, args)
		if err != nil {
			fmt.Fprintln(os.Stderr, red("revlock guard: "+err.Error()+". Nothing was installed. To go on without the check: REVLOCK_GUARD=off "+tool+" …"))
			return errSilent
		}
		if len(x.Bad) > 0 {
			fmt.Fprintln(os.Stderr, red("revlock guard: stopped. On the list of harmful packages: "+printable(strings.Join(x.Bad, ", "))+". Nothing was installed."))
			return errSilent
		}
		for _, t := range x.Trap {
			fmt.Fprintln(os.Stderr, yellow("revlock guard: "+printable(t)))
		}
		if x.Checked > 0 {
			more := ""
			if !x.Whole {
				more = " (what comes along with them was not checked)"
			}
			fmt.Fprintf(os.Stderr, "%s\n", dim(fmt.Sprintf("revlock guard: %d packages, none on the list of harmful ones%s", x.Checked, more)))
		}
	}
	c := exec.Command(real, args...) // not tied to ctx: the tool handles its own stop
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = append(os.Environ(), "REVLOCK_GUARD_IN=1")
	if err := c.Run(); err != nil {
		var x *exec.ExitError
		if errors.As(err, &x) {
			os.Exit(x.ExitCode())
		}
		return err
	}
	return nil
}
