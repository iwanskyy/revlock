package engine

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

var states = map[string]bool{"triage": true, "todo": true, "in_progress": true, "in_review": true, "done": true}
var priorities = map[string]bool{"urgent": true, "high": true, "normal": true, "low": true}

// Clip shortens a text to n characters.
func Clip(s string, n int) string { return clip(s, n) }

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (e *Engine) IssueCreate(ctx context.Context, r *Repo, author, title, body, priority, source string) (*Object, error) {
	title = clip(strings.ReplaceAll(title, "\n", " "), 200)
	if title == "" {
		return nil, errors.New("title is required")
	}
	if priority == "" {
		priority = "normal"
	}
	if !priorities[priority] {
		return nil, errors.New("priority must be urgent, high, normal or low")
	}
	state := "todo"
	if source == "thought" {
		state = "triage" // written down in passing, so somebody still has to think about it
	}
	o, err := e.Create(ctx, r, Issues, author, "", map[string]string{"title": title, "body": clip(body, 20000), "priority": priority, "state": state, "source": source})
	if err == nil {
		e.publish("issue.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	}
	return o, err
}

func (e *Engine) IssueUpdate(ctx context.Context, r *Repo, author, id string, set map[string]string, comment string) (*Object, error) {
	if s, ok := set["state"]; ok && !states[s] {
		return nil, errors.New("state must be triage, todo, in_progress, in_review or done")
	}
	if p, ok := set["priority"]; ok && !priorities[p] {
		return nil, errors.New("priority must be urgent, high, normal or low")
	}
	if a, ok := set["assignee"]; ok {
		set["assignee"] = person(clip(strings.ReplaceAll(a, "\n", " "), 80))
	}
	for _, k := range []string{"due", "cycle"} {
		if v := set[k]; v != "" {
			if _, err := time.Parse(time.DateOnly, v); err != nil {
				return nil, errors.New("a date looks like 2027-01-31")
			}
		}
	}
	if v := set["estimate"]; v != "" && !slices.Contains([]string{"1", "2", "3", "5"}, v) {
		return nil, errors.New("the size must be 1, 2, 3 or 5")
	}
	var c *Comment
	if b := clip(comment, 20000); b != "" {
		c = &Comment{Body: b}
	}
	if len(set) == 0 && c == nil {
		return nil, errors.New("nothing to change")
	}
	o, err := e.Append(ctx, r, Issues, id, author, set, c)
	if err == nil {
		e.publish("issue.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
		if set["state"] == "done" && o.Fields["crash_fingerprint"] != "" {
			go e.CloudResolve(context.WithoutCancel(ctx), r, o.Fields["crash_fingerprint"])
		}
	}
	return o, err
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// IssueStart creates the fix branch and moves the issue to in_progress.
// It switches to the branch only when the working copy is clean.
func (e *Engine) IssueStart(ctx context.Context, r *Repo, author, id string) (*Object, bool, error) {
	o, err := e.Get(ctx, r, Issues, id)
	if err != nil {
		return nil, false, err
	}
	b := o.Fields["branch"]
	if b == "" {
		b = strings.Trim("fix/"+strings.ToLower(o.ID)+"-"+slug(o.Fields["title"], 40), "-")
	}
	if _, err := r.G.Commit(ctx, "refs/heads/"+b); err != nil {
		base := "HEAD"
		if r.Cfg != nil {
			if _, err := r.G.Commit(ctx, "refs/heads/"+r.Cfg.Project.DefaultBranch); err == nil {
				base = "refs/heads/" + r.Cfg.Project.DefaultBranch
			}
		}
		if _, err := r.G.Out(ctx, "branch", "--no-track", "--", b, base); err != nil {
			return nil, false, err
		}
	}
	switched := false
	if ch, err := r.G.Status(ctx); err == nil && len(ch) == 0 {
		_, err := r.G.Out(ctx, "switch", b)
		switched = err == nil
	}
	o, err = e.IssueUpdate(ctx, r, author, o.ID, map[string]string{"state": "in_progress", "branch": b}, "")
	return o, switched, err
}

func (e *Engine) PRCreate(ctx context.Context, r *Repo, author, title, source, target, summary, issue string) (*Object, error) {
	title = clip(strings.ReplaceAll(title, "\n", " "), 200)
	if source == "" {
		source = r.G.Branch(ctx)
	}
	if target == "" {
		target = "main"
		if r.Cfg != nil {
			target = r.Cfg.Project.DefaultBranch
		}
	}
	if title == "" || source == "" {
		return nil, errors.New("title and source branch are required")
	}
	if source == target {
		return nil, errors.New("source and target are the same branch")
	}
	for _, b := range []string{source, target} {
		if _, err := r.G.Commit(ctx, "refs/heads/"+b); err != nil {
			return nil, fmt.Errorf("branch %q does not exist", b)
		}
	}
	open, err := e.List(ctx, r, PRs, "", map[string]string{"state": "open", "source": source, "target": target})
	if err != nil {
		return nil, err
	}
	if len(open) > 0 {
		return nil, fmt.Errorf("PR #%s is already open for %s", open[0].ID, source)
	}
	var iss *Object
	if issue != "" {
		if iss, err = e.Get(ctx, r, Issues, issue); err != nil {
			return nil, err
		}
	} else if l, _ := e.List(ctx, r, Issues, "", map[string]string{"branch": source}); len(l) > 0 {
		iss = l[0]
	}
	set := map[string]string{"title": title, "summary": clip(summary, 20000), "source": source, "target": target, "state": "open"}
	if iss != nil {
		set["issue"] = iss.ID
	}
	o, err := e.Create(ctx, r, PRs, author, "", set)
	if err != nil {
		return nil, err
	}
	if iss != nil && iss.Fields["state"] != "done" {
		e.IssueUpdate(ctx, r, author, iss.ID, map[string]string{"state": "in_review", "pr": o.ID, "branch": source}, "")
	}
	e.publish("pr.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	return o, nil
}

func (e *Engine) PRComment(ctx context.Context, r *Repo, author, id, file string, line int, body string) (*Object, error) {
	body = clip(body, 20000)
	if body == "" {
		return nil, errors.New("comment is empty")
	}
	o, err := e.Get(ctx, r, PRs, id)
	if err != nil {
		return nil, err
	}
	sha, _ := r.G.Commit(ctx, "refs/heads/"+o.Fields["source"])
	o, err = e.Append(ctx, r, PRs, id, author, nil, &Comment{Body: body, File: file, Line: line, Commit: sha})
	if err == nil {
		e.publish("pr.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	}
	return o, err
}

func (e *Engine) PRClose(ctx context.Context, r *Repo, author, id string) (*Object, error) {
	o, err := e.Get(ctx, r, PRs, id)
	if err != nil {
		return nil, err
	}
	if o.Fields["state"] != "open" {
		return nil, fmt.Errorf("PR #%s is already %s", o.ID, o.Fields["state"])
	}
	return e.Append(ctx, r, PRs, id, author, map[string]string{"state": "closed"}, nil)
}

// PRAsk names the person whose review is wanted. An empty name takes the request back.
func (e *Engine) PRAsk(ctx context.Context, r *Repo, author, id, who string) (*Object, error) {
	o, err := e.Append(ctx, r, PRs, id, author, map[string]string{"reviewer": person(clip(strings.ReplaceAll(who, "\n", " "), 80))}, nil)
	if err == nil {
		e.publish("pr.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	}
	return o, err
}

type PRView struct {
	Knows []Knows  `json:"knows"` // who changed these files most
	Reads []string `json:"reads"` // order to read the files in: what others build on comes first
	Reach int      `json:"reach"` // files outside the change that could notice it
	Bare  []string `json:"bare"`  // changed files that no test reaches
	PR    *Object  `json:"pr"`
	Head  string   `json:"head"`
	Base  string   `json:"base"`
	Check string   `json:"check"`
	Diff  string   `json:"diff"`
}

func (e *Engine) prTips(ctx context.Context, r *Repo, o *Object) (head, base string, err error) {
	if o.Fields["state"] != "open" && o.Fields["base_sha"] != "" {
		return o.Fields["head_sha"], o.Fields["base_sha"], nil
	}
	find := func(b string) (string, error) {
		s, err := r.G.Commit(ctx, "refs/heads/"+b)
		if err != nil {
			s, err = r.G.Commit(ctx, "refs/remotes/revlock/"+b)
		}
		return s, err
	}
	if head, err = find(o.Fields["source"]); err != nil {
		return "", "", fmt.Errorf("branch %s is not available here", o.Fields["source"])
	}
	t, err := find(o.Fields["target"])
	if err != nil {
		return "", "", fmt.Errorf("branch %s is not available here", o.Fields["target"])
	}
	if base, err = r.G.Out(ctx, "merge-base", t, head); err != nil {
		return "", "", errors.New("the branches share no history")
	}
	return head, base, nil
}

func (e *Engine) PRRead(ctx context.Context, r *Repo, id string, max int) (*PRView, error) {
	o, err := e.Get(ctx, r, PRs, id)
	if err != nil {
		return nil, err
	}
	v := &PRView{PR: o, Check: "NONE", Knows: []Knows{}, Reads: []string{}, Bare: []string{}}
	if v.Head, v.Base, err = e.prTips(ctx, r, o); err != nil {
		v.Diff = "(" + err.Error() + ")"
		return v, nil
	}
	v.Check = e.checkState(ctx, r, v.Head)
	if v.Diff, err = e.Diff(ctx, r, DiffOpts{Base: v.Base, Target: v.Head, MaxBytes: max}); err != nil {
		return nil, err
	}
	return v, e.guide(ctx, r, v)
}

// guide helps a reviewer start: what to read first, who knows it, and how far it reaches.
func (e *Engine) guide(ctx context.Context, r *Repo, v *PRView) error {
	out, err := r.G.Run(ctx, nil, nil, "diff", "--name-only", "-z", v.Base, v.Head)
	if err != nil {
		return err
	}
	b, err := e.Brain(ctx, r)
	if err != nil {
		return err
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	near := b.reach(files...)
	v.Reach, v.Knows = len(near), b.knows(files...)
	rank := map[string]int{}
	for _, f := range files {
		x := b.Files[f]
		switch {
		case x == nil:
			rank[f] = 900
			continue
		case x.Test:
			rank[f] = 500
			continue
		}
		for _, u := range x.UsedBy { // each changed file that builds on this one moves it up
			if has(files, u) && !b.Files[u].Test {
				rank[f]--
			}
		}
		tested := false
		for n := range b.reach(f) {
			tested = tested || b.Files[n].Test
		}
		if l := langs[path.Ext(f)]; !tested && l != "doc" && l != "web" && l != "text" && l != "sql" {
			v.Bare = append(v.Bare, f)
		}
	}
	sort.SliceStable(files, func(i, j int) bool { return rank[files[i]] < rank[files[j]] })
	v.Reads = append(v.Reads, files...)
	return nil
}

// PRMerge creates the merge commit without a checkout, then moves the target branch.
func (e *Engine) PRMerge(ctx context.Context, r *Repo, author, id string) (*Object, error) {
	o, err := e.Get(ctx, r, PRs, id)
	if err != nil {
		return nil, err
	}
	if o.Fields["state"] != "open" {
		return nil, fmt.Errorf("PR #%s is already %s", o.ID, o.Fields["state"])
	}
	head, base, err := e.prTips(ctx, r, o)
	if err != nil {
		return nil, err
	}
	tref := "refs/heads/" + o.Fields["target"]
	tip, err := r.G.Commit(ctx, tref)
	if err != nil {
		return nil, fmt.Errorf("branch %s does not exist here", o.Fields["target"])
	}
	if head == base {
		return nil, errors.New("nothing to merge")
	}
	m := ""
	// A lane that was already merged and checked on exactly these two commits lands as that same commit, signature included.
	if l, _ := e.List(ctx, r, Lanes, "", map[string]string{"branch": o.Fields["source"], "state": laneReady, "onto": tip, "head": head}); len(l) > 0 && r.G.Has(ctx, l[0].Fields["merge"]) {
		m = l[0].Fields["merge"]
	}
	if m == "" {
		tree, files, err := mergeTree(ctx, r.G, tip, head)
		if err != nil {
			return nil, err
		}
		if len(files) > 0 {
			return nil, fmt.Errorf("merge conflict in %s: merge %s into %s first", strings.Join(files, ", "), o.Fields["target"], o.Fields["source"])
		}
		b, err := r.G.Run(ctx, nil, r.G.Identity(ctx), "commit-tree", tree, "-p", tip, "-p", head, "-m", fmt.Sprintf("Merge #%s: %s", o.ID, o.Fields["title"]))
		if err != nil {
			return nil, err
		}
		m = strings.TrimSpace(string(b))
	}
	if err := r.moveBranch(ctx, o.Fields["target"], m, tip); err != nil {
		return nil, err
	}
	o, err = e.Append(ctx, r, PRs, id, author, map[string]string{"state": "merged", "merge_sha": m, "head_sha": head, "base_sha": base}, nil)
	if err == nil {
		e.landed(ctx, r, o)
		e.CloseMerged(ctx, r)
		e.publish("pr.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	}
	return o, err
}

// inMain says for each issue whose change was merged into the main branch that it is there.
func (e *Engine) inMain(ctx context.Context, r *Repo, l []*Object) (out []*Object, err error) {
	var prs map[string]*Object
	main := "main"
	if r.Cfg != nil {
		main = r.Cfg.Project.DefaultBranch
	}
	for _, o := range l {
		if o.Fields["state"] != "in_review" || o.Fields["pr"] == "" {
			continue
		}
		if prs == nil {
			prs = map[string]*Object{}
			m, err := e.List(ctx, r, PRs, "", map[string]string{"state": "merged"})
			if err != nil {
				return nil, err
			}
			for _, p := range m {
				prs[p.ID] = p
			}
		}
		if p := prs[o.Fields["pr"]]; p != nil && p.Fields["target"] == main {
			out = append(out, o)
		}
	}
	return out, nil
}

// Issues lists issues and marks with in_main those that are in the main code and wait for a release.
func (e *Engine) Issues(ctx context.Context, r *Repo, q string, where map[string]string) ([]*Object, error) {
	l, err := e.List(ctx, r, Issues, q, where)
	if err != nil {
		return nil, err
	}
	in, err := e.inMain(ctx, r, l)
	for _, o := range in {
		o.Fields["in_main"] = "1"
	}
	return l, err
}

// CloseMerged marks issues as done once their change is in the main code. A project that releases from here
// waits for the release instead, and a crash waits until somebody says that it is gone.
func (e *Engine) CloseMerged(ctx context.Context, r *Repo) {
	if r.Cfg != nil && len(r.Cfg.Deploy) > 0 {
		return
	}
	l, err := e.List(ctx, r, Issues, "", map[string]string{"state": "in_review"})
	if err != nil || len(l) == 0 {
		return
	}
	in, _ := e.inMain(ctx, r, l)
	for _, o := range in {
		if o.Fields["source"] != "crash" {
			e.IssueUpdate(ctx, r, "revlock", o.ID, map[string]string{"state": "done"}, "")
		}
	}
}
