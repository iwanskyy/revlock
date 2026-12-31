package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The way back to GitHub: what a person did here with issues and requests appears there too. It is off until somebody
// turns it on, and then it sends only what was done after that. Code never goes along, and neither do words of agents.

type GitHubState struct {
	Name string `json:"name"` // owner/name, "" without one
	On   bool   `json:"on"`
	At   int64  `json:"at,omitempty"` // the last round
	Sent int    `json:"sent,omitempty"`
	Err  string `json:"error,omitempty"`
}

func (e *Engine) GitHubState(ctx context.Context, r *Repo) GitHubState {
	s := GitHubState{}
	json.Unmarshal([]byte(e.setting("github/"+r.ID, "{}")), &s)
	s.Name, s.On = r.gitHub(ctx), e.Prefs(ctx, r).GitHub
	return s
}

// GitHubBegin remembers from when on something is sent.
func (e *Engine) GitHubBegin(r *Repo, on bool) error {
	v := ""
	if on {
		v = strconv.FormatInt(time.Now().Unix(), 10)
	}
	return e.set("github-from/"+r.ID, v)
}

// GitHubBoth brings in what is new on GitHub and sends back what was done here.
func (e *Engine) GitHubBoth(ctx context.Context, r *Repo) error {
	gh := r.gitHub(ctx)
	from, _ := strconv.ParseInt(e.setting("github-from/"+r.ID, ""), 10, 64)
	if gh == "" || from == 0 {
		return nil
	}
	s := GitHubState{At: time.Now().Unix()}
	err := e.Update(ctx, &Imported{ID: r.ID}, func(string) {})
	if err == nil {
		s.Sent, err = e.gitHubSend(ctx, r, gh, time.Unix(from, 0))
	}
	if err != nil {
		s.Err = err.Error()
	}
	b, _ := json.Marshal(s)
	if serr := e.set("github/"+r.ID, string(b)); err == nil {
		err = serr
	}
	return err
}

func (e *Engine) gitHubSend(ctx context.Context, r *Repo, gh string, from time.Time) (sent int, err error) {
	unlock, err := e.lock(ctx, r, "import") // two at once would write the same thing twice
	if err != nil {
		return 0, err
	}
	defer unlock()
	me := e.event("").Author
	after := func(ts string) bool { t, err := time.Parse(time.RFC3339, ts); return err == nil && !t.Before(from) }
	for _, k := range []string{Issues, PRs} {
		l, err := e.List(ctx, r, k, "", nil)
		if err != nil {
			return sent, err
		}
		for _, o := range l {
			no := gitHubNo(o, gh)
			if no == 0 && k == Issues && o.Fields["source"] == "manual" && o.Author == me && after(o.CreatedAt) && o.Fields["state"] != "canceled" && o.Fields["state"] != "done" {
				if no, err = e.gitHubNew(ctx, r, gh, o); err != nil {
					return sent, err
				}
				if no > 0 {
					sent++
				}
			}
			if no == 0 {
				continue
			}
			if o, err = e.Get(ctx, r, k, o.ID); err != nil {
				return sent, err
			}
			if after(o.UpdatedAt) {
				n, err := e.gitHubEdit(ctx, r, gh, k, no, o)
				if sent += n; err != nil {
					return sent, err
				}
			}
			for _, c := range o.Comments {
				if c.Author != me || !after(c.CreatedAt) {
					continue
				}
				ok, err := e.gitHubSay(ctx, r, gh, no, c)
				if err != nil {
					return sent, err
				}
				if ok {
					sent++
				}
			}
		}
	}
	return sent, nil
}

// gitHubNo is the number an object has on GitHub, whether it came from there or went there.
func gitHubNo(o *Object, gh string) int {
	for _, k := range []string{"uid", "github_uid"} {
		if n, ok := strings.CutPrefix(o.Fields[k], "github.com/"+strings.ToLower(gh)+"#"); ok {
			v, _ := strconv.Atoi(n)
			return v
		}
	}
	return 0
}

// claim makes sure that something is sent once. A crash between sending and writing it down leaves it unsent, which a
// person notices and can repeat; a second copy in public could not be taken back.
func (e *Engine) claim(ctx context.Context, r *Repo, what, body string) (bool, error) {
	x, err := e.DB.ExecContext(ctx, `INSERT OR IGNORE INTO github_sent(repo_id,local,remote,mark,at) VALUES(?,?,0,?,?)`, r.ID, what, mark(body), time.Now().Unix())
	if err != nil {
		return false, err
	}
	n, err := x.RowsAffected()
	return n == 1, err
}

// refused gives a claim back when GitHub said no, so that nothing was sent.
func (e *Engine) refused(ctx context.Context, r *Repo, what string, err error) error {
	var no ghRefused
	if errors.As(err, &no) {
		e.DB.ExecContext(ctx, `DELETE FROM github_sent WHERE repo_id=? AND local=?`, r.ID, what)
	}
	return err
}

