package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"revlock/internal/store"
)

// A standing job is work that comes back: every night, once a week, or whenever the newest version fails its check. It
// spends money without anybody watching, so the whole of it is a decision of the person and sealed with the others.

type Job struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Text    string   `json:"text"`
	Points  []string `json:"points"`
	Recipe  string   `json:"recipe,omitempty"`
	When    string   `json:"when"` // night, week or failed
	Hour    int      `json:"hour"`
	Day     int      `json:"day"` // 0 is Sunday
	Agent   string   `json:"agent,omitempty"`
	Each    float64  `json:"each"`  // dollars for one time
	Month   float64  `json:"month"` // and for a calendar month
	On      bool     `json:"on"`
	Created int64    `json:"created"`
}

type JobView struct {
	Job
	Last  int64   `json:"last"`
	Issue string  `json:"issue,omitempty"` // of the last time
	Note  string  `json:"note,omitempty"`  // what came of it, or why it was left out
	Spent float64 `json:"spent"`           // this month
	Next  int64   `json:"next,omitempty"`
}

func (j *Job) clean() error {
	j.Title, j.Text = clip(strings.ReplaceAll(j.Title, "\n", " "), 160), clip(j.Text, 6000)
	j.Points = nn(lines(cleanPoints(strings.Join(j.Points, "\n"))))
	switch {
	case j.Title == "":
		return errors.New("say what is to be done")
	case j.When != "night" && j.When != "week" && j.When != "failed":
		return errors.New("say when: every night, every week, or when the check fails")
	case j.Hour < 0 || j.Hour > 23 || j.Day < 0 || j.Day > 6:
		return errors.New("this is not an hour or a day")
	case j.Each < .5 || j.Each > 100:
		return errors.New("the limit for one time must be between $0.50 and $100")
	case j.Month < j.Each || j.Month > 1000:
		return errors.New("the limit for a month must be at least the one for one time, and at most $1000")
	}
	return nil
}

