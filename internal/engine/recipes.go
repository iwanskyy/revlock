package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A recipe is a way of doing something that worked here before, written down so that it can be repeated. Revlock drafts one
// from finished work, an agent may propose one, and it counts only after the person has kept it.

const Recipes = "recipes"

type Recipe struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	When   string   `json:"when"`
	Steps  string   `json:"steps"`
	Points []string `json:"points"`
	Files  []string `json:"files"`
	State  string   `json:"state"` // proposed, kept or dropped
	By     string   `json:"by"`
	From   string   `json:"from,omitempty"` // the lane it was drawn from
	Why    string   `json:"why,omitempty"`  // only for an idea of Revlock's own
	Uses   int      `json:"uses"`
	Clean  int      `json:"clean"` // right the first time
	At     string   `json:"at,omitempty"`
}

func recipeOf(o *Object) *Recipe {
	f := o.Fields
	return &Recipe{ID: o.ID, Title: f["title"], When: f["when"], Steps: f["body"], Points: nn(lines(f["points"])), Files: nn(lines(f["files"])), State: f["state"], By: f["by"], From: f["from"], At: o.UpdatedAt}
}

// Text is what an agent gets that follows the recipe.
func (x *Recipe) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Recipe %s: %s\n", x.ID, x.Title)
	if x.When != "" {
		b.WriteString("For: " + x.When + "\n")
	}
	b.WriteString("\n" + x.Steps + "\n")
	if len(x.Points) > 0 {
		b.WriteString("\nWhat must work at the end:\n- " + strings.Join(x.Points, "\n- ") + "\n")
	}
	if len(x.Files) > 0 {
		b.WriteString("\nWhat it usually changes: " + strings.Join(x.Files, ", ") + "\n")
	}
	return b.String()
}

func (x *Recipe) clean() error {
	x.Title, x.When, x.Steps = clip(strings.ReplaceAll(x.Title, "\n", " "), 160), clip(strings.ReplaceAll(x.When, "\n", " "), 300), clip(x.Steps, 8000)
	x.Points = lines(cleanPoints(strings.Join(x.Points, "\n")))
	var fs []string
	for _, f := range x.Files {
		if f = clip(strings.Trim(strings.TrimPrefix(strings.TrimSpace(f), "./"), "/"), 300); f != "" && !strings.Contains(f, "..") && !has(fs, f) && len(fs) < 20 {
			fs = append(fs, f)
		}
	}
	x.Files = fs
	if x.Title == "" || x.Steps == "" {
		return errors.New("a recipe needs a name and the steps")
	}
	return nil
}

func (x *Recipe) fields() map[string]string {
	return map[string]string{"title": x.Title, "when": x.When, "body": x.Steps, "points": strings.Join(x.Points, "\n"), "files": strings.Join(x.Files, "\n")}
}

// ProposeRecipe files what an agent suggests. Nobody follows it before the person has kept it.
func (e *Engine) ProposeRecipe(ctx context.Context, r *Repo, author string, x Recipe) (*Recipe, error) {
	if err := x.clean(); err != nil {
		return nil, err
	}
	all, err := e.List(ctx, r, Recipes, "", nil)
	if err != nil {
		return nil, err
	}
	open := 0
	for _, o := range all {
		if strings.EqualFold(o.Fields["title"], x.Title) && o.Fields["state"] != "dropped" {
			return nil, fmt.Errorf("recipe %s is called that already", o.ID)
		}
		if o.Fields["state"] == "proposed" {
			open++
		}
	}
	if open >= 10 {
		return nil, errors.New("ten proposals wait for the person already")
	}
	set := x.fields()
	set["state"], set["by"], set["from"] = "proposed", author, x.From
	o, err := e.Create(ctx, r, Recipes, author, "", set)
	if err != nil {
		return nil, err
	}
	e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	return recipeOf(o), nil
}

// KeepRecipe is the person's word: a new one, a proposal as it is, or either with changes.
func (e *Engine) KeepRecipe(ctx context.Context, r *Repo, x Recipe) (*Recipe, error) {
	if err := x.clean(); err != nil {
		return nil, err
	}
	set := x.fields()
	set["state"] = "kept"
	var o *Object
	var err error
	if x.ID == "" {
		set["by"], set["from"] = owner(), x.From
		o, err = e.Create(ctx, r, Recipes, "", "", set)
	} else {
		o, err = e.Append(ctx, r, Recipes, x.ID, "", set, nil)
	}
	if err != nil {
		return nil, err
	}
	if x.From != "" {
		e.settle(ctx, r, "recipe", x.From)
	}
	e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": o.ID})
	return recipeOf(o), nil
}