func (e *Engine) gitHubNew(ctx context.Context, r *Repo, gh string, o *Object) (int, error) {
	f := o.Fields
	what := "issue/" + f["uid"]
	if ok, err := e.claim(ctx, r, what, f["title"]); err != nil || !ok {
		return 0, err
	}
	var x ghItem
	if err := ghSend(ctx, "POST", "/repos/"+gh+"/issues", map[string]string{"title": f["title"], "body": f["body"]}, &x); err != nil {
		return 0, e.refused(ctx, r, what, err)
	}
	e.DB.ExecContext(ctx, `UPDATE github_sent SET remote=? WHERE repo_id=? AND local=?`, x.Number, r.ID, what)
	// What GitHub will say about it is known already, so that it does not come back as a change.
	set := map[string]string{"title": clip(strings.ReplaceAll(x.Title, "\n", " "), 200), "body": clip(x.Body, 20000), "source": "github", "state": "todo", "priority": "normal"}
	_, err := e.Append(ctx, r, Issues, o.ID, "", map[string]string{"github_uid": fmt.Sprintf("github.com/%s#%d", strings.ToLower(gh), x.Number), "github": marks(set)}, nil)
	return x.Number, err
}

// gitHubEdit sends a changed title, text or state, but only what differs from what GitHub said last.
func (e *Engine) gitHubEdit(ctx context.Context, r *Repo, gh, kind string, no int, o *Object) (int, error) {
	var last map[string]string
	if json.Unmarshal([]byte(o.Fields["github"]), &last) != nil {
		return 0, nil
	}
	text := map[string]string{Issues: "body", PRs: "summary"}[kind]
	send, now := map[string]string{}, map[string]string{}
	if v := o.Fields["title"]; v != "" && mark(v) != last["title"] {
		send["title"], now["title"] = v, mark(v)
	}
	if v := o.Fields[text]; mark(v) != last[text] && len(v) < 19000 { // a text that was cut on the way in must not replace the whole one
		send["body"], now[text] = v, mark(v)
	}
	closed, was, open := false, false, "todo"
	if kind == Issues {
		closed, was = o.Fields["state"] == "done" || o.Fields["state"] == "canceled", last["state"] == mark("done")
	} else {
		if o.Fields["state"] == "merged" || last["state"] == mark("merged") {
			return 0, nil // GitHub sees that by itself once the code is there
		}
		closed, was, open = o.Fields["state"] == "closed", last["state"] == mark("closed"), "open"
	}
	if closed != was {
		send["state"], now["state"] = "open", mark(open)
		if closed {
			send["state"], now["state"] = "closed", mark(map[string]string{Issues: "done", PRs: "closed"}[kind])
		}
	}
	if len(send) == 0 {
		return 0, nil
	}
	if err := ghSend(ctx, "PATCH", fmt.Sprintf("/repos/%s/issues/%d", gh, no), send, nil); err != nil {
		return 0, err
	}
	for k, v := range now {
		last[k] = v
	}
	b, _ := json.Marshal(last)
	_, err := e.Append(ctx, r, kind, o.ID, "", map[string]string{"github": string(b)}, nil)
	return 1, err
}

func (e *Engine) gitHubSay(ctx context.Context, r *Repo, gh string, no int, c Comment) (bool, error) {
	body := c.Body
	if c.File != "" {
		body = fmt.Sprintf("`%s`, line %d:\n\n%s", c.File, c.Line, body)
	}
	what := "comment/" + c.ID
	if ok, err := e.claim(ctx, r, what, body); err != nil || !ok {
		return false, err
	}
	var x ghComment
	if err := ghSend(ctx, "POST", fmt.Sprintf("/repos/%s/issues/%d/comments", gh, no), map[string]string{"body": body}, &x); err != nil {
		return false, e.refused(ctx, r, what, err)
	}
	_, err := e.DB.ExecContext(ctx, `UPDATE github_sent SET remote=? WHERE repo_id=? AND local=?`, x.ID, r.ID, what)
	return true, err
}

// ours tells whether a comment on GitHub is one that was sent from here.
func (e *Engine) ours(ctx context.Context, r *Repo) func(ghComment) bool {
	ids, open := map[int64]bool{}, map[string]bool{}
	rows, _ := e.DB.Rows(ctx, `SELECT remote,mark FROM github_sent WHERE repo_id=? AND local LIKE 'comment/%'`, r.ID)
	for _, x := range rows {
		if n, _ := x["remote"].(int64); n > 0 {
			ids[n] = true
		} else {
			open[x["mark"].(string)] = true
		}
	}
	return func(c ghComment) bool { return c.Path == "" && (ids[c.ID] || open[mark(c.Body)]) }
}

// ghRefused means that GitHub answered and did nothing.
type ghRefused struct{ msg string }

func (r ghRefused) Error() string { return r.msg }

func ghSend(ctx context.Context, method, p string, body, out any) error {
	tok := ghToken(ctx)
	if tok == "" {
		return ghRefused{"sign in to GitHub first, under Add project"}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, githubAPI+p, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "revlock")
	resp, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	a, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode >= 500:
		return fmt.Errorf("GitHub answered %s", resp.Status)
	case resp.StatusCode == 401:
		return ghRefused{"GitHub did not accept the login: sign in again under Add project"}
	case resp.StatusCode == 403 || resp.StatusCode == 429:
		return ghRefused{"GitHub does not let you write there now. Either you have no right to, or it asks to slow down"}
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		return ghRefused{"GitHub has no place for this: issues may be switched off there"}
	case resp.StatusCode >= 300:
		return ghRefused{"GitHub answered " + resp.Status}
	case err != nil:
		return err
	case out == nil:
		return nil
	}
	return json.Unmarshal(a, out)
}
