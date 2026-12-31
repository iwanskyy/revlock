package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A goal is what a person wants, in their words. An agent proposes how to split it into tasks, the person starts it, and
// from then on Revlock, and not a model, keeps the order, gives out the tasks, counts the money and knows what is done.
// Everything is written down, so a restart or a lost conversation changes nothing.

const (
	Goals_       = "goals"
	GoalPlanning = "planning" // an agent is thinking about how to split it
	GoalPlan     = "plan"     // waits for the person to start it
	GoalRunning  = "running"
	GoalPaused   = "paused"
	GoalDone     = "done"
	GoalStopped  = "stopped"

	maxTasks = 15
	MaxTries = 4 // starts of an agent on one task before a person has to look
)

type Task struct {
	Title  string   `json:"title"`
	Body   string   `json:"body,omitempty"`
	Points []string `json:"points"`          // what must work, proven one by one
	After  []int    `json:"after,omitempty"` // numbers of the tasks it needs, from 1
	Files  []string `json:"files,omitempty"` // what it will probably change
	Issue  string   `json:"issue,omitempty"`

	State string  `json:"state,omitempty"` // worked out, never stored
	Why   string  `json:"why,omitempty"`
	Lane  string  `json:"lane,omitempty"`
	Run   string  `json:"run,omitempty"` // the newest one
	Agent string  `json:"agent,omitempty"`
	Tries int     `json:"tries,omitempty"`
	Looks int     `json:"looks,omitempty"`
	Cost  float64 `json:"cost_usd,omitempty"`
	last  *AgentRun
	lane  *Lane
}

func (t *Task) Last() *AgentRun { return t.last }
func (t *Task) InLane() *Lane   { return t.lane }

// Proven says that nothing is left for a person to judge.
func (t *Task) Proven() bool { return t.State == "ready" && t.Why == "" }

// Words for where a task stands. An agent reads them too.
var taskWords = map[string]string{"": "not started", "waits": "waits for another task", "next": "can start", "working": "being worked on", "asked": "waits for an answer of the person",
	"checking": "being tested", "look": "waits for the second look", "looking": "a second AI looks at it", "ready": "proven, waits to be added", "landed": "done", "again": "goes on soon", "stuck": "stands still", "held": "stopped by the person"}

type Goal struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	Body    string  `json:"body"`
	State   string  `json:"state"`
	Why     string  `json:"why,omitempty"` // it is paused
	Notes   string  `json:"notes,omitempty"`
	By      string  `json:"by,omitempty"` // who made the plan
	Tasks   []*Task `json:"tasks"`
	Budget  float64 `json:"budget_usd"`
	Spent   float64 `json:"spent_usd"`
	Unknown int     `json:"unknown"` // runs of tools that do not say what they cost
	Land    bool    `json:"land"`    // proven work goes in without another press
	Mine    bool    `json:"mine"`    // this computer does the work
	Owner   string  `json:"owner"`
	Created string  `json:"created_at"`
	Updated string  `json:"updated_at"`
	uid     string
}

// GoalGo is the word of the person that a goal may run. It is sealed with the other decisions, because whoever could
// change it could spend money.
type GoalGo struct {
	Budget float64 `json:"budget"`
	Land   bool    `json:"land"`
	Issues string  `json:"issues"` // the tasks that were agreed to
	Done   string  `json:"done"`   // tasks the person called done themselves
}

func (g *Goal) Done() (n int) {
	for _, t := range g.Tasks {
		if t.State == "landed" {
			n++
		}
	}
	return
}

func (e *Engine) NewGoal(ctx context.Context, r *Repo, author, title, body, state string) (*Goal, error) {
	title = clip(strings.ReplaceAll(strings.TrimSpace(title), "\n", " "), 300)
	if title == "" {
		return nil, errors.New("say what you want to have at the end")
	}
	o, err := e.Create(ctx, r, Goals_, author, "", map[string]string{"title": title, "body": clip(body, 8000), "state": state, "owner": owner(), "plan": "[]"})
	if err != nil {
		return nil, err
	}
	e.goalChanged(r, o.ID)
	return e.Goal(ctx, r, o.ID)
}

