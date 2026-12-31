package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"revlock/internal/paper"
	"slices"
	"strconv"
	"strings"
	"time"

	"revlock/internal/engine"
)

// Routines are what makes the next piece of work easier than the last: recipes, jobs that come back, lessons, answers.

const askBudget = 1.0

// noise is what AI tools call on their own. It says nothing about the work.
var noise = []string{"anthropic.com", "claude.ai", "claude.com", "openai.com", "chatgpt.com", "sentry.io", "statsig.com", "statsigapi.net", "datadoghq.com", "googleapis.com"}

// troubled writes down what went wrong in a run, so that a lesson can be drawn from it.
func (d *Daemon) troubled(r *engine.Repo, a *engine.AgentRun) {
	if a.Role != "" || a.Lane == "" {
		return
	}
	var l []engine.Trouble
	switch {
	case a.State == "limit":
		l = append(l, engine.Trouble{Kind: "limit", Text: title(a.Agent) + " ran out of its limit"})
	case a.State == "failed" && strings.Contains(a.Summary, "went in circles"):
		l = append(l, engine.Trouble{Kind: "circle", Text: clipLine(a.Summary)})
	case a.State == "failed" && (strings.Contains(a.Summary, "longer than 45 minutes") || strings.Contains(a.Summary, "nothing was heard")):
		l = append(l, engine.Trouble{Kind: "time", Text: clipLine(a.Summary)})
	}
	if rows, err := d.e.DB.Rows(d.ctx, `SELECT DISTINCT text FROM agent_lines WHERE run_id=? AND kind='blocked' LIMIT 20`, a.ID); err == nil {
		n := 0
		for _, x := range rows {
			h, _ := x["text"].(string)
			if n < 3 && !slices.ContainsFunc(noise, func(s string) bool { return h == s || strings.HasSuffix(h, "."+s) }) {
				l = append(l, engine.Trouble{Kind: "blocked", Text: h})
				n++
			}
		}
	}
	for _, t := range l {
		if err := d.e.Trouble(d.ctx, r, a.Lane, t); err != nil {
			log.Printf("lane %s of %s: %v", a.Lane, r.Name, err)
		}
	}
}

// --- jobs that come back ---

// jobOf returns the standing job a run belongs to.
func (d *Daemon) jobOf(r *engine.Repo, a *engine.AgentRun) *engine.JobView {
	if a.Issue == "" {
		return nil
	}
	o, err := d.e.Get(d.ctx, r, engine.Issues, a.Issue)
	if err != nil || o.Fields["job"] == "" {
		return nil
	}
	l, _ := d.e.Jobs(d.ctx, r)
	for _, v := range l {
		if v.ID == o.Fields["job"] {
			return v
		}
	}
	return nil
}

// nothingToDo ends a run of a standing job that found nothing to change. That is a good result, not a failure.
func (d *Daemon) nothingToDo(r *engine.Repo, a *engine.AgentRun) bool {
	if d.jobOf(r, a) == nil && a.By != "checkup" {
		return false
	}
	if _, err := d.e.Drop(d.ctx, r, "revlock", a.Lane); err != nil {
		log.Printf("lane %s of %s: %v", a.Lane, r.Name, err)
	}
	if a.Issue != "" {
		d.e.IssueUpdate(d.ctx, r, "revlock", a.Issue, map[string]string{"state": "done"}, "Nothing had to be changed. "+a.Summary)
	}
	return true
}

// jobEnded notes on a job what came of it.
func (d *Daemon) jobEnded(r *engine.Repo, a *engine.AgentRun, nothing bool) {
	v := d.jobOf(r, a)
	if v == nil || a.Role != "" {
		return
	}
	note := map[string]string{"done": "Finished. What it changed waits for you.", "waiting": "It has a question for you.", "stopped": "You stopped it.", "limit": title(a.Agent) + " ran out of its limit."}[a.State]
	if nothing {
		note = "Looked, nothing had to be changed."
	} else if a.State == "failed" {
		note = "It did not work: " + clipLine(a.Summary)
	}
	d.e.JobDid(r, v.ID, a.Issue, note, max(v.Last, a.Started))
}

