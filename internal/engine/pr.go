package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"revlock/internal/flaws"
	"revlock/internal/scan"
)

// PRNote is one remark about a line that a pull request adds.
type PRNote struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Level string `json:"level"`
	Name  string `json:"name"`
	Why   string `json:"why,omitempty"`
	Fix   string `json:"fix"`
	There bool   `json:"there,omitempty"` // it was written on GitHub before
}

type PRLook struct {
	Number int      `json:"number"`
	Head   string   `json:"head"`
	Files  int      `json:"files"`
	Notes  []PRNote `json:"notes"`
	Sent   int      `json:"sent"`
	Took   float64  `json:"took"`
}

type PRItem struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Who    string `json:"who"`
}

// OpenPRs lists the open pull requests on GitHub.
func (e *Engine) OpenPRs(ctx context.Context, r *Repo) ([]PRItem, error) {
	gh := r.gitHub(ctx)
	if gh == "" {
		return nil, errors.New("this project is not on GitHub")
	}
	out := []PRItem{}
	err := ghList(ctx, "/repos/"+gh+"/pulls?state=open&sort=updated&direction=desc&per_page=50", 1, func(b []byte) (int, error) {
		var l []struct {
			Number int
			Title  string
			User   ghUser
		}
		err := json.Unmarshal(b, &l)
		for _, x := range l {
			out = append(out, PRItem{x.Number, Clip(x.Title, 160), x.User.Login})
		}
		return len(l), err
	})
	return out, err
}

// LookAtPR reads what a pull request adds, on this computer. send writes the remarks on GitHub, next to the lines.
func (e *Engine) LookAtPR(ctx context.Context, r *Repo, no int, send bool) (*PRLook, error) {
	begin := time.Now()
	gh := r.gitHub(ctx)
	if gh == "" {
		return nil, errors.New("this project is not on GitHub")
	}
	if no < 1 {
		return nil, errors.New("say which pull request, by its number")
	}
	var pr ghPull
	if err := ghList(ctx, fmt.Sprintf("/repos/%s/pulls/%d", gh, no), 1, func(b []byte) (int, error) { return 0, json.Unmarshal(b, &pr) }); err != nil {
		return nil, err
	}
	if pr.Number != no || !shaRe.MatchString(pr.Head.SHA) || strings.HasPrefix(pr.Base.Ref, "-") {
		return nil, errors.New("there is no such pull request")
	}
	ref := fmt.Sprintf("refs/remotes/origin/pull/%d", no)
	if _, err := r.G.Run(ctx, nil, ghEnv(ctx), "fetch", "--quiet", "--no-tags", "origin", fmt.Sprintf("+refs/pull/%d/head:%s", no, ref), "+refs/heads/"+pr.Base.Ref+":refs/remotes/origin/"+pr.Base.Ref); err != nil {
		return nil, err
	}
	base, err := r.G.Out(ctx, "merge-base", "refs/remotes/origin/"+pr.Base.Ref, ref)
	if err != nil {
		return nil, err
	}
	head, err := r.G.Commit(ctx, ref)
	if err != nil {
		return nil, err
	}
	out := &PRLook{Number: no, Head: head}
	if out.Notes, out.Files, err = e.between(ctx, r, base, head); err != nil {
		return nil, err
	}
	old, err := collect[struct{ Body string }](ctx, fmt.Sprintf("/repos/%s/pulls/%d/comments?per_page=100", gh, no), nil)
	if err != nil {
		return nil, err
	}
	for i := range out.Notes {
		m := "<!-- revlock " + out.Notes[i].ID + " -->"
		out.Notes[i].There = slices.ContainsFunc(old, func(c struct{ Body string }) bool { return strings.Contains(c.Body, m) })
	}
	if send {
		type comment struct {
			Path string `json:"path"`
			Line int    `json:"line"`
			Side string `json:"side"`
			Body string `json:"body"`
		}
		var l []comment
		for _, n := range out.Notes {
			if !n.There && n.Level != "note" && len(l) < 20 {
				l = append(l, comment{n.Path, n.Line, "RIGHT", n.text()})
			}
		}
		if len(l) > 0 {
			if err := ghSend(ctx, "POST", fmt.Sprintf("/repos/%s/pulls/%d/reviews", gh, no), map[string]any{"commit_id": head, "event": "COMMENT", "comments": l}, nil); err != nil {
				return nil, err
			}
			out.Sent = len(l)
			e.Audit(r.ID, "person", "pr_notes", fmt.Sprintf("%s#%d: %d", gh, no, len(l)))
		}
	}
	out.Took = time.Since(begin).Seconds()
	return out, nil
}

func (n PRNote) text() string {
	s := "**" + n.Name + "**\n\n"
	if n.Why != "" {
		s += n.Why + "\n\n"
	}
	return s + n.Fix + "\n\n<sub>Found by Revlock on the computer of the person who wrote this.</sub>\n<!-- revlock " + n.ID + " -->"
}

var hunkRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// newLines says which lines of which files are new between two commits.
func (r *Repo) newLines(ctx context.Context, from, to string) (map[string]map[int]bool, error) {
	b, err := r.G.Run(ctx, nil, nil, "-c", "core.quotePath=false", "diff", "--unified=0", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--src-prefix=a/", "--dst-prefix=b/", from, to, "--")
	if err != nil {
		return nil, err
	}
	out := map[string]map[int]bool{}
	var now map[int]bool
	left := 0
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		l := sc.Text()
		if left > 0 && (strings.HasPrefix(l, "+") || strings.HasPrefix(l, "-")) { // a line of code can look like a head
			if l[0] == '+' {
				left--
			}
			continue
		}
		if p, ok := strings.CutPrefix(l, "+++ "); ok {
			now = nil
			if p, ok = strings.CutPrefix(strings.TrimSuffix(p, "\t"), "b/"); ok {
				now = map[int]bool{}
				out[p] = now
			}
		} else if m := hunkRe.FindStringSubmatch(l); m != nil && now != nil {
			a, _ := strconv.Atoi(m[1])
			n := 1
			if m[2] != "" {
				n, _ = strconv.Atoi(m[2])
			}
			for i := range n {
				now[a+i] = true
			}
			left = n
		}
	}
	return out, sc.Err()
}