func (e *Engine) goalChanged(r *Repo, id string) {
	e.publish("goal.changed", map[string]string{"repo_id": r.ID, "id": id})
}

func (e *Engine) SetGoal(ctx context.Context, r *Repo, author, id string, set map[string]string) error {
	_, err := e.Append(ctx, r, Goals_, id, author, set, nil)
	if err == nil {
		e.goalChanged(r, id)
	}
	return err
}

// SetPlan takes a proposal for how to reach a goal. Nothing runs because of it.
func (e *Engine) SetPlan(ctx context.Context, r *Repo, author, id, notes string, tasks []Task) (*Goal, error) {
	g, err := e.Goal(ctx, r, id)
	if err != nil {
		return nil, err
	}
	if g.State != GoalPlanning && g.State != GoalPlan {
		return nil, errors.New("this goal has been started, so its plan stays. Add an issue instead")
	}
	if len(tasks) == 0 || len(tasks) > maxTasks {
		return nil, fmt.Errorf("a plan has 1 to %d tasks", maxTasks)
	}
	seen := map[string]bool{}
	for i := range tasks {
		t := &tasks[i]
		t.Title, t.Body = clip(strings.ReplaceAll(strings.TrimSpace(t.Title), "\n", " "), 200), clip(t.Body, 6000)
		if t.Title == "" {
			return nil, fmt.Errorf("task %d has no title", i+1)
		}
		if k := strings.ToLower(t.Title); seen[k] {
			return nil, fmt.Errorf("two tasks are called %q", t.Title)
		} else {
			seen[k] = true
		}
		if t.Points = lines(cleanPoints(strings.Join(t.Points, "\n"))); len(t.Points) == 0 {
			return nil, fmt.Errorf("task %d says nowhere what must work at the end. Give at least one point that can be tried", i+1)
		}
		var after []int
		for _, n := range t.After {
			if n < 1 || n > len(tasks) || n == i+1 {
				return nil, fmt.Errorf("task %d waits for task %d, which does not exist", i+1, n)
			}
			after = append(after, n)
		}
		t.After = after
		for j, f := range t.Files {
			t.Files[j] = clip(strings.Trim(strings.TrimPrefix(f, "./"), "/"), 300)
		}
		if len(t.Files) > 20 {
			t.Files = t.Files[:20]
		}
		t.Issue, t.State, t.Why, t.Lane, t.Run, t.Agent, t.Tries, t.Looks, t.Cost = "", "", "", "", "", "", 0, 0, 0
	}
	// Tasks that wait for each other in a circle would never start.
	mark := make([]int, len(tasks))
	var walk func(int) bool
	walk = func(i int) bool {
		if mark[i] == 1 {
			return false
		}
		if mark[i] == 0 {
			mark[i] = 1
			for _, n := range tasks[i].After {
				if !walk(n - 1) {
					return false
				}
			}
			mark[i] = 2
		}
		return true
	}
	for i := range tasks {
		if !walk(i) {
			return nil, errors.New("some tasks wait for each other in a circle")
		}
	}
	if err := e.SetGoal(ctx, r, author, g.ID, map[string]string{"plan": jsonOf(tasks), "notes": clip(notes, 4000), "state": GoalPlan, "why": "", "by": author}); err != nil {
		return nil, err
	}
	return e.Goal(ctx, r, g.ID)
}

// UsualBudget is what a plan may use when nobody says otherwise.
func (g *Goal) UsualBudget() float64 { return float64(max(5, 5*len(g.Tasks))) }

