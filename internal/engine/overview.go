package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Person struct {
	Name     string   `json:"name"`
	Machines []string `json:"machines"`
	You      bool     `json:"you"`
}

// People lists everyone this project knows: trusted machines, and whoever wrote or was given something.
func (e *Engine) People(ctx context.Context, r *Repo) ([]Person, error) {
	me := person(owner())
	m := map[string]*Person{me: {Name: me, Machines: []string{}, You: true}}
	add := func(o string) {
		n := person(o)
		if n == "" {
			return
		}
		if m[n] == nil {
			m[n] = &Person{Name: n, Machines: []string{}}
		}
		if o != n && !has(m[n].Machines, o) {
			m[n].Machines = append(m[n].Machines, o)
		}
	}
	rows, err := e.DB.Rows(ctx, `SELECT owner FROM trusted_keys WHERE repo_id=? AND revoked_at=''`, r.ID)
	if err != nil {
		return nil, err
	}
	for _, x := range rows {
		add(x["owner"].(string))
	}
	for _, k := range []string{Issues, PRs, Lanes} {
		l, err := e.List(ctx, r, k, "", nil)
		if err != nil {
			return nil, err
		}
		for _, o := range l {
			if strings.Contains(o.Author, "@") {
				add(o.Author)
			}
			add(o.Fields["assignee"])
			add(o.Fields["reviewer"])
			add(o.Fields["owner"])
		}
	}
	out := []Person{}
	for _, p := range m {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].You != out[j].You {
			return out[i].You
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Need is one thing that waits for this person, in plain words.
type Need struct {
	Repo  string `json:"repo"`
	Name  string `json:"name"`
	Kind  string `json:"kind"` // approval, question, crash, land, fix, conflict, review, main, diverged
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
	At    int64  `json:"at"`
	rank  int

	Options []string `json:"options,omitempty"` // ready answers to a question
	Pick    string   `json:"pick,omitempty"`

	What   string   `json:"what,omitempty"`   // everything a waiting step would do
	Steps  []string `json:"steps,omitempty"`  // the tasks of a plan
	Budget float64  `json:"budget,omitempty"` // what it may use
}

type Env struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	At      string `json:"at"`
	Watched bool   `json:"watched"`
}

type Project struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Path     string  `json:"path"`
	Branch   string  `json:"branch"`
	Check    string  `json:"check"`         // of the default branch
	Ran      *Ran    `json:"ran,omitempty"` // the newest check, when that branch has no result
	Good     string  `json:"good"`          // last signed pass on it
	Behind   int     `json:"since_good"`
	Live     []Env   `json:"live"`
	Issues   int     `json:"issues"`
	Working  int     `json:"working"`
	Last     int64   `json:"last"`
	Needs    []Need  `json:"needs"`
	Error    string  `json:"error,omitempty"`
	Activity [14]int `json:"activity"` // commits a day, today last

	Open []begun `json:"-"` // what the person or their agents began here
	next []Need  // what to do when nothing waits
}

type begun struct {
	Work
	paused bool
}

// Projects sums up every project on this machine.
func (e *Engine) Projects(ctx context.Context) ([]*Project, error) {
	rows, err := e.DB.Rows(ctx, `SELECT id,name,local_path FROM repos ORDER BY name`)
	if err != nil {
		return nil, err
	}
	out := []*Project{}
	for _, x := range rows {
		p := &Project{ID: x["id"].(string), Name: x["name"].(string), Path: x["local_path"].(string), Live: []Env{}, Needs: []Need{}}
		if Present(p.Path) {
			out = append(out, p)
		}
	}
	var wg sync.WaitGroup
	sem := make(chan bool, 4)
	for _, p := range out {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- true
			defer func() { <-sem }()
			if err := e.sumUp(ctx, p); err != nil {
				p.Error = err.Error()
			}
		}()
	}
	wg.Wait()
	return out, ctx.Err()
}

// Present tells whether a registered folder is still a project of its own. Older versions listed worktrees separately.
func Present(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, ".git"))
	if err == nil {
		return !strings.Contains(filepath.ToSlash(string(b)), "/.git/worktrees/")
	}
	st, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && st.IsDir()
}

