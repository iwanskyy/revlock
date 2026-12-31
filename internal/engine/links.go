package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Hop is one stop on the way between two places in the code.
type Hop struct {
	Path string `json:"path"`
	How  string `json:"how,omitempty"`  // uses, used, together: how it hangs on the stop before
	Line int    `json:"line,omitempty"` // where the one names the other
	Text string `json:"text,omitempty"`
}

// Way is the shortest connection between two files, or the lack of one.
type Way struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Steps []Hop  `json:"steps"`
}

// Way finds how one file reaches another. First along what the code uses, then against it, and last over files that
// always change together although no line of code connects them.
func (e *Engine) Way(ctx context.Context, r *Repo, from, to string) (*Way, error) {
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil, err
	}
	x, err := b.find(strings.TrimPrefix(from, r.Path+"/"))
	if err != nil {
		return nil, err
	}
	y, err := b.find(strings.TrimPrefix(to, r.Path+"/"))
	if err != nil {
		return nil, err
	}
	if x == y {
		return nil, errors.New("these two are in the same file: " + x.Path)
	}
	w := &Way{From: x.Path, To: y.Path, Steps: []Hop{}}
	type next func(f *BrainFile) []Hop
	uses := func(f *BrainFile) (l []Hop) {
		for _, n := range f.Uses {
			l = append(l, Hop{Path: n, How: "uses"})
		}
		return
	}
	used := func(f *BrainFile) (l []Hop) {
		for _, n := range f.UsedBy {
			l = append(l, Hop{Path: n, How: "used"})
		}
		return
	}
	both := func(f *BrainFile) []Hop { return append(uses(f), used(f)...) }
	all := func(f *BrainFile) []Hop {
		l := both(f)
		for _, t := range b.together(f.Path) {
			l = append(l, Hop{Path: t.Path, How: "together"})
		}
		return l
	}
	for _, go_ := range []next{uses, used, both, all} {
		if l := b.walk(x.Path, y.Path, go_); l != nil {
			w.Steps = l
			break
		}
	}
	at := x.Path
	for i := range w.Steps {
		s := &w.Steps[i]
		user, other := at, s.Path
		if s.How == "used" {
			user, other = s.Path, at
		}
		if s.How != "together" {
			s.Line, s.Text = r.names(b, user, other)
		}
		at = s.Path
	}
	return w, nil
}

func (b *Brain) walk(from, to string, next func(*BrainFile) []Hop) []Hop {
	came := map[string]Hop{from: {}}
	prev := map[string]string{}
	for todo := []string{from}; len(todo) > 0; todo = todo[1:] {
		for _, s := range next(b.Files[todo[0]]) {
			if _, ok := came[s.Path]; ok || b.Files[s.Path] == nil {
				continue
			}
			came[s.Path], prev[s.Path] = s, todo[0]
			if s.Path == to {
				var out []Hop
				for p := to; p != from; p = prev[p] {
					out = append(out, came[p])
				}
				slices.Reverse(out)
				return out
			}
			todo = append(todo, s.Path)
		}
	}
	return nil
}

// names is the line in which one file mentions something of the other.
func (r *Repo) names(b *Brain, user, other string) (int, string) {
	p := filepath.Join(r.Path, filepath.FromSlash(user))
	if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() || st.Size() > brainMaxSize {
		return 0, ""
	}
	src, err := os.ReadFile(p)
	if err != nil {
		return 0, ""
	}
	base := other[strings.LastIndex(other, "/")+1:]
	stem, _, _ := strings.Cut(base, ".")
	var words []string
	for _, s := range b.Files[other].Symbols {
		if len(s.Name) > 3 {
			words = append(words, s.Name)
		}
	}
	l := strings.Split(string(src), "\n")
	for i, t := range l { // the line that brings the file in says it best
		if i < 200 && len(t) < 400 && holds(t, stem) && (strings.Contains(t, "import") || strings.Contains(t, "require") || strings.Contains(t, "from") || strings.Contains(t, "use ") || strings.Contains(t, "include") || strings.Contains(t, "](") || strings.Contains(t, "[[")) {
			return i + 1, clip(strings.TrimSpace(t), 160)
		}
	}
	for i, t := range l {
		if len(t) < 400 && slices.ContainsFunc(words, func(w string) bool { return holds(t, w) }) {
			return i + 1, clip(strings.TrimSpace(t), 160)
		}
	}
	return 0, ""
}

