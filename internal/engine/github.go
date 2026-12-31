package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"revlock/internal/gitx"
	"revlock/internal/store"
)

// ghEnv hands the token to git for this one call. It is not visible in the process list and never stored.
func ghEnv(ctx context.Context) []string {
	t := ghToken(ctx)
	if t == "" {
		return nil
	}
	return []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://github.com/.extraheader",
		"GIT_CONFIG_VALUE_0=Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+t))}
}

type ghUser struct {
	Login string `json:"login"`
}

type ghItem struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	State     string    `json:"state"`
	User      ghUser    `json:"user"`
	Assignee  *ghUser   `json:"assignee"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Labels    []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PR *struct {
		MergedAt *time.Time `json:"merged_at"`
	} `json:"pull_request"`
}

type ghPull struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Merge  string `json:"merge_commit_sha"`
	Head   struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ghComment struct {
	ID        int64     `json:"id"`
	User      ghUser    `json:"user"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	IssueURL  string    `json:"issue_url"`
	PullURL   string    `json:"pull_request_url"`
	Path      string    `json:"path"`
	Line      int       `json:"line"`
	Commit    string    `json:"commit_id"`
}

// GitHubRepo is a project the signed-in person can bring over.
type GitHubRepo struct {
	Name     string    `json:"full_name"`
	Private  bool      `json:"private"`
	About    string    `json:"description"`
	PushedAt time.Time `json:"pushed_at"`
	Archived bool      `json:"archived"`
	Repo     string    `json:"repo"`
}

// GitHubRepos lists the person's own projects, newest work first. signed is false when there is no login to use.
func (e *Engine) GitHubRepos(ctx context.Context) (out []GitHubRepo, signed bool, err error) {
	if ghToken(ctx) == "" {
		return []GitHubRepo{}, false, nil
	}
	err = ghList(ctx, "/user/repos?per_page=100&sort=pushed&affiliation=owner,collaborator,organization_member", 3, func(b []byte) (int, error) {
		var l []GitHubRepo
		err := json.Unmarshal(b, &l)
		out = append(out, l...)
		return len(l), err
	})
	if err != nil {
		return nil, true, err
	}
	here := map[string]string{}
	rows, _ := e.DB.Rows(ctx, `SELECT id,local_path FROM repos`)
	for _, x := range rows {
		if p := x["local_path"].(string); Present(p) {
			if n := (&Repo{G: gitx.Git{Dir: p}}).gitHub(ctx); n != "" {
				here[strings.ToLower(n)] = x["id"].(string)
			}
		}
	}
	for i := range out {
		out[i].Repo = here[strings.ToLower(out[i].Name)]
	}
	return out, true, nil
}

var nextRe = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// ghList walks a paged list. Pages it could not finish are an error, so nothing goes missing silently.
func ghList(ctx context.Context, p string, pages int, page func([]byte) (int, error)) error {
	tok := ghToken(ctx)
	u := githubAPI + p
	for i := 0; u != ""; i++ {
		if i == pages {
			return nil
		}
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return err
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "revlock")
		resp, err := apiClient.Do(req)
		if err != nil {
			return err
		}
		var b bytes.Buffer
		_, err = b.ReadFrom(http.MaxBytesReader(nil, resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			return err
		}
		switch {
		case resp.StatusCode == 401:
			return errors.New("GitHub did not accept the login: run `gh auth login`")
		case resp.StatusCode == 403 || resp.StatusCode == 429:
			if tok == "" {
				return errors.New("GitHub limits visitors without a login: run `gh auth login` and add the project again")
			}
			return errors.New("GitHub asks to slow down: try again in an hour, nothing is lost")
		case resp.StatusCode == 404 || resp.StatusCode == 410:
			return nil // the project has this part switched off
		case resp.StatusCode != 200:
			return fmt.Errorf("GitHub answered %s", resp.Status)
		}
		if _, err := page(b.Bytes()); err != nil {
			return err
		}
		next := nextRe.FindStringSubmatch(resp.Header.Get("Link"))
		u = ""
		if next != nil && strings.HasPrefix(next[1], githubAPI+"/") {
			u = next[1]
		}
	}
	return nil
}