func (e *Engine) sumUp(ctx context.Context, p *Project) error {
	r, err := e.ByID(ctx, p.ID)
	if err != nil {
		return err
	}
	add := func(rank int, kind, id, title, text string, at int64) {
		p.Needs = append(p.Needs, Need{Repo: p.ID, Name: r.Name, Kind: kind, ID: id, Title: title, Text: text, At: at, rank: rank})
	}
	p.Name, p.Check = r.Name, "NONE"
	b, tip, err := r.target(ctx)
	p.Branch = b
	if err == nil {
		if p.Check = e.checkState(ctx, r, tip); p.Check == "NONE" {
			if p.Ran = e.lastRan(ctx, r, tip); p.Ran == nil {
				p.Ran = e.lastRan(ctx, r, "")
			}
		}
		g, ok, err := e.LastGood(ctx, r)
		if err != nil {
			return err
		}
		if ok {
			p.Good = g
			n, _ := r.G.Out(ctx, "rev-list", "--count", "--first-parent", g+".."+tip)
			fmt.Sscan(n, &p.Behind)
		}
		if p.Check == "FAIL" {
			add(2, "main", "", b+" is broken", "The newest commit does not pass its check.", 0)
		}
		log, _ := r.G.Out(ctx, "log", "--since=14.days", "--format=%ct", tip)
		y, m, d := time.Now().Date()
		midnight := time.Date(y, m, d, 0, 0, 0, 0, time.Local)
		for _, l := range strings.Fields(log) {
			var t int64
			fmt.Sscan(l, &t)
			p.Last = max(p.Last, t)
			for i := range 14 {
				if t >= midnight.AddDate(0, 0, -i).Unix() {
					p.Activity[13-i]++
					break
				}
			}
		}
		if p.Last == 0 {
			s, _ := r.G.Out(ctx, "log", "-1", "--format=%ct", tip)
			fmt.Sscan(s, &p.Last)
		}
		if tr, err := r.G.Commit(ctx, "refs/remotes/revlock/"+b); err == nil && !r.G.IsAncestor(ctx, tr, tip) && !r.G.IsAncestor(ctx, tip, tr) {
			add(3, "diverged", b, b+" went two ways", "You and the team both added commits. Merge revlock/"+b+" to join them.", 0)
		}
	}
	envs, err := e.DB.Rows(ctx, `SELECT name,active,deployed_at,watch_until FROM environments WHERE repo_id=? ORDER BY name`, p.ID)
	if err != nil {
		return err
	}
	for _, x := range envs {
		p.Live = append(p.Live, Env{x["name"].(string), x["active"].(string), x["deployed_at"].(string), x["watch_until"].(int64) > time.Now().Unix()})
	}
	ask, err := e.DB.Rows(ctx, `SELECT id,client,impact,requested_at FROM mcp_events WHERE repo_id=? AND approval='pending'`, p.ID)
	if err != nil {
		return err
	}
	for _, x := range ask {
		add(0, "approval", x["id"].(string), strings.SplitN(x["impact"].(string), "\n", 2)[0], x["client"].(string)+" is waiting for your answer.", x["requested_at"].(int64))
		if _, more, ok := strings.Cut(x["impact"].(string), "\n"); ok {
			p.Needs[len(p.Needs)-1].What = strings.TrimSpace(more)
		}
	}
	qs, err := e.List(ctx, r, Asks, "", map[string]string{"state": "open"})
	if err != nil {
		return err
	}
	for _, q := range qs {
		t := q.Fields["agent"] + " asks."
		if w := q.Fields["why"]; w != "" {
			t += " " + w
		}
		add(0, "question", q.ID, q.Fields["question"], t, unix(q.CreatedAt))
		n := &p.Needs[len(p.Needs)-1]
		n.Options, n.Pick = lines(q.Fields["options"]), q.Fields["pick"]
	}
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return err
	}
	me := person(owner())
	var free []*Object
	for _, o := range iss {
		if o.Fields["state"] == "done" {
			continue
		}
		p.Issues++
		if a := o.Fields["assignee"]; (a == "" || a == me) && o.Fields["state"] != "in_review" {
			free = append(free, o)
		}
		if o.Fields["state"] == "triage" && o.Fields["source"] == "crash" {
			t := "Users are hitting this error."
			if n := o.Fields["occurrences"]; n != "" {
				t = "Users hit this error " + n + " times."
				if n == "1" {
					t = "A user hit this error once."
				}
			}
			add(1, "crash", o.ID, o.Fields["title"], t, unix(o.UpdatedAt))
		}
	}
	goals, err := e.Goals(ctx, r)
	if err != nil {
		return err
	}
	led := map[string]bool{} // tasks that Revlock looks after itself, so the person is asked about the goal only
	for _, g := range goals {
		for _, t := range g.Tasks {
			led[t.Issue] = led[t.Issue] || g.Mine && (g.State == GoalRunning || g.State == GoalPaused)
		}
	}
	began := func(kind, id, title, issue string, at int64, paused bool) {
		p.Open = append(p.Open, begun{Work{Repo: p.ID, Name: r.Name, Kind: kind, ID: id, Title: title, At: at, issue: issue}, paused})
	}
	for _, g := range goals {
		if g.Mine && (g.State == GoalRunning || g.State == GoalPaused) {
			began("goal", g.ID, g.Title, "", unix(g.Updated), g.State == GoalPaused)
		}
	}
	lanes, err := e.List(ctx, r, Lanes, "", nil)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	inLane, second := map[string]bool{}, e.Prefs(ctx, r).Second
	keys, err := e.Trusted(ctx, r)
	if err != nil {
		return err
	}
	for _, o := range lanes {
		f := o.Fields
		s := f["state"]
		if s == laneLanded || s == laneDropped {
			continue
		}
		p.Working++
		inLane[f["pr"]], taken[f["issue"]] = true, true
		who := f["agent"]
		if who == "" {
			who = person(f["owner"])
		}
		if f["owner"] != owner() || led[f["issue"]] {
			continue
		}
		at := unix(o.UpdatedAt)
		began("lane", o.ID, f["title"], f["issue"], at, false)
		if t := readBaton(f["baton"]); t != nil && t.Why != "question" && s == laneWorking {
			add(5, "relay", o.ID, f["title"], map[string]string{"limit": who + " ran out of its limit.", "stopped": who + " was stopped.", "failed": who + " did not manage it.", "handover": who + " handed this over."}[t.Why]+" Another AI can go on where it stopped.", at)
		}
		switch s {
		case laneReady:
			t := who + " finished this. It passed together with the newest " + b + "."
			if v := e.readReview(f["review"], f["uid"], keys); v != nil && v.Head == f["head"] {
				t += " " + map[string]string{"ok": v.By + " found nothing wrong with it.", "problems": v.By + " found problems in it.", "unsure": v.By + " could not judge it."}[v.Verdict]
			} else if second && f["agent"] != "" {
				t += " A second AI still has to look at it."
			}
			if f["db"] != "" {
				t += " It changes the database."
			}
			if w := e.WatchedLane(ctx, r, o.ID); w.State == "waits" && w.Head == f["head"] {
				t += " The night watch left it to you, because " + w.Note + "."
			}
			add(4, "land", o.ID, f["title"], t, at)
		case laneConflict:
			add(5, "conflict", o.ID, f["title"], strings.SplitN(f["message"], "\n", 2)[0], at)
		case laneFailed:
			if f["structure"] != "" {
				add(5, "fix", o.ID, f["title"], "It does not fit the structure of the project.", at)
			} else {
				add(5, "fix", o.ID, f["title"], "The check failed after merging with "+b+".", at)
			}
		}
	}
	suggest(p, r, free, func(id string) bool { return taken[id] || led[id] }, began)
	running := map[string]bool{}
	runs, err := e.AgentRuns(ctx, p.ID, "state='running'")
	if err != nil {
		return err
	}
	for _, a := range runs {
		running["lane/"+a.Lane], running["issue/"+a.Issue] = true, true
	}
	for i, w := range p.Open {
		p.Open[i].Busy = running[w.Kind+"/"+w.ID]
	}
	for _, g := range goals {
		if !g.Mine {
			continue
		}
		switch g.State {
		case GoalPlan:
			add(1, "plan", g.ID, g.Title, "The plan is ready: "+howMany(len(g.Tasks), "task", "tasks")+". Nothing starts before you say so.", unix(g.Updated))
			n := &p.Needs[len(p.Needs)-1]
			for _, t := range g.Tasks {
				n.Steps = append(n.Steps, t.Title)
			}
			n.Budget = g.UsualBudget()
		case GoalPaused:
			add(1, "goal", g.ID, g.Title, "This goal is paused. "+g.Why, unix(g.Updated))
		case GoalRunning:
			for _, t := range g.Tasks {
				switch {
				case t.State == "stuck" || t.State == "held":
					add(2, "goal", g.ID, t.Title, "This task stands still. "+t.Why, unix(g.Updated))
				case t.Proven() && !g.Land:
					add(4, "land", t.Lane, t.Title, "It is proven and passed together with the newest "+b+". What builds on it waits.", unix(g.Updated))
				case t.State == "ready" && t.Why != "":
					add(4, "land", t.Lane, t.Title, t.Why, unix(g.Updated))
				}
			}
		}
	}
	prs, err := e.List(ctx, r, PRs, "", map[string]string{"state": "open"})
	if err != nil {
		return err
	}
	for _, o := range prs {
		if v := o.Fields["reviewer"]; v == me || (v == "" && !inLane[o.ID] && o.Author != owner()) {
			add(6, "review", o.ID, o.Fields["title"], person(o.Author)+" asks for a review.", unix(o.UpdatedAt))
		}
	}
	recipes, err := e.List(ctx, r, Recipes, "", map[string]string{"state": "proposed"})
	if err != nil {
		return err
	}
	for _, o := range recipes {
		add(7, "recipe", o.ID, o.Fields["title"], o.Fields["by"]+" suggests a recipe, so that work like this goes faster next time.", unix(o.CreatedAt))
	}
	lessons, err := e.Lessons(ctx, r)
	if err != nil {
		return err
	}
	for _, l := range lessons { // once can happen to anybody
		if l.Rule != "" && l.Times > 1 {
			add(7, "lesson", l.Key, l.What, fmt.Sprintf("%d times lately. A rule could prevent it: %s", l.Times, l.Rule), l.Cases[0].At)
			break
		}
	}
	if m, err := e.Morning(ctx, r, time.Now()); err != nil {
		return err
	} else if len(m.In)+len(m.Waits) > 0 {
		add(1, "morning", strconv.FormatInt(m.At, 10), m.title(), "The night watch looked after what broke.", m.At)
		p.Needs[len(p.Needs)-1].Steps = m.steps()
	}
	if t, err := e.Tidied(ctx, r); err != nil {
		return err
	} else if n := len(t.Mess); n > 0 && !t.Seen && e.Prefs(ctx, r).Clean {
		add(7, "tidy", strconv.FormatInt(t.At, 10), howMany(n, "thing", "things")+" to tidy up", "The weekly look at the project found them. Nothing was changed.", t.At)
	}
	sort.SliceStable(p.Needs, func(i, j int) bool { return p.Needs[i].rank < p.Needs[j].rank })
	return nil
}