// GoalImpact says in plain words what a yes to a plan sets going.
func (e *Engine) GoalImpact(ctx context.Context, r *Repo, id string, budget float64, land bool) (string, error) {
	g, err := e.Goal(ctx, r, id)
	if err != nil {
		return "", err
	}
	if g.State != GoalPlan || !g.Mine || len(g.Tasks) == 0 {
		return "", errors.New("this goal has no plan that waits to be started here")
	}
	if budget < 1 || budget > 1000 {
		return "", errors.New("the limit must be between $1 and $1000")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Start %q: %s, up to $%s\n", g.Title, howMany(len(g.Tasks), "task", "tasks"), strconv.FormatFloat(budget, 'f', -1, 64))
	for i, t := range g.Tasks {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, t.Title)
		for _, p := range t.Points {
			fmt.Fprintf(&b, "   Must work: %s\n", p)
		}
	}
	if land {
		b.WriteString("\nWhat is proven goes into the main code by itself. Nothing goes live because of it.")
	} else {
		b.WriteString("\nYou add each finished task to the main code yourself.")
	}
	if g.Notes != "" {
		b.WriteString("\n\n" + g.Notes)
	}
	return b.String(), nil
}

// StartGoal is a person's decision. It turns the plan into issues and seals what may be spent.
func (e *Engine) StartGoal(ctx context.Context, r *Repo, author, id string, budget float64, land bool, skip []int) (*Goal, error) {
	g, err := e.Goal(ctx, r, id)
	if err != nil {
		return nil, err
	}
	if g.State != GoalPlan || !g.Mine {
		return nil, errors.New("this goal has no plan that waits to be started here")
	}
	if budget < 1 || budget > 1000 {
		return nil, errors.New("the limit must be between $1 and $1000")
	}
	out := map[int]bool{}
	for _, n := range skip {
		out[n] = true
	}
	var keep []*Task
	at := map[int]int{}
	for i, t := range g.Tasks {
		if !out[i+1] {
			keep = append(keep, t)
			at[i+1] = len(keep)
		}
	}
	if len(keep) == 0 {
		return nil, errors.New("no task is left")
	}
	var ids []string
	for _, t := range keep {
		var after []int
		for _, n := range t.After {
			if at[n] > 0 {
				after = append(after, at[n])
			}
		}
		t.After = after
		o, err := e.IssueCreate(ctx, r, author, t.Title, t.Body, "", "manual")
		if err != nil {
			return nil, err
		}
		// The person has read these points and started the goal, so no agent changes them.
		if _, err := e.IssueUpdate(ctx, r, author, o.ID, map[string]string{"goal": g.ID, "points": strings.Join(t.Points, "\n"), "points_by": "person", "state": "todo"}, ""); err != nil {
			return nil, err
		}
		t.Issue = o.ID
		ids = append(ids, o.ID)
	}
	if err := e.allowGoal(r, g, &GoalGo{Budget: budget, Land: land, Issues: strings.Join(ids, " ")}); err != nil {
		return nil, err
	}
	plain := make([]Task, len(keep))
	for i, t := range keep {
		plain[i] = Task{Title: t.Title, Body: t.Body, Points: t.Points, After: t.After, Files: t.Files, Issue: t.Issue}
	}
	if err := e.SetGoal(ctx, r, author, g.ID, map[string]string{"plan": jsonOf(plain), "state": GoalRunning, "why": ""}); err != nil {
		return nil, err
	}
	return e.Goal(ctx, r, g.ID)
}

func (e *Engine) allowGoal(r *Repo, g *Goal, v *GoalGo) error {
	return e.EditTrust(func(t *Trust) error {
		if t.Goals == nil {
			t.Goals = map[string]GoalGo{}
		}
		if v == nil {
			delete(t.Goals, r.ID+"/"+g.uid)
		} else {
			t.Goals[r.ID+"/"+g.uid] = *v
		}
		return nil
	})
}

