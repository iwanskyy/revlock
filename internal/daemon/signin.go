package daemon

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"time"

	"revlock/internal/engine"
	"revlock/internal/sys"
)

// Inside the walls a tool can read its sign-in but not write a new one, so one that ran out stays that way.
var signedOutRe = regexp.MustCompile(`(?i)(token|session|sign-?in|login) (has |was )?expired|please run /login|not logged in`)

// renew lets the tool itself renew its sign-in, the way it does whenever a person uses it: outside the walls, with one fixed
// sentence, in an empty folder, without tools, settings or servers. Nothing from a project reaches this call.
func (m *maker) renews(ctx context.Context, path string) error {
	if len(m.renew) == 0 {
		return errors.New("no way to renew it")
	}
	dir, err := os.MkdirTemp("", "revlock-signin-")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, m.renew...)
	cmd.Dir, cmd.WaitDelay = dir, 5*time.Second
	sys.Group(cmd)
	return cmd.Run()
}

// signedIn runs a tool and, when its sign-in had run out before it did anything, renews that and runs it once more.
func (d *Daemon) signedIn(ctx context.Context, a *engine.AgentRun, m *maker, path string, run func() error) error {
	out := func(err error) bool {
		return ctx.Err() == nil && a.Cost == 0 && (err != nil || a.State == "failed") && (signedOutRe.MatchString(a.Summary) || err != nil && signedOutRe.MatchString(err.Error()))
	}
	err := run()
	if !out(err) {
		return err
	}
	if m.renews(ctx, path) == nil {
		d.e.RunLine(a, "said", "The sign-in of "+m.title+" had run out. It was renewed, so this starts again.")
		a.State, a.Summary = "running", ""
		if err = run(); !out(err) {
			return err
		}
	}
	a.State, a.Summary = "failed", m.title+" is not signed in any more. Open "+m.title+" on this computer once and sign in, then start this again. Revlock never sees your password."
	return nil
}
