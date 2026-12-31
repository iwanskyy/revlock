package engine

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Warning is something a change may break. Every one rests on something that was counted or found, never on a guess.
type Warning struct {
	Kind  string   `json:"kind"` // contract, gone, hole, danger, together, untested, past
	File  string   `json:"file"`
	Name  string   `json:"name,omitempty"` // the declaration, or the other file
	Was   string   `json:"was,omitempty"`
	Now   string   `json:"now,omitempty"`
	At    []string `json:"at,omitempty"`
	Times int      `json:"times,omitempty"`
	Of    int      `json:"of,omitempty"`
}

// Outlook is what a change may break and what speaks for it, before it goes in.
type Outlook struct {
	Head  string    `json:"head"`
	Watch []Warning `json:"watch"`
	Tests int       `json:"tests"` // tests that reach what it changes
	Added int       `json:"added"` // tests it brings or changes itself
	Files int       `json:"files"`
}

func readOutlook(s string) *Outlook {
	o := &Outlook{}
	if s == "" || unJSON(s, o) != nil {
		return nil
	}
	return o
}

func (w Warning) Text() string {
	switch w.Kind {
	case "gone":
		return fmt.Sprintf("%s is gone from %s but still used at %s", w.Name, w.File, strings.Join(w.At, ", "))
	case "contract":
		return fmt.Sprintf("%s in %s is now %s. Not adjusted yet: %s", w.Name, w.File, w.Now, strings.Join(w.At, ", "))
	case "together":
		return fmt.Sprintf("%s usually changes together with %s (%d of %d times), and that one is not in this change", w.File, w.Name, w.Times, w.Of)
	case "untested":
		return "no test reaches " + w.File
	case "past":
		return fmt.Sprintf("%d of %d earlier pieces of work on %s needed a correction, last: %s", w.Times, w.Of, w.File, w.Name)
	case "danger":
		return fmt.Sprintf("%s:%d: %s: %s How to close it: %s", w.File, w.Times, w.Name, w.Now, w.Was)
	case "hole":
		return fmt.Sprintf("%s:%d: %s: %s", w.File, w.Times, HoleText(w.Name), w.Now)
	}
	return w.Kind
}

// HoleText says in plain words what can get out there.
func HoleText(kind string) string {
	switch kind {
	case "file":
		return "a file with keys is part of the project"
	case "public":
		return "this name puts a secret into the page that every visitor gets"
	case "printed":
		return "a secret is written to the log"
	case "inject":
		return "a stranger's text runs as a command in this workflow"
	case "target":
		return "this workflow runs a stranger's code with your keys"
	case "robot":
		return "an AI in this workflow obeys anybody"
	}
	return kind
}

func (o *Outlook) Text() string {
	var b strings.Builder
	if len(o.Watch) == 0 {
		b.WriteString("Nothing found that this change is likely to break.\n")
	} else {
		b.WriteString("This change may break something. Look at these places first:\n")
		for _, w := range o.Watch {
			b.WriteString("- " + w.Text() + "\n")
		}
	}
	if o.Tests > 0 || o.Added > 0 {
		fmt.Fprintf(&b, "Speaks for it: %d tests reach what it changes, %d of its files are tests.\n", o.Tests, o.Added)
	}
	return b.String()
}

