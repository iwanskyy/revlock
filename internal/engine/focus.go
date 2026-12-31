package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"revlock/internal/store"
)

// Focus answers "what do I do now" with one thing. Everything else is there too, but in second place.

// Todo is one thing for the person, with the reason why it matters.
type Todo struct {
	Need
	Why  string `json:"why"`
	Back int64  `json:"back,omitempty"` // put off until then
}

// Work is something that was begun and is not finished. A goal counts once, however many tasks it has.
type Work struct {
	Repo  string `json:"repo"`
	Name  string `json:"name"`
	Kind  string `json:"kind"` // goal, lane or issue
	ID    string `json:"id"`
	Title string `json:"title"`
	At    int64  `json:"at"`
	Busy  bool   `json:"busy"` // an agent is on it right now
	issue string
}

type Focus struct {
	Now      *Todo      `json:"now"`
	Next     []Todo     `json:"next"`
	Later    []Todo     `json:"later"`
	Open     []Work     `json:"open"`
	Away     []Work     `json:"away"`
	Limit    int        `json:"limit"` // 0 for none
	Thoughts []*Thought `json:"thoughts"`
}

const usualLimit = 3

var whys = map[string]string{
	"approval": "It cannot go on before you answer.",
	"question": "The work stands still until you answer.",
	"plan":     "Nothing starts before you have read it.",
	"goal":     "The goal does not move on without you.",
	"crash":    "People who use it run into this right now.",
	"morning":  "This happened while you were away.",
	"tidy":     "Nothing is urgent. A tidy project is easier for you and for AI tools.",
	"main":     "Nothing new can go live while this is broken.",
	"diverged": "The longer it waits, the harder it gets to join.",
	"land":     "It is finished. One press and it is off your list.",
	"relay":    "It is half done and nobody goes on with it.",
	"fix":      "It is nearly done. Only this is in the way.",
	"conflict": "It gets harder to join with every day.",
	"review":   "Somebody waits for you to read it.",
	"recipe":   "Nothing is urgent. This saves you time later.",
	"lesson":   "Nothing is urgent. This saves you time later.",
	"go_on":    "You began this. Finishing it is worth more than starting something new.",
	"todo":     "Nothing waits for you, so this is next on your list.",
	"triage":   "Nothing waits for you. You wrote this down and did not look at it since.",
}

func (e *Engine) setting(k, usual string) string {
	v := usual
	e.DB.QueryRow(`SELECT v FROM settings WHERE k=?`, k).Scan(&v)
	return v
}

