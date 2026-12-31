package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"revlock/internal/gitx"
)

// A baton is what one agent or person leaves for whoever goes on with the work: what is done, what is left and what did
// not work. It travels with the lane, so the next one can be another tool or sit at another computer.
type Baton struct {
	From  string   `json:"from"`
	Why   string   `json:"why"` // limit, question, stopped, failed or handover
	Done  string   `json:"done,omitempty"`
	Left  string   `json:"left,omitempty"`
	Tried []string `json:"tried,omitempty"`
	Steps []string `json:"steps,omitempty"` // the last things it did, kept by Revlock and not by the agent
	At    int64    `json:"at"`
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

func readBaton(s string) *Baton {
	var b Baton
	if s == "" || json.Unmarshal([]byte(s), &b) != nil {
		return nil
	}
	return &b
}

// HandOver ends a session's hold on its lane. Unfinished edits are committed, so they reach other computers too.
func (e *Engine) HandOver(ctx context.Context, r *Repo, l *Lane, b Baton) error {
	if !l.Local {
		return fmt.Errorf("lane %s is on another machine", l.ID)
	}
	if !l.Active() {
		return fmt.Errorf("lane %s is already %s", l.ID, l.State)
	}
	if l.Dirty > 0 {
		g := gitx.Git{Dir: l.Path}
		if _, err := g.Run(ctx, nil, g.Identity(ctx), "add", "-A"); err != nil {
			return err
		}
		if _, err := g.Run(ctx, nil, g.Identity(ctx), "commit", "--quiet", "-m", "Unfinished: "+l.Title); err != nil {
			return err
		}
	}
	b.Done, b.Left, b.At = clip(b.Done, 6000), clip(b.Left, 6000), time.Now().Unix()
	if b.Why == "" {
		b.Why = "handover"
	}
	if len(b.Tried) > 12 {
		b.Tried = b.Tried[:12]
	}
	for i, t := range b.Tried {
		b.Tried[i] = clip(t, 600)
		// Everybody profits from knowing what failed, not only the next one here.
		if _, err := e.Remember(ctx, r, b.From, "tried", strings.SplitN(b.Tried[i], "\n", 2)[0], b.Tried[i], append([]string{}, l.Files...)); err != nil {
			return err
		}
	}
	if _, err := e.setLane(ctx, r, l, map[string]string{"baton": jsonOf(b)}); err != nil {
		return err
	}
	_, err := e.DB.ExecContext(ctx, `UPDATE lanes SET session='' WHERE repo_id=? AND uid=?`, r.ID, l.fields["uid"])
	return err
}

// WorkTake lets an agent or a person go on with a lane that was handed over or left alone.
func (e *Engine) WorkTake(ctx context.Context, r *Repo, id string, o WorkOpts) (*Lane, string, error) {
	unlock, err := e.lock(ctx, r, "lanes")
	if err != nil {
		return nil, "", err
	}
	defer unlock()
	l, err := e.Lane(ctx, r, id)
	if err != nil {
		return nil, "", err
	}
	return e.take(ctx, r, l, o)
}

func (e *Engine) take(ctx context.Context, r *Repo, l *Lane, o WorkOpts) (*Lane, string, error) {
	if !l.Active() {
		return nil, "", fmt.Errorf("lane %s is already %s", l.ID, l.State)
	}
	busy := l.State == laneChecking || l.State == laneQueued
	if busy || !o.Force && l.Baton == nil && time.Now().Unix()-l.Seen <= int64(laneIdle.Seconds()) && (o.Session == "" || l.fields["session"] != o.Session) {
		return nil, "", fmt.Errorf("%s is still at work in lane %s (%s): leave a message with work_say", l.Who(), l.ID, l.Title)
	}
	text := e.BatonText(ctx, r, l)
	if !l.Local {
		if err := e.fetchLane(ctx, r, l); err != nil {
			return nil, "", err
		}
	}
	set := map[string]string{"state": laneWorking, "baton": "", "message": "", "owner": owner()}
	if o.Agent != l.Agent {
		set["agent"], set["hands"] = o.Agent, strings.Trim(l.fields["hands"]+"\n"+l.Who(), "\n")
	}
	if _, err := e.setLane(ctx, r, l, set); err != nil {
		return nil, "", err
	}
	if _, err := e.DB.ExecContext(ctx, `UPDATE lanes SET seen_at=?, session=? WHERE repo_id=? AND uid=?`, time.Now().Unix(), o.Session, r.ID, l.fields["uid"]); err != nil {
		return nil, "", err
	}
	l, err := e.Lane(ctx, r, l.ID)
	return l, text, err
}

// fetchLane makes a folder here for a lane that was begun on another computer.
func (e *Engine) fetchLane(ctx context.Context, r *Repo, l *Lane) error {
	tip, err := r.G.Commit(ctx, "refs/remotes/revlock/"+l.Branch)
	if err != nil {
		return fmt.Errorf("the work of lane %s has not arrived on this computer. Whoever has it must send branch %s first", l.ID, l.Branch)
	}
	if err := os.MkdirAll(e.lanesDir(r), 0o700); err != nil {
		return err
	}
	dir := filepath.Join(e.lanesDir(r), slug(l.Branch, 60))
	if _, err := os.Lstat(dir); err == nil {
		dir += "-" + fmt.Sprint(time.Now().Unix())
	}
	args := []string{"worktree", "add", "--quiet", "-b", l.Branch, dir, tip}
	if h, err := r.G.Commit(ctx, "refs/heads/"+l.Branch); err == nil {
		if h != tip && !r.G.IsAncestor(ctx, tip, h) {
			return fmt.Errorf("branch %s here differs from the one that was sent: merge them first", l.Branch)
		}
		args = []string{"worktree", "add", "--quiet", dir, l.Branch}
	}
	if _, err := r.G.Out(ctx, args...); err != nil {
		return err
	}
	_, err = e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO lanes(repo_id,uid,path,session,seen_at) VALUES(?,?,?,'',?)`, r.ID, l.fields["uid"], dir, time.Now().Unix())
	return err
}

// BatonText tells the next one where the work stands. What Revlock saw itself comes first, what others wrote after it.
func (e *Engine) BatonText(ctx context.Context, r *Repo, l *Lane) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Lane %s, %q, was begun by %s.\n", l.ID, l.Title, l.Who())
	if _, tip, err := r.target(ctx); err == nil && l.Head != "" {
		if s, _ := r.G.Out(ctx, "log", "--reverse", "--format=- %h %s", "-n", "30", tip+".."+l.Head); s != "" {
			b.WriteString("\nCommits so far:\n" + s + "\n")
		}
		if s, _ := r.G.Out(ctx, "diff", "--stat=100", tip+"..."+l.Head); s != "" {
			b.WriteString("\n" + clip(s, 3000) + "\n")
		}
	}
	if (l.State == laneFailed || l.State == laneConflict) && l.Message != "" {
		b.WriteString("\nThe last check:\n" + clip(l.Message, 4000) + "\n")
	}
	if v := l.Review; v != nil && len(v.Findings)+len(v.Points) > 0 {
		fmt.Fprintf(&b, "\nWhat %s found when it looked at commit %s:\n%s", v.By, short(v.Head), v.text())
	}
	if t := l.Baton; t != nil {
		w := map[string]string{"limit": "It ran out of its usage limit.", "question": "It stopped to ask a person.", "stopped": "It was stopped.", "failed": "It ended with an error."}[t.Why]
		fmt.Fprintf(&b, "\nLeft by %s. %s\n", t.From, w)
		for _, x := range [][2]string{{"Done", t.Done}, {"Still to do", t.Left}} {
			if x[1] != "" {
				b.WriteString("\n" + x[0] + ":\n" + x[1] + "\n")
			}
		}
		if len(t.Tried) > 0 {
			b.WriteString("\nTried, did not work:\n- " + strings.Join(t.Tried, "\n- ") + "\n")
		}
		if len(t.Steps) > 0 {
			b.WriteString("\nIts last steps:\n- " + strings.Join(t.Steps, "\n- ") + "\n")
		}
	}
	if l, err := e.List(ctx, r, Asks, "", map[string]string{"lane": l.ID, "state": "answered"}); err == nil {
		for _, q := range l {
			fmt.Fprintf(&b, "\n%s was asked: %s\nThe answer: %s\n", person(q.Fields["answered_by"]), q.Fields["question"], q.Fields["answer"])
		}
	}
	return b.String()
}

// --- questions to a person ---

const Asks = "asks"

type AskOpts struct {
	Question, Why, Pick string
	Options             []string
	Agent, Lane, Issue  string
}

// AskPerson files a question. When a person answered the same one before, that answer comes straight back.
func (e *Engine) AskPerson(ctx context.Context, r *Repo, o AskOpts) (*Object, error) {
	o.Question = clip(strings.ReplaceAll(o.Question, "\n", " "), 300)
	if o.Question == "" {
		return nil, errors.New("question is required")
	}
	var opts []string
	for _, x := range o.Options {
		if x = clip(strings.ReplaceAll(x, "\n", " "), 160); x != "" && !has(opts, x) {
			opts = append(opts, x)
		}
	}
	if len(opts) < 2 || len(opts) > 4 {
		return nil, errors.New("give two to four ready answers in options, so the person only has to press one")
	}
	if o.Pick != "" && !has(opts, o.Pick) {
		return nil, errors.New("recommended must be one of the options")
	}
	all, err := e.List(ctx, r, Asks, "", map[string]string{"question": o.Question})
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		if s := x.Fields["state"]; s == "answered" || s == "open" && x.Fields["lane"] == o.Lane {
			return x, nil
		}
	}
	x, err := e.Create(ctx, r, Asks, o.Agent, "", map[string]string{"question": o.Question, "why": clip(o.Why, 2000), "options": strings.Join(opts, "\n"), "pick": o.Pick,
		"agent": o.Agent, "lane": o.Lane, "issue": o.Issue, "state": "open", "title": o.Question})
	if err == nil {
		e.publish("ask.changed", map[string]string{"repo_id": r.ID, "id": x.ID, "state": "open"})
	}
	return x, err
}

// Answer is given by a person. It is kept as a decision, so no agent has to ask again.
func (e *Engine) Answer(ctx context.Context, r *Repo, author, id, text string) (*Object, error) {
	if text = clip(text, 4000); text == "" {
		return nil, errors.New("the answer is empty")
	}
	o, err := e.Get(ctx, r, Asks, id)
	if err != nil {
		return nil, err
	}
	if o.Fields["state"] != "open" {
		return nil, errors.New("this question was answered already")
	}
	if author == "" {
		author = owner()
	}
	if o, err = e.Append(ctx, r, Asks, id, author, map[string]string{"state": "answered", "answer": text, "answered_by": author}, nil); err != nil {
		return nil, err
	}
	var files []string
	if l, err := e.Lane(ctx, r, o.Fields["lane"]); err == nil {
		files = l.Files
	}
	if _, err := e.Remember(ctx, r, author, "decision", o.Fields["question"], text, files); err != nil {
		return nil, err
	}
	e.publish("ask.changed", map[string]string{"repo_id": r.ID, "id": o.ID, "state": "answered"})
	return o, nil
}

// --- what has to work ---

const maxPoints = 12

// cleanPoints keeps one thing to prove per line.
func cleanPoints(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = clip(strings.TrimLeft(strings.TrimSpace(l), "-*• "), 240); l != "" && !has(out, l) && len(out) < maxPoints {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// SetPoints says what must work before an issue counts as solved. An agent may only fill in what nobody has written:
// otherwise the one that is measured could move the mark.
func (e *Engine) SetPoints(ctx context.Context, r *Repo, author, id, points string, byPerson bool) (*Object, error) {
	o, err := e.Get(ctx, r, Issues, id)
	if err != nil {
		return nil, err
	}
	if !byPerson && o.Fields["points"] != "" {
		return nil, errors.New("this issue already says what must work, and only a person changes that")
	}
	by := "agent"
	if byPerson {
		by = "person"
	}
	return e.IssueUpdate(ctx, r, author, o.ID, map[string]string{"points": cleanPoints(points), "points_by": by}, "")
}