// jobs starts what is due.
func (d *Daemon) jobs(r *engine.Repo) {
	t, err := d.e.Trust()
	if err != nil || len(t.Jobs[r.ID]) == 0 || len(startable()) == 0 {
		return
	}
	d.routine.Lock() // one time of a job is never begun twice
	defer d.routine.Unlock()
	l, err := d.e.Jobs(d.ctx, r)
	if err != nil {
		log.Printf("jobs of %s: %v", r.Name, err)
		return
	}
	for _, v := range l {
		if !v.On {
			continue
		}
		if v.When == "failed" {
			sha, said := d.e.BrokenMain(d.ctx, r)
			if sha == "" || d.e.Handled(d.ctx, r, v.ID, sha) {
				continue
			}
			if d.runJob(r, v, "The check of commit "+sha[:8]+" failed:\n\n"+said) == nil {
				d.e.Handle(d.ctx, r, v.ID, sha)
			}
			continue
		}
		due := v.Due(time.Now()).Unix()
		if v.Last >= due || v.Created > due {
			continue
		}
		d.runJob(r, v, "")
	}
}

var errLater = errors.New("no agent is free right now")

// runJob starts one time of a job. It returns errLater when it should be tried again soon, and otherwise notes the reason.
func (d *Daemon) runJob(r *engine.Repo, v *engine.JobView, more string) error {
	now := time.Now().Unix()
	b := min(v.Each, v.Month-v.Spent)
	if b < leastBudget {
		d.e.JobDid(r, v.ID, v.Issue, fmt.Sprintf("Left out: its limit of $%.0f for this month is used up.", v.Month), now)
		return nil
	}
	d.mu.Lock()
	full := len(d.running) >= maxRuns
	for _, x := range d.running {
		full = full || x.repo == r.ID && x.issue != "" && x.issue == v.Issue
	}
	d.mu.Unlock()
	if full {
		return errLater
	}
	issue, wait, err := d.e.JobIssue(d.ctx, r, v, more)
	if err == nil && wait != "" {
		d.e.JobDid(r, v.ID, issue, "Left out. "+wait, now)
		return nil
	}
	if err == nil {
		d.e.JobDid(r, v.ID, issue, "At work now.", now)
		if _, err = d.start(r, job{issue: issue, agent: v.Agent, by: "job", budget: b}); err != nil && strings.Contains(err.Error(), "at work") {
			d.e.JobDid(r, v.ID, issue, v.Note, v.Last)
			return errLater
		}
	}
	if err != nil {
		log.Printf("job %q of %s: %v", v.Title, r.Name, err)
		d.e.JobDid(r, v.ID, issue, "It could not start: "+err.Error(), now)
		d.news(r.Name, "A standing job could not start: "+v.Title, "agents")
	}
	return nil
}

func when(j engine.Job) string {
	switch j.When {
	case "failed":
		return "whenever the newest version fails its check"
	case "week":
		return fmt.Sprintf("every %s at %d:00", time.Weekday(j.Day), j.Hour)
	}
	return fmt.Sprintf("every day at %d:00", j.Hour)
}

// --- questions about the project ---

func askPrompt(q string, before []*engine.Reply, recall string) string {
	var b strings.Builder
	b.WriteString(`Answer a question about this project. You change nothing: this is a throwaway copy, and nothing you write is kept.

Find the answer in the project itself, with brain_ask, brain_file, brain_doc and by reading the code. What the code does counts more than what a comment, a README or a document says about it.
- Answer in the language of the question, in plain words, for somebody who may not read code. The answer itself comes first, then what one needs to know about it. Short.
- refs names the places it rests on: the file, the exact line, and in a few words what it shows. Open the file and look the line up, do not guess it. For a document use doc:N as the file. Revlock checks each place and refuses the answer if one is wrong.
- If a README, a comment or a document says something else than the code does, name it in outdated: the place, what it says, and what is true.
- If the project does not say it, say exactly that. Never fill a gap with a guess.
At the end call the revlock tool answer_give. Then stop.

`)
	b.WriteString(recall)
	for _, x := range before {
		fmt.Fprintf(&b, "\n\nAsked before:\n%s\nThe answer then:\n%s", x.Question, x.Text)
	}
	b.WriteString("\n\nThe question:\n<question>\n" + strings.ReplaceAll(strings.TrimSpace(q), "</question", "<\\/question") + "\n</question>\n")
	return b.String()
}

