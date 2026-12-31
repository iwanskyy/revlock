package engine

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"revlock/internal/config"
	"revlock/internal/runner"
	"revlock/internal/store"
)

// A review is a look at finished work by an agent that did not write it. The agent says what is wrong and how each point
// can be tried. Revlock itself then tries it, in a clean container, on the exact merge that would go in. So a point is
// never proven by somebody's word.

type Finding struct {
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Problem string `json:"problem"`
}

// PointTry is how the reviewer wants a point to be tried.
type PointTry struct {
	Point int           `json:"point"` // counted from 1
	Run   string        `json:"run"`   // a command that ends with 0 only when the point holds
	Page  string        `json:"page"`  // a path to show, for example /login
	Note  string        `json:"note"`
	Steps []runner.Step `json:"steps"` // what a person would do on the page
}

type Point struct {
	Text  string        `json:"text"`
	State string        `json:"state"` // works, broken, look or unsure
	How   string        `json:"how,omitempty"`
	Run   string        `json:"run,omitempty"`
	Out   string        `json:"out,omitempty"`
	Page  string        `json:"page,omitempty"`
	Shot  string        `json:"shot,omitempty"` // of a picture kept on the computer that made it
	Film  string        `json:"film,omitempty"` // the same for a film
	Steps []runner.Step `json:"steps,omitempty"`
}

type Review struct {
	Lane     string    `json:"lane"` // its uid, so it fits no other
	Head     string    `json:"head"`
	Merge    string    `json:"merge"`
	Maker    string    `json:"maker"`
	By       string    `json:"by"`
	Run      string    `json:"run"`
	Verdict  string    `json:"verdict"` // ok, problems or unsure
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
	Points   []Point   `json:"points"`
	Lesson   string    `json:"lesson,omitempty"` // a rule that would have prevented the problems, as the reviewer words it
	At       int64     `json:"at"`
	Key      string    `json:"key"`
	Sig      string    `json:"sig,omitempty"`

	Same  bool `json:"same,omitempty"`  // the same tool in a new session, because there was no other
	Stale bool `json:"stale,omitempty"` // the work changed after it. Worked out, never stored
}

const reviewDomain = "revlock-review-v1\n"

func (v Review) signed() []byte {
	v.Sig, v.Stale = "", false
	return []byte(reviewDomain + jsonOf(v))
}

func (v *Review) text() string {
	var b strings.Builder
	if v.Summary != "" {
		b.WriteString(v.Summary + "\n")
	}
	for _, f := range v.Findings {
		at := f.File
		if f.Line > 0 {
			at += fmt.Sprintf(":%d", f.Line)
		}
		b.WriteString("- " + strings.TrimSpace(at+" "+f.Problem) + "\n")
	}
	for _, p := range v.Points {
		if p.State == "broken" {
			fmt.Fprintf(&b, "- Does not work: %s\n  Tried with: %s\n  %s\n", p.Text, p.Run, strings.ReplaceAll(clip(p.Out, 1200), "\n", "\n  "))
		}
	}
	return b.String()
}

// readReview returns the review a lane carries, if a trusted computer signed it for this very lane.
func (e *Engine) readReview(s, uid string, keys map[string]ed25519.PublicKey) *Review {
	v := &Review{}
	if s == "" || unJSON(s, v) != nil || v.Lane != uid {
		return nil
	}
	k, ok := keys[v.Key]
	sig, err := base64.StdEncoding.DecodeString(v.Sig)
	if !ok || err != nil || !ed25519.Verify(k, v.signed(), sig) {
		return nil
	}
	return v
}

