package engine

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Trouble is something that went wrong during a piece of work, written down at the moment it happened and by Revlock
// itself. From several of them it draws a lesson, which becomes a rule only when the person says so.

type Trouble struct {
	Kind string `json:"kind"` // check, conflict, structure, review, circle, time, limit, blocked
	Text string `json:"text"`
	Step string `json:"step,omitempty"` // the check that failed
	Rule string `json:"rule,omitempty"` // what an agent suggests, so that it does not happen again
	By   string `json:"by,omitempty"`
	At   int64  `json:"at"`
}

func troubles(s string) (out []Trouble) {
	if s != "" {
		unJSON(s, &out)
	}
	return
}

const maxTroubles = 10

func addTrouble(was string, t Trouble) string {
	l := troubles(was)
	t.Text, t.Rule, t.At = clip(t.Text, 500), clip(strings.ReplaceAll(t.Rule, "\n", " "), 300), time.Now().Unix()
	for _, x := range l {
		if x.Kind == t.Kind && x.Text == t.Text {
			return was
		}
	}
	if len(l) >= maxTroubles {
		l = l[1:]
	}
	return jsonOf(append(l, t))
}

// Trouble keeps what went wrong with a lane.
func (e *Engine) Trouble(ctx context.Context, r *Repo, lane string, t Trouble) error {
	l, err := e.Lane(ctx, r, lane)
	if err != nil {
		return err
	}
	_, err = e.setLane(ctx, r, l, map[string]string{"trouble": addTrouble(l.fields["trouble"], t)})
	return err
}

// right says whether finished work needed no correction of any kind.
func right(e *Engine, f map[string]string, keys map[string]ed25519.PublicKey) bool {
	v := e.readReview(f["review"], f["uid"], keys)
	return f["fails"] == "" && f["hands"] == "" && f["sent_back"] == "" && (v == nil || v.Verdict != "problems")
}

type Case struct {
	Lane  string `json:"lane"`
	Title string `json:"title"`
	Text  string `json:"text"`
	At    int64  `json:"at"`
}

type Lesson struct {
	Key   string `json:"key"`
	What  string `json:"what"`           // what went wrong, in plain words
	Rule  string `json:"rule,omitempty"` // proposed. Empty when there is nothing a rule could do
	By    string `json:"by,omitempty"`   // the agent that worded it
	Tip   string `json:"tip,omitempty"`  // what the person can do instead
	Times int    `json:"times"`
	Cases []Case `json:"cases"`
	kind  string
}

const lessonSpan = 45 * 24 * time.Hour

func (e *Engine) lessonOf(r *Repo, t Trouble) *Lesson {
	l := &Lesson{kind: t.Kind, Rule: t.Rule, By: t.By}
	key := t.Kind
	first := strings.SplitN(t.Text, "\n", 2)[0]
	switch t.Kind {
	case "check":
		key += t.Step
		l.What = "Work was handed in although the check “" + t.Step + "” fails"
		if t.Step == "" {
			l.What = "Work was handed in although its check fails"
		}
		l.By = ""
		l.Rule = ""
		if r.Cfg != nil {
			for _, c := range r.Cfg.Check {
				if c.Name == t.Step && len(c.Run) < 160 && !strings.Contains(c.Run, "\n") {
					l.Rule = "Run `" + c.Run + "` in your folder and make it pass before you hand your work in"
				}
			}
		}
	case "conflict":
		l.What = "Two pieces of work changed the same place"
		l.Rule = "Merge the newest main branch into your lane before you hand your work in"
	case "structure":
		l.What = "Work did not fit the structure of the project"
		l.Tip = "This is held back already, so no rule is needed. If it was right after all, change the rules on this page."
	case "review":
		// Each finding is a thing of its own, unless the reviewer put it into words that fit others too.
		key += strings.ToLower(first)
		l.What = first
		if t.Rule != "" {
			key = t.Kind + strings.ToLower(t.Rule)
		}
	case "circle":
		l.What = "An agent did the same thing again and again"
		l.Rule = "When a step fails twice in the same way, stop and find the cause before you try it again"
	case "time":
		l.What = "A piece of work took too long and was stopped"
		l.Tip = "Smaller tasks help. Under Goals a large wish is split for you."
	case "limit":
		l.What = "The usage limit of an AI tool ran out in the middle of work"
		l.Tip = "Under Safety you can let another AI tool go on by itself."
	case "blocked":
		key += first
		l.What = "Agents wanted to reach " + first + ", which is closed for them"
		l.Tip = "If the work needs it, add it to allow under [runner] in revlock.toml. Revlock asks you before it opens."
	default:
		return nil
	}
	h := sha256.Sum256([]byte(key))
	l.Key = hex.EncodeToString(h[:8])
	return l
}

