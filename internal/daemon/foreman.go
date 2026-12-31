package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"revlock/internal/engine"
	"revlock/internal/gitx"
)

// The foreman carries out goals: it gives out tasks in their order, has finished work looked at, sends it back, stops at
// the limit and calls the person only for a decision. It keeps nothing in its head. Every round starts from what is
// written down, so it goes on after a restart as if nothing had happened.

const (
	leastBudget = 0.5              // dollars left, below which nothing new is started
	limitWait   = 30 * time.Minute // before a tool that ran out is tried again
)

const me = "" // the person at this computer

func (d *Daemon) drive(r *engine.Repo) {
	if len(startable()) == 0 {
		return
	}
	t, err := d.e.Trust()
	if err != nil {
		return
	}
	some := false
	for k := range t.Goals {
		some = some || strings.HasPrefix(k, r.ID+"/")
	}
	if !some {
		return
	}
	goals, err := d.e.Goals(d.ctx, r)
	if err != nil {
		log.Printf("goals of %s: %v", r.Name, err)
		return
	}
	for _, g := range goals {
		if g.State == engine.GoalRunning && g.Mine {
			d.driveOne(r, g)
		}
	}
}

func (d *Daemon) driveOne(r *engine.Repo, g *engine.Goal) {
	set := func(state, why string) {
		if err := d.e.SetGoal(d.ctx, r, "revlock", g.ID, map[string]string{"state": state, "why": why}); err != nil {
			log.Printf("goal %s of %s: %v", g.ID, r.Name, err)
		}
	}
	if g.Done() == len(g.Tasks) {
		set(engine.GoalDone, "")
		d.e.Audit(r.ID, "revlock", "goal_done", map[string]any{"goal": g.ID, "title": g.Title, "spent_usd": g.Spent})
		d.news(r.Name, "Goal reached: "+g.Title, "agents")
		return
	}
	held, on := d.reserved(g)
	left := func() float64 { return g.Budget - g.Spent - held }
	busy := map[string]bool{} // files that are being changed right now
	for _, t := range g.Tasks {
		if l := t.InLane(); l != nil && l.Active() {
			for _, f := range append(slices.Clone(l.Files), t.Files...) {
				busy[f] = true
			}
		}
	}
	waits, short := false, false
	start := func(t *engine.Task, budget float64, f func(budget float64) (*engine.AgentRun, error)) {
		if left() < leastBudget {
			short = true
			return
		}
		b := min(budget, left())
		if _, err := f(b); err != nil {
			if !strings.Contains(err.Error(), "at work") {
				log.Printf("goal %s of %s, %q: %v", g.ID, r.Name, t.Title, err)
			}
			return
		}
		held += b
		on++
	}
	for i, t := range g.Tasks {
		l := t.InLane()
		switch t.State {
		case "next":
			if clash(busy, t.Files) {
				continue // the other one goes first, so the two never have to be untangled
			}
			start(t, runBudget, func(b float64) (*engine.AgentRun, error) {
				return d.start(r, job{issue: t.Issue, agent: d.pick(r, t, i, on), by: "goal", budget: b})
			})
			for _, f := range t.Files {
				busy[f] = true
			}
		case "look":
			start(t, checkBudget, func(b float64) (*engine.AgentRun, error) { return d.lookFor(r, l.ID, "", "auto", b) })
		case "again":
			last := t.Last()
			agent := last.Agent
			if last.State == "limit" {
				// Another tool takes over at once. Alone, the same one is tried again later.
				if next := another(d.tired(r)...); next != "" {
					agent = next
				} else if time.Since(time.Unix(last.Finished, 0)) < limitWait {
					waits = true
					continue
				}
			} else if t.Tries >= 2 && last.State == "failed" {
				if next := another(last.Agent); next != "" {
					agent = next // two tries of the same tool were enough
				}
			}
			if v := l.Review; v != nil && !v.Stale && l.State == "ready" {
				if err := d.e.SentBack(d.ctx, r, l); err != nil {
					continue
				}
			}
			start(t, runBudget, func(b float64) (*engine.AgentRun, error) { return d.goOnFor(r, l.ID, agent, "goal", b) })
		case "ready":
			if g.Land && t.Proven() {
				if _, err := d.e.Land(d.ctx, r, "revlock", l.ID, "mcp"); err != nil {
					log.Printf("goal %s of %s, %q was not added: %v", g.ID, r.Name, t.Title, err)
				} else {
					d.e.Audit(r.ID, "revlock", "goal_added", map[string]any{"goal": g.ID, "task": t.Issue, "lane": l.ID})
					go d.tendOne(r.ID, true) // what waited for it can start
				}
				return // the main code is new, so everything is looked at afresh
			}
		}
	}
	if on == 0 && !waits && short {
		set(engine.GoalPaused, fmt.Sprintf("Its limit of $%.0f is used up. Nothing is lost: give it more and it goes on.", g.Budget))
		d.notify(r.Name, "A goal reached its limit and is paused: "+g.Title, "agents")
	}
}

