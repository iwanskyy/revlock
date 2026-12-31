package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"

	"revlock/internal/engine"
)

const checkupEach = 3.0 // dollars for one part, where the tool can be told

// checkup goes on with the reading of a whole project, one part after the other.
func (d *Daemon) checkup(r *engine.Repo) {
	t, err := d.e.Trust()
	if err != nil || !t.Checkups[r.ID].On {
		return
	}
	d.routine.Lock()
	defer d.routine.Unlock()
	v, err := d.e.Checkup(d.ctx, r)
	if err != nil || !v.On {
		return
	}
	end := func(note, news string) {
		if err := d.e.EndCheckup(r, note); err != nil {
			log.Printf("check-up of %s: %v", r.Name, err)
			return
		}
		d.news(r.Name, news, "routines")
	}
	failed, read := 0, 0
	for _, p := range v.Parts {
		switch p.State {
		case "running":
			d.mu.Lock()
			_, on := d.running[p.Run]
			d.mu.Unlock()
			if on {
				return
			}
			d.e.CheckupEnded(d.ctx, r, &engine.AgentRun{ID: p.Run, Lane: p.Lane}, "open") // Revlock was closed in between
			return
		case "done":
			read++
		case "failed":
			failed++
		}
	}
	i := slices.IndexFunc(v.Parts, func(p *engine.CheckPart) bool { return p.State == "open" })
	switch left := v.Budget - v.Spent; {
	case i < 0:
		end(map[bool]string{true: "done", false: "failed"}[failed == 0 || read > 0], fmt.Sprintf("The check-up is done: %d parts read, %d things wait for you", read, len(v.Rest)))
	case failed >= 2 && failed > read:
		end("failed", "The check-up stopped, because it did not work twice")
	case left < leastBudget:
		end("budget", fmt.Sprintf("The check-up reached its limit: %d parts read, %d still open", read, v.Left))
	default:
		p := v.Parts[i]
		a, err := d.start(r, job{title: map[bool]string{false: "Check-up of ", true: "Attack on "}[v.Attack] + p.Title, agent: v.Agent, by: "checkup", budget: min(checkupEach, left), brief: d.e.CheckupBrief(d.ctx, r, p)})
		if err != nil {
			if !errors.Is(err, errFull) {
				end("failed", "The check-up could not go on: "+clipLine(err.Error()))
			}
			return
		}
		if err := d.e.CheckupDid(d.ctx, r, p, a, "running"); err != nil {
			log.Printf("check-up of %s: %v", r.Name, err)
		}
	}
}

// checkupEnded notes how the reading of a part went.
func (d *Daemon) checkupEnded(r *engine.Repo, a *engine.AgentRun) {
	if a.By != "checkup" || a.Role != "" {
		return
	}
	state := "failed"
	if a.State == "done" || a.State == "waiting" {
		state = "done"
	} else if a.State == "stopped" {
		state = "open"
	}
	if err := d.e.CheckupEnded(d.ctx, r, a, state); err != nil {
		log.Printf("check-up of %s: %v", r.Name, err)
	}
	if a.State == "limit" || a.State == "stopped" && d.ctx.Err() == nil {
		d.e.EndCheckup(r, a.State)
	}
}

func (d *Daemon) checkupRoutes(on func(string, func(context.Context, *engine.Repo, *http.Request) (any, error))) {
	on("GET /checkup", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Checkup(ctx, p) })
	on("POST /checkup/start", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct {
			Agent  string
			Budget float64
			Again  bool
			Attack bool
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if len(startable()) == 0 {
			return nil, errors.New("this needs Claude Code or Codex on the computer where Revlock runs, on macOS or Linux")
		}
		if err := d.person(ctx, r, fmt.Sprintf(map[bool]string{false: "let an AI agent read all of %s, repair what it is sure about, and use up to $%.0f", true: "let an AI agent look for holes in all of %s, close what it can prove, and use up to $%.0f"}[b.Attack], p.Name, b.Budget)); err != nil {
			return nil, err
		}
		if err := d.e.StartCheckup(ctx, p, b.Agent, b.Budget, b.Again, b.Attack); err != nil {
			return nil, err
		}
		d.e.Audit(p.ID, "person", "checkup_started", map[string]any{"budget": b.Budget, "agent": b.Agent})
		go func() {
			if _, err := d.e.Tidy(d.ctx, p); err != nil { // what needs no AI is found first
				log.Printf("tidying of %s: %v", p.Name, err)
			}
			d.tendOne(p.ID, true)
		}()
		return d.e.Checkup(ctx, p)
	})
	on("POST /checkup/stop", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		if err := d.e.EndCheckup(p, "stopped"); err != nil {
			return nil, err
		}
		d.mu.Lock()
		for id, x := range d.running {
			if a, err := d.e.AgentRunByID(ctx, p.ID, id); err == nil && x.repo == p.ID && a.By == "checkup" {
				x.stop(errStopped)
			}
		}
		d.mu.Unlock()
		return d.e.Checkup(ctx, p)
	})
	on("POST /rest/{n}/{do}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		do := r.PathValue("do")
		if do != "issue" && do != "leave" {
			return nil, errors.New("this cannot be done with it")
		}
		return d.e.RestTo(ctx, p, "person", r.PathValue("n"), do == "issue")
	})
}