// Review takes what a reviewing agent found. session is the run that Revlock started for it, so nobody reviews by claiming to.
func (e *Engine) Review(ctx context.Context, r *Repo, session, verdict, summary, lesson string, finds []Finding, tries []PointTry) (*Review, error) {
	l, err := e.AgentRuns(ctx, r.ID, "id=? AND role='check' AND state='running'", session)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, errors.New("only an agent that Revlock started to look at a change can give this")
	}
	run := l[0]
	ln, err := e.Lane(ctx, r, run.Lane)
	if err != nil {
		return nil, err
	}
	if !ln.Active() || ln.Head != run.Head {
		return nil, errors.New("the change moved on while you looked, so this no longer counts. Stop here")
	}
	if verdict != "ok" && verdict != "problems" && verdict != "unsure" {
		return nil, errors.New("verdict must be ok, problems or unsure")
	}
	v := &Review{Lane: ln.fields["uid"], Head: run.Head, Merge: run.Merge, Maker: ln.Agent, By: run.Agent, Same: run.Agent == ln.Agent, Run: run.ID, Verdict: verdict,
		Summary: clip(summary, 4000), Findings: []Finding{}, Points: []Point{}, Key: e.KeyID, Lesson: clip(strings.ReplaceAll(lesson, "\n", " "), 300)}
	for _, f := range finds[:min(len(finds), 30)] {
		if f.Problem = clip(f.Problem, 1500); f.Problem != "" {
			f.File = clip(f.File, 300)
			v.Findings = append(v.Findings, f)
		}
	}
	if verdict == "ok" && len(v.Findings) > 0 {
		v.Verdict = "problems"
	}
	if ln.Issue != "" {
		if o, err := e.Get(ctx, r, Issues, ln.Issue); err == nil {
			for _, t := range lines(o.Fields["points"]) {
				v.Points = append(v.Points, Point{Text: t, State: "unsure", How: "The agent named no way to try it."})
			}
		}
	}
	any := false
	for _, t := range tries {
		if t.Point < 1 || t.Point > len(v.Points) {
			return nil, fmt.Errorf("there is no point %d, there are %d", t.Point, len(v.Points))
		}
		p := &v.Points[t.Point-1]
		p.Run, p.Page, p.How = clip(t.Run, 4000), t.Page, clip(t.Note, 600)
		if p.Page != "" && !strings.HasPrefix(p.Page, "/") {
			return nil, errors.New("page is a path on the project's own site and starts with /")
		}
		if len(t.Steps) > 0 && p.Page == "" {
			return nil, errors.New("steps need the page they start on")
		}
		if len(t.Steps) > 20 {
			return nil, errors.New("20 steps are the most for one point")
		}
		for _, s := range t.Steps {
			if err := s.Check(); err != nil {
				return nil, fmt.Errorf("point %d: %w", t.Point, err)
			}
		}
		p.Steps = t.Steps
		any = any || p.Run != "" || p.Page != ""
	}
	if any {
		if err := e.try(ctx, r, v); err != nil {
			return nil, err
		}
	}
	for _, p := range v.Points {
		if p.State == "broken" {
			v.Verdict = "problems"
		}
	}
	v.At = time.Now().Unix()
	v.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(e.Key, v.signed()))
	if _, err := e.setLane(ctx, r, ln, map[string]string{"review": jsonOf(v)}); err != nil {
		return nil, err
	}
	return v, nil
}

// try runs the commands and takes the pictures, on the merge that was checked and in a container of its own.
func (e *Engine) try(ctx context.Context, r *Repo, v *Review) error {
	give := func(why string) error {
		for i := range v.Points {
			if p := &v.Points[i]; p.Run != "" || p.Page != "" {
				p.State, p.Out = "unsure", why
			}
		}
		return nil
	}
	raw, err := r.G.Run(ctx, nil, nil, "show", v.Merge+":"+config.FileName)
	if err != nil {
		return give("The project has no revlock.toml, so there is no container to try it in.")
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		return give(err.Error())
	}
	c := *r
	c.Cfg = cfg
	if cfg.Runner.Engine == "host" || cfg.Runner.Image == "" {
		return give("Commands from an agent run only in a container, and this project's checks use none.")
	}
	if m := e.Missing(&c); len(m) > 0 {
		return give((&PermissionError{m}).Error())
	}
	release, err := e.slot(ctx)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, config.Dur(cfg.Runner.Timeout, 15*time.Minute))
	defer cancel()
	work := filepath.Join(e.Home, "work", store.NewID())
	defer os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	src := filepath.Join(work, "src")
	if err := r.materialize(ctx, v.Merge, src); err != nil {
		return err
	}
	sb, err := runner.Start(ctx, cfg, r.ID, src)
	if err != nil {
		return give(err.Error())
	}
	defer sb.Close()
	for _, s := range cfg.Check { // they install and build what the commands need
		var out bytes.Buffer
		if code, err := sb.Exec(ctx, s.Run, &out); err != nil {
			return give("Getting ready took too long or broke off: " + err.Error())
		} else if code != 0 {
			return give("The check " + s.Name + " failed first:\n" + tailOf(out.String(), 1500))
		}
	}
	for i := range v.Points {
		p := &v.Points[i]
		if p.Run == "" {
			continue
		}
		var out bytes.Buffer
		tctx, stop := context.WithTimeout(ctx, 3*time.Minute)
		code, err := sb.Exec(tctx, p.Run, &out)
		stop()
		p.Out = tailOf(out.String(), 2500)
		switch {
		case ctx.Err() != nil:
			return give("There was no time left.")
		case err != nil:
			p.State, p.Out = "unsure", strings.TrimSpace(p.Out+"\nStopped after 3 minutes.")
		case code == 0:
			p.State = "works"
		case code == 126 || code == 127:
			p.State, p.Out = "unsure", strings.TrimSpace(p.Out+"\nThe command could not be started.")
		default:
			p.State = "broken"
			if p.Out == "" {
				p.Out = fmt.Sprintf("It ended with %d and said nothing.", code)
			}
		}
	}
	e.shoot(ctx, cfg, sb, v, work)
	return nil
}

