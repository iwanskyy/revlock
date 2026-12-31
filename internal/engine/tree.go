package engine

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The feature tree says what the product is for, and what every part of the code is there to serve.
// The purpose, the names and the roles come from people and agents. How much really rests on a feature is measured
// from the code, so the tree can object when the two disagree.

const Features = "features"

var roles = map[string]int{"core": 0, "key": 1, "support": 2, "side": 3}

type FeatureOpts struct {
	ID, Title, About, Role, Parent, State string
	Files                                 []string
}

// PlaceFeature adds a feature or changes one. What a person decided about a role, an agent cannot overrule.
func (e *Engine) PlaceFeature(ctx context.Context, r *Repo, agent string, o FeatureOpts) (*Object, error) {
	unlock, err := e.lock(ctx, r, "features")
	if err != nil {
		return nil, err
	}
	defer unlock()
	all, err := e.List(ctx, r, Features, "", map[string]string{"state": ""})
	if err != nil {
		return nil, err
	}
	live := map[string]*Object{}
	var core, cur *Object
	for _, x := range all {
		if x.Fields["state"] == "dropped" {
			continue
		}
		live[x.ID] = x
		if x.Fields["role"] == "core" {
			core = x
		}
		if o.ID == x.ID || (o.ID == "" && strings.EqualFold(x.Fields["title"], strings.TrimSpace(o.Title))) {
			cur = x
		}
	}
	if o.ID != "" && cur == nil {
		return nil, fmt.Errorf("feature %s not found", o.ID)
	}
	set := map[string]string{}
	if t := clip(strings.ReplaceAll(o.Title, "\n", " "), 80); t != "" {
		set["title"] = t
	}
	if t := clip(o.About, 1000); t != "" {
		set["about"] = t
	}
	if o.State != "" {
		if o.State != "planned" && o.State != "live" && o.State != "dropped" {
			return nil, errors.New("state must be planned, live or dropped")
		}
		set["state"] = o.State
	}
	if o.Role != "" {
		if _, ok := roles[o.Role]; !ok {
			return nil, errors.New("role must be core, key, support or side")
		}
		set["role"] = o.Role
	} else if cur == nil {
		return nil, errors.New("role is required: core, key, support or side")
	}
	if o.Role == "core" && core != nil && (cur == nil || cur.ID != core.ID) {
		return nil, fmt.Errorf("the core is already %q (feature %s): a product has one", core.Fields["title"], core.ID)
	}
	if o.Parent != "" {
		p := strings.TrimPrefix(o.Parent, "#")
		if live[p] == nil {
			for id, x := range live {
				if strings.EqualFold(x.Fields["title"], o.Parent) {
					p = id
				}
			}
		}
		if live[p] == nil {
			return nil, fmt.Errorf("parent %q is not in the tree", o.Parent)
		}
		for up, n := p, 0; up != "" && n < 50; n++ {
			if cur != nil && up == cur.ID {
				return nil, errors.New("a feature cannot sit under itself")
			}
			if live[up] == nil {
				break
			}
			up = live[up].Fields["parent"]
		}
		set["parent"] = p
	}
	if len(o.Files) > 0 {
		f := []string{}
		for _, x := range o.Files {
			x = path.Clean(filepath.ToSlash(strings.TrimPrefix(x, r.Path+"/")))
			if x != "." && !strings.HasPrefix(x, "../") && !has(f, x) {
				f = append(f, x)
			}
		}
		sort.Strings(f)
		set["files"] = strings.Join(f, "\n")
	}
	var out *Object
	if cur == nil {
		if set["title"] == "" {
			return nil, errors.New("title is required")
		}
		if set["parent"] == "" && set["role"] != "core" && core != nil {
			set["parent"] = core.ID
		}
		if set["state"] == "" {
			set["state"] = "live"
		}
		if agent == "" {
			set["fixed"] = "1"
		}
		out, err = e.Create(ctx, r, Features, agent, "", set)
	} else {
		if agent != "" && cur.Fields["fixed"] == "1" && ((set["role"] != "" && set["role"] != cur.Fields["role"]) || set["state"] == "dropped") {
			return nil, fmt.Errorf("a person decided that %q is %s: leave that as it is, or ask them", cur.Fields["title"], cur.Fields["role"])
		}
		if agent == "" && set["role"] != "" {
			set["fixed"] = "1"
		}
		if set["role"] == "core" {
			set["parent"] = ""
		}
		for k, v := range set {
			if cur.Fields[k] == v {
				delete(set, k)
			}
		}
		if len(set) == 0 {
			return cur, nil
		}
		out, err = e.Append(ctx, r, Features, cur.ID, agent, set, nil)
	}
	if err == nil {
		e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": out.ID})
	}
	return out, err
}