// share is what an agent may spend on a task of a goal that goes on after an answer: 0 when the goal is paused or used up.
func (d *Daemon) share(r *engine.Repo, issue string) float64 {
	goals, err := d.e.Goals(d.ctx, r)
	if err != nil {
		return 0
	}
	for _, g := range goals {
		for _, t := range g.Tasks {
			if t.Issue == issue && g.State == engine.GoalRunning {
				held, _ := d.reserved(g)
				if b := min(runBudget, g.Budget-g.Spent-held); b >= leastBudget {
					return b
				}
			}
		}
	}
	return 0
}

// reserved is what the agents at work on a goal may still spend.
func (d *Daemon) reserved(g *engine.Goal) (sum float64, n int) {
	mine := map[string]bool{}
	for _, t := range g.Tasks {
		mine[t.Issue] = true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, x := range d.running {
		if x.issue != "" && mine[x.issue] {
			sum += x.budget
			n++
		}
	}
	return
}

func clash(busy map[string]bool, files []string) bool {
	for _, f := range files {
		for b := range busy {
			if f == b || strings.HasPrefix(b, f+"/") || strings.HasPrefix(f, b+"/") {
				return true
			}
		}
	}
	return false
}

// tired lists the tools that ran out of their limit a short while ago.
func (d *Daemon) tired(r *engine.Repo) (out []string) {
	l, err := d.e.AgentRuns(d.ctx, r.ID, "state='limit' AND finished_at>?", time.Now().Add(-limitWait).Unix())
	if err != nil {
		return nil
	}
	for _, a := range l {
		out = append(out, a.Agent)
	}
	return
}

// pick chooses a tool for a new task: the one that did such work best here, or else each in turn.
func (d *Daemon) pick(r *engine.Repo, t *engine.Task, i, on int) string {
	can := startable()
	if tired := d.tired(r); len(tired) > 0 {
		if rest := slices.DeleteFunc(slices.Clone(can), func(a string) bool { return slices.Contains(tired, a) }); len(rest) > 0 {
			can = rest
		}
	}
	if len(can) < 2 {
		return can[0]
	}
	if s, err := d.e.Scores(d.ctx, r, t.Issue, can); err == nil && s.Advice != nil {
		return s.Advice.Agent
	}
	return can[(i+on)%len(can)]
}

// --- a plan ---

func (d *Daemon) plan(r *engine.Repo, title, body, agent string) (*engine.Goal, error) {
	if len(startable()) == 0 {
		return nil, errors.New("this needs Claude Code or Codex on this computer, on macOS or Linux")
	}
	g, err := d.e.NewGoal(d.ctx, r, me, title, body, engine.GoalPlanning)
	if err != nil {
		return nil, err
	}
	return g, d.planAgain(r, g, agent)
}

func (d *Daemon) planAgain(r *engine.Repo, g *engine.Goal, agent string) error {
	_, err := d.start(r, job{title: g.Title, agent: agent, by: "person", role: "plan", goal: g.ID, budget: checkBudget})
	if err != nil {
		d.e.SetGoal(d.ctx, r, "revlock", g.ID, map[string]string{"state": engine.GoalPlan, "why": err.Error()})
	}
	return err
}

func planPrompt(g *engine.Goal, recall string) string {
	return `Make a plan for a goal in this repository. You do not write the code: other agents do that, each in a folder of its own and at the same time where that is possible. They know nothing but the text of their task and what is in the project.

Look at the project first, with brain_tree, brain_ask, brain_file and by reading. Then split the goal into tasks:
- As few as possible, usually 2 to 6. One is fine for something small. At most 15.
- Each can be tested and added to the main code on its own, and the project works after each one.
- In the body say what to do and how it has to fit with the other tasks: names, file formats, addresses. What two tasks share is decided here, not by them.
- Name existing functions and files that must be reused, so that nothing is written twice.
- points say what must work at the end, in plain words, each something that can be tried by running it.
- after holds the numbers of tasks whose result is needed first. Leave it empty where possible, so work goes on side by side.
- files holds what the task will change. Two tasks that change the same file do not run at the same time.
Do not add anything the person did not ask for.

At the end call the revlock tool goal_plan once with the tasks. Write into notes, in two or three plain sentences for somebody who does not read code, what will happen and what you assumed. Then stop. Nothing you write into files is kept.

` + recall + "\n\nThe goal, as the person wrote it:\n<goal>\n" + strings.ReplaceAll(strings.TrimSpace(g.Title+"\n\n"+g.Body), "</goal", "<\\/goal") + "\n</goal>\n"
}

// planned decides what happens when the agent that made a plan is done.
func (d *Daemon) planned(r *engine.Repo, a *engine.AgentRun) {
	g, err := d.e.Goal(d.ctx, r, a.Goal)
	if err != nil {
		return
	}
	if g.State == engine.GoalPlan && len(g.Tasks) > 0 {
		a.State = "done"
		d.notify(r.Name, "The plan is ready. Nothing starts before you say so: "+g.Title, "agents")
		return
	}
	if a.State == "running" || a.State == "done" {
		a.State, a.Summary = "failed", strings.TrimSpace("It made no plan.\n\n"+a.Summary)
	}
	if g.State == engine.GoalPlanning {
		d.e.SetGoal(d.ctx, r, "revlock", g.ID, map[string]string{"state": engine.GoalPlan, "why": "No plan came out of it. " + clipLine(a.Summary)})
	}
}

// --- a brake for agents that run in circles ---

const (
	circleMax  = 6  // the same step with nothing changed in between
	circleSpan = 40 // looked at among the last steps
)

type circles struct {
	dir  string
	last []string // step, and the state of the folder it was done in
}

// again says whether this step was done too often without anything having changed in the folder.
func (c *circles) again(step string) bool {
	n := 0
	for _, s := range c.last {
		if strings.HasPrefix(s, step+"\x00") {
			n++
		}
	}
	mark := step + "\x00"
	if n >= 1 { // the folder is only looked at when a step repeats
		mark += c.state()
	}
	c.last = append(c.last, mark)
	if len(c.last) > circleSpan {
		c.last = c.last[1:]
	}
	if n+1 < circleMax {
		return false
	}
	same := 0
	for _, s := range c.last {
		if s == mark {
			same++
		}
	}
	return same >= circleMax-1
}

func (c *circles) state() string {
	h := sha256.New()
	for _, a := range [][]string{{"rev-parse", "HEAD"}, {"status", "--porcelain", "-uall"}, {"diff", "HEAD"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks"}, a...)...)
		cmd.Dir, cmd.Stdout = c.dir, h
		cmd.Run()
		cancel()
	}
	// Git says nothing about what is in files it does not know yet, so their time and size stand for it.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "ls-files", "-o", "--exclude-standard", "-z")
	cmd.Dir = c.dir
	out, _ := cmd.Output()
	for i, f := range strings.Split(string(out), "\x00") {
		if st, err := os.Lstat(filepath.Join(c.dir, f)); err == nil && f != "" && i < 2000 {
			fmt.Fprintf(h, "%s %d %d\n", f, st.Size(), st.ModTime().UnixNano())
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// tipOf is the newest version of the main code.
func (d *Daemon) tipOf(r *engine.Repo) (string, error) {
	g := gitx.Git{Dir: r.Main}
	b := "main"
	if r.Cfg != nil {
		b = r.Cfg.Project.DefaultBranch
	}
	return g.Commit(d.ctx, "refs/heads/"+b)
}

func (d *Daemon) goalRoutes(on func(string, func(context.Context, *engine.Repo, *http.Request) (any, error))) {
	on("GET /now", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Now(ctx, p) })
	on("GET /goals", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		l, err := d.e.Goals(ctx, p)
		can := []map[string]string{}
		for _, a := range startable() {
			can = append(can, map[string]string{"id": a, "title": title(a)})
		}
		return map[string]any{"goals": l, "agents": can}, err
	})
	on("POST /goals", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Title, Body, Agent string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.plan(p, b.Title, b.Body, b.Agent)
	})
	on("POST /goals/{n}/{do}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct {
			Budget float64
			Land   bool
			Skip   []int
			Task   int
			Agent  string
			Anyway bool
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		n, do := r.PathValue("n"), r.PathValue("do")
		g, err := d.e.Goal(ctx, p, n)
		if err != nil {
			return nil, err
		}
		switch do {
		case "start":
			if err := d.begin(ctx, p, "goal", n, b.Anyway); err != nil {
				return nil, err
			}
			// It lets agents work and spend, so it takes the person and not only the page.
			what := fmt.Sprintf("let AI agents work on the goal %q and use up to $%.0f", engine.Clip(g.Title, 80), b.Budget)
			if b.Land {
				what += ", and add what is proven to the main code"
			}
			if err := d.person(ctx, r, what+" in "+p.Name); err != nil {
				return nil, err
			}
			g, err = d.e.StartGoal(ctx, p, me, n, b.Budget, b.Land, b.Skip)
		case "plan":
			if g.State != engine.GoalPlan {
				return nil, errors.New("this goal has been started already")
			}
			if err = d.e.SetGoal(ctx, p, me, n, map[string]string{"state": engine.GoalPlanning, "why": ""}); err == nil {
				err = d.planAgain(p, g, b.Agent)
			}
		case "done":
			g, err = d.e.CallDone(ctx, p, me, n, b.Task)
		case "go":
			if err := d.begin(ctx, p, "goal", n, b.Anyway); err != nil {
				return nil, err
			}
			if b.Budget > g.Budget {
				if err := d.person(ctx, r, fmt.Sprintf("raise the limit of the goal %q to $%.0f in %s", engine.Clip(g.Title, 80), b.Budget, p.Name)); err != nil {
					return nil, err
				}
			}
			g, err = d.e.TurnGoal(ctx, p, me, n, do, b.Budget)
		case "pause", "stop":
			if g, err = d.e.TurnGoal(ctx, p, me, n, do, 0); err == nil {
				d.stopGoal(p, g)
			}
		default:
			err = errors.New("unknown action")
		}
		if err != nil {
			return nil, err
		}
		d.e.Audit(p.ID, "person", "goal_"+do, map[string]any{"goal": n, "title": g.Title, "budget_usd": b.Budget, "land": b.Land})
		go d.tendOne(p.ID, true)
		return g, nil
	})
	on("POST /lanes/{n}/fits", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		l, err := d.e.LetIn(ctx, p, r.PathValue("n"))
		if err != nil {
			return nil, err
		}
		d.e.Audit(p.ID, "person", "let_in", map[string]any{"lane": l.ID, "problems": l.Structure})
		go d.tendOne(p.ID, true)
		return l, nil
	})
	on("POST /rules", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b engine.RuleOpts
		if err := read(r, &b); err != nil {
			return nil, err
		}
		o, err := d.e.AddRule(ctx, p, me, b)
		if err == nil {
			d.e.Audit(p.ID, "person", "rule", b)
		}
		return o, err
	})
}

// stopGoal ends the agents that work on a goal. What they did stays in their lanes.
func (d *Daemon) stopGoal(r *engine.Repo, g *engine.Goal) {
	mine := map[string]bool{}
	for _, t := range g.Tasks {
		mine[t.Issue] = true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, x := range d.running {
		if x.repo == r.ID && (x.goal == g.ID || x.issue != "" && mine[x.issue]) {
			x.stop(errGoal)
		}
	}
}

var errGoal = errors.New("the goal was paused")

func (d *Daemon) planCopy(ctx context.Context, r *engine.Repo, a *engine.AgentRun) (string, func(), error) {
	tip, err := d.tipOf(r)
	if err != nil {
		return "", nil, errors.New("this project has no commit yet. Save its first version, then try again")
	}
	a.Merge = tip
	dir, done, err := d.copyFor(ctx, r, a)
	return filepath.Clean(dir), done, err
}