func collect[T any](ctx context.Context, p string, stop func(T) bool) ([]T, error) {
	var out []T
	err := ghList(ctx, p, 500, func(b []byte) (int, error) {
		var l []T
		err := json.Unmarshal(b, &l)
		for _, x := range l {
			if stop != nil && stop(x) {
				continue
			}
			out = append(out, x)
		}
		return len(l), err
	})
	return out, err
}

var (
	urgentRe = regexp.MustCompile(`(?i)\b(urgent|critical|blocker|p0)\b`)
	highRe   = regexp.MustCompile(`(?i)\b(high|important|p1)\b`)
	lowRe    = regexp.MustCompile(`(?i)\b(low|minor|p3|p4)\b`)
)

// gitHubItems stores issues, pull requests and comments under the numbers they had, with their authors and dates.
// Running it again adds only what changed, and does not undo edits made here on fields GitHub did not touch.
func (e *Engine) gitHubItems(ctx context.Context, r *Repo, gh, since string, im *Imported, step Step) error {
	q := ""
	if since != "" {
		q = "&since=" + url.QueryEscape(since)
	}
	step("Bringing over issues and pull requests")
	items, err := collect[ghItem](ctx, "/repos/"+gh+"/issues?state=all&sort=created&direction=asc&per_page=100"+q, nil)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	var cutoff time.Time
	if since != "" {
		cutoff, _ = time.Parse(time.RFC3339, since)
	}
	var pulls []ghPull
	for _, x := range items {
		if x.PR != nil {
			if pulls, err = collect(ctx, "/repos/"+gh+"/pulls?state=all&sort=updated&direction=desc&per_page=100", func(p ghPull) bool { return p.UpdatedAt.Before(cutoff) }); err != nil {
				return err
			}
			break
		}
	}
	step("Bringing over comments")
	talk, err := collect[ghComment](ctx, "/repos/"+gh+"/issues/comments?sort=created&direction=asc&per_page=100"+q, nil)
	if err != nil {
		return err
	}
	if len(pulls) > 0 {
		more, err := collect[ghComment](ctx, "/repos/"+gh+"/pulls/comments?sort=created&direction=asc&per_page=100"+q, nil)
		if err != nil {
			return err
		}
		talk = append(talk, more...)
	}
	byNo, ours := map[int][]ghComment{}, e.ours(ctx, r)
	for _, c := range talk {
		if ours(c) {
			continue
		}
		n, _ := strconv.Atoi(path.Base(or(c.IssueURL, c.PullURL)))
		byNo[n] = append(byNo[n], c)
	}
	step(fmt.Sprintf("Saving %d issues and pull requests", len(items)))
	branches, err := e.pullBranches(ctx, r, gh, pulls)
	if err != nil {
		return err
	}
	for _, k := range []string{Issues, PRs} {
		w, err := e.newWriter(ctx, r, k)
		if err != nil {
			return err
		}
		n := 0
		for _, x := range items {
			if (x.PR != nil) != (k == PRs) {
				continue
			}
			set := map[string]string{"title": clip(strings.ReplaceAll(x.Title, "\n", " "), 200)}
			if k == PRs {
				b, ok := branches[x.Number]
				if !ok {
					continue
				}
				set["summary"], set["source"], set["target"], set["state"] = clip(x.Body, 20000), b.source, b.target, x.State
				if x.PR.MergedAt != nil {
					set["state"] = "merged"
				}
				if b.head != "" {
					set["head_sha"], set["base_sha"] = b.head, b.base
				}
			} else {
				set["body"], set["source"], set["state"], set["priority"] = clip(x.Body, 20000), "github", "todo", "normal"
				if x.State == "closed" {
					set["state"] = "done"
				}
				l := []string{}
				for _, y := range x.Labels {
					l = append(l, y.Name)
				}
				if s := strings.Join(l, ", "); s != "" {
					set["labels"] = clip(s, 400)
					switch {
					case urgentRe.MatchString(s):
						set["priority"] = "urgent"
					case highRe.MatchString(s):
						set["priority"] = "high"
					case lowRe.MatchString(s):
						set["priority"] = "low"
					}
				}
				if x.Assignee != nil {
					set["assignee"] = x.Assignee.Login
				}
			}
			uid := fmt.Sprintf("github.com/%s#%d", strings.ToLower(gh), x.Number)
			if w.put(uid, x.Number, x.User.Login, x.CreatedAt, x.UpdatedAt, set, byNo[x.Number]) {
				n++
			}
		}
		if err := w.flush(ctx); err != nil {
			return err
		}
		if k == Issues {
			im.Issues = n
		} else {
			im.PRs = n
		}
	}
	e.publish("issue.changed", map[string]string{"repo_id": r.ID})
	e.publish("pr.changed", map[string]string{"repo_id": r.ID})
	return nil
}

