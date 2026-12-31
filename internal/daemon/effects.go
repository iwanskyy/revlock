package daemon

import (
	"context"
	"errors"
	"log"
	"net/http"

	"revlock/internal/engine"
)

// pictures shows what finished work looks like, one piece at a time, where the project says how its site is started.
func (d *Daemon) pictures(r *engine.Repo) {
	l := d.e.WantsPictures(d.ctx, r)
	if len(l) == 0 || !d.picturing.TryLock() {
		return
	}
	go func() {
		defer d.picturing.Unlock()
		if err := d.e.Pictures(d.ctx, r, l[0]); err != nil && d.ctx.Err() == nil {
			log.Printf("pictures of lane %s of %s: %v", l[0], r.Name, err)
		}
	}()
}

func (d *Daemon) effectRoutes(on func(string, func(context.Context, *engine.Repo, *http.Request) (any, error))) {
	on("GET /effects", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		l, err := d.e.Effects(ctx, p)
		return map[string]any{"effects": l, "site": p.Cfg != nil && p.Cfg.Preview.Command != "", "agents": len(startable()) > 0 && p.Cfg != nil}, err
	})
	on("POST /effects/{n}/pictures", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		if !d.picturing.TryLock() {
			return nil, errors.New("Revlock takes other pictures right now. Try again in a few minutes")
		}
		n := r.PathValue("n")
		go func() {
			defer d.picturing.Unlock()
			if err := d.e.Pictures(d.ctx, p, n); err != nil && d.ctx.Err() == nil {
				log.Printf("pictures of lane %s of %s: %v", n, p.Name, err)
			}
		}()
		return map[string]bool{"ok": true}, nil
	})
	on("POST /effects/{n}/undo", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		l, err := d.e.UndoWork(ctx, p, r.PathValue("n"))
		if err != nil {
			return nil, err
		}
		d.e.Audit(p.ID, "person", "undo", map[string]any{"lane": r.PathValue("n"), "title": l.Title})
		go func() { // the check can take minutes
			if _, err := d.e.WorkFinish(d.ctx, p, l, "Takes earlier work out of the main code again.", "ui"); err != nil && d.ctx.Err() == nil {
				log.Printf("lane %s of %s: %v", l.ID, p.Name, err)
			}
		}()
		return l, nil
	})
	on("POST /effects/setup", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		o, err := d.e.IssueCreate(ctx, p, me, "Let Revlock take pictures of the site", "Add [preview] to revlock.toml, so that Revlock can start the site and take pictures of it before and after a change:\n\n[preview]\ncommand = \"the command that starts the site and keeps running\"\nport = 3000\npages = [\"/\"]\n\nThe command runs in the check container, after the steps under [[check]], without internet. It must listen on that port, on every address. If the site needs a database or keys, start it with made-up sample data, never with real ones. pages names up to four pages that show the product best. Change nothing else in the project unless the site cannot start without it.", "", "manual")
		if err != nil {
			return nil, err
		}
		if _, err = d.e.SetPoints(ctx, p, me, o.ID, "The site starts with the command under [preview] and its first page shows up", true); err != nil {
			return nil, err
		}
		return d.startRun(p, o.ID, "", "person")
	})
}