// Due is the last moment before now at which the job should have run. A computer that was off then does it later, once.
func (j *Job) Due(now time.Time) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), j.Hour, 0, 0, 0, now.Location())
	if j.When == "week" {
		t = t.AddDate(0, 0, -((int(t.Weekday()) - j.Day + 7) % 7))
		if t.After(now) {
			t = t.AddDate(0, 0, -7)
		}
	} else if t.After(now) {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

func (j *Job) next(now time.Time) int64 {
	switch {
	case !j.On || j.When == "failed":
		return 0
	case j.When == "week":
		return j.Due(now).AddDate(0, 0, 7).Unix()
	}
	return j.Due(now).AddDate(0, 0, 1).Unix()
}

const maxJobs = 20

// SaveJob adds a job or changes one. The caller has asked the person.
func (e *Engine) SaveJob(ctx context.Context, r *Repo, j Job) (*Job, error) {
	if err := j.clean(); err != nil {
		return nil, err
	}
	if j.Recipe != "" {
		if _, err := e.Recipe(ctx, r, j.Recipe); err != nil {
			return nil, err
		}
	}
	err := e.EditTrust(func(t *Trust) error {
		if t.Jobs == nil {
			t.Jobs = map[string][]Job{}
		}
		l := t.Jobs[r.ID]
		i := slices.IndexFunc(l, func(x Job) bool { return x.ID == j.ID })
		if j.ID != "" && i < 0 {
			return errors.New("there is no such job")
		}
		if i >= 0 {
			j.Created = l[i].Created
			l[i] = j
		} else {
			if len(l) >= maxJobs {
				return fmt.Errorf("%d jobs are the most for one project", maxJobs)
			}
			j.ID, j.Created = store.NewID(), time.Now().Unix()
			l = append(l, j)
		}
		t.Jobs[r.ID] = l
		return nil
	})
	if err != nil {
		return nil, err
	}
	e.publish("job.changed", map[string]string{"repo_id": r.ID, "id": j.ID})
	return &j, nil
}

func (e *Engine) DropJob(r *Repo, id string) error {
	err := e.EditTrust(func(t *Trust) error {
		t.Jobs[r.ID] = slices.DeleteFunc(t.Jobs[r.ID], func(x Job) bool { return x.ID == id })
		if len(t.Jobs[r.ID]) == 0 {
			delete(t.Jobs, r.ID)
		}
		return nil
	})
	if err == nil {
		e.DB.Exec(`DELETE FROM job_state WHERE repo_id=? AND id=?`, r.ID, id)
		e.publish("job.changed", map[string]string{"repo_id": r.ID, "id": id})
	}
	return err
}

func (e *Engine) Jobs(ctx context.Context, r *Repo) ([]*JobView, error) {
	t, err := e.Trust()
	if err != nil {
		return nil, err
	}
	out := []*JobView{}
	now := time.Now()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Unix()
	var iss []*Object
	for _, j := range t.Jobs[r.ID] {
		if iss == nil {
			if iss, err = e.List(ctx, r, Issues, "", map[string]string{"source": "job"}); err != nil {
				return nil, err
			}
		}
		v := &JobView{Job: j, Next: j.next(now)}
		e.DB.QueryRowContext(ctx, `SELECT last_at,issue,note FROM job_state WHERE repo_id=? AND id=?`, r.ID, j.ID).Scan(&v.Last, &v.Issue, &v.Note)
		g := &Goal{}
		for _, o := range iss {
			if o.Fields["job"] != j.ID {
				continue
			}
			runs, err := e.AgentRuns(ctx, r.ID, "issue=? AND started_at>=?", o.ID, month)
			if err != nil {
				return nil, err
			}
			for _, a := range runs {
				if a.State == "running" {
					g.Spent += a.Budget
				} else {
					g.count(a, nil)
				}
			}
		}
		v.Spent = g.Spent
		out = append(out, v)
	}
	return out, nil
}

func (e *Engine) JobDid(r *Repo, id, issue, note string, at int64) {
	e.DB.Exec(`INSERT OR REPLACE INTO job_state(repo_id,id,last_at,issue,note) VALUES(?,?,?,?,?)`, r.ID, id, at, issue, clip(note, 500))
	e.publish("job.changed", map[string]string{"repo_id": r.ID, "id": id})
}

// JobIssue makes the issue for one time, or returns the one from last time when that is not finished. wait says why
// nothing should be started now.
func (e *Engine) JobIssue(ctx context.Context, r *Repo, v *JobView, more string) (id, wait string, err error) {
	if v.Issue != "" {
		if o, err := e.Get(ctx, r, Issues, v.Issue); err == nil && o.Fields["state"] != "done" {
			lanes, err := e.List(ctx, r, Lanes, "", map[string]string{"issue": o.ID})
			if err != nil {
				return "", "", err
			}
			for _, l := range lanes {
				switch s := l.Fields["state"]; {
				case s == laneReady, s == laneChecking, s == laneQueued:
					return o.ID, "What it made last time still waits to be added: " + o.ID + ".", nil
				case s == laneWorking && readBaton(l.Fields["baton"]) != nil && readBaton(l.Fields["baton"]).Why == "question":
					return o.ID, "It waits for your answer to a question: " + o.ID + ".", nil
				}
			}
			return o.ID, "", nil
		}
	}
	body := v.Text
	if more != "" {
		body = strings.TrimSpace(body + "\n\n" + more)
	}
	body = strings.TrimSpace(body + "\n\nThis comes back regularly. If there is nothing to do this time, change nothing and say in one sentence what you looked at.")
	o, err := e.IssueCreate(ctx, r, "revlock", v.Title+", "+time.Now().Format("2 January"), body, "", "job")
	if err != nil {
		return "", "", err
	}
	set := map[string]string{"job": v.ID}
	if v.Recipe != "" {
		set["recipe"] = v.Recipe
	}
	if len(v.Points) > 0 {
		set["points"], set["points_by"] = strings.Join(v.Points, "\n"), "person"
	}
	_, err = e.IssueUpdate(ctx, r, "revlock", o.ID, set, "")
	return o.ID, "", err
}

// BrokenMain returns the newest commit of the main code if its check failed, and what the check said.
func (e *Engine) BrokenMain(ctx context.Context, r *Repo) (sha, said string) {
	_, tip, err := r.target(ctx)
	if err != nil || e.checkState(ctx, r, tip) != "FAIL" {
		return "", ""
	}
	e.DB.QueryRowContext(ctx, `SELECT s.name || char(10) || s.error_extract FROM ci_steps s JOIN ci_runs c ON c.id=s.run_id WHERE c.repo_id=? AND c.commit_sha=? AND c.dirty=0 AND s.status='failed' ORDER BY c.started_at DESC, s.idx LIMIT 1`, r.ID, tip).Scan(&said)
	return tip, clip(said, 3000)
}

// Handled says whether a job already took up a commit that failed, and Handle notes that it did.
func (e *Engine) Handled(ctx context.Context, r *Repo, job, sha string) bool {
	m, err := e.settled(ctx, r, "job "+job)
	return err != nil || m[sha] != 0
}

func (e *Engine) Handle(ctx context.Context, r *Repo, job, sha string) {
	e.settle(ctx, r, "job "+job, sha)
}

// ErrNothing is returned when an agent ended and left no change.
var ErrNothing = errors.New("it changed nothing")