type pullBranch struct{ source, target, head, base string }

// pullBranches gives every open pull request a local branch, forks included, so it can be read, checked and merged here.
func (e *Engine) pullBranches(ctx context.Context, r *Repo, gh string, pulls []ghPull) (map[int]pullBranch, error) {
	out := map[int]pullBranch{}
	have, err := r.G.Refs(ctx, "refs/heads", "refs/remotes/origin")
	if err != nil {
		return nil, err
	}
	specs, asks := []string{}, []string{}
	for _, p := range pulls {
		b := pullBranch{source: p.Head.Ref, target: p.Base.Ref}
		if own := p.Head.Repo != nil && strings.EqualFold(p.Head.Repo.FullName, gh); !own || b.source == b.target {
			b.source = fmt.Sprintf("pr-%d", p.Number)
		}
		if p.State == "open" {
			specs = append(specs, fmt.Sprintf("+refs/pull/%d/head:refs/remotes/origin/pull/%d", p.Number, p.Number))
		} else if shaRe.MatchString(p.Merge) {
			asks = append(asks, p.Merge)
			b.head = p.Merge
		}
		out[p.Number] = b
	}
	for len(specs) > 0 {
		n := min(200, len(specs))
		if _, err := r.G.Run(ctx, nil, ghEnv(ctx), append([]string{"fetch", "--quiet", "--no-tags", "origin"}, specs[:n]...)...); err != nil {
			return nil, err
		}
		specs = specs[n:]
	}
	for _, p := range pulls {
		if p.State != "open" {
			continue
		}
		name := "refs/heads/" + out[p.Number].source
		new, err := r.G.Commit(ctx, fmt.Sprintf("refs/remotes/origin/pull/%d", p.Number))
		if err != nil {
			continue
		}
		if old := have[name]; old == "" {
			if err := r.G.UpdateRef(ctx, name, new, gitx.Zero); err != nil {
				return nil, err
			}
		} else if old != new && r.G.IsAncestor(ctx, old, new) {
			r.moveBranch(ctx, out[p.Number].source, new, old)
		}
	}
	// What a merged request changed is its merge commit against the main branch before it.
	parent := map[string]string{}
	if len(asks) > 0 {
		b, err := r.G.Run(ctx, strings.NewReader(strings.Join(asks, "^1\n")+"^1\n"), nil, "cat-file", "--batch-check=%(objectname)")
		if err != nil {
			return nil, err
		}
		for i, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if i < len(asks) && shaRe.MatchString(l) {
				parent[asks[i]] = l
			}
		}
	}
	for n, b := range out {
		if b.head != "" {
			if b.base = parent[b.head]; b.base == "" {
				b.head = ""
			}
			out[n] = b
		}
	}
	return out, nil
}

// writer stores many objects with a single git process instead of several per object.
type writer struct {
	r    *Repo
	kind string
	refs map[string]string // ref -> commit
	byID map[string]*Object
	uids map[string]*Object
	out  bytes.Buffer
}

