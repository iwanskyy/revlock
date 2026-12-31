package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"revlock/internal/gitx"
	"revlock/internal/store"
)

// A run is one piece of work that Revlock gave to an agent: what it was asked, everything it did, what it cost, and the
// commits that came out. Later that answers why a commit exists.
type AgentRun struct {
	ID       string   `json:"id"`
	Repo     string   `json:"repo_id"`
	Issue    string   `json:"issue"`
	Title    string   `json:"title"`
	Lane     string   `json:"lane"`
	Branch   string   `json:"branch"`
	Agent    string   `json:"agent"`
	Race     bool     `json:"-"`    // one of two that answer the same issue
	By       string   `json:"by"`   // person, crash, relay or check
	Role     string   `json:"role"` // "" makes something, "check" looks at what another one made, "plan" splits a goal
	Goal     string   `json:"goal"` // for a plan
	Budget   float64  `json:"budget_usd"`
	Prev     string   `json:"prev"`  // the run it goes on from
	Head     string   `json:"head"`  // what a check looks at
	Merge    string   `json:"merge"` // and that together with the newest main branch
	State    string   `json:"state"` // running, done, failed, stopped, limit or waiting
	Summary  string   `json:"summary"`
	Commits  []string `json:"commits"`
	Cost     float64  `json:"cost_usd"`
	In       int64    `json:"tokens_in"`
	Out      int64    `json:"tokens_out"`
	Started  int64    `json:"started_at"`
	Finished int64    `json:"finished_at"`
	Model    string   `json:"model"` // as the tool calls it
}

const runCols = `id,repo_id,issue,title,lane,branch,agent,by_whom,state,summary,commits,cost_usd,tokens_in,tokens_out,started_at,finished_at,role,prev,head,merge_sha,goal,budget,model`

func (e *Engine) NewRun(a *AgentRun) error {
	a.ID, a.State, a.Started = store.NewID(), "running", time.Now().Unix()
	return e.SaveRun(a)
}

func (e *Engine) SaveRun(a *AgentRun) error {
	c, _ := json.Marshal(a.Commits)
	_, err := e.DB.Exec(`INSERT OR REPLACE INTO agent_runs(`+runCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Repo, a.Issue, a.Title, a.Lane, a.Branch, a.Agent, a.By, a.State, a.Summary, string(c), a.Cost, a.In, a.Out, a.Started, a.Finished, a.Role, a.Prev, a.Head, a.Merge, a.Goal, a.Budget, a.Model)
	e.publish("agent.run", map[string]any{"repo_id": a.Repo, "id": a.ID, "state": a.State, "lane": a.Lane})
	return err
}

func (e *Engine) AgentRuns(ctx context.Context, repo, where string, args ...any) ([]*AgentRun, error) {
	q := `SELECT ` + runCols + ` FROM agent_runs WHERE repo_id=?`
	if where != "" {
		q += " AND " + where
	}
	rows, err := e.DB.QueryContext(ctx, q+` ORDER BY started_at DESC, id DESC LIMIT 200`, append([]any{repo}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AgentRun{}
	for rows.Next() {
		a, c := &AgentRun{}, ""
		if err := rows.Scan(&a.ID, &a.Repo, &a.Issue, &a.Title, &a.Lane, &a.Branch, &a.Agent, &a.By, &a.State, &a.Summary, &c, &a.Cost, &a.In, &a.Out, &a.Started, &a.Finished, &a.Role, &a.Prev, &a.Head, &a.Merge, &a.Goal, &a.Budget, &a.Model); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(c), &a.Commits)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (e *Engine) AgentRunByID(ctx context.Context, repo, id string) (*AgentRun, error) {
	l, err := e.AgentRuns(ctx, repo, "id=?", id)
	if err == nil && len(l) == 0 {
		err = errors.New("no such run")
	}
	if err != nil {
		return nil, err
	}
	return l[0], nil
}

func (e *Engine) RunLine(a *AgentRun, kind, text string) {
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	if len(text) > 4000 {
		text = strings.ToValidUTF8(text[:4000], "") + "…"
	}
	e.DB.Exec(`INSERT INTO agent_lines(run_id,at,kind,text) VALUES(?,?,?,?)`, a.ID, time.Now().Unix(), kind, text)
	e.publish("agent.line", map[string]any{"repo_id": a.Repo, "id": a.ID, "kind": kind, "text": text})
}

func (e *Engine) RunLines(ctx context.Context, id string) ([]map[string]any, error) {
	return e.DB.Rows(ctx, `SELECT at,kind,text FROM agent_lines WHERE run_id=? ORDER BY id LIMIT 5000`, id)
}

// StartLane makes the folder an agent of ours works in. Work that nobody asked for by hand never lands by itself.
func (e *Engine) StartLane(ctx context.Context, r *Repo, a *AgentRun) (*Lane, []string, error) {
	if a.Lane != "" {
		l, text, err := e.WorkTake(ctx, r, a.Lane, WorkOpts{Agent: a.Agent, Session: a.ID, Force: true})
		return l, []string{text}, err
	}
	l, hints, err := e.WorkStart(ctx, r, WorkOpts{Agent: a.Agent, Session: a.ID, Title: a.Title, Issue: a.Issue, Race: a.Race})
	via := a.By
	if a.Race {
		via = "race" // neither of the two goes in by itself
	}
	if err == nil && via != "person" {
		_, err = e.setLane(ctx, r, l, map[string]string{"via": via})
	}
	return l, hints, err
}

// Wrap saves what an agent left behind in its folder and hands it in for the check.
func (e *Engine) Wrap(ctx context.Context, r *Repo, a *AgentRun) error {
	l, err := e.Lane(ctx, r, a.Lane)
	if err != nil {
		return err
	}
	g := gitx.Git{Dir: l.Path}
	if l.Dirty > 0 {
		if _, err := g.Run(ctx, nil, g.Identity(ctx), "add", "-A"); err != nil {
			return err
		}
		if _, err := g.Run(ctx, nil, g.Identity(ctx), "commit", "--quiet", "-m", a.Title); err != nil {
			return err
		}
		if l, err = e.Lane(ctx, r, a.Lane); err != nil {
			return err
		}
	}
	if s, err := g.Out(ctx, "rev-list", "--max-count=200", l.Base+"..HEAD"); err == nil {
		a.Commits = strings.Fields(s)
	}
	if len(a.Commits) == 0 {
		return ErrNothing
	}
	if l.State == laneLanded || l.State == laneDropped || l.State == laneReady && l.fields["head"] == l.Head || l.State == laneChecking || l.State == laneQueued {
		return nil // it handed the work in itself
	}
	_, err = e.WorkFinish(ctx, r, l, fmt.Sprintf("%s\n\nMade by %s in run %s.", a.Summary, a.Agent, a.ID), "agent")
	return err
}

// WhyCommit finds the run a commit came from.
func (e *Engine) WhyCommit(ctx context.Context, r *Repo, sha string) (*AgentRun, error) {
	if !shaRe.MatchString(sha) {
		return nil, errors.New("not a commit")
	}
	l, err := e.AgentRuns(ctx, r.ID, "commits LIKE ?", `%"`+sha+`"%`)
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return l[0], nil
}
