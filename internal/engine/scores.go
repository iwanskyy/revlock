package engine

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Scores count what became of the work of each AI tool in this project. Nothing is estimated: a number is there only when
// something happened.

type Score struct {
	Agent   string  `json:"agent"`
	Given   int     `json:"given"`   // pieces of work that ended or were handed in
	Landed  int     `json:"landed"`  // went in
	Clean   int     `json:"clean"`   // went in without a failed check, a problem found by another AI, or help
	Dropped int     `json:"dropped"` // given up
	Limits  int     `json:"limits"`  // times it ran out of its limit
	Cost    float64 `json:"cost_usd"`
	Costed  int     `json:"costed"`
	Minutes float64 `json:"minutes"`
	Timed   int     `json:"timed"`
}

const enough = 3 // fewer than this says nothing about a tool

type Advice struct {
	Agent string `json:"agent"`
	Why   string `json:"why"`
}

type Scores struct {
	All    []*Score  `json:"all"`
	Advice *Advice   `json:"advice,omitempty"`
	Note   string    `json:"note"`
	Told   *Foretold `json:"foretold"` // how well the forecasts held
}

func (s *Score) share() float64 { return float64(s.Clean) / float64(max(1, s.Given)) }

// Scores counts over the project. With an issue, it also says who did similar work best, once there is enough to go by.
func (e *Engine) Scores(ctx context.Context, r *Repo, issue string, can []string) (*Scores, error) {
	objs, err := e.List(ctx, r, Lanes, "", nil)
	if err != nil {
		return nil, err
	}
	runs, err := e.AgentRuns(ctx, r.ID, "role=''")
	if err != nil {
		return nil, err
	}
	keys, _ := e.Trusted(ctx, r)
	by := map[string][]*AgentRun{}
	limits := map[string]int{}
	for _, a := range runs {
		by[a.Lane] = append(by[a.Lane], a)
		if a.State == "limit" {
			limits[a.Agent]++
		}
	}
	crashes := map[string]bool{}
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	var about *Object
	for _, o := range iss {
		crashes[o.ID] = o.Fields["source"] == "crash"
		if o.ID == issue {
			about = o
		}
	}
	var areas []string
	if about != nil {
		if b, err := e.Brain(ctx, r); err == nil {
			for _, f := range b.mentions(about) {
				areas = append(areas, area(f))
			}
		}
	}
	count := func(want func(f map[string]string) bool) map[string]*Score {
		m := map[string]*Score{}
		for _, o := range objs {
			f := o.Fields
			st := f["state"]
			if f["agent"] == "" || f["chat"] != "" || st != laneLanded && st != laneDropped || !want(f) {
				continue
			}
			s := m[f["agent"]]
			if s == nil {
				s = &Score{Agent: f["agent"]}
				m[s.Agent] = s
			}
			s.Given++
			if st == laneDropped {
				s.Dropped++
			} else {
				s.Landed++
				if right(e, f, keys) {
					s.Clean++
				}
			}
			cost, mins := 0.0, 0.0
			for _, a := range by[o.ID] {
				cost += a.Cost
				mins += float64(max(0, a.Finished-a.Started)) / 60
			}
			if cost > 0 {
				s.Cost += cost
				s.Costed++
			}
			if mins > 0 {
				s.Minutes += mins
				s.Timed++
			}
		}
		return m
	}
	out := &Scores{All: []*Score{}, Told: e.foretold(objs, by)}
	all := count(func(map[string]string) bool { return true })
	for a, n := range limits {
		if all[a] == nil {
			all[a] = &Score{Agent: a}
		}
		all[a].Limits = n
	}
	for _, s := range all {
		out.All = append(out.All, s)
	}
	sort.Slice(out.All, func(i, j int) bool {
		a, b := out.All[i], out.All[j]
		if a.Given != b.Given {
			return a.Given > b.Given
		}
		return a.Agent < b.Agent
	})
	if about == nil {
		return out, nil
	}
	near := func(f map[string]string) bool {
		for _, x := range lines(f["files"]) {
			if has(areas, area(x)) {
				return true
			}
		}
		return false
	}
	what := "work like this"
	for i, want := range []func(map[string]string) bool{near, func(f map[string]string) bool { return crashes[f["issue"]] == crashes[issue] }} {
		if i == 1 {
			what = map[bool]string{true: "crashes", false: "tasks"}[crashes[issue]]
		}
		var l []*Score
		for _, s := range count(want) {
			if s.Given >= enough && has(can, s.Agent) {
				l = append(l, s)
			}
		}
		if len(l) == 0 {
			continue
		}
		sort.Slice(l, func(i, j int) bool {
			a, b := l[i], l[j]
			if a.share() != b.share() {
				return a.share() > b.share()
			}
			if x, y := a.Cost/float64(max(1, a.Costed)), b.Cost/float64(max(1, b.Costed)); a.Costed > 0 && b.Costed > 0 && x != y {
				return x < y
			}
			return a.Agent < b.Agent
		})
		s := l[0]
		w := fmt.Sprintf("%d of %d %s went in here without a correction", s.Clean, s.Given, what)
		if s.Costed > 0 {
			w += fmt.Sprintf(", worth $%.2f each on average", s.Cost/float64(s.Costed))
		}
		if len(l) > 1 {
			w += fmt.Sprintf(". The next one: %d of %d", l[1].Clean, l[1].Given)
		}
		out.Advice = &Advice{s.Agent, strings.ToUpper(w[:1]) + w[1:] + "."}
		return out, nil
	}
	out.Note = fmt.Sprintf("After %d finished tasks of one tool, Revlock says here which one does work like this best.", enough)
	return out, nil
}