func (e *Engine) set(k, v string) error {
	_, err := e.DB.Exec(`INSERT INTO settings(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
	return err
}

// Limit says how many things may be open at once. 0 means that nobody counts.
func (e *Engine) Limit() int {
	n, _ := strconv.Atoi(e.setting("limit", strconv.Itoa(usualLimit)))
	return n
}

func (e *Engine) SetLimit(n int) error {
	if n < 0 || n > 20 {
		return errors.New("the limit must be between 1 and 20, or 0 for none")
	}
	return e.set("limit", strconv.Itoa(n))
}

func stepKey(n Need) string          { return n.Kind + "/" + n.ID + "/" + n.Title }
func workKey(kind, id string) string { return "work/" + kind + "/" + id }

type putOff struct {
	repo, key, kind, id, title string
	until, at                  int64
}

func (e *Engine) putOffs(ctx context.Context) (map[string]putOff, error) {
	rows, err := e.DB.QueryContext(ctx, `SELECT repo_id,key,kind,id,title,until,at FROM later`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]putOff{}
	for rows.Next() {
		var p putOff
		if err := rows.Scan(&p.repo, &p.key, &p.kind, &p.id, &p.title, &p.until, &p.at); err != nil {
			return nil, err
		}
		m[p.repo+" "+p.key] = p
	}
	return m, rows.Err()
}

// Focus looks at every project. here is the one that is open, because staying in it is easier than jumping.
func (e *Engine) Focus(ctx context.Context, here string) (*Focus, error) {
	l, err := e.Projects(ctx)
	if err != nil {
		return nil, err
	}
	off, err := e.putOffs(ctx)
	if err != nil {
		return nil, err
	}
	f := &Focus{Next: []Todo{}, Later: []Todo{}, Open: []Work{}, Away: []Work{}, Limit: e.Limit()}
	var all []Todo
	now := time.Now().Unix()
	for _, p := range l {
		away, open := map[string]bool{}, map[string]bool{}
		for _, w := range p.Open {
			open[w.ID] = open[w.ID] || w.Kind == "issue"
			if _, ok := off[p.ID+" "+workKey(w.Kind, w.ID)]; ok && w.Kind != "issue" {
				f.Away = append(f.Away, w.Work)
				away[w.Kind+"/"+w.ID] = true
			} else if !w.paused {
				f.Open = append(f.Open, w.Work)
			}
		}
		for _, o := range off { // an issue that was put away is an ordinary one again, so only this list remembers it
			if o.repo == p.ID && o.kind == "issue" && o.until == 0 && !open[o.id] {
				f.Away = append(f.Away, Work{Repo: p.ID, Name: p.Name, Kind: "issue", ID: o.id, Title: o.title, At: o.at})
				away["issue/"+o.id] = true
			}
		}
		for _, n := range append(slices.Clone(p.Needs), p.next...) {
			if away["lane/"+n.ID] && (n.Kind == "land" || n.Kind == "fix" || n.Kind == "conflict" || n.Kind == "relay") || away["goal/"+n.ID] && n.Kind == "goal" || away["issue/"+n.ID] && n.Kind == "todo" {
				continue
			}
			s := Todo{Need: n, Why: whys[n.Kind]}
			// What changed since comes back early.
			if o, ok := off[p.ID+" "+stepKey(n)]; ok && o.until > now && n.At <= o.at {
				s.Back = o.until
				f.Later = append(f.Later, s)
				continue
			}
			all = append(all, s)
		}
	}
	far := func(r string) int { return map[bool]int{true: 0, false: 1}[r == here] }
	slices.SortStableFunc(all, func(a, b Todo) int {
		return cmp.Or(a.rank-b.rank, far(a.Repo)-far(b.Repo), cmp.Compare(a.At, b.At))
	})
	slices.SortFunc(f.Later, func(a, b Todo) int { return cmp.Compare(a.Back, b.Back) })
	slices.SortFunc(f.Away, func(a, b Work) int { return cmp.Compare(b.At, a.At) })
	if len(all) > 0 {
		f.Now, f.Next = &all[0], all[1:]
	}
	f.Thoughts, err = e.Thoughts(ctx)
	return f, err
}

// Later puts one thing off until a moment. until 0 brings it back now.
func (e *Engine) Later(ctx context.Context, r *Repo, n Need, until int64) error {
	if until == 0 {
		_, err := e.DB.ExecContext(ctx, `DELETE FROM later WHERE repo_id=? AND key=?`, r.ID, stepKey(n))
		return err
	}
	now := time.Now()
	if until < now.Unix() || until > now.AddDate(0, 1, 0).Unix() {
		return errors.New("choose a time within the next month")
	}
	e.DB.ExecContext(ctx, `DELETE FROM later WHERE until>0 AND until<?`, now.AddDate(0, 0, -1).Unix())
	_, err := e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO later(repo_id,key,kind,id,title,until,at) VALUES(?,?,?,?,?,?,?)`, r.ID, stepKey(n), n.Kind, n.ID, n.Title, until, max(now.Unix(), n.At))
	return err
}