// TurnGoal pauses, goes on with or stops a goal, or gives it another limit. Only a person does this.
func (e *Engine) TurnGoal(ctx context.Context, r *Repo, author, id, to string, budget float64) (*Goal, error) {
	g, err := e.Goal(ctx, r, id)
	if err != nil {
		return nil, err
	}
	set := map[string]string{"why": ""}
	switch to {
	case "pause":
		if g.State != GoalRunning {
			return nil, errors.New("this goal is not running")
		}
		set["state"], set["why"] = GoalPaused, "You paused it."
	case "go":
		if g.State != GoalPaused || !g.Mine {
			return nil, errors.New("this goal is not paused here")
		}
		t, err := e.Trust()
		if err != nil {
			return nil, err
		}
		v, ok := t.Goals[r.ID+"/"+g.uid]
		if !ok {
			return nil, errors.New("this goal was never started on this computer")
		}
		if budget > 0 {
			if budget > 1000 {
				return nil, errors.New("the limit must be between $1 and $1000")
			}
			v.Budget = budget
			if err := e.allowGoal(r, g, &v); err != nil {
				return nil, err
			}
		}
		set["state"], set["since"] = GoalRunning, strconv.FormatInt(time.Now().Unix(), 10)
	case "stop":
		if g.State == GoalDone || g.State == GoalStopped {
			return nil, errors.New("this goal is over already")
		}
		if err := e.allowGoal(r, g, nil); err != nil {
			return nil, err
		}
		set["state"] = GoalStopped
	default:
		return nil, errors.New("unknown action")
	}
	if err := e.SetGoal(ctx, r, author, g.ID, set); err != nil {
		return nil, err
	}
	return e.Goal(ctx, r, g.ID)
}

// CallDone lets the person say that a task is done although no work of an agent went in for it.
func (e *Engine) CallDone(ctx context.Context, r *Repo, author, id string, n int) (*Goal, error) {
	g, err := e.Goal(ctx, r, id)
	if err != nil {
		return nil, err
	}
	t, err := e.Trust()
	if err != nil {
		return nil, err
	}
	v, ok := t.Goals[r.ID+"/"+g.uid]
	if !ok || n < 1 || n > len(g.Tasks) || g.Tasks[n-1].State == "landed" {
		return nil, errors.New("there is no such open task")
	}
	v.Done = strings.TrimSpace(v.Done + " " + g.Tasks[n-1].Issue)
	if err := e.allowGoal(r, g, &v); err != nil {
		return nil, err
	}
	if _, err := e.IssueUpdate(ctx, r, author, g.Tasks[n-1].Issue, map[string]string{"state": "done"}, ""); err != nil {
		return nil, err
	}
	e.goalChanged(r, g.ID)
	return e.Goal(ctx, r, g.ID)
}

func (e *Engine) Goal(ctx context.Context, r *Repo, id string) (*Goal, error) {
	o, err := e.Get(ctx, r, Goals_, id)
	if err != nil {
		return nil, err
	}
	l, err := e.goals(ctx, r, []*Object{o})
	if err != nil {
		return nil, err
	}
	return l[0], nil
}

// Goals lists them, newest first, with where each task stands right now.
func (e *Engine) Goals(ctx context.Context, r *Repo) ([]*Goal, error) {
	l, err := e.List(ctx, r, Goals_, "", nil)
	if err != nil || len(l) == 0 {
		return []*Goal{}, err
	}
	return e.goals(ctx, r, l)
}