func (e *Engine) shoot(ctx context.Context, cfg *config.Config, sb runner.Sandbox, v *Review, work string) {
	var want []*Point
	for i := range v.Points {
		if v.Points[i].Page != "" {
			want = append(want, &v.Points[i])
		}
	}
	if len(want) == 0 {
		return
	}
	no := func(p *Point, why string) {
		if p.Run == "" {
			p.State = "unsure"
		}
		p.Out = strings.TrimSpace(p.Out + "\nNo picture: " + why)
	}
	if cfg.Preview.Command == "" {
		for _, p := range want {
			no(p, "revlock.toml does not say how to start the site. Add [preview] with command and port.")
		}
		return
	}
	site, err := runner.Preview(ctx, sb, cfg.Preview.Command, cfg.Preview.Port)
	if err != nil {
		for _, p := range want {
			no(p, err.Error())
		}
		return
	}
	defer site.Close()
	for i, p := range want {
		if i >= 6 {
			no(p, "six are the most for one look.")
			continue
		}
		var png []byte
		var film *runner.Film
		if dir := filepath.Join(work, fmt.Sprintf("chrome%d", i)); len(p.Steps) > 0 {
			if film, err = site.Film(ctx, p.Page, dir, p.Steps); err == nil {
				png = film.Last
			}
		} else {
			png, err = site.Shot(ctx, p.Page, dir)
		}
		if err != nil {
			no(p, err.Error())
			continue
		}
		h := sha256.Sum256(png)
		n := hex.EncodeToString(h[:])
		os.MkdirAll(filepath.Join(e.Home, "shots"), 0o700)
		if err := os.WriteFile(filepath.Join(e.Home, "shots", n+".png"), png, 0o600); err != nil {
			no(p, err.Error())
			continue
		}
		p.Shot = n
		if p.Run == "" {
			p.State = "look" // a picture proves nothing by itself: a person looks at it
		}
		if film != nil {
			e.filmed(p, film)
		}
	}
}

// filmed keeps a film and reads from it whether the point holds. Unlike a picture it can prove one: something was done, and
// what should come of it was there afterwards and not before.
func (e *Engine) filmed(p *Point, f *runner.Film) {
	raw := []byte(jsonOf(f))
	h := sha256.Sum256(raw)
	n := hex.EncodeToString(h[:])
	if os.WriteFile(filepath.Join(e.Home, "shots", n+".film"), raw, 0o600) == nil {
		p.Film = n
	}
	say := func(s string) { p.Out = strings.TrimSpace(p.Out + "\n" + s) }
	last := f.Steps[len(f.Steps)-1]
	switch {
	case !f.OK() && f.Lost:
		say(last.Text + ": " + last.Why)
		if p.Run == "" {
			p.State = "unsure" // maybe the reviewer named it wrongly
		}
	case !f.OK():
		say(last.Text + ": " + last.Why)
		p.State = "broken"
	case p.Run != "": // the command decides
	case p.Steps[len(p.Steps)-1].Do == "see" && !f.Before:
		p.State = "works"
	case f.Before:
		say("The last text was on the page before anything was done, so the film alone proves nothing.")
	}
}

// Film returns a film that a review refers to.
func (e *Engine) Film(name string) ([]byte, error) { return e.kept(name, ".film", "film") }

// Shot returns a picture that a review refers to.
func (e *Engine) Shot(name string) ([]byte, error) { return e.kept(name, ".png", "picture") }

func (e *Engine) kept(name, end, what string) ([]byte, error) {
	if len(name) != 64 || strings.Trim(name, "0123456789abcdef") != "" {
		return nil, errors.New("no such " + what)
	}
	b, err := os.ReadFile(filepath.Join(e.Home, "shots", name+end))
	if err != nil {
		return nil, errors.New("this " + what + " is on the computer where the work was checked")
	}
	return b, nil
}