// holds says whether a word stands in the text by itself.
func holds(t, w string) bool {
	for from := 0; ; {
		i := strings.Index(t[from:], w)
		if i < 0 || w == "" {
			return false
		}
		i += from
		j := i + len(w)
		if (i == 0 || !wordy(t[i-1])) && (j == len(t) || !wordy(t[j])) {
			return true
		}
		from = i + 1
	}
}

func wordy(c byte) bool { return c == '_' || c >= '0' && c <= '9' || c|32 >= 'a' && c|32 <= 'z' }

// Text tells the way in words, for an AI.
func (w *Way) Text() string {
	if len(w.Steps) == 0 {
		return w.From + " and " + w.To + " are not connected: no code, no document and no common changes lead from one to the other."
	}
	var b strings.Builder
	b.WriteString(w.From + "\n")
	for _, s := range w.Steps {
		b.WriteString("  " + map[string]string{"uses": "uses", "used": "is used by", "together": "usually changes together with"}[s.How] + " " + s.Path)
		if s.Line > 0 {
			b.WriteString(" (line " + strconv.Itoa(s.Line) + ": " + s.Text + ")")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// --- links between notes ---

// Tie is something that a note names in double square brackets.
type Tie struct {
	Name string `json:"name"` // as it is written
	Kind string `json:"kind"` // note, doc, issue, feature, file, or nothing when there is no such thing
	ID   string `json:"id,omitempty"`
}

// Ties is what notes and documents name, and by whom each is named.
type Ties struct {
	To   map[string][]Tie `json:"to"`   // "note:3" or "doc:1" -> what it names
	From map[string][]Tie `json:"from"` // what is named -> by which notes and documents
}

// Ties reads the links in all notes and documents. Nothing is kept: they follow from the texts, so they are never out of date.
func (e *Engine) Ties(ctx context.Context, r *Repo) (*Ties, error) {
	notes, err := e.List(ctx, r, Notes, "", map[string]string{"state": "kept"})
	if err != nil {
		return nil, err
	}
	docs, err := e.List(ctx, r, Docs, "", map[string]string{"state": "kept"})
	if err != nil {
		return nil, err
	}
	x := &Ties{To: map[string][]Tie{}, From: map[string][]Tie{}}
	named := false
	for _, o := range append(slices.Clone(notes), docs...) {
		named = named || strings.Contains(o.Fields["title"]+withFiles(o.Fields["body"]), "[[")
	}
	if !named {
		return x, nil
	}
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil, err
	}
	iss, err := e.List(ctx, r, Issues, "", nil)
	if err != nil {
		return nil, err
	}
	know := map[string]Tie{}
	put := func(kind, id string, names ...string) {
		for _, n := range names {
			if n = strings.ToLower(strings.TrimSpace(plainLinks(n))); n != "" {
				if _, ok := know[n]; !ok {
					know[n] = Tie{Kind: kind, ID: id}
				}
			}
		}
	}
	for _, o := range notes {
		put("note", o.ID, o.ID, o.Fields["title"])
	}
	for _, o := range docs {
		put("doc", o.ID, o.ID, o.Fields["title"])
	}
	for _, o := range iss {
		put("issue", o.ID, o.ID, o.Fields["title"])
	}
	if t, err := e.Tree(ctx, r); err == nil && !t.Guessed {
		for _, f := range t.Features {
			put("feature", f.ID, f.Title)
		}
	}
	for i, l := range [][]*Object{notes, docs} {
		kind := []string{"note", "doc"}[i]
		for _, o := range l {
			seen := map[string]bool{}
			for _, m := range wiki.FindAllStringSubmatch(o.Fields["title"]+"\n"+withFiles(o.Fields["body"]), 60) {
				n := strings.TrimSpace(m[1])
				t, ok := know[strings.ToLower(n)]
				if !ok {
					if f, err := b.find(n); err == nil {
						t = Tie{Kind: "file", ID: f.Path}
					}
				}
				t.Name = n
				if t.Kind == kind && t.ID == o.ID || seen[n] {
					continue
				}
				seen[n] = true
				me := kind + ":" + o.ID
				x.To[me] = append(x.To[me], t)
				if t.ID != "" {
					it := t.Kind + ":" + t.ID
					x.From[it] = append(x.From[it], Tie{Name: plainLinks(o.Fields["title"]), Kind: kind, ID: o.ID})
				}
			}
		}
	}
	return x, nil
}

// plainLinks takes the brackets off.
func plainLinks(s string) string { return wiki.ReplaceAllString(s, "$1") }
