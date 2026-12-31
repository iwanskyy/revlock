package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"revlock/internal/engine"
)

// One thing at a time: what to do now, what can wait, and how much may be open at once.

// begin is asked before a person starts something. It stops them when enough is open, unless they want it anyway.
func (d *Daemon) begin(ctx context.Context, r *engine.Repo, kind, id string, anyway bool) error {
	if !anyway {
		if err := d.e.Room(ctx, r.ID, kind, id); err != nil {
			return err
		}
	}
	return d.e.TakeBack(ctx, r, kind, id)
}

// putAway stops whoever works on something and takes it off the open work.
func (d *Daemon) putAway(ctx context.Context, r *engine.Repo, kind, id string) error {
	if err := d.e.PutAway(ctx, r, me, kind, id); err != nil {
		return err
	}
	if kind == "goal" {
		g, err := d.e.Goal(ctx, r, id)
		if err != nil {
			return err
		}
		d.stopGoal(r, g)
	} else {
		d.mu.Lock()
		for _, x := range d.running {
			if x.repo == r.ID && (kind == "lane" && x.lane == id || kind == "issue" && x.issue == id) {
				x.stop(errStopped)
			}
		}
		d.mu.Unlock()
	}
	return d.e.Audit(r.ID, "person", "put_away", map[string]string{"kind": kind, "id": id})
}

func (d *Daemon) focusRoutes(m *http.ServeMux, on func(string, func(context.Context, *engine.Repo, *http.Request) (any, error))) {
	m.HandleFunc("GET /api/now", func(w http.ResponseWriter, r *http.Request) {
		v, err := d.e.Focus(r.Context(), r.URL.Query().Get("repo"))
		write(w, v, err)
	})
	m.HandleFunc("POST /api/limit", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Limit int }
		err := read(r, &b)
		if err == nil {
			err = d.e.SetLimit(b.Limit)
		}
		write(w, map[string]int{"limit": d.e.Limit()}, err)
	})
	m.HandleFunc("POST /api/thoughts", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Text, Repo string }
		if err := read(r, &b); err != nil {
			write(w, nil, err)
			return
		}
		t, err := d.e.Jot(r.Context(), me, b.Text, b.Repo)
		write(w, t, err)
	})
	m.HandleFunc("POST /api/thoughts/{id}", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Repo string
			Drop bool
		}
		if err := read(r, &b); err != nil {
			write(w, nil, err)
			return
		}
		if b.Drop {
			write(w, map[string]bool{"ok": true}, d.e.DropThought(r.Context(), me, r.PathValue("id")))
			return
		}
		t, err := d.e.PlaceThought(r.Context(), me, r.PathValue("id"), b.Repo)
		write(w, t, err)
	})
	on("GET /thread", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Thread(ctx, p) })
	on("POST /looked", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ View, ID, Title string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, d.e.Looked(ctx, p, b.View, b.ID, b.Title)
	})
	on("POST /later", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct {
			Kind, ID, Title string
			At, Until       int64
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, d.e.Later(ctx, p, engine.Need{Kind: b.Kind, ID: b.ID, Title: b.Title, At: b.At}, b.Until)
	})
	on("POST /away", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct {
			Kind, ID string
			Back     bool
			Anyway   bool
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		ok := map[string]bool{"ok": true}
		if !b.Back {
			return ok, d.putAway(ctx, p, b.Kind, b.ID)
		}
		if err := d.begin(ctx, p, b.Kind, b.ID, b.Anyway); err != nil {
			return nil, err
		}
		switch b.Kind {
		case "goal":
			if _, err := d.e.TurnGoal(ctx, p, me, b.ID, "go", 0); err != nil {
				return nil, err
			}
			d.e.Audit(p.ID, "person", "goal_go", map[string]any{"goal": b.ID})
			go d.tendOne(p.ID, true)
		case "issue":
			if _, err := d.e.IssueUpdate(ctx, p, me, b.ID, map[string]string{"state": "in_progress"}, ""); err != nil {
				return nil, err
			}
		}
		return ok, nil
	})
}

// --- quiet messages ---

// bundle keeps a message that blocks nothing for the one of the day.
func (d *Daemon) bundle(title, text, at string) {
	d.e.DB.Exec(`INSERT INTO bundled(at,title,text,screen) VALUES(?,?,?,?)`, time.Now().Unix(), title, text, at)
}

// daily sends what was kept, once a day at the hour the person chose. A computer that slept through it catches up.
func (d *Daemon) daily(now time.Time) error {
	p, err := d.pushing()
	if err != nil {
		return err
	}
	due := time.Date(now.Year(), now.Month(), now.Day(), p.hour(), 0, 0, 0, now.Location())
	if now.Before(due) {
		due = due.AddDate(0, 0, -1)
	}
	rows, err := d.e.DB.Rows(d.ctx, `SELECT id,title,text FROM bundled WHERE at<? ORDER BY id`, due.Unix())
	if err != nil || len(rows) == 0 {
		return err
	}
	if _, err := d.e.DB.ExecContext(d.ctx, `DELETE FROM bundled WHERE id<=?`, rows[len(rows)-1]["id"]); err != nil {
		return err
	}
	var s []string
	for i, x := range rows {
		if i == 4 && len(rows) > 5 {
			s = append(s, fmt.Sprintf("and %d more", len(rows)-4))
			break
		}
		s = append(s, x["title"].(string)+": "+engine.Clip(x["text"].(string), 90))
	}
	d.send(map[bool]string{true: "One thing since yesterday", false: fmt.Sprintf("%d things since yesterday", len(rows))}[len(rows) == 1], strings.Join(s, "\n"), "")
	return nil
}

func (p pushing) hour() int {
	if p.Hour == nil {
		return 17
	}
	return *p.Hour
}

func (d *Daemon) setCalm(all bool, hour int) error {
	if hour < 0 || hour > 23 {
		return errors.New("choose an hour from 0 to 23")
	}
	return d.editPushing(func(p *pushing) error { p.All, p.Hour = all, &hour; return nil })
}