// PutAway takes a piece of work off the open ones without losing it. Whoever works on it must have been stopped before.
func (e *Engine) PutAway(ctx context.Context, r *Repo, author, kind, id string) error {
	title := ""
	switch kind {
	case "goal":
		g, err := e.Goal(ctx, r, id)
		if err != nil {
			return err
		}
		if title = g.Title; g.State == GoalRunning {
			if _, err := e.TurnGoal(ctx, r, author, id, "pause", 0); err != nil {
				return err
			}
		}
	case "lane":
		l, err := e.Lane(ctx, r, id)
		if err != nil {
			return err
		}
		title = l.Title
	case "issue":
		o, err := e.IssueUpdate(ctx, r, author, id, map[string]string{"state": "todo"}, "")
		if err != nil {
			return err
		}
		title = o.Fields["title"]
	default:
		return errors.New("only a goal, a piece of work or an issue can be put away")
	}
	_, err := e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO later(repo_id,key,kind,id,title,until,at) VALUES(?,?,?,?,?,0,?)`, r.ID, workKey(kind, id), kind, id, title, time.Now().Unix())
	e.publish("lane.changed", map[string]string{"repo_id": r.ID})
	return err
}

// TakeBack makes something that was put away open again.
func (e *Engine) TakeBack(ctx context.Context, r *Repo, kind, id string) error {
	_, err := e.DB.ExecContext(ctx, `DELETE FROM later WHERE repo_id=? AND key=?`, r.ID, workKey(kind, id))
	e.publish("lane.changed", map[string]string{"repo_id": r.ID})
	return err
}

// FullError says that enough is open already. The person can put something away, or begin anyway.
type FullError struct {
	Open  []Work `json:"open"`
	Limit int    `json:"limit"`
}

func (f *FullError) Error() string {
	return fmt.Sprintf("%s open already. Put one away first, or start anyway", howMany(len(f.Open), "thing is", "things are"))
}

// Room tells whether the person may begin one more thing. What is open already may always go on.
func (e *Engine) Room(ctx context.Context, repo, kind, id string) error {
	n := e.Limit()
	if n == 0 {
		return nil
	}
	f, err := e.Focus(ctx, repo)
	if err != nil || len(f.Open) < n {
		return err
	}
	for _, w := range f.Open {
		if w.Repo == repo && (w.Kind == kind && w.ID == id || kind == "issue" && w.issue == id) {
			return nil
		}
	}
	return &FullError{f.Open, n}
}

// --- thoughts ---

// Thought is something the person wrote down in passing. Revlock finds the project it belongs to, or asks.
type Thought struct {
	ID    string  `json:"id"`
	Text  string  `json:"text"`
	At    int64   `json:"at"`
	Repo  string  `json:"repo,omitempty"` // where it went
	Name  string  `json:"name,omitempty"`
	Issue string  `json:"issue,omitempty"`
	Maybe []Place `json:"maybe,omitempty"` // where it could go, best first
}

type Place struct {
	Repo string `json:"repo"`
	Name string `json:"name"`
}

func stems(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if r := []rune(w); len(r) >= 4 { // endings change, the beginning of a word stays
			m[string(r[:min(len(r), 5)])] = true
		}
	}
	return m
}

func spoken(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

// placeFor guesses the project. sure is true only when one project clearly stands out.
func (e *Engine) placeFor(ctx context.Context, text, here string) (l []Place, sure bool, err error) {
	rows, err := e.DB.Rows(ctx, `SELECT r.id,r.name,r.local_path FROM repos r LEFT JOIN visits v ON v.repo_id=r.id ORDER BY r.id=? DESC, v.seen DESC, r.name`, here)
	if err != nil {
		return nil, false, err
	}
	type cand struct {
		Place
		by    map[string]float64
		score float64
	}
	var all []*cand
	said, padded := stems(text), " "+spoken(text)+" "
	for _, x := range rows {
		if !Present(x["local_path"].(string)) {
			continue
		}
		c := &cand{Place: Place{x["id"].(string), x["name"].(string)}, by: map[string]float64{}}
		all = append(all, c)
		if n := spoken(c.Name); n != "" && strings.Contains(padded, " "+n+" ") {
			c.score = 100
		}
		r, err := e.ByID(ctx, c.Repo)
		if err != nil {
			continue
		}
		note := func(s string, v float64) {
			for w := range stems(s) {
				if said[w] {
					c.by[w] = max(c.by[w], v)
				}
			}
		}
		for k, v := range map[string]float64{Features: 3, Goals_: 3, Issues: 2, Notes: 1} {
			objs, err := e.List(ctx, r, k, "", nil)
			if err != nil {
				return nil, false, err
			}
			for _, o := range objs {
				note(o.Fields["title"], v)
			}
		}
		files, _ := r.G.Out(ctx, "ls-files")
		for i, p := range strings.Split(files, "\n") {
			if i > 20000 {
				break
			}
			note(strings.TrimSuffix(path.Base(p), path.Ext(p)), 1)
		}
	}
	if len(all) == 1 {
		return []Place{all[0].Place}, true, nil
	}
	for _, c := range all { // a word that every project knows says nothing
		for w, v := range c.by {
			k := 0
			for _, o := range all {
				if o.by[w] > 0 {
					k++
				}
			}
			c.score += v * math.Log2(float64(len(all)+1)/float64(k))
		}
	}
	slices.SortStableFunc(all, func(a, b *cand) int { return cmp.Compare(b.score, a.score) })
	for _, c := range all[:min(len(all), 5)] {
		l = append(l, c.Place)
	}
	return l, len(all) > 0 && all[0].score >= 3 && all[0].score >= 2*all[1].score, nil
}

// Jot keeps a thought. When its project is clear it becomes an issue there, otherwise it waits for one press.
func (e *Engine) Jot(ctx context.Context, author, text, here string) (*Thought, error) {
	text = clip(text, 4000)
	if text == "" {
		return nil, errors.New("write something first")
	}
	t := &Thought{ID: store.NewID(), Text: text, At: time.Now().Unix()}
	if _, err := e.DB.ExecContext(ctx, `INSERT INTO thoughts(id,at,text) VALUES(?,?,?)`, t.ID, t.At, t.Text); err != nil {
		return nil, err
	}
	l, sure, err := e.placeFor(ctx, text, here)
	if err != nil {
		return nil, err // it is kept, only not placed
	}
	if sure {
		return e.PlaceThought(ctx, author, t.ID, l[0].Repo)
	}
	t.Maybe = l
	e.publish("thought.changed", map[string]string{"id": t.ID})
	return t, nil
}

func (e *Engine) thought(ctx context.Context, id string) (*Thought, error) {
	t := &Thought{ID: id}
	if err := e.DB.QueryRowContext(ctx, `SELECT at,text,repo_id,issue FROM thoughts WHERE id=?`, id).Scan(&t.At, &t.Text, &t.Repo, &t.Issue); err != nil {
		return nil, errors.New("this thought is gone already")
	}
	return t, nil
}

// title is the first line or sentence, so that a long thought still has a short name.
func titleOf(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if r := []rune(l); len(r) > 90 {
		if i := strings.IndexAny(l, ".?!"); i > 0 && i < 160 {
			l = l[:i+1]
		} else if i := strings.LastIndex(string(r[:90]), " "); i > 0 {
			l = l[:i] + "…"
		}
	}
	return strings.TrimSpace(l)
}

// PlaceThought puts a thought into a project, or moves it there from another one.
func (e *Engine) PlaceThought(ctx context.Context, author, id, repo string) (*Thought, error) {
	t, err := e.thought(ctx, id)
	if err != nil {
		return nil, err
	}
	r, err := e.ByID(ctx, repo)
	if err != nil {
		return nil, err
	}
	if t.Repo == r.ID {
		t.Name = r.Name
		return t, nil
	}
	text := t.Text
	if a, b, ok := strings.Cut(text, ":"); ok && spoken(a) == spoken(r.Name) {
		text = strings.TrimSpace(b)
	}
	title, body := titleOf(text), ""
	if title != text {
		body = text
	}
	o, err := e.IssueCreate(ctx, r, author, title, body, "", "thought")
	if err != nil {
		return nil, err
	}
	if t.Issue != "" {
		e.closeThought(ctx, author, t, "Moved to "+r.Name+", "+o.ID+".")
	}
	t.Repo, t.Name, t.Issue = r.ID, r.Name, o.ID
	_, err = e.DB.ExecContext(ctx, `UPDATE thoughts SET repo_id=?,issue=? WHERE id=?`, t.Repo, t.Issue, t.ID)
	e.publish("thought.changed", map[string]string{"id": t.ID})
	return t, err
}

func (e *Engine) closeThought(ctx context.Context, author string, t *Thought, why string) {
	if r, err := e.ByID(ctx, t.Repo); err == nil {
		e.IssueUpdate(ctx, r, author, t.Issue, map[string]string{"state": "done"}, why)
	}
}

// DropThought throws a thought away. An issue made from it is closed.
func (e *Engine) DropThought(ctx context.Context, author, id string) error {
	t, err := e.thought(ctx, id)
	if err != nil {
		return err
	}
	if t.Issue != "" {
		e.closeThought(ctx, author, t, "Taken back.")
	}
	_, err = e.DB.ExecContext(ctx, `DELETE FROM thoughts WHERE id=?`, id)
	e.publish("thought.changed", map[string]string{"id": id})
	return err
}

// Thoughts lists the ones without a project, newest first.
func (e *Engine) Thoughts(ctx context.Context) ([]*Thought, error) {
	rows, err := e.DB.Rows(ctx, `SELECT id,at,text FROM thoughts WHERE repo_id='' ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	out := []*Thought{}
	for i, x := range rows {
		t := &Thought{ID: x["id"].(string), At: x["at"].(int64), Text: x["text"].(string)}
		if i < 5 { // guessing reads the projects, and nobody looks at the sixth before the first
			if t.Maybe, _, err = e.placeFor(ctx, t.Text, ""); err != nil {
				return nil, err
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// --- where was I ---

// Thread is what a person needs to get back into a project: three lines.
type Thread struct {
	Repo    string   `json:"repo"`
	Name    string   `json:"name"`
	Since   int64    `json:"since"` // the last visit, 0 for the first one
	Was     string   `json:"was"`   // what they did last
	How     string   `json:"how"`   // looked, saved or worked
	View    string   `json:"view"`  // where that is
	ID      string   `json:"id"`
	Changed []string `json:"changed"` // while they were away
	Next    *Todo    `json:"next"`
}

const awayFor = 30 * time.Minute

// Look notes what a person has open, so that they find back to it.
func (e *Engine) Looked(ctx context.Context, r *Repo, view, id, title string) error {
	now := time.Now().Unix()
	_, err := e.DB.ExecContext(ctx, `INSERT INTO visits(repo_id,seen,since,view,id,title,at) VALUES(?1,?2,0,?3,?4,?5,?2)
		ON CONFLICT(repo_id) DO UPDATE SET since=CASE WHEN seen<?2-?6 THEN seen ELSE since END, seen=?2, view=?3, id=?4, title=?5, at=?2`, r.ID, now, view, id, clip(title, 200), int64(awayFor.Seconds()))
	return err
}

// Thread tells where the person left off. Opening it counts as a visit.
func (e *Engine) Thread(ctx context.Context, r *Repo) (*Thread, error) {
	var seen, since, at int64
	var view, id, title string
	e.DB.QueryRowContext(ctx, `SELECT seen,since,view,id,title,at FROM visits WHERE repo_id=?`, r.ID).Scan(&seen, &since, &view, &id, &title, &at)
	now := time.Now().Unix()
	if seen > 0 && now-seen > int64(awayFor.Seconds()) {
		since = seen
	}
	if _, err := e.DB.ExecContext(ctx, `INSERT INTO visits(repo_id,seen,since) VALUES(?1,?2,?3) ON CONFLICT(repo_id) DO UPDATE SET seen=?2, since=?3`, r.ID, now, since); err != nil {
		return nil, err
	}
	t := &Thread{Repo: r.ID, Name: r.Name, Since: since, Changed: []string{}}
	end := since
	if end == 0 {
		end = now
	}
	last := int64(0)
	was := func(at int64, how, title, view, id string) {
		if title != "" && at <= end+60 && at > last {
			last, t.How, t.Was, t.View, t.ID = at, how, title, view, id
		}
	}
	was(at, "looked", title, view, id)
	if mail, err := r.G.Out(ctx, "config", "user.email"); err == nil && mail != "" {
		if s, err := r.G.Out(ctx, "log", "-1", "--branches", "--fixed-strings", "--author=<"+mail+">", "--no-merges", "--until="+strconv.FormatInt(end+60, 10), "--format=%ct%x09%H%x09%s"); err == nil {
			if p := strings.SplitN(s, "\t", 3); len(p) == 3 {
				ct, _ := strconv.ParseInt(p[0], 10, 64)
				was(ct, "saved", p[2], "code", p[1])
			}
		}
	}
	p := &Project{ID: r.ID, Needs: []Need{}}
	if err := e.sumUp(ctx, p); err != nil {
		return nil, err
	}
	for _, w := range p.Open {
		was(w.At, "worked", w.Title, map[string]string{"goal": "goals", "lane": "team", "issue": "issues"}[w.Kind], w.ID)
	}
	if l := append(slices.Clone(p.Needs), p.next...); len(l) > 0 {
		t.Next = &Todo{Need: l[0], Why: whys[l[0].Kind]}
	}
	if since == 0 {
		return t, nil
	}
	add := func(n int, one, many string) {
		if n > 0 {
			t.Changed = append(t.Changed, howMany(n, one, many))
		}
	}
	if _, tip, err := r.target(ctx); err == nil {
		n := 0
		s, _ := r.G.Out(ctx, "rev-list", "--count", "--first-parent", "--since="+strconv.FormatInt(since, 10), tip)
		fmt.Sscan(s, &n)
		add(n, "new version saved", "new versions saved")
	}
	n := func(q string) (k int) {
		e.DB.QueryRowContext(ctx, `SELECT count(*) FROM `+q, r.ID, since).Scan(&k)
		return
	}
	add(n(`agent_runs WHERE repo_id=? AND finished_at>? AND state='done' AND role=''`), "agent finished its work", "agents finished their work")
	add(n(`agent_runs WHERE repo_id=? AND finished_at>? AND state IN ('failed','limit') AND role=''`), "agent did not manage it", "agents did not manage it")
	add(n(`ci_runs WHERE repo_id=? AND started_at>? AND status='failed'`), "test failed", "tests failed")
	add(n(`releases WHERE repo_id=? AND started_at>? AND status='healthy'`), "version went live", "versions went live")
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	fresh, broke := 0, 0
	for _, o := range iss {
		if unix(o.CreatedAt) > since {
			if o.Fields["source"] == "crash" {
				broke++
			} else {
				fresh++
			}
		}
	}
	add(fresh, "new task", "new tasks")
	add(broke, "new crash", "new crashes")
	return t, nil
}
