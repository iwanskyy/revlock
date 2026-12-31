package engine

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"revlock/internal/scan"
)

const mostLessons = 150

// Teach keeps what a person decided about a finding, so that the next ones like it are judged better in this project. what
// is "path:ID". Agents have no way to call it, and what was learned lies in the file that only a person's decisions change.
func (e *Engine) Teach(ctx context.Context, r *Repo, what string, real bool) error {
	i := strings.LastIndexByte(what, ':')
	if i < 0 {
		return fmt.Errorf("nothing is called %s here", what)
	}
	f, err := e.finding(ctx, r, what[:i], what[i+1:])
	if err != nil {
		return err
	}
	l := f.Lesson(real)
	l.At = time.Now().Unix()
	return e.EditTrust(func(t *Trust) error {
		if t.Lessons == nil {
			t.Lessons = map[string][]scan.Lesson{}
		}
		if real {
			delete(t.Grants[r.ID], "secret "+what)
		}
		t.Lessons[r.ID] = append(without(t.Lessons[r.ID], what), l)
		if n := len(t.Lessons[r.ID]); n > mostLessons {
			t.Lessons[r.ID] = t.Lessons[r.ID][n-mostLessons:]
		}
		return nil
	})
}

func without(l []scan.Lesson, what string) (out []scan.Lesson) {
	for _, x := range l {
		if x.What != what {
			out = append(out, x)
		}
	}
	return
}

// finding looks a value up again, in the file as it is now or in any version there ever was.
func (e *Engine) finding(ctx context.Context, r *Repo, path, id string) (*scan.Finding, error) {
	if b, err := os.ReadFile(filepath.Join(r.Path, filepath.FromSlash(path))); err == nil && filepath.IsLocal(filepath.FromSlash(path)) {
		for _, f := range scan.Secrets(path, b) {
			if f.ID == id {
				return &f, nil
			}
		}
	}
	out, err := r.G.Run(ctx, nil, nil, "rev-list", "--objects", "--all")
	if err != nil {
		return nil, err
	}
	var l []blob
	for _, x := range strings.Split(string(out), "\n") {
		if sha, p, ok := strings.Cut(x, " "); ok && p == path {
			l = append(l, blob{sha, p})
		}
	}
	fs, err := e.scanBlobs(ctx, r, l)
	if err != nil {
		return nil, err
	}
	for _, f := range fs {
		if f.ID == id {
			return &f, nil
		}
	}
	return nil, fmt.Errorf("no password or key with the ID %s is in %s", id, path)
}

// Decided notes a person's yes to values that stay in the files, and learns from it.
func (e *Engine) Decided(ctx context.Context, r *Repo, what []string) {
	for _, w := range what {
		if s, ok := strings.CutPrefix(w, "secret "); ok {
			if err := e.Teach(ctx, r, s, false); err != nil {
				log.Print("learn from a decision: ", err)
			}
		}
	}
}
