package engine

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// SortTitle is the question under which an AI reads the finds. What it says is shown next to each find. It hides nothing:
// a person decides what is harmless.
const SortTitle = "Sort the finds into real ones and false alarms"

var reSorted = regexp.MustCompile(`(?m)^[\s*\-]*\x60?([A-Za-z0-9_.:-]{4,64}?)\x60?\s*\|\s*(real|harmless|unsure)\s*\|\s*(.+?)\s*$`)

// SortBrief is what the AI is asked. Only places in code, a model has nothing to add to a published list of holes.
func (e *Engine) SortBrief(ctx context.Context, r *Repo, lang string) (string, error) {
	x, err := e.Dangers(ctx, r)
	if err != nil {
		return "", err
	}
	l := slices.DeleteFunc(x.List, func(d Danger) bool { return d.Group != "code" || d.Second != "" })
	if len(l) == 0 {
		return "", fmt.Errorf("there is no place in the code that waits to be read")
	}
	slices.SortStableFunc(l, func(a, b Danger) int { return rank(a.Level) - rank(b.Level) })
	var b strings.Builder
	b.WriteString(`A scanner pointed at the places below. Some are real holes, some are false alarms. You change nothing: this is a throwaway copy.

For each place, open the file and follow the value: where it comes from, what checks or escapes it, and whether a stranger can really reach it. Try to show that the scanner is wrong before you agree with it.

Give your verdicts with the revlock tool answer_give. In text, write one line for each place, exactly like this:
ID | real | one sentence that says why
ID | harmless | one sentence that says what stops it
ID | unsure | one sentence that says what you could not see
In refs, name for each place the line that decides your verdict. Say harmless only when you read the line that stops it. Then stop.
`)
	if lang == "pl" {
		b.WriteString("Write the sentences in Polish. Keep the words real, harmless and unsure as they are.\n")
	}
	b.WriteString("\nThe places:\n")
	for _, d := range l[:min(len(l), 25)] {
		fmt.Fprintf(&b, "\n%s | %s | %s:%d\n", d.ID, d.Name, d.Path, d.Line)
		if d.From != "" {
			fmt.Fprintf(&b, "  what a stranger sends comes in at %s\n", d.From)
		}
	}
	return b.String(), nil
}

func rank(level string) int { return map[string]int{"sure": 0, "look": 1, "note": 2}[level] }

// sorted writes next to each find what the last AI that read it said.
func (e *Engine) sorted(ctx context.Context, r *Repo, l []Danger) {
	all, err := e.Replies(ctx, r, "")
	if err != nil {
		return
	}
	said := map[string][2]string{}
	for _, x := range all { // newest first
		// A line that decided a verdict has changed: what was said may not hold any more.
		if x.State != "done" || x.Stale > 0 || !strings.HasPrefix(x.Question, SortTitle) {
			continue
		}
		for id, v := range verdicts(x.Text) {
			if _, ok := said[id]; !ok {
				said[id] = v
			}
		}
	}
	for i := range l {
		if v, ok := said[l[i].ID]; ok {
			l[i].Second, l[i].Why = v[0], v[1]
		}
	}
}

func verdicts(text string) map[string][2]string {
	out := map[string][2]string{}
	for _, m := range reSorted.FindAllStringSubmatch(text, 100) {
		out[m[1]] = [2]string{m[2], clip(m[3], 300)}
	}
	return out
}