// Foresee compares two commits and says what the step from one to the other may break. b is the project as it is on disk,
// so the use of a changed declaration is looked up in the new commit itself.
func (e *Engine) Foresee(ctx context.Context, r *Repo, from, to, self string) (*Outlook, error) {
	out, err := r.G.Run(ctx, nil, nil, "diff", "--no-renames", "--name-only", "-z", from, to)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" && !generated.MatchString(f) {
			files = append(files, f)
		}
	}
	o := &Outlook{Head: to, Watch: []Warning{}, Files: len(files)}
	if len(files) == 0 {
		return o, nil
	}
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil, err
	}
	// What was declared before and is used in files this change leaves alone.
	con, err := r.changedContracts(ctx, from, to, files)
	if err != nil {
		return nil, err
	}
	var others []string
	for n := range b.reach(files...) {
		if !slices.Contains(files, n) {
			others = append(others, n)
		}
	}
	sort.Strings(others)
	use, err := r.uses(ctx, b, to, others, con)
	if err != nil {
		return nil, err
	}
	for _, u := range use {
		k := "contract"
		if u.Now == "" {
			k = "gone"
		}
		o.Watch = append(o.Watch, Warning{Kind: k, File: u.File, Name: u.Name, Was: clip(u.Was, 160), Now: clip(u.Now, 160), At: u.At})
	}
	hs, err := r.newHoles(ctx, from, to)
	if err != nil {
		return nil, err
	}
	for _, h := range hs[:min(len(hs), 5)] {
		o.Watch = append(o.Watch, Warning{Kind: "hole", File: h.Path, Name: h.Kind, Now: h.Text, Times: h.Line})
	}
	ds, err := e.newDangers(ctx, r, from, to, files)
	if err != nil {
		return nil, err
	}
	for _, d := range ds[:min(len(ds), 5)] {
		o.Watch = append(o.Watch, Warning{Kind: "danger", File: d.Path, Name: d.Name, Now: clip(d.Text, 160), Was: d.Fix, Times: d.Line})
	}
	tests := map[string]bool{}
	var bare []Warning
	pairs := map[string]bool{}
	var pair []Warning
	for _, f := range files {
		if isTest(f) {
			o.Added++
			continue
		}
		x := b.Files[f]
		if x == nil {
			continue
		}
		t := b.testsOf(f)
		for _, n := range t {
			tests[n] = true
		}
		if len(t) == 0 && len(x.UsedBy) > 0 && codeFile(f) {
			bare = append(bare, Warning{Kind: "untested", File: f, Times: len(x.UsedBy)})
		}
		for _, p := range b.together(f) {
			// Often enough to be a habit, and not already told from the other side.
			if p.Of >= 4 && p.Times*10 >= p.Of*6 && !slices.Contains(files, p.Path) && !pairs[p.Path] {
				pairs[p.Path] = true
				pair = append(pair, Warning{Kind: "together", File: f, Name: p.Path, Times: p.Times, Of: p.Of})
			}
		}
	}
	o.Tests = len(tests)
	most := func(l []Warning, n int, less func(a, b Warning) bool) {
		sort.SliceStable(l, func(i, j int) bool { return less(l[i], l[j]) })
		o.Watch = append(o.Watch, l[:min(len(l), n)]...)
	}
	most(pair, 3, func(a, b Warning) bool { return a.Times*b.Of > b.Times*a.Of })
	old, err := e.stumbles(ctx, r, files, self)
	if err != nil {
		return nil, err
	}
	most(old, 2, func(a, b Warning) bool { return a.Times > b.Times })
	most(bare, 2, func(a, b Warning) bool { return a.Times > b.Times })
	return o, nil
}

func codeFile(f string) bool { return hasTests[strings.ToLower(f[strings.LastIndexByte(f, '.')+1:])] }

var hasTests = map[string]bool{"go": true, "ts": true, "tsx": true, "js": true, "jsx": true, "mjs": true, "py": true, "rs": true}

// stumbles counts, file by file, how often earlier work there had to be corrected.
func (e *Engine) stumbles(ctx context.Context, r *Repo, files []string, self string) ([]Warning, error) {
	l, err := e.List(ctx, r, Lanes, "", nil)
	if err != nil {
		return nil, err
	}
	keys, err := e.Trusted(ctx, r)
	if err != nil {
		return nil, err
	}
	by := map[string]*Warning{}
	for _, x := range l { // newest first
		f := x.Fields
		if x.ID == self || f["state"] != laneLanded && f["state"] != laneDropped {
			continue
		}
		bad := !right(e, f, keys)
		for _, n := range lines(f["files"]) {
			if !slices.Contains(files, n) {
				continue
			}
			w := by[n]
			if w == nil {
				w = &Warning{Kind: "past", File: n}
				by[n] = w
			}
			if w.Of++; bad {
				if w.Times++; w.Name == "" {
					if t := troubles(f["trouble"]); len(t) > 0 {
						w.Name = clip(strings.SplitN(t[len(t)-1].Text, "\n", 2)[0], 120)
					} else {
						w.Name = f["title"]
					}
				}
			}
		}
	}
	var out []Warning
	for _, w := range by {
		if w.Times >= 2 && w.Times*2 >= w.Of {
			out = append(out, *w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out, nil
}

// LaneOutlook looks at a lane as it is right now, edits that are not committed included.
func (e *Engine) LaneOutlook(ctx context.Context, r *Repo) (*Outlook, error) {
	l, err := e.LaneAt(ctx, r)
	if err != nil {
		return nil, err
	}
	_, tip, err := r.target(ctx)
	if err != nil {
		return nil, err
	}
	base, err := r.G.Out(ctx, "merge-base", tip, l.Head)
	if err != nil {
		return nil, err
	}
	return e.Foresee(ctx, r, strings.TrimSpace(base), l.snap, l.ID)
}