type Feature struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	About   string   `json:"about,omitempty"`
	Role    string   `json:"role"` // "" = found by folder, nobody has placed it yet
	Parent  string   `json:"parent"`
	State   string   `json:"state"`
	By      string   `json:"by"`
	Fixed   bool     `json:"fixed"`
	Paths   []string `json:"paths"`
	Files   []string `json:"files"`
	Lines   int      `json:"lines"`
	Tested  int      `json:"tested"` // percent of its code files that some test reaches
	Work    int      `json:"work"`   // commits in the last 14 days
	Born    int64    `json:"born"`
	Last    int64    `json:"last"`
	BuildOn []string `json:"builds_on"`
	Carries []string `json:"carries"` // features that build on this one
	Issues  []string `json:"issues"`
	Crashes int      `json:"crashes"`
	Lanes   []string `json:"lanes"`
	Doubt   string   `json:"doubt,omitempty"`
}

type Tree struct {
	Features []*Feature     `json:"features"`
	Guessed  bool           `json:"guessed"`
	Unplaced []string       `json:"unplaced"`
	Focus    map[string]int `json:"focus"` // share of recent work by role, in percent
	Advice   []string       `json:"advice"`
	Prompt   string         `json:"prompt"`
}

const treePrompt = `Set up the feature tree of this project with the Revlock MCP tools.
1. Read the README and the entry points, and use brain_ask to find your way.
2. Call brain_feature once with role "core": the one thing this product is for, in the words of its users (for example "Send documents"), not a technical layer.
3. Then add the features that serve it. role "key" = the product is pointless without it, "support" = other features build on it, "side" = nice to have. Give each one its files or folders, a sentence on what it does, and its parent.
4. Stop when brain_tree lists no unplaced code files that matter. Between 5 and 20 features is usually right.`

func (t *Tree) by(id string) *Feature {
	for _, f := range t.Features {
		if f.ID == id {
			return f
		}
	}
	return nil
}

func code(p string) bool {
	switch langs[strings.ToLower(path.Ext(p))] {
	case "doc", "text", "":
		return false
	}
	return true
}

// owner finds the feature a file belongs to: the one that names the longest path to it.
func (t *Tree) owner(p string) *Feature {
	var best *Feature
	n := -1
	for _, f := range t.Features {
		for _, x := range f.Paths {
			if len(x) > n && covers([]string{x}, p) {
				best, n = f, len(x)
			}
		}
	}
	return best
}