func (e *Engine) newWriter(ctx context.Context, r *Repo, kind string) (*writer, error) {
	l, err := e.List(ctx, r, kind, "", nil)
	if err != nil {
		return nil, err
	}
	w := &writer{r: r, kind: kind, byID: map[string]*Object{}, uids: map[string]*Object{}}
	for _, o := range l {
		w.byID[o.ID] = o
		w.uids[o.Fields["uid"]] = o
		if u := o.Fields["github_uid"]; u != "" { // it went there from here
			w.uids[u] = o
		}
	}
	w.refs, err = r.G.Refs(ctx, "refs/revlock/"+kind)
	return w, err
}

func (w *writer) id(no int) string {
	f := func(n int) string {
		if w.kind == Issues {
			return fmt.Sprintf("%s-%d", w.r.Cfg.Project.Key, n)
		}
		return strconv.Itoa(n)
	}
	if w.byID[f(no)] == nil {
		return f(no)
	}
	// Taken by something created here: use the next number nobody has, far above both.
	for n := 100_000 + no; ; n++ {
		if w.byID[f(n)] == nil {
			return f(n)
		}
	}
}

// put queues the events an object lacks and reports whether there were any.
func (w *writer) put(uid string, no int, author string, created, updated time.Time, set map[string]string, talk []ghComment) bool {
	author = clip(or(author, "ghost"), 80) + "@github"
	old := w.uids[uid]
	evs := []Event{}
	stamp := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	id := ""
	if old == nil {
		id = w.id(no)
		set["github"] = marks(set)
		set["uid"] = uid
		evs = append(evs, Event{ID: store.IDAt(created, uid), TS: stamp(created), Author: author, Set: set})
		w.byID[id] = &Object{ID: id}
	} else {
		id = old.ID
		var last map[string]string
		json.Unmarshal([]byte(old.Fields["github"]), &last)
		diff := map[string]string{}
		for k, v := range set {
			if last[k] != mark(v) {
				diff[k] = v
			}
		}
		if len(diff) > 0 {
			diff["github"] = marks(set)
			evs = append(evs, Event{ID: store.IDAt(time.Now(), uid+stamp(updated)), TS: stamp(updated), Author: "github", Set: diff})
		}
	}
	have := map[string]bool{}
	if old != nil {
		for _, c := range old.Comments {
			have[c.ID] = true
		}
	}
	for _, c := range talk {
		x := Event{ID: store.IDAt(c.CreatedAt, fmt.Sprintf("%s/%d/%s", uid, c.ID, c.Path)), TS: stamp(c.CreatedAt), Author: clip(or(c.User.Login, "ghost"), 80) + "@github",
			Comment: &Comment{Body: clip(c.Body, 20000), File: c.Path, Line: c.Line, Commit: c.Commit}}
		if !have[x.ID] && x.Comment.Body != "" {
			evs = append(evs, x)
		}
	}
	if len(evs) == 0 {
		return false
	}
	sort.Slice(evs, func(i, j int) bool { return evs[i].ID < evs[j].ID })
	name := ref(w.kind, id)
	msg := "revlock: " + w.kind + " from GitHub"
	fmt.Fprintf(&w.out, "commit %s\ncommitter revlock <revlock@localhost> %d +0000\ndata %d\n%s\n", name, time.Now().Unix(), len(msg), msg)
	if c := w.refs[name]; c != "" {
		fmt.Fprintf(&w.out, "from %s\n", c)
	}
	for _, ev := range evs {
		b, _ := json.Marshal(ev)
		fmt.Fprintf(&w.out, "M 100644 inline %s.json\ndata %d\n%s\n", ev.ID, len(b), b)
	}
	w.out.WriteByte('\n')
	return true
}

// marks remembers what GitHub said last time, so a later run can tell its changes from the ones made here.
func marks(set map[string]string) string {
	m := map[string]string{}
	for k, v := range set {
		m[k] = mark(v)
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func mark(v string) string {
	h := sha256.Sum256([]byte(v))
	return hex.EncodeToString(h[:6])
}

func (w *writer) flush(ctx context.Context) error {
	if w.out.Len() == 0 {
		return nil
	}
	w.out.WriteString("done\n")
	_, err := w.r.G.Run(ctx, &w.out, nil, "fast-import", "--quiet", "--done", "--date-format=raw")
	return err
}
