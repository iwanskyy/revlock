package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"revlock/internal/gitx"
)

// What a project knows besides its code: documents the person added, and answers to questions about it. An answer names
// the lines it rests on. Revlock looks them up itself, both when the answer is given and whenever it is shown.

const Docs = "docs"

const maxDoc = 200_000

type Doc struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	Size  int    `json:"size"`
	Kind  string `json:"kind"` // text, table or canvas
	By    string `json:"by"`
	At    string `json:"at"`
}

func docOf(o *Object, body bool) *Doc {
	d := &Doc{ID: o.ID, Title: o.Fields["title"], Size: len(o.Fields["body"]), Kind: docKind(o.Fields["body"]), By: person(o.Author), At: o.UpdatedAt}
	if body {
		d.Body = o.Fields["body"]
	}
	return d
}

// SaveDoc adds a document or replaces its text.
func (e *Engine) SaveDoc(ctx context.Context, r *Repo, id, title, body string) (*Doc, error) {
	title, body = clip(strings.ReplaceAll(title, "\n", " "), 200), strings.TrimSpace(body)
	switch {
	case title == "" || body == "":
		return nil, errors.New("a document needs a name and some text")
	case len(body) > maxDoc:
		return nil, fmt.Errorf("this text is too long: %d KB are the most. Split it", maxDoc/1000)
	case !utf8.ValidString(body) || strings.ContainsRune(body, 0):
		return nil, errors.New("only plain text or Markdown works here. Save the document as text first")
	}
	set := map[string]string{"title": title, "body": body, "state": "kept"}
	var o *Object
	var err error
	if id == "" {
		o, err = e.Create(ctx, r, Docs, "", "", set)
	} else {
		o, err = e.Append(ctx, r, Docs, id, "", set, nil)
	}
	if err != nil {
		return nil, err
	}
	e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	return docOf(o, false), nil
}

func (e *Engine) DropDoc(ctx context.Context, r *Repo, id string) error {
	_, err := e.Append(ctx, r, Docs, id, "", map[string]string{"state": "dropped", "body": ""}, nil)
	if err == nil {
		e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": id})
	}
	return err
}

func (e *Engine) Docs(ctx context.Context, r *Repo) ([]*Doc, error) {
	l, err := e.List(ctx, r, Docs, "", map[string]string{"state": "kept"})
	if err != nil {
		return nil, err
	}
	out := []*Doc{}
	for _, o := range l {
		out = append(out, docOf(o, false))
	}
	return out, nil
}

func (e *Engine) Doc(ctx context.Context, r *Repo, id string) (*Doc, error) {
	o, err := e.Get(ctx, r, Docs, strings.TrimPrefix(id, "doc:"))
	if err != nil {
		return nil, err
	}
	if o.Fields["state"] != "kept" {
		return nil, errors.New("this document was taken away")
	}
	return docOf(o, true), nil
}

// --- answers ---

type Ref struct {
	File string `json:"file"` // a path, or doc:N for a document
	Line int    `json:"line"`
	Note string `json:"note,omitempty"`

	Text  string `json:"text,omitempty"`  // the line as it was
	State string `json:"state,omitempty"` // same, moved, changed or gone. Worked out, never stored
	Now   int    `json:"now,omitempty"`   // its line today, when it moved
}

// Outdated is a description that says something else than the code does.
type Outdated struct {
	Ref
	Says string `json:"says"`
	But  string `json:"but"`
}

type Reply struct {
	ID       string     `json:"id"`
	Question string     `json:"question"`
	State    string     `json:"state"` // running, done or failed
	Text     string     `json:"text"`
	Refs     []Ref      `json:"refs"`
	Outdated []Outdated `json:"outdated"`
	Agent    string     `json:"agent"`
	Prev     string     `json:"prev,omitempty"`
	Cost     float64    `json:"cost_usd"`
	At       int64      `json:"at"`
	Commit   string     `json:"commit"`
	Stale    int        `json:"stale"` // places that changed since
	New      int        `json:"commits_since"`
}

// place reads files and documents as they were at a commit, each once.
type place struct {
	e    *Engine
	r    *Repo
	at   string
	have map[string][]string
}

func (p *place) lines(ctx context.Context, f string) ([]string, bool) {
	if l, ok := p.have[f]; ok {
		return l, l != nil
	}
	var s string
	var err error
	if id, ok := strings.CutPrefix(f, "doc:"); ok {
		var d *Doc
		if d, err = p.e.Doc(ctx, p.r, id); err == nil {
			s = d.Body
		}
	} else {
		var b []byte
		b, err = gitx.Git{Dir: p.r.Main}.Run(ctx, nil, nil, "show", p.at+":"+f)
		s = string(b)
	}
	var l []string
	if err == nil {
		l = strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	}
	p.have[f] = l
	return l, err == nil
}

