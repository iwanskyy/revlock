package daemon

import (
	"context"
	"net/http"

	"revlock/internal/engine"
)

// dbWork is a piece of work that changes the database.
type dbWork struct {
	ID      string             `json:"id"`
	Title   string             `json:"title"`
	Who     string             `json:"who"`
	State   string             `json:"state"`
	At      string             `json:"at"`
	Changes []*engine.DBChange `json:"changes"`
}

func (d *Daemon) databaseRoutes(on func(string, func(context.Context, *engine.Repo, *http.Request) (any, error))) {
	on("GET /database", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		l, err := d.e.RealDBs(ctx, p)
		if err != nil {
			return nil, err
		}
		work, past := []*dbWork{}, 0
		if len(l) > 0 {
			lanes, err := d.e.Lanes(ctx, p)
			if err != nil {
				return nil, err
			}
			for _, x := range lanes {
				if x.State == "dropped" || !x.Active() && past >= 5 {
					continue
				}
				c, err := d.e.LaneDB(ctx, p, x)
				if err != nil {
					return nil, err
				}
				if len(c) == 0 {
					continue
				}
				if !x.Active() {
					past++
				}
				work = append(work, &dbWork{x.ID, x.Title, x.Who(), x.State, x.Updated, c})
			}
		}
		return map[string]any{"databases": l, "work": work}, nil
	})
	type body struct{ File, Copy string }
	on("POST /database/keep", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b body
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.e.KeepDB(ctx, p, b.File, "asked")
	})
	on("POST /database/apply", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b body
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if err := d.person(ctx, r, "change the database "+b.File+" of "+p.Name); err != nil {
			return nil, err
		}
		l, err := d.e.ApplyDB(d.ctx, p, b.File)
		if err != nil {
			return nil, err
		}
		d.e.Audit(p.ID, "person", "db_apply", map[string]any{"file": b.File, "steps": l})
		return map[string]any{"steps": l}, nil
	})
	on("POST /database/putback", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b body
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if err := d.person(ctx, r, "put an older copy of the database "+b.File+" of "+p.Name+" back"); err != nil {
			return nil, err
		}
		if err := d.e.PutBackDB(d.ctx, p, b.File, b.Copy); err != nil {
			return nil, err
		}
		d.e.Audit(p.ID, "person", "db_putback", map[string]any{"file": b.File, "copy": b.Copy})
		return map[string]bool{"ok": true}, nil
	})
}