func tailOf(s string, n int) string {
	s = strings.TrimSpace(strings.ToValidUTF8(runner.StripANSI(s), "�"))
	if len(s) > n {
		s = "…" + strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

// ReviewError keeps work out until another agent has looked, where a person asked for that.
type ReviewError struct {
	Why  string
	Data bool // it is about what is stored, not about a second look
}

func (v *ReviewError) Error() string { return v.Why }

// gate says why a lane may not go in yet.
func (e *Engine) gate(ctx context.Context, r *Repo, l *Lane) error {
	db, err := e.LaneDB(ctx, r, l)
	if err != nil {
		return err
	}
	if err := dbStop(db); err != nil {
		return err
	}
	if !e.Prefs(ctx, r).Second || l.Agent == "" {
		return nil
	}
	return judge(l)
}

// judge says what is missing before work counts as proven.
func judge(l *Lane) error {
	v := l.Review
	switch {
	case v == nil:
		return &ReviewError{Why: "no second AI has looked at this yet"}
	case v.Stale:
		return &ReviewError{Why: "it changed after the second AI looked at it"}
	case v.Verdict == "problems":
		return &ReviewError{Why: v.By + " found problems in it"}
	case v.Verdict == "unsure":
		return &ReviewError{Why: v.By + " could not tell whether it is right"}
	}
	open := 0
	for _, p := range v.Points {
		if p.State != "works" {
			open++
		}
	}
	if open > 0 {
		return &ReviewError{Why: fmt.Sprintf("%d of %d points are not proven", open, len(v.Points))}
	}
	return nil
}

// Gate is the same for a change that is merged without its lane.
func (e *Engine) Gate(ctx context.Context, r *Repo, pr string) error {
	all, err := e.Lanes(ctx, r)
	if err != nil {
		return err
	}
	for _, l := range all {
		if l.Active() && l.PR != "" && l.PR == strings.TrimPrefix(pr, "#") {
			return e.gate(ctx, r, l)
		}
	}
	return nil
}

// Proven returns the commit that was handed in and its merge that passed, or nothing.
func (l *Lane) Proven() (head, merge string) {
	if l.State != laneReady || l.fields["head"] != l.Head {
		return "", ""
	}
	return l.fields["head"], l.fields["merge"]
}

// Mine says whether something belongs to the person at this computer.
func (e *Engine) Mine(o string) bool { return o == owner() }

// SentBack marks work that went back for a correction, so it does not count as right the first time.
func (e *Engine) SentBack(ctx context.Context, r *Repo, l *Lane) error {
	set := map[string]string{"sent_back": "yes"}
	if v := l.Review; v != nil {
		t := l.fields["trouble"]
		for _, f := range v.Findings[:min(len(v.Findings), 3)] {
			t = addTrouble(t, Trouble{Kind: "review", Text: strings.TrimPrefix(f.File+": "+f.Problem, ": "), Rule: v.Lesson, By: v.By})
		}
		for _, p := range v.Points {
			if p.State == "broken" {
				t = addTrouble(t, Trouble{Kind: "review", Text: "Did not work: " + p.Text, Rule: v.Lesson, By: v.By})
			}
		}
		set["trouble"] = t
	}
	_, err := e.setLane(ctx, r, l, set)
	return err
}

// Assured sums up, for the person who approves a release, how the changes in it were looked at.
func (e *Engine) Assured(ctx context.Context, r *Repo, from, to string) string {
	all, err := e.List(ctx, r, Lanes, "", map[string]string{"state": laneLanded})
	if err != nil {
		return ""
	}
	keys, _ := e.Trusted(ctx, r)
	n, seen, works, points := 0, 0, 0, 0
	var open []string
	for _, o := range all {
		f := o.Fields
		m := f["merge"]
		if m == "" || f["agent"] == "" || !r.G.IsAncestor(ctx, m, to) || from != "" && r.G.IsAncestor(ctx, m, from) {
			continue
		}
		n++
		v := e.readReview(f["review"], f["uid"], keys)
		if v == nil || v.Head != f["head"] {
			open = append(open, "not looked at: "+f["title"])
			continue
		}
		if v.Verdict == "ok" {
			seen++
		} else {
			open = append(open, "went in although "+v.By+" said "+v.Verdict+": "+f["title"])
		}
		for _, p := range v.Points {
			points++
			if p.State == "works" {
				works++
			}
		}
	}
	if n == 0 {
		return ""
	}
	s := fmt.Sprintf("%d of %d changes by agents were found good by a second one", seen, n)
	if points > 0 {
		s += fmt.Sprintf(", %d of %d points proven", works, points)
	}
	if len(open) > 0 {
		s += "\n          " + strings.Join(open[:min(len(open), 5)], "\n          ")
	}
	return s
}