func (p *place) check(ctx context.Context, x *Ref) error {
	x.File = strings.TrimPrefix(strings.TrimSpace(x.File), "./")
	l, ok := p.lines(ctx, x.File)
	if !ok {
		return fmt.Errorf("%s does not exist in this version of the project", x.File)
	}
	if x.Line < 1 || x.Line > len(l) {
		return fmt.Errorf("%s has %d lines, so there is no line %d", x.File, len(l), x.Line)
	}
	x.Text, x.Note = clip(l[x.Line-1], 300), clip(x.Note, 300)
	if x.Text == "" {
		return fmt.Errorf("line %d of %s is empty. Name the line that shows it", x.Line, x.File)
	}
	return nil
}

func (p *place) compare(ctx context.Context, x *Ref) {
	l, ok := p.lines(ctx, x.File)
	if !ok {
		x.State = "gone"
		return
	}
	if x.Line <= len(l) && clip(l[x.Line-1], 300) == x.Text {
		x.State = "same"
		return
	}
	at := 0
	for i, t := range l {
		if clip(t, 300) == x.Text && (at == 0 || abs(i+1-x.Line) < abs(at-x.Line)) {
			at = i + 1
		}
	}
	if x.State = "changed"; at > 0 && len(strings.TrimSpace(x.Text)) > 3 { // a lone bracket is found anywhere
		x.State, x.Now = "moved", at
	}
}

func abs(x int) int { return max(x, -x) }

// Answer takes the reply of an agent that Revlock started for a question. Every place it names has to be there.
func (e *Engine) GiveAnswer(ctx context.Context, r *Repo, session, text string, refs []Ref, old []Outdated) error {
	l, err := e.AgentRuns(ctx, r.ID, "id=? AND role='ask' AND state='running'", session)
	if err != nil {
		return err
	}
	if len(l) == 0 {
		return errors.New("only an agent that Revlock started for a question can give this")
	}
	a := l[0]
	if text = clip(text, 12000); text == "" {
		return errors.New("the answer is empty")
	}
	if len(refs) == 0 && len(old) == 0 {
		return errors.New("name the lines your answer rests on in refs. If the project does not say it, name the place where one would expect it")
	}
	if len(refs) > 30 || len(old) > 15 {
		return errors.New("that is too much. Name the places that matter most")
	}
	p := &place{e, r, a.Merge, map[string][]string{}}
	var bad []string
	for i := range refs {
		if err := p.check(ctx, &refs[i]); err != nil {
			bad = append(bad, err.Error())
		}
	}
	for i := range old {
		old[i].Says, old[i].But = clip(old[i].Says, 400), clip(old[i].But, 400)
		if err := p.check(ctx, &old[i].Ref); err != nil {
			bad = append(bad, err.Error())
		}
	}
	if len(bad) > 0 {
		return errors.New("Some places are wrong, so the answer was not taken. Look them up and give it again:\n- " + strings.Join(bad, "\n- "))
	}
	_, err = e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO answers(id,repo_id,at,text,refs,outdated,commit_sha) VALUES(?,?,?,?,?,?,?)`, a.ID, r.ID, time.Now().Unix(), text, jsonOf(nn(refs)), jsonOf(nn(old)), a.Merge)
	return err
}

// Replies lists the questions, newest first, and says of every place whether it still holds.
func (e *Engine) Replies(ctx context.Context, r *Repo, id string) ([]*Reply, error) {
	where, args := "role='ask'", []any{}
	if id != "" {
		where, args = where+" AND id=?", []any{id}
	}
	runs, err := e.AgentRuns(ctx, r.ID, where, args...)
	if err != nil {
		return nil, err
	}
	gone, err := e.settled(ctx, r, "answer")
	if err != nil {
		return nil, err
	}
	out := []*Reply{}
	_, tip, _ := r.target(ctx)
	now := &place{e, r, tip, map[string][]string{}}
	since := map[string]int{}
	for _, a := range runs {
		if gone[a.ID] != 0 || len(out) >= 30 {
			continue
		}
		x := &Reply{ID: a.ID, Question: a.Title, State: a.State, Agent: a.Agent, Prev: a.Prev, Cost: a.Cost, At: a.Started, Commit: a.Merge, Refs: []Ref{}, Outdated: []Outdated{}}
		var refs, old string
		if err := e.DB.QueryRowContext(ctx, `SELECT text,refs,outdated FROM answers WHERE id=? AND repo_id=?`, a.ID, r.ID).Scan(&x.Text, &refs, &old); err == nil {
			unJSON(refs, &x.Refs)
			unJSON(old, &x.Outdated)
			x.State = "done"
		} else if a.State != "running" {
			x.State, x.Text = "failed", a.Summary
		}
		for i := range x.Refs {
			now.compare(ctx, &x.Refs[i])
			if s := x.Refs[i].State; s == "changed" || s == "gone" {
				x.Stale++
			}
		}
		for i := range x.Outdated {
			now.compare(ctx, &x.Outdated[i].Ref)
		}
		if tip != "" && a.Merge != "" && a.Merge != tip {
			n, ok := since[a.Merge]
			if !ok {
				s, _ := r.G.Out(ctx, "rev-list", "--count", a.Merge+".."+tip)
				fmt.Sscan(s, &n)
				since[a.Merge] = n
			}
			x.New = n
		}
		out = append(out, x)
	}
	return out, nil
}

func (e *Engine) DropReply(ctx context.Context, r *Repo, id string) error {
	return e.settle(ctx, r, "answer", id)
}