func (e *Engine) goals(ctx context.Context, r *Repo, l []*Object) ([]*Goal, error) {
	trust, err := e.Trust()
	if err != nil {
		return nil, err
	}
	var lanes []*Lane
	byIssue := map[string]*Lane{}
	out := []*Goal{}
	for _, o := range l {
		f := o.Fields
		g := &Goal{ID: o.ID, Title: f["title"], Body: f["body"], State: f["state"], Why: f["why"], Notes: f["notes"], By: f["by"], Owner: f["owner"], Mine: f["owner"] == owner(),
			Created: o.CreatedAt, Updated: o.UpdatedAt, Tasks: []*Task{}, uid: f["uid"]}
		if err := json.Unmarshal([]byte(f["plan"]), &g.Tasks); err != nil {
			g.Tasks = []*Task{}
		}
		go_, ok := trust.Goals[r.ID+"/"+g.uid]
		g.Budget, g.Land = go_.Budget, go_.Land
		var ids []string
		for _, t := range g.Tasks {
			ids = append(ids, t.Issue)
			t.State = ""
		}
		// Somebody else's goal, or a plan that is not the one the person agreed to, is shown but never carried out here.
		if g.State == GoalRunning && g.Mine && (!ok || go_.Issues != strings.Join(ids, " ")) {
			g.State, g.Why = GoalPaused, "Its plan is not the one that was agreed to."
		}
		if g.State != GoalPlanning && g.State != GoalPlan && len(g.Tasks) > 0 {
			if lanes == nil {
				if lanes, err = e.Lanes(ctx, r); err != nil {
					return nil, err
				}
				for _, x := range lanes {
					if y := byIssue[x.Issue]; x.Issue != "" && (y == nil || !y.Active() && x.Active() || y.Active() == x.Active() && x.Created > y.Created) {
						byIssue[x.Issue] = x
					}
				}
			}
			since, _ := strconv.ParseInt(f["since"], 10, 64)
			for _, t := range g.Tasks {
				if err := e.stand(ctx, r, g, t, byIssue[t.Issue], t.Issue != "" && has(strings.Fields(go_.Done), t.Issue), since); err != nil {
					return nil, err
				}
			}
			for _, t := range g.Tasks {
				if t.State != "next" {
					continue
				}
				for _, n := range t.After {
					if n > 0 && n <= len(g.Tasks) && g.Tasks[n-1].State != "landed" {
						t.State, t.Why = "waits", "Starts after: "+g.Tasks[n-1].Title
						break
					}
				}
			}
		}
		plan, err := e.AgentRuns(ctx, r.ID, "goal=? AND role='plan'", g.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range plan {
			g.count(a, nil)
		}
		out = append(out, g)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// What a run that was cut off is taken to have cost for each minute, in dollars. It is meant to be more than usual.
const cutRate = 1.0

// count adds what a run cost. When a tool was cut off it does not say, so its time is counted instead.
func (g *Goal) count(a *AgentRun, t *Task) {
	c := a.Cost
	if c == 0 && a.Agent == "codex" {
		g.Unknown++
	} else if c == 0 && a.State != "running" && a.In == 0 && a.Finished-a.Started > 5 {
		c = min(a.Budget, float64(a.Finished-a.Started)/60*cutRate)
	}
	if a.State == "running" {
		return
	}
	g.Spent += c
	if t != nil {
		t.Cost += c
	}
}

const closedWords = "Revlock was closed"

// stand works out where a task stands, from its lane and its runs and not from what an agent says.
func (e *Engine) stand(ctx context.Context, r *Repo, g *Goal, t *Task, l *Lane, called bool, since int64) error {
	runs, err := e.AgentRuns(ctx, r.ID, "issue=?", t.Issue)
	if err != nil {
		return err
	}
	busy := ""
	for _, a := range runs {
		g.count(a, t)
		if a.State == "running" {
			busy = a.Role
			if a.Role == "" {
				busy = "work"
			}
		}
		if a.Role == "check" {
			if a.Started >= since {
				t.Looks++
			}
			continue
		}
		if t.last == nil {
			t.last, t.Run, t.Agent = a, a.ID, a.Agent
		}
		if a.Started >= since && a.By != "answer" && a.State != "limit" && !strings.HasPrefix(a.Summary, closedWords) {
			t.Tries++
		}
	}
	if l != nil {
		t.lane, t.Lane = l, l.ID
		if l.Agent != "" {
			t.Agent = l.Agent
		}
	}
	last := t.last
	switch {
	case l != nil && l.State == laneLanded || called:
		t.State = "landed"
	case busy == "work":
		t.State = "working"
	case busy == "check":
		t.State = "looking"
	case l == nil || !l.Active():
		t.State = "next"
		if last != nil && last.State == "failed" {
			t.Why = clip(strings.SplitN(last.Summary, "\n", 2)[0], 300)
			if t.Tries >= MaxTries {
				t.State = "stuck"
			}
		}
	case last != nil && last.State == "waiting":
		t.State = "asked"
	case l.State == laneQueued || l.State == laneChecking:
		t.State = "checking"
	case l.State == laneReady:
		v, broken, open := l.Review, 0, 0
		if v != nil {
			for _, p := range v.Points {
				if p.State == "broken" {
					broken++
				} else if p.State != "works" {
					open++
				}
			}
		}
		switch err := judge(l); {
		case err == nil:
			t.State = "ready"
		case v == nil || v.Stale:
			if t.State = "look"; t.Looks >= maxLooks {
				t.State, t.Why = "stuck", "The second look did not come to an end."
			}
		case (v.Verdict == "problems" || broken > 0) && t.Tries < MaxTries && t.Looks < maxLooks:
			t.State, t.Why = "again", v.By+" found problems, so it goes back once more."
		case v.Verdict == "ok" && broken == 0 && t.Looks < 2:
			t.State, t.Why = "look", "Not every point is proven yet, so it is looked at once more."
		case v.Verdict == "ok" && broken == 0:
			// Some things only a person can judge. It never goes in by itself then.
			t.State, t.Why = "ready", fmt.Sprintf("%s found nothing wrong, but %d of %d points could not be proven. Look at them before you add it.", v.By, open, len(v.Points))
		default:
			t.State, t.Why = "stuck", strings.ToUpper(err.Error()[:1])+err.Error()[1:]+"."
		}
	case last != nil && last.State == "stopped" && !strings.HasPrefix(last.Summary, closedWords):
		t.State, t.Why = "held", "You stopped it. It goes on when you say so."
	case last != nil:
		t.State = "again"
		if l.State == laneFailed || l.State == laneConflict {
			t.Why = clip(strings.SplitN(l.Message, "\n", 2)[0], 300)
		} else if last.State == "failed" {
			t.Why = clip(strings.SplitN(last.Summary, "\n", 2)[0], 300)
		}
		if t.Tries >= MaxTries {
			t.State = "stuck"
			if t.Why == "" {
				t.Why = fmt.Sprintf("%d tries did not bring it to an end.", t.Tries)
			}
		}
	default:
		t.State = "working" // somebody took it up by hand
	}
	return nil
}

const maxLooks = 3

// Text is what an agent hears about goals.
func (g *Goal) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Goal %s: %s (%s)\n", g.ID, g.Title, g.State)
	if g.Why != "" {
		b.WriteString(g.Why + "\n")
	}
	if g.Budget > 0 {
		fmt.Fprintf(&b, "$%.2f of $%.2f used\n", g.Spent, g.Budget)
	}
	for i, t := range g.Tasks {
		w := taskWords[t.State]
		if t.Why != "" {
			w += ". " + t.Why
		}
		fmt.Fprintf(&b, "%d. %s %s: %s\n", i+1, t.Issue, t.Title, w)
	}
	return b.String()
}

// --- what is going on ---

type Line struct {
	Text string `json:"text"`
	Dim  string `json:"dim,omitempty"`
	Kind string `json:"kind"` // lane, run, goal, issue
	ID   string `json:"id"`
	At   int64  `json:"at,omitempty"`
}

// Now says in one sentence what is going on, and names the one thing to do next, if there is one.
type Now struct {
	Text  string `json:"text"`
	More  string `json:"more,omitempty"`
	Next  *Need  `json:"next,omitempty"`
	Done  []Line `json:"done"`
	Doing []Line `json:"doing"`
	Still []Line `json:"still"`
}

func howMany(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func (e *Engine) Now(ctx context.Context, r *Repo) (*Now, error) {
	p := &Project{ID: r.ID, Needs: []Need{}}
	if err := e.sumUp(ctx, p); err != nil {
		return nil, err
	}
	n := &Now{Done: []Line{}, Doing: []Line{}, Still: []Line{}}
	lanes, err := e.Lanes(ctx, r)
	if err != nil {
		return nil, err
	}
	goals, err := e.Goals(ctx, r)
	if err != nil {
		return nil, err
	}
	runs, err := e.AgentRuns(ctx, r.ID, "state='running'")
	if err != nil {
		return nil, err
	}
	at := map[string]*AgentRun{}
	for _, a := range runs {
		at[a.Lane] = a
		if a.Role == "plan" {
			n.Doing = append(n.Doing, Line{a.Title, "making a plan", "goal", a.Goal, a.Started})
		}
	}
	day := time.Now().Add(-24 * time.Hour).Unix()
	for _, l := range lanes {
		if t := unix(l.Updated); l.State == laneLanded {
			if t > day {
				n.Done = append(n.Done, Line{l.Title, "added to the main code", "lane", l.ID, t})
			}
			continue
		}
		if !l.Active() {
			continue
		}
		a, idle := at[l.ID], time.Now().Unix()-l.Seen > int64(laneIdle.Seconds())
		switch {
		case a != nil && a.Role == "check":
			n.Doing = append(n.Doing, Line{l.Title, a.Agent + " looks whether it is right", "lane", l.ID, a.Started})
		case a != nil:
			n.Doing = append(n.Doing, Line{l.Title, a.Agent + " works on it", "lane", l.ID, a.Started})
		case l.State == laneChecking || l.State == laneQueued:
			n.Doing = append(n.Doing, Line{l.Title, "being tested", "lane", l.ID, 0})
		case l.State == laneReady:
			n.Still = append(n.Still, Line{l.Title, "finished, not in the main code yet", "lane", l.ID, 0})
		case l.State == laneFailed || l.State == laneConflict:
			w := "did not pass its test"
			if len(l.Structure) > 0 {
				w = "does not fit the structure"
			} else if l.State == laneConflict {
				w = "collides with newer work"
			}
			n.Still = append(n.Still, Line{l.Title, w, "lane", l.ID, 0})
		case l.Baton != nil && l.Baton.Why == "question":
			n.Still = append(n.Still, Line{l.Title, "waits for your answer", "lane", l.ID, 0})
		case l.Baton != nil || l.Local && idle:
			n.Still = append(n.Still, Line{l.Title, "nobody goes on with it", "lane", l.ID, 0})
		default:
			n.Doing = append(n.Doing, Line{l.Title, l.Who() + " works on it", "lane", l.ID, l.Seen})
		}
	}
	for _, g := range goals {
		switch g.State {
		case GoalDone:
			if t := unix(g.Updated); t > day {
				n.Done = append(n.Done, Line{g.Title, "goal reached", "goal", g.ID, t})
			}
		case GoalPaused:
			n.Still = append(n.Still, Line{g.Title, "the goal is paused", "goal", g.ID, 0})
		case GoalRunning:
			if n.More == "" && len(g.Tasks) > 0 {
				n.More = fmt.Sprintf("Goal “%s”: %d of %d tasks done", g.Title, g.Done(), len(g.Tasks))
				if g.Budget > 0 {
					n.More += fmt.Sprintf(", $%.2f of $%.0f used", g.Spent, g.Budget)
				}
				n.More += "."
			}
		}
	}
	if len(p.Needs) > 0 {
		x := p.Needs[0]
		n.Next = &x
	}
	var s []string
	if k := len(n.Doing); k > 0 {
		s = append(s, howMany(k, "thing is", "things are")+" being worked on")
	}
	if k := len(n.Still); k > 0 && len(s) == 0 {
		s = append(s, howMany(k, "thing stands", "things stand")+" still")
	} else if k > 0 {
		s = append(s, howMany(k, "stands", "stand")+" still")
	}
	switch {
	case len(s) == 0:
		n.Text = "Nothing is running and nothing stands still."
	case len(p.Needs) == 0:
		n.Text = strings.Join(s, ", ") + ". Nothing needs you."
	default:
		n.Text = strings.Join(s, ", ") + "."
	}
	if k := len(p.Needs); k > 0 {
		if len(s) == 0 {
			n.Text = ""
		}
		n.Text = strings.TrimSpace(n.Text + " " + howMany(k, "thing needs", "things need") + " you.")
	}
	return n, nil
}
