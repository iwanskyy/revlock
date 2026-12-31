package engine

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
)

// A forecast says before work starts what it will probably cost, how long it takes and how likely it is right the first
// time. It is counted from work that was finished in this very project. With less than three such pieces it says so
// instead of guessing.

type Range struct {
	Low  float64 `json:"low"`
	Mid  float64 `json:"mid"`
	High float64 `json:"high"`
	N    int     `json:"n"` // pieces of work it was counted from
}

type Forecast struct {
	Known  bool     `json:"known"`
	N      int      `json:"n"`
	Clean  int      `json:"clean"` // went in without a correction
	Like   string   `json:"like"`
	Chance string   `json:"chance"` // good, even or low
	Cost   *Range   `json:"cost,omitempty"`
	Mins   *Range   `json:"minutes,omitempty"`
	Text   string   `json:"text"`
	Hints  []string `json:"hints"` // what would make it more likely to work out
}

// sample is one finished piece of work of an agent.
type sample struct {
	files      []string
	crash      bool
	clean      bool
	cost, mins float64
}

// samples reads the finished work of the project once, so that many forecasts can be made from it.
func (e *Engine) samples(ctx context.Context, r *Repo) ([]sample, error) {
	lanes, err := e.List(ctx, r, Lanes, "", nil)
	if err != nil {
		return nil, err
	}
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	crash := map[string]bool{}
	for _, o := range iss {
		crash[o.ID] = o.Fields["source"] == "crash"
	}
	type sum struct {
		cost  float64
		secs  int64
		blind bool // a run that does not say what it cost
	}
	runs := map[string]*sum{}
	rows, err := e.DB.QueryContext(ctx, `SELECT lane,cost_usd,agent,started_at,finished_at FROM agent_runs WHERE repo_id=? AND lane!='' AND state!='running'`, r.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var lane, agent string
		var cost float64
		var from, to int64
		if err := rows.Scan(&lane, &cost, &agent, &from, &to); err != nil {
			return nil, err
		}
		s := runs[lane]
		if s == nil {
			s = &sum{}
			runs[lane] = s
		}
		s.cost += cost
		s.secs += max(0, to-from)
		s.blind = s.blind || cost == 0 && to-from > 5
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	keys, _ := e.Trusted(ctx, r)
	var out []sample
	for _, o := range lanes {
		f := o.Fields
		if f["agent"] == "" || f["chat"] != "" || f["state"] != laneLanded && f["state"] != laneDropped {
			continue
		}
		x := sample{files: lines(f["files"]), crash: crash[f["issue"]], clean: f["state"] == laneLanded && right(e, f, keys)}
		if s := runs[o.ID]; s != nil {
			x.mins = float64(s.secs) / 60
			if !s.blind {
				x.cost = s.cost
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// spread gives the middle half of the values, so that one odd piece of work does not bend it.
func spread(l []float64) *Range {
	l = slices.DeleteFunc(slices.Clone(l), func(x float64) bool { return x <= 0 })
	if len(l) < enough {
		return nil
	}
	slices.Sort(l)
	at := func(q float64) float64 {
		p := q * float64(len(l)-1)
		i := int(p)
		if i+1 >= len(l) {
			return l[len(l)-1]
		}
		return l[i] + (l[i+1]-l[i])*(p-float64(i))
	}
	return &Range{at(.25), at(.5), at(.75), len(l)}
}

func forecast(all []sample, areas []string, crash bool) *Forecast {
	near := func(s sample) bool {
		return slices.ContainsFunc(s.files, func(f string) bool { return has(areas, area(f)) })
	}
	f := &Forecast{Hints: []string{}}
	for _, k := range []struct {
		like string
		want func(sample) bool
	}{{"tasks in the same part of the code", near}, {map[bool]string{true: "crashes", false: "tasks"}[crash], func(s sample) bool { return s.crash == crash }}, {"tasks of any kind", func(sample) bool { return true }}} {
		var cost, mins []float64
		n, clean := 0, 0
		for _, s := range all {
			if !k.want(s) {
				continue
			}
			n++
			if s.clean {
				clean++
			}
			cost, mins = append(cost, s.cost), append(mins, s.mins)
		}
		if n < enough {
			continue
		}
		f.Known, f.N, f.Clean, f.Like, f.Cost, f.Mins = true, n, clean, k.like, spread(cost), spread(mins)
		// With few pieces behind it, the share is pulled towards the middle.
		switch p := float64(clean+1) / float64(n+2); {
		case p >= .7:
			f.Chance = "good"
		case p >= .45:
			f.Chance = "even"
		default:
			f.Chance = "low"
		}
		break
	}
	f.say()
	return f
}

func (f *Forecast) say() {
	if !f.Known {
		f.Text = fmt.Sprintf("No forecast yet: it needs %d finished tasks in this project.", enough)
		return
	}
	var s []string
	if f.Cost != nil {
		s = append(s, "worth "+dollars(f.Cost))
	}
	if f.Mins != nil {
		s = append(s, minutes(f.Mins))
	}
	t := fmt.Sprintf("%d of %d %s were right the first time", f.Clean, f.N, f.Like)
	if len(s) > 0 {
		t = "Probably " + strings.Join(s, ", ") + ". " + strings.ToUpper(t[:1]) + t[1:]
	}
	f.Text = t + "."
}

func dollars(r *Range) string {
	a, b := fmt.Sprintf("%.2f", r.Low), fmt.Sprintf("%.2f", r.High)
	if a == b {
		return "$" + a
	}
	return "$" + a + " to $" + b
}

func minutes(r *Range) string {
	a, b := max(1, int(math.Round(r.Low))), max(1, int(math.Round(r.High)))
	if a == b {
		return howMany(a, "minute", "minutes")
	}
	return fmt.Sprintf("%d to %d minutes", a, b)
}

// Forecast looks at one issue. Besides the numbers it names what is missing in the issue itself.
func (e *Engine) Forecast(ctx context.Context, r *Repo, issue string) (*Forecast, error) {
	o, err := e.Get(ctx, r, Issues, issue)
	if err != nil {
		return nil, err
	}
	all, err := e.samples(ctx, r)
	if err != nil {
		return nil, err
	}
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil, err
	}
	files := b.mentions(o)
	var areas []string
	for _, f := range files {
		areas = append(areas, area(f))
	}
	f := forecast(all, areas, o.Fields["source"] == "crash")
	if o.Fields["points"] == "" {
		f.Hints = append(f.Hints, "It does not say yet what must work at the end, so nobody can prove it.")
	}
	if len(files) == 0 && o.Fields["source"] != "crash" {
		f.Hints = append(f.Hints, "It names no file. If you know the place, name it.")
	}
	for _, p := range files[:min(len(files), 3)] {
		if x := b.Files[p]; x != nil && !x.Test && len(b.testsOf(p)) == 0 {
			f.Hints = append(f.Hints, "No test reaches "+p+", so a mistake there would not be noticed.")
			break
		}
	}
	return f, nil
}

// GoalForecast adds up the tasks of a plan. Its time is that of the longest chain of tasks that wait for each other.
func (e *Engine) GoalForecast(ctx context.Context, r *Repo, id string, skip []int) (*Forecast, error) {
	g, err := e.Goal(ctx, r, id)
	if err != nil {
		return nil, err
	}
	all, err := e.samples(ctx, r)
	if err != nil {
		return nil, err
	}
	sum := &Forecast{Known: true, Cost: &Range{}, Mins: &Range{}, Hints: []string{}}
	end := make([]*Range, len(g.Tasks))
	n := 0
	for i, t := range g.Tasks {
		if slices.Contains(skip, i+1) {
			continue
		}
		n++
		var areas []string
		for _, f := range t.Files {
			areas = append(areas, area(f))
		}
		f := forecast(all, areas, false)
		if !f.Known {
			f.say()
			f.Hints = []string{}
			return f, nil
		}
		sum.N, sum.Clean = f.N, f.Clean
		if f.Chance == "low" {
			sum.Hints = append(sum.Hints, fmt.Sprintf("Task %d is in a part where only %d of %d tasks were right the first time.", i+1, f.Clean, f.N))
		}
		if f.Cost == nil {
			sum.Cost = nil
		} else if sum.Cost != nil {
			sum.Cost.Low += f.Cost.Low
			sum.Cost.Mid += f.Cost.Mid
			sum.Cost.High += f.Cost.High
			sum.Cost.N = f.Cost.N
		}
		if f.Mins == nil {
			sum.Mins = nil
		} else if sum.Mins != nil {
			end[i] = f.Mins
		}
	}
	if n == 0 {
		return &Forecast{Text: "No task is left.", Hints: []string{}}, nil
	}
	if sum.Mins != nil {
		var chain func(i int) Range
		chain = func(i int) Range {
			var a Range
			for _, k := range g.Tasks[i].After {
				if c := chain(k - 1); c.Mid > a.Mid {
					a = c
				}
			}
			if x := end[i]; x != nil {
				a = Range{a.Low + x.Low, a.Mid + x.Mid, a.High + x.High, x.N}
			}
			return a
		}
		for i := range g.Tasks {
			if c := chain(i); end[i] != nil && c.Mid > sum.Mins.Mid {
				*sum.Mins = c
			}
		}
	}
	var s []string
	if sum.Cost != nil {
		s = append(s, "worth "+dollars(sum.Cost))
	}
	if sum.Mins != nil {
		s = append(s, minutes(sum.Mins)+" when tasks that can are done side by side")
	}
	sum.Text = fmt.Sprintf("%s here so far: %d of %d were right the first time.", "Tasks", sum.Clean, sum.N)
	if len(s) > 0 {
		sum.Text = "Probably " + strings.Join(s, ", ") + ". Counted from tasks that were finished here."
	}
	return sum, nil
}

// Foretell writes the forecast down when work starts, so it can be held against what came out.
func (e *Engine) Foretell(ctx context.Context, r *Repo, l *Lane, f *Forecast) {
	if f != nil && f.Known && f.Cost != nil && l.fields["foretold"] == "" {
		e.setLane(ctx, r, l, map[string]string{"foretold": jsonOf(map[string]any{"cost": f.Cost, "minutes": f.Mins})})
	}
}

// Foretold says how often the cost stayed at or below what was named as the upper end.
type Foretold struct {
	N    int `json:"n"`
	Held int `json:"held"`
}

func (e *Engine) foretold(objs []*Object, by map[string][]*AgentRun) *Foretold {
	f := &Foretold{}
	for _, o := range objs {
		var x struct{ Cost *Range }
		if s := o.Fields["foretold"]; s == "" || o.Fields["state"] != laneLanded || unJSON(s, &x) != nil || x.Cost == nil {
			continue
		}
		cost := 0.0
		for _, a := range by[o.ID] {
			cost += a.Cost
		}
		if cost == 0 {
			continue
		}
		f.N++
		if cost <= x.Cost.High*1.1 {
			f.Held++
		}
	}
	return f
}