// Lessons gathers what went wrong lately, the most frequent first. What the person has decided about does not come back.
func (e *Engine) Lessons(ctx context.Context, r *Repo) ([]*Lesson, error) {
	objs, err := e.List(ctx, r, Lanes, "", nil)
	if err != nil {
		return nil, err
	}
	gone, err := e.settled(ctx, r, "lesson")
	if err != nil {
		return nil, err
	}
	rules, err := e.Rules(ctx, r)
	if err != nil {
		return nil, err
	}
	by := map[string]*Lesson{}
	out := []*Lesson{}
	since := time.Now().Add(-lessonSpan).Unix()
	for _, o := range objs {
		for _, t := range troubles(o.Fields["trouble"]) {
			if t.At < since {
				continue
			}
			l := e.lessonOf(r, t)
			if l == nil || t.At <= gone[l.Key] {
				continue
			}
			if x := by[l.Key]; x != nil {
				l = x
			} else {
				for _, n := range rules {
					if strings.EqualFold(n.Fields["title"], l.Rule) {
						l.Rule, l.Tip = "", "There is a rule for it already, and it happened again. Say it more clearly, or make it part of what must work."
					}
				}
				by[l.Key] = l
				out = append(out, l)
			}
			l.Times++
			l.Cases = append(l.Cases, Case{o.ID, o.Fields["title"], t.Text, t.At})
		}
	}
	for _, l := range out {
		sort.Slice(l.Cases, func(i, j int) bool { return l.Cases[i].At > l.Cases[j].At })
		l.Cases = l.Cases[:min(len(l.Cases), 5)]
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Rule != "") != (b.Rule != "") {
			return a.Rule != ""
		}
		if a.Times != b.Times {
			return a.Times > b.Times
		}
		return a.Cases[0].At > b.Cases[0].At
	})
	return out, nil
}

// Learn is the person's decision about a lesson: text becomes a rule for every agent, and without text it is put away.
func (e *Engine) Learn(ctx context.Context, r *Repo, key, text string) error {
	l, err := e.Lessons(ctx, r)
	if err != nil {
		return err
	}
	for _, x := range l {
		if x.Key != key {
			continue
		}
		if strings.TrimSpace(text) != "" {
			if _, err := e.AddRule(ctx, r, "", RuleOpts{Kind: "said", Text: text}); err != nil {
				return err
			}
		}
		return e.settle(ctx, r, "lesson", key)
	}
	return errors.New("this lesson is not open any more")
}

// settled holds what the person has decided about proposals of Revlock, and when.
func (e *Engine) settled(ctx context.Context, r *Repo, what string) (map[string]int64, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT key,at FROM settled WHERE repo_id=? AND what=?`, r.ID, what)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]int64{}
	for rows.Next() {
		var k string
		var at int64
		if err := rows.Scan(&k, &at); err != nil {
			return nil, err
		}
		m[k] = at
	}
	return m, rows.Err()
}

func (e *Engine) settle(ctx context.Context, r *Repo, what, key string) error {
	_, err := e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO settled(repo_id,what,key,at) VALUES(?,?,?,?)`, r.ID, what, key, time.Now().Unix())
	e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": key})
	return err
}

// Look back at one piece of work: what it cost, against what was expected, and what went wrong on the way.
type LookBack struct {
	Cost     float64   `json:"cost_usd"`
	Minutes  float64   `json:"minutes"`
	Runs     int       `json:"runs"`
	Expected *Range    `json:"expected,omitempty"`
	Troubles []Trouble `json:"troubles"`
	Lessons  []*Lesson `json:"lessons"` // still open, and drawn from this work too
}

func (e *Engine) LookBack(ctx context.Context, r *Repo, lane string) (*LookBack, error) {
	o, err := e.Get(ctx, r, Lanes, lane)
	if err != nil {
		return nil, err
	}
	runs, err := e.AgentRuns(ctx, r.ID, "lane=?", o.ID)
	if err != nil {
		return nil, err
	}
	b := &LookBack{Troubles: troubles(o.Fields["trouble"]), Lessons: []*Lesson{}, Runs: len(runs)}
	if b.Troubles == nil {
		b.Troubles = []Trouble{}
	}
	for _, a := range runs {
		b.Cost += a.Cost
		if a.Finished > a.Started {
			b.Minutes += float64(a.Finished-a.Started) / 60
		}
	}
	var x struct{ Cost *Range }
	json.Unmarshal([]byte(o.Fields["foretold"]), &x)
	b.Expected = x.Cost
	all, err := e.Lessons(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, l := range all {
		for _, c := range l.Cases {
			if c.Lane == o.ID {
				b.Lessons = append(b.Lessons, l)
				break
			}
		}
	}
	return b, nil
}

func (t Trouble) String() string { return fmt.Sprintf("%s: %s", t.Kind, t.Text) }