func (e *Engine) DropRecipe(ctx context.Context, r *Repo, id string) error {
	_, err := e.Append(ctx, r, Recipes, id, "", map[string]string{"state": "dropped"}, nil)
	if err == nil {
		e.publish("note.changed", map[string]string{"repo_id": r.ID, "id": id})
	}
	return err
}

// NoRecipe puts one of Revlock's own ideas away for good.
func (e *Engine) NoRecipe(ctx context.Context, r *Repo, lane string) error {
	return e.settle(ctx, r, "recipe", lane)
}

// Recipe returns one that the person has kept.
func (e *Engine) Recipe(ctx context.Context, r *Repo, id string) (*Recipe, error) {
	o, err := e.Get(ctx, r, Recipes, id)
	if err != nil {
		return nil, err
	}
	if o.Fields["state"] != "kept" {
		return nil, fmt.Errorf("recipe %s was not kept by the person, so it does not count", o.ID)
	}
	return recipeOf(o), nil
}

// Recipes lists what is kept and what is proposed, with how work went that followed them.
func (e *Engine) Recipes(ctx context.Context, r *Repo) ([]*Recipe, error) {
	l, err := e.List(ctx, r, Recipes, "", nil)
	if err != nil {
		return nil, err
	}
	out, by := []*Recipe{}, map[string]*Recipe{}
	for _, o := range l {
		if o.Fields["state"] != "dropped" {
			x := recipeOf(o)
			out = append(out, x)
			by[x.ID] = x
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	of := map[string]*Recipe{}
	for _, o := range iss {
		if x := by[o.Fields["recipe"]]; x != nil {
			of[o.ID] = x
		}
	}
	lanes, err := e.List(ctx, r, Lanes, "", map[string]string{"state": laneLanded})
	if err != nil {
		return nil, err
	}
	keys, _ := e.Trusted(ctx, r)
	for _, o := range lanes {
		if x := of[o.Fields["issue"]]; x != nil {
			x.Uses++
			if right(e, o.Fields, keys) {
				x.Clean++
			}
		}
	}
	return out, nil
}

// Follow says by which recipe an issue is to be done, or by none. What must work at the end comes with it.
func (e *Engine) Follow(ctx context.Context, r *Repo, author, issue, id string) (*Object, error) {
	set := map[string]string{"recipe": id}
	if id != "" {
		x, err := e.Recipe(ctx, r, id)
		if err != nil {
			return nil, err
		}
		o, err := e.Get(ctx, r, Issues, issue)
		if err != nil {
			return nil, err
		}
		if o.Fields["points"] == "" && len(x.Points) > 0 {
			set["points"], set["points_by"] = strings.Join(x.Points, "\n"), "person"
		}
	}
	return e.IssueUpdate(ctx, r, author, issue, set, "")
}

var (
	toolCmd = regexp.MustCompile(`(?i)\b(test|build|lint|check|tsc|vet|migrate|generate|install|compile|format)\b`)
	dull    = regexp.MustCompile(`(?i)^(unfinished|merge|wip|fixup)\b`)
)

// Draft writes a recipe from what really happened in a finished piece of work: its commits, its commands, its files.
func (e *Engine) Draft(ctx context.Context, r *Repo, lane string) (*Recipe, error) {
	o, err := e.Get(ctx, r, Lanes, lane)
	if err != nil {
		return nil, err
	}
	f := o.Fields
	if f["state"] != laneLanded {
		return nil, errors.New("only work that went in can become a recipe")
	}
	x := &Recipe{Title: f["title"], When: "Work like “" + f["title"] + "”", Points: []string{}, Files: nn(lines(f["files"])), From: o.ID, State: "idea"}
	if f["issue"] != "" {
		if i, err := e.Get(ctx, r, Issues, f["issue"]); err == nil {
			x.Points = nn(lines(i.Fields["points"]))
		}
	}
	var steps []string
	if f["base"] != "" && f["head"] != "" {
		s, _ := r.G.Out(ctx, "log", "--reverse", "--no-merges", "--format=%s", "-n", "15", f["base"]+".."+f["head"])
		for _, l := range lines(s) {
			if !dull.MatchString(l) && !strings.EqualFold(l, f["title"]) && !has(steps, l) {
				steps = append(steps, l)
			}
		}
	}
	runs, err := e.AgentRuns(ctx, r.ID, "lane=? AND role=''", o.ID)
	if err != nil {
		return nil, err
	}
	var cmds []string
	for i := len(runs) - 1; i >= 0; i-- {
		rows, err := e.DB.QueryContext(ctx, `SELECT text FROM agent_lines WHERE run_id=? AND kind='did' AND text LIKE 'Bash %' ORDER BY id`, runs[i].ID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var t string
			rows.Scan(&t)
			if t = strings.TrimPrefix(t, "Bash "); len(t) < 100 && toolCmd.MatchString(t) && !strings.ContainsAny(t, "|<>…") && !has(cmds, t) {
				cmds = append(cmds, t)
			}
		}
		rows.Close()
	}
	if len(cmds) > 5 {
		cmds = cmds[len(cmds)-5:]
	}
	if len(steps) == 0 {
		for _, a := range runs {
			if a.Summary != "" {
				steps = append(steps, clip(strings.SplitN(a.Summary, "\n\n", 2)[0], 600))
				break
			}
		}
	}
	var b strings.Builder
	for i, s := range steps {
		fmt.Fprintf(&b, "%d. %s\n", i+1, s)
	}
	n := len(steps)
	if len(cmds) > 0 {
		n++
		fmt.Fprintf(&b, "%d. Try it out: `%s`\n", n, strings.Join(cmds, "`, `"))
	}
	if n == 0 {
		b.WriteString("1. " + f["title"] + "\n")
	}
	var bad []string
	for _, t := range troubles(f["trouble"]) {
		if t.Kind == "check" || t.Kind == "review" || t.Kind == "conflict" {
			bad = append(bad, strings.SplitN(t.Text, "\n", 2)[0])
		}
	}
	if len(bad) > 0 {
		b.WriteString("\nWatch out for:\n- " + strings.Join(bad[:min(len(bad), 4)], "\n- ") + "\n")
	}
	x.Steps = strings.TrimSpace(b.String())
	return x, x.clean()
}

func words(s string) (out []string) {
	for _, w := range ftsWord.FindAllString(strings.ToLower(s), 30) {
		if len(w) > 2 && !stop[w] && !has(out, w) {
			out = append(out, w)
		}
	}
	return
}

func shared(a, b []string) (n int) {
	for _, x := range a {
		if has(b, x) {
			n++
		}
	}
	return
}

const maxIdeas = 3

// RecipeIdeas finds work that was right the first time and that came up more than once, so writing it down pays off.
func (e *Engine) RecipeIdeas(ctx context.Context, r *Repo) ([]*Recipe, error) {
	l, err := e.List(ctx, r, Lanes, "", map[string]string{"state": laneLanded})
	if err != nil || len(l) < 2 {
		return []*Recipe{}, err
	}
	gone, err := e.settled(ctx, r, "recipe")
	if err != nil {
		return nil, err
	}
	have, err := e.List(ctx, r, Recipes, "", nil)
	if err != nil {
		return nil, err
	}
	from := map[string]bool{}
	var names [][]string
	for _, o := range have {
		from[o.Fields["from"]] = true
		names = append(names, words(o.Fields["title"]+" "+o.Fields["when"]))
	}
	keys, _ := e.Trusted(ctx, r)
	sort.Slice(l, func(i, j int) bool { return l[i].UpdatedAt > l[j].UpdatedAt })
	l = l[:min(len(l), 80)]
	out, taken := []*Recipe{}, map[string]bool{}
	since := time.Now().Add(-lessonSpan).Unix()
	for _, o := range l {
		f := o.Fields
		if len(out) == maxIdeas {
			break
		}
		if f["agent"] == "" || f["chat"] != "" || taken[o.ID] || from[o.ID] || gone[o.ID] != 0 || unix(o.UpdatedAt) < since || !right(e, f, keys) {
			continue
		}
		w, files := words(f["title"]), lines(f["files"])
		known := false
		for _, n := range names {
			known = known || shared(w, n) >= 2 && shared(w, n)*2 >= len(w)
		}
		if known {
			continue
		}
		var like []string
		for _, y := range l {
			if y.ID == o.ID {
				continue
			}
			v, vf := words(y.Fields["title"]), lines(y.Fields["files"])
			n := shared(w, v)
			alike := n >= 2 && n*2 >= max(len(w), len(v))
			if !alike && n >= 1 && len(files) > 0 {
				alike = shared(files, vf)*2 >= max(len(files), len(vf))
			}
			if alike {
				like = append(like, y.Fields["title"])
				taken[y.ID] = true
			}
		}
		if len(like) == 0 {
			continue
		}
		x, err := e.Draft(ctx, r, o.ID)
		if err != nil {
			continue
		}
		x.Why = fmt.Sprintf("Work like this came up %d times. This one was right the first time.", len(like)+1)
		x.When = "Work like “" + f["title"] + "” or “" + like[0] + "”"
		out = append(out, x)
	}
	return out, nil
}