func (e *Engine) Tree(ctx context.Context, r *Repo) (*Tree, error) {
	b, err := e.shown(ctx, r)
	if err != nil {
		return nil, err
	}
	objs, err := e.List(ctx, r, Features, "", nil)
	if err != nil {
		return nil, err
	}
	t := &Tree{Features: []*Feature{}, Unplaced: []string{}, Focus: map[string]int{}, Advice: []string{}, Prompt: treePrompt}
	hasCore := false
	for _, o := range objs {
		f := o.Fields
		if f["state"] == "dropped" {
			continue
		}
		hasCore = hasCore || f["role"] == "core"
		t.Features = append(t.Features, &Feature{ID: o.ID, Title: f["title"], About: f["about"], Role: f["role"], Parent: f["parent"], State: f["state"], By: o.Author, Fixed: f["fixed"] == "1", Paths: lines(f["files"])})
	}
	if len(t.Features) == 0 {
		t.guess(r.Name, b)
	}
	root := ""
	for _, f := range t.Features {
		if f.Role == "core" {
			root = f.ID
		}
	}
	for _, f := range t.Features { // a parent that was dropped, or never given
		if f.ID != root && t.by(f.Parent) == nil {
			f.Parent = root
		}
		f.Files, f.BuildOn, f.Carries, f.Issues, f.Lanes = []string{}, []string{}, []string{}, []string{}, []string{}
	}
	in := map[string]*Feature{}
	for n, x := range b.Files {
		f := t.owner(n)
		if f == nil {
			if code(n) && !x.Test {
				t.Unplaced = append(t.Unplaced, n)
			}
			continue
		}
		in[n] = f
		f.Files = append(f.Files, n)
		f.Lines += x.Lines
		f.Last = max(f.Last, x.Last)
		if x.First > 0 && (f.Born == 0 || x.First < f.Born) {
			f.Born = x.First
		}
	}
	sort.Strings(t.Unplaced)
	tested := map[string]bool{}
	for n, x := range b.Files {
		if x.Test { // walk down from each test: everything below it is reached
			q := []string{n}
			for len(q) > 0 {
				c := q[0]
				q = q[1:]
				for _, u := range b.Files[c].Uses {
					if !tested[u] {
						tested[u] = true
						q = append(q, u)
					}
				}
			}
		}
	}
	total, week := 0, map[string]int{}
	h, err := e.history(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, c := range h.recent {
		seen := map[string]bool{}
		for _, n := range c {
			if f := in[n]; f != nil && !seen[f.ID] {
				seen[f.ID] = true
				f.Work++
				week[f.Role]++
				total++
			}
		}
	}
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	for _, o := range iss {
		if o.Fields["state"] == "done" {
			continue
		}
		f := t.by(o.Fields["feature"])
		if f == nil {
			for _, m := range b.mentions(o) {
				if f = in[m]; f != nil {
					break
				}
			}
		}
		if f != nil {
			f.Issues = append(f.Issues, o.ID)
			if o.Fields["source"] == "crash" {
				f.Crashes++
			}
		}
	}
	lanes, err := e.Lanes(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, l := range lanes {
		if !l.Active() {
			continue
		}
		on := l.Files
		if len(on) == 0 {
			on = l.Areas
		}
		for _, n := range on {
			f := in[n]
			if f == nil {
				f = t.owner(n)
			}
			if f != nil && !has(f.Lanes, l.ID) {
				f.Lanes = append(f.Lanes, l.ID)
			}
		}
	}
	for _, f := range t.Features {
		sort.Strings(f.Files)
		n, ok := 0, 0
		for _, x := range f.Files {
			if b.Files[x].Test {
				continue
			}
			if l := langs[path.Ext(x)]; code(x) && l != "web" && l != "sql" {
				n++
				if tested[x] {
					ok++
				}
			}
			for _, u := range b.Files[x].Uses {
				if g := in[u]; g != nil && g != f {
					if !has(f.BuildOn, g.ID) {
						f.BuildOn = append(f.BuildOn, g.ID)
					}
					if !has(g.Carries, f.ID) {
						g.Carries = append(g.Carries, f.ID)
					}
				}
			}
		}
		f.Tested = -1
		if n > 0 {
			f.Tested = ok * 100 / n
		}
	}
	names := func(ids []string) string {
		var l []string
		for _, i := range ids {
			l = append(l, t.by(i).Title)
		}
		return strings.Join(l, ", ")
	}
	for _, f := range t.Features {
		sort.Strings(f.BuildOn)
		sort.Strings(f.Carries)
		var big []string
		for _, i := range f.Carries {
			if g := t.by(i); g.Role == "core" || g.Role == "key" {
				big = append(big, i)
			}
		}
		if f.Role == "side" && len(big) > 0 {
			f.Doubt = "Marked as a side feature, yet " + names(big) + " build on it."
		} else if (f.Role == "core" || f.Role == "key") && f.Tested >= 0 && f.Tested < 50 {
			f.Doubt = fmt.Sprintf("Matters a lot, yet tests reach only %d%% of its files.", f.Tested)
		}
	}
	sort.SliceStable(t.Features, func(i, j int) bool {
		a, b := t.Features[i], t.Features[j]
		if roles[a.Role] != roles[b.Role] {
			return roles[a.Role] < roles[b.Role]
		}
		if a.Born != b.Born {
			return a.Born < b.Born
		}
		return a.Title < b.Title
	})
	if total > 0 && !t.Guessed {
		for k, n := range week {
			t.Focus[k] = (n*100 + total/2) / total
		}
		if total >= 8 && t.Focus["side"] > 50 {
			t.Advice = append(t.Advice, fmt.Sprintf("%d%% of the last two weeks went into side features.", t.Focus["side"]))
		}
	}
	if !t.Guessed && !hasCore {
		t.Advice = append(t.Advice, "Nothing is marked as the core yet, so it is not clear what all this serves.")
	}
	return t, nil
}

// guess draws a first tree from the folders, so there is something to look at before anybody names it.
func (t *Tree) guess(name string, b *Brain) {
	t.Guessed = true
	size := map[string]int{}
	for n, f := range b.Files {
		if code(n) && !f.Test {
			size[f.Area] += f.Lines
		}
	}
	var l []string
	for a := range size {
		l = append(l, a)
	}
	sort.Slice(l, func(i, j int) bool {
		if size[l[i]] != size[l[j]] {
			return size[l[i]] > size[l[j]]
		}
		return l[i] < l[j]
	})
	t.Features = append(t.Features, &Feature{ID: "root", Title: name, State: "live", Paths: []string{}})
	for _, a := range l[:min(len(l), 14)] {
		p := []string{a}
		if a == "root" {
			p = nil
			for n := range b.Files {
				if !strings.Contains(n, "/") {
					p = append(p, n)
				}
			}
		}
		t.Features = append(t.Features, &Feature{ID: "area:" + a, Title: a, Parent: "root", State: "live", Paths: p})
	}
}

// Text prints the tree for an agent.
func (t *Tree) Text() string {
	var b strings.Builder
	if t.Guessed {
		b.WriteString("Nobody has described this product yet. The parts below are only its folders.\n\n" + t.Prompt + "\n\n")
	}
	seen := map[string]bool{}
	var walk func(f *Feature, deep int)
	walk = func(f *Feature, deep int) {
		if seen[f.ID] {
			return
		}
		seen[f.ID] = true
		role := f.Role
		if role == "" {
			role = "folder"
		}
		fmt.Fprintf(&b, "%s%s [%s, feature %s] %d files", strings.Repeat("  ", deep), f.Title, role, f.ID, len(f.Files))
		if n := len(f.Carries); n > 0 {
			fmt.Fprintf(&b, ", %d features build on it", n)
		}
		if f.State == "planned" {
			b.WriteString(", planned")
		}
		b.WriteString("\n")
		in := strings.Repeat("  ", deep+1)
		if f.About != "" {
			fmt.Fprintf(&b, "%s%s\n", in, strings.ReplaceAll(f.About, "\n", " "))
		}
		if len(f.Paths) > 0 && !t.Guessed {
			fmt.Fprintf(&b, "%s%s\n", in, strings.Join(f.Paths[:min(len(f.Paths), 6)], ", "))
		}
		if f.Doubt != "" {
			fmt.Fprintf(&b, "%s! %s\n", in, f.Doubt)
		}
		for _, x := range t.Features {
			if x.Parent == f.ID {
				walk(x, deep+1)
			}
		}
	}
	for _, f := range t.Features {
		if t.by(f.Parent) == nil {
			walk(f, 0)
		}
	}
	for _, a := range t.Advice {
		fmt.Fprintf(&b, "! %s\n", a)
	}
	if n := len(t.Unplaced); n > 0 {
		fmt.Fprintf(&b, "\n%d code files belong to no feature: %s\n", n, strings.Join(t.Unplaced[:min(n, 15)], ", "))
	}
	return b.String()
}

// Homeless returns the files of a lane that no feature claims. An empty tree asks for nothing.
func (e *Engine) Homeless(ctx context.Context, r *Repo, files []string) []string {
	objs, err := e.List(ctx, r, Features, "", nil)
	if err != nil {
		return nil
	}
	t := &Tree{}
	for _, o := range objs {
		if o.Fields["state"] != "dropped" {
			t.Features = append(t.Features, &Feature{ID: o.ID, Paths: lines(o.Fields["files"])})
		}
	}
	var out []string
	for _, f := range files {
		if len(t.Features) > 0 && code(f) && !isTest(f) && t.owner(f) == nil {
			out = append(out, f)
		}
	}
	return out
}

const recentWork = 14 * 24 * time.Hour