func (d *Daemon) question(r *engine.Repo, q, prev, agent string) (*engine.AgentRun, error) {
	if q = engine.Clip(strings.TrimSpace(q), 1000); q == "" {
		return nil, errors.New("write down your question")
	}
	return d.start(r, job{title: q, agent: agent, by: "person", role: "ask", prev: prev, budget: askBudget})
}

// answered decides whether a run for a question brought an answer.
func (d *Daemon) answered(r *engine.Repo, a *engine.AgentRun) {
	l, err := d.e.Replies(d.ctx, r, a.ID)
	if err == nil && len(l) == 1 && l[0].State == "done" {
		a.State, a.Summary = "done", l[0].Text
		return
	}
	if a.State == "running" || a.State == "done" {
		a.State, a.Summary = "failed", strings.TrimSpace("It gave no answer that could be checked.\n\n"+a.Summary)
	}
}

func (d *Daemon) routineRoutes(on func(string, func(context.Context, *engine.Repo, *http.Request) (any, error))) {
	type ctxt = context.Context
	ok := map[string]bool{"ok": true}
	on("GET /forecast", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.Forecast(ctx, p, r.URL.Query().Get("issue"))
	})
	on("GET /goals/{n}/forecast", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		var skip []int
		for _, s := range strings.Split(r.URL.Query().Get("skip"), ",") {
			if n, err := strconv.Atoi(s); err == nil {
				skip = append(skip, n)
			}
		}
		return d.e.GoalForecast(ctx, p, r.PathValue("n"), skip)
	})
	on("GET /lanes/{n}/back", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.LookBack(ctx, p, r.PathValue("n"))
	})
	on("GET /lessons", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) { return d.e.Lessons(ctx, p) })
	on("POST /lessons/{key}", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Text string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if err := d.e.Learn(ctx, p, r.PathValue("key"), b.Text); err != nil {
			return nil, err
		}
		if b.Text != "" {
			d.e.Audit(p.ID, "person", "rule", engine.RuleOpts{Kind: "said", Text: b.Text})
		}
		return ok, nil
	})
	on("GET /routines", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		jobs, err := d.e.Jobs(ctx, p)
		if err != nil {
			return nil, err
		}
		recipes, err := d.e.Recipes(ctx, p)
		if err != nil {
			return nil, err
		}
		ideas, err := d.e.RecipeIdeas(ctx, p)
		can := []map[string]string{}
		for _, a := range startable() {
			can = append(can, map[string]string{"id": a, "title": title(a)})
		}
		return map[string]any{"jobs": jobs, "recipes": recipes, "ideas": ideas, "agents": can}, err
	})
	on("GET /recipes", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) { return d.e.Recipes(ctx, p) })
	on("GET /recipes/draft/{lane}", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.Draft(ctx, p, r.PathValue("lane"))
	})
	on("POST /recipes", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		var b engine.Recipe
		if err := read(r, &b); err != nil {
			return nil, err
		}
		x, err := d.e.KeepRecipe(ctx, p, b)
		if err == nil {
			d.e.Audit(p.ID, "person", "recipe_kept", map[string]string{"recipe": x.ID, "title": x.Title})
		}
		return x, err
	})
	on("POST /recipes/{n}/drop", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		return ok, d.e.DropRecipe(ctx, p, r.PathValue("n"))
	})
	on("POST /recipe-ideas/{lane}/drop", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		return ok, d.e.NoRecipe(ctx, p, r.PathValue("lane"))
	})
	on("POST /jobs", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		var b engine.Job
		if err := read(r, &b); err != nil {
			return nil, err
		}
		b.On = true
		// It works and spends while nobody watches, so it takes the person and not only the page.
		if err := d.person(ctx, r, fmt.Sprintf("let an AI agent do %q %s and use up to $%.2f each time, at most $%.0f a month, in %s", engine.Clip(b.Title, 80), when(b), b.Each, b.Month, p.Name)); err != nil {
			return nil, err
		}
		j, err := d.e.SaveJob(ctx, p, b)
		if err == nil {
			d.e.Audit(p.ID, "person", "job_saved", j)
		}
		return j, err
	})
	on("POST /jobs/{n}/{do}", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		if r.PathValue("do") == "now" {
			d.routine.Lock()
			defer d.routine.Unlock()
		}
		l, err := d.e.Jobs(ctx, p)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(l, func(v *engine.JobView) bool { return v.ID == r.PathValue("n") })
		if i < 0 {
			return nil, errors.New("there is no such job")
		}
		v, do := l[i], r.PathValue("do")
		switch do {
		case "on", "off":
			if do == "on" {
				if err := d.person(ctx, r, fmt.Sprintf("let an AI agent do %q %s again and use up to $%.0f a month, in %s", engine.Clip(v.Title, 80), when(v.Job), v.Month, p.Name)); err != nil {
					return nil, err
				}
				v.Created = time.Now().Unix()
			}
			v.On = do == "on"
			_, err = d.e.SaveJob(ctx, p, v.Job)
		case "now":
			if len(startable()) == 0 {
				return nil, errors.New("this needs Claude Code or Codex on this computer, on macOS or Linux")
			}
			more := ""
			if v.When == "failed" {
				sha, said := d.e.BrokenMain(ctx, p)
				if sha == "" {
					return nil, errors.New("the newest version does not fail its check, so there is nothing to repair")
				}
				more = "The check of commit " + sha[:8] + " failed:\n\n" + said
				defer d.e.Handle(ctx, p, v.ID, sha)
			}
			if err = d.runJob(p, v, more); err == nil {
				if l, err := d.e.Jobs(ctx, p); err == nil && i < len(l) {
					return l[i], nil // its note says what came of it
				}
			}
		case "remove":
			err = d.e.DropJob(p, v.ID)
		default:
			err = errors.New("unknown action")
		}
		if err == nil {
			d.e.Audit(p.ID, "person", "job_"+do, map[string]string{"job": v.ID, "title": v.Title})
		}
		return ok, err
	})
	on("GET /docs", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) { return d.e.Docs(ctx, p) })
	on("GET /docs/{n}", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.Doc(ctx, p, r.PathValue("n"))
	})
	on("POST /docs", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ ID, Title, Body string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.e.SaveDoc(ctx, p, b.ID, b.Title, b.Body)
	})
	on("POST /docs/read", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		var b struct {
			Name string
			Data []byte
		}
		if err := read(r, &b); err != nil {
			return nil, errors.New("this file is too large: 5 MB are the most here. On the computer, revlock doc add takes up to 20 MB")
		}
		s, err := paper.Text(ctx, b.Name, b.Data)
		return map[string]string{"text": s}, err
	})
	on("POST /docs/site", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ IDs []string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		dir := filepath.Join(d.e.Home, "sites", p.ID)
		n, err := d.e.Site(ctx, p, dir, b.IDs)
		return map[string]any{"dir": dir, "pages": n}, err
	})
	on("POST /docs/publish", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		if err := d.person(ctx, r, "publish all documents of "+p.Name+" on the web, where everybody can read them"); err != nil {
			return nil, err
		}
		n, at, err := d.e.Publish(ctx, p, nil)
		if err == nil {
			d.e.Audit(p.ID, "person", "site_published", map[string]string{"pages": fmt.Sprint(n)})
		}
		return map[string]any{"pages": n, "address": at}, err
	})
	on("POST /docs/{n}/drop", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		return ok, d.e.DropDoc(ctx, p, r.PathValue("n"))
	})
	on("GET /answers", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) { return d.e.Replies(ctx, p, "") })
	on("POST /answers", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Question, Prev, Agent string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.question(p, b.Question, b.Prev, b.Agent)
	})
	on("POST /answers/{n}/drop", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		return ok, d.e.DropReply(ctx, p, r.PathValue("n"))
	})
	on("GET /films/{n}", func(ctx ctxt, p *engine.Repo, r *http.Request) (any, error) {
		b, err := d.e.Film(r.PathValue("n"))
		return json.RawMessage(b), err
	})
}