// suggest finds what the person could do here when nobody waits for them: finish what they began, or take the most
// important thing from the list.
func suggest(p *Project, r *Repo, free []*Object, taken func(string) bool, began func(kind, id, title, issue string, at int64, paused bool)) {
	order := map[string]int{"urgent": 0, "high": 1, "normal": 2, "low": 3}
	var best *Object
	rank := func(o *Object) int {
		return order[o.Fields["priority"]] + map[bool]int{true: 10}[o.Fields["state"] == "triage"]
	}
	for _, o := range free {
		f, at := o.Fields, unix(o.UpdatedAt)
		if taken(o.ID) {
			continue
		}
		if f["state"] == "in_progress" {
			began("issue", o.ID, f["title"], o.ID, at, false)
			p.next = append(p.next, Need{Repo: p.ID, Name: r.Name, Kind: "go_on", ID: o.ID, Title: f["title"], Text: "It is in progress.", At: at, rank: 8})
			continue
		}
		if f["source"] == "crash" && f["state"] == "triage" {
			continue // that already waits for them
		}
		if best == nil || rank(o) < rank(best) || rank(o) == rank(best) && o.CreatedAt < best.CreatedAt {
			best = o
		}
	}
	if best != nil {
		f, k := best.Fields, "todo"
		if f["state"] == "triage" {
			k = "triage"
		}
		p.next = append(p.next, Need{Repo: p.ID, Name: r.Name, Kind: k, ID: best.ID, Title: f["title"], Text: map[string]string{"urgent": "It is urgent.", "high": "It is important."}[f["priority"]], At: unix(best.UpdatedAt), rank: 9 + map[bool]int{true: 1}[k == "triage"]})
	}
}

func unix(iso string) int64 {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return 0
	}
	return t.Unix()
}
