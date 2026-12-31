package daemon

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"revlock/internal/engine"
)

var errNotThere = errors.New("this is not on the list any more")

// nightWatch is the night watch of one project: it has a broken main branch repaired, and lets small, proven repairs in.
func (d *Daemon) nightWatch(r *engine.Repo) {
	if !d.e.Prefs(d.ctx, r).Night {
		return
	}
	d.mend(r)
	ready, err := d.e.List(d.ctx, r, engine.Lanes, "", map[string]string{"state": "ready"})
	if err != nil {
		return
	}
	for _, o := range ready {
		if o.Fields["agent"] == "" || !d.e.Mine(o.Fields["owner"]) || !d.e.ByWatch(d.ctx, r, o.ID) || d.ofGoal(r, &engine.AgentRun{Issue: o.Fields["issue"]}) {
			continue
		}
		w := d.e.WatchedLane(d.ctx, r, o.ID)
		if w.Head == o.Fields["head"] && w.State != "proven" {
			continue
		}
		if !d.guarding.TryLock() {
			return
		}
		go func() {
			defer d.guarding.Unlock()
			d.weigh(r, o.ID, w)
		}()
		return // the others come next round
	}
}

// weigh decides about one repair.
func (d *Daemon) weigh(r *engine.Repo, id string, w engine.Watched) {
	l, err := d.e.Lane(d.ctx, r, id)
	if err != nil {
		return
	}
	head, _ := l.Proven()
	if head == "" {
		return // it is being checked again
	}
	say := func(state, note string) {
		if err := d.e.Watch(d.ctx, r, engine.Watched{Lane: l.ID, Head: head, State: state, Note: note, Title: l.Title}); err != nil && d.ctx.Err() == nil {
			log.Printf("night watch of %s: %v", r.Name, err)
		}
	}
	why, err := d.e.Risk(d.ctx, r, l)
	if err == nil && why == "" && (w.Head != head || w.State != "proven") {
		if why, err = d.e.Reproduced(d.ctx, r, l); err == nil && why == "" {
			say("proven", "")
		}
	}
	if d.ctx.Err() != nil {
		return
	}
	if err != nil {
		say("waits", "it could not be tried: "+clipLine(err.Error()))
		return
	}
	if why != "" {
		say("waits", why)
		return
	}
	if err := d.e.Judge(l); err != nil {
		if l.Review != nil && !l.Review.Stale {
			say("waits", err.Error())
			return
		}
		had, e2 := d.e.AgentRuns(d.ctx, r.ID, "lane=? AND role='check'", l.ID)
		if e2 == nil && (len(startable()) == 0 || len(had) >= maxLooks || slices.ContainsFunc(had, func(a *engine.AgentRun) bool { return a.Head == head && a.State != "running" })) {
			say("waits", err.Error())
		}
		return // a second AI looks at it first
	}
	if _, err := d.e.Land(d.ctx, r, "revlock", l.ID, "mcp"); err != nil {
		if d.ctx.Err() == nil && !strings.Contains(err.Error(), "is already") {
			say("waits", clipLine(err.Error()))
		}
		return
	}
	say("landed", "")
	d.e.Audit(r.ID, "revlock", "night_land", map[string]string{"lane": l.ID, "title": l.Title})
}

// mend hands a main branch that fails its check to an agent, once for each commit.
func (d *Daemon) mend(r *engine.Repo) {
	if len(startable()) == 0 {
		return
	}
	sha, said := d.e.BrokenMain(d.ctx, r)
	if sha == "" || d.e.Handled(d.ctx, r, "night", sha) {
		return
	}
	if l, err := d.e.Jobs(d.ctx, r); err != nil || slices.ContainsFunc(l, func(v *engine.JobView) bool { return v.On && v.When == "failed" }) {
		return // the person set up a job of their own for this
	}
	if n, err := d.e.AgentRuns(d.ctx, r.ID, "by_whom IN ('crash','night') AND started_at>?", time.Now().Add(-24*time.Hour).Unix()); err != nil || len(n) >= maxAuto {
		return
	}
	d.routine.Lock()
	defer d.routine.Unlock()
	if d.e.Handled(d.ctx, r, "night", sha) {
		return
	}
	d.e.Handle(d.ctx, r, "night", sha)
	o, err := d.e.IssueCreate(d.ctx, r, "revlock", "Repair the check", "The newest version fails its check. Find the cause and repair that. Never switch a test off or make it weaker to get it to pass.\n\nThe check of commit "+sha[:8]+" failed:\n\n"+said, "high", "manual")
	if err == nil {
		if _, err = d.e.SetPoints(d.ctx, r, "revlock", o.ID, "The check passes, and no test was weakened to get there", true); err == nil {
			_, err = d.startRun(r, o.ID, "", "night")
		}
	}
	if err != nil {
		log.Printf("nobody repairs the check of %s: %v", r.Name, err)
	}
}

// clean looks for mess once a week.
func (d *Daemon) clean(r *engine.Repo) {
	if !d.e.Prefs(d.ctx, r).Clean || !d.e.TidyDue(d.ctx, r) || !d.guarding.TryLock() {
		return
	}
	go func() {
		defer d.guarding.Unlock()
		if _, err := d.e.Tidy(d.ctx, r); err != nil && d.ctx.Err() == nil {
			log.Printf("tidying of %s: %v", r.Name, err)
		}
	}()
}

func (d *Daemon) nightRoutes(on func(string, func(context.Context, *engine.Repo, *http.Request) (any, error))) {
	on("GET /watch", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		l, err := d.e.WatchedAll(ctx, p)
		if err != nil {
			return nil, err
		}
		t, err := d.e.Tidied(ctx, p)
		f := d.e.Prefs(ctx, p)
		return map[string]any{"watched": l, "tidy": t, "night": f.Night, "clean": f.Clean, "agents": len(startable()) > 0, "checks": p.Cfg != nil && len(p.Cfg.Check) > 0, "crashes": p.Cfg != nil && p.Cfg.Ingest.Endpoint != "", "most": maxAuto, "each": runBudget}, err
	})
	on("POST /watch/read", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Until int64 }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, d.e.MorningRead(ctx, p, b.Until)
	})
	on("POST /tidy", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		if _, err := d.e.Tidy(ctx, p); err != nil {
			return nil, err
		}
		d.e.TidySeen(ctx, p)
		return d.e.Tidied(ctx, p)
	})
	on("POST /tidy/seen", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return map[string]bool{"ok": true}, d.e.TidySeen(ctx, p)
	})
	on("POST /tidy/{key}/{act}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		key := r.PathValue("key")
		switch r.PathValue("act") {
		case "leave":
			return map[string]bool{"ok": true}, d.e.TidyLeave(ctx, p, key)
		case "agent":
			o, err := d.e.TidyIssue(ctx, p, me, key)
			if err != nil {
				return nil, err
			}
			return d.startRun(p, o.ID, "", "person")
		case "branches":
			t, err := d.e.Tidied(ctx, p)
			if err != nil {
				return nil, err
			}
			for _, m := range t.Mess {
				if m.Key == key && m.Kind == "branches" {
					gone, err := d.e.ClearLeftovers(ctx, p, m.Where)
					if len(gone) > 0 { // with their commits, so each can be made again
						d.e.Audit(p.ID, "person", "branches_removed", map[string]any{"branches": gone})
					}
					if err != nil {
						return nil, err
					}
					return map[string]any{"gone": len(gone)}, d.e.TidyLeave(ctx, p, key)
				}
			}
		}
		return nil, errNotThere
	})
}