// filesAt reads files as they were in a commit.
func (r *Repo) filesAt(ctx context.Context, commit string, want func(string) bool) (map[string][]byte, error) {
	b, err := r.G.Run(ctx, nil, nil, "ls-tree", "-r", "-z", "-l", commit)
	if err != nil {
		return nil, err
	}
	var ask strings.Builder
	var names []string
	for _, l := range strings.Split(string(b), "\x00") {
		head, name, ok := strings.Cut(l, "\t")
		f := strings.Fields(head)
		if !ok || len(f) < 4 || f[1] != "blob" || f[0] == "120000" || !want(name) {
			continue
		}
		if n, _ := strconv.Atoi(f[3]); n > 4<<20 {
			continue
		}
		ask.WriteString(f[2] + "\n")
		names = append(names, name)
	}
	b, err = r.G.Run(ctx, strings.NewReader(ask.String()), nil, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	in := bufio.NewReader(bytes.NewReader(b))
	for _, n := range names {
		l, err := in.ReadString('\n')
		if err != nil {
			return nil, err
		}
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		size, _ := strconv.Atoi(f[2])
		x := make([]byte, size)
		if _, err := io.ReadFull(in, x); err != nil {
			return nil, err
		}
		in.ReadByte()
		out[n] = x
	}
	return out, nil
}

// between tells what is wrong in the lines that came in between two commits.
func (e *Engine) between(ctx context.Context, r *Repo, from, to string) ([]PRNote, int, error) {
	add, err := r.newLines(ctx, from, to)
	if err != nil {
		return nil, 0, err
	}
	files, err := r.filesAt(ctx, to, func(n string) bool {
		return wanted(n) || add[n] != nil && !scan.Skip(n) || scan.IsLock(n) && add[n] != nil
	})
	if err != nil {
		return nil, 0, err
	}
	var l []flaws.File
	var names []string
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if wanted(n) {
			l = append(l, flaws.File{Path: n, Text: files[n]})
		}
	}
	t, _ := e.Trust()
	out := []PRNote{}
	for _, d := range inCode(l) {
		at := add[d.Path] != nil && add[d.Path][d.Line]
		line, p := d.Line, d.Path
		if !at && d.From != "" { // the hole was there, but the way to it is new
			if fp, fl, ok := cutLast(d.From, ":"); ok {
				if n, _ := strconv.Atoi(fl); add[fp] != nil && add[fp][n] {
					at, p, line = true, fp, n
				}
			}
		}
		if !at || t.Grants[r.ID]["danger "+d.ID] != 0 {
			continue
		}
		n := PRNote{ID: d.ID, Path: p, Line: line, Level: d.Level, Name: d.Name, Fix: d.Fix}
		if d.From != "" {
			n.Why = "It comes in at `" + d.From + "` and does harm at `" + d.Path + ":" + strconv.Itoa(d.Line) + "`."
		}
		if d.CWE > 0 {
			n.Name += fmt.Sprintf(" (CWE-%d)", d.CWE)
		}
		out = append(out, n)
	}
	var fresh, was []scan.Package
	lock := map[string]string{}
	for _, n := range names {
		if add[n] == nil {
			continue
		}
		if !scan.Skip(n) {
			for _, f := range scan.Secrets(n, files[n]) {
				if f.Maybe || !add[n][f.Line] {
					continue
				}
				level := "look"
				if f.Sure {
					level = "sure"
				}
				out = append(out, PRNote{ID: "leak-" + f.ID, Path: n, Line: f.Line, Level: level, Name: "This looks like a password or key: " + f.About, Fix: "Make a new one where it comes from, because everybody who can see this pull request can read it. Then keep it out of the code."})
			}
		}
		if scan.IsLock(n) {
			old := map[string]bool{}
			if b, err := r.G.Run(ctx, nil, nil, "show", from+":"+n); err == nil {
				for _, p := range scan.Packages(n, b) {
					old[p.Eco+" "+p.String()] = true
					was = append(was, p)
				}
			}
			for _, p := range scan.Packages(n, files[n]) {
				if !old[p.Eco+" "+p.String()] {
					fresh = append(fresh, p)
					lock[p.String()] = n
				}
			}
		}
	}
	fresh = once(fresh)
	for _, d := range oddParts(fresh, lock) {
		if d.Level != "note" {
			out = append(out, inLock(d, files, add))
		}
	}
	if t.Packages == "online" && len(fresh) > 0 {
		lctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		k, err := e.known(lctx, fresh, lock, nil, nil)
		if err != nil {
			return nil, 0, err
		}
		for _, d := range k {
			if d.Level != "note" {
				out = append(out, inLock(d, files, add))
			}
		}
		bad, look, _ := e.newParts(ctx, fresh, was)
		for i, x := range [][]string{bad, look} {
			for _, s := range x {
				name, why, _ := strings.Cut(s, ": ")
				d := Danger{ID: dangerID("newpart", s), Level: []string{"sure", "look"}[i], Name: name + []string{": this package looks harmful", ": look at this package first"}[i], Text: why, Fix: "Read what it does before you let it in.", Path: lock[name], Package: name}
				out = append(out, inLock(d, files, add))
			}
		}
	}
	slices.SortStableFunc(out, func(a, b PRNote) int {
		o := []string{"sure", "look", "note"}
		return slices.Index(o, a.Level) - slices.Index(o, b.Level)
	})
	return out, len(add), nil
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// inLock puts a remark about a package next to the new line that names it.
func inLock(d Danger, files map[string][]byte, add map[string]map[int]bool) PRNote {
	n := PRNote{ID: d.ID, Path: d.Path, Level: d.Level, Name: d.Name, Fix: d.Fix}
	if d.Kind == "known" {
		n.Why = Clip(strings.Join(d.Known, "\n"), 500)
	} else {
		n.Why = Clip(d.Text, 500)
	}
	name, _, _ := cutLast(d.Package, " ")
	for i, l := range strings.Split(string(files[d.Path]), "\n") {
		if add[d.Path][i+1] && (n.Line == 0 || strings.Contains(l, name)) {
			n.Line = i + 1
			if strings.Contains(l, name) {
				break
			}
		}
	}
	return n
}

// Sarif writes the findings in the form that GitHub, GitLab, Azure and editors read.
func (x *Dangers) Sarif(version string) []byte {
	type text struct {
		Text string `json:"text"`
	}
	type rule struct {
		ID    string         `json:"id"`
		Short text           `json:"shortDescription"`
		Help  text           `json:"help"`
		Props map[string]any `json:"properties"`
	}
	type result struct {
		Rule  string            `json:"ruleId"`
		Level string            `json:"level"`
		Msg   text              `json:"message"`
		At    []map[string]any  `json:"locations"`
		Print map[string]string `json:"partialFingerprints"`
	}
	rules, seen, res := []rule{}, map[string]bool{}, []result{}
	for _, d := range x.List {
		if d.Group == "site" || d.Group == "cloud" || d.Group == "server" {
			continue // they have no place in a file
		}
		if !seen[d.Kind] {
			seen[d.Kind] = true
			p := map[string]any{"tags": []string{"security"}}
			if d.CWE > 0 {
				p["tags"] = []string{"security", fmt.Sprintf("external/cwe/cwe-%03d", d.CWE)}
			}
			p["security-severity"] = map[string]string{"sure": "8.5", "look": "5.0", "note": "2.0"}[d.Level]
			rules = append(rules, rule{d.Kind, text{d.Name}, text{d.Fix}, p})
		}
		res = append(res, result{d.Kind, map[string]string{"sure": "error", "look": "warning", "note": "note"}[d.Level], text{d.Name + ". " + d.Fix},
			[]map[string]any{{"physicalLocation": map[string]any{"artifactLocation": map[string]string{"uri": d.Path}, "region": map[string]int{"startLine": max(1, d.Line)}}}}, map[string]string{"revlock/v1": d.ID}})
	}
	b, _ := json.MarshalIndent(map[string]any{"$schema": "https://json.schemastore.org/sarif-2.1.0.json", "version": "2.1.0",
		"runs": []any{map[string]any{"tool": map[string]any{"driver": map[string]any{"name": "Revlock", "version": version, "informationUri": "https://revlock.app", "rules": rules}}, "results": res}}}, "", " ")
	return b
}
