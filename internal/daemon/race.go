// Several answers to one issue: each agent in a folder of its own, and the person takes the better one.
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"

	"revlock/internal/engine"
)

// race puts several agents on one issue. The same one may be named more than once.
func (d *Daemon) race(ctx context.Context, r *engine.Repo, issue string, who []string) ([]*engine.AgentRun, error) {
	set := d.setup()
	can := installed()
	if len(who) == 0 {
		for _, m := range can[:min(2, len(can))] {
			who = append(who, m.id)
		}
	}
	if len(who) < 2 {
		return nil, errors.New("pick at least two: two tools, or the same one twice")
	}
	for _, id := range who {
		if !slices.ContainsFunc(can, func(m maker) bool { return m.id == id }) {
			return nil, fmt.Errorf("%s is not installed on this computer", id)
		}
		if d.rule(id, "work_start") == "deny" {
			return nil, fmt.Errorf("you do not allow %s to work on code. Change that under Safety", title(id))
		}
	}
	x, err := d.e.IssueContext(ctx, r, issue, 1000)
	if err != nil {
		return nil, err
	}
	all, err := d.e.Lanes(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, l := range all {
		if l.Active() && l.Issue == x.Issue.ID {
			return nil, fmt.Errorf("somebody already works on this in lane %s: add it to the main code or drop it first", l.ID)
		}
	}
	d.mu.Lock()
	n := len(d.running)
	d.mu.Unlock()
	if n+len(who) > set.AtOnce {
		return nil, fmt.Errorf("%d %w, and at most %d may be at once. Wait, pick fewer, or raise it with: revlock agent at-once", n, errFull, set.AtOnce)
	}
	if err := d.begin(ctx, r, "issue", x.Issue.ID, false); err != nil {
		return nil, err
	}
	var out []*engine.AgentRun
	for _, id := range who {
		a, err := d.start(r, job{issue: x.Issue.ID, agent: id, by: "person", race: true})
		if err != nil {
			if len(out) == 0 {
				return nil, err
			}
			log.Printf("%s of %s was not started: %v", id, x.Issue.ID, err)
			continue // the others are at work, and their answers count by themselves
		}
		out = append(out, a)
	}
	return out, nil
}
