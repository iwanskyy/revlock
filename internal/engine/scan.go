package engine

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"revlock/internal/scan"
)

type blob struct{ sha, path string }

// SecretError stops a check or a push that would keep or send a password or key.
type SecretError struct{ Found []scan.Finding }

func (s *SecretError) Error() string {
	var b strings.Builder
	n := "A password or key is"
	if len(s.Found) > 1 {
		n = fmt.Sprintf("%d passwords or keys are", len(s.Found))
	}
	b.WriteString(n + " in the code:")
	for i, f := range s.Found {
		if i == 10 {
			fmt.Fprintf(&b, "\n  and %d more", len(s.Found)-10)
			break
		}
		fmt.Fprintf(&b, "\n  %s:%d  %s  %s  (ID %s)", f.Path, f.Line, f.Rule, f.Shown, f.ID)
	}
	b.WriteString("\nTake it out of the file and make a new one at the service it belongs to, because it stays in the history. If it is only an example, a person can allow it: revlock allow secret " + s.Found[0].ID)
	return b.String()
}

// scanBlobs looks through files as they are in commits. Files that were clean before are not read again.
func (e *Engine) scanBlobs(ctx context.Context, r *Repo, l []blob) ([]scan.Finding, error) {
	known := map[string]bool{}
	rows, err := e.DB.QueryContext(ctx, `SELECT sha FROM scanned WHERE repo_id=? AND rules=?`, r.ID, scan.Version)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s string
		rows.Scan(&s)
		known[s] = true
	}
	rows.Close()
	l = slices.DeleteFunc(l, func(b blob) bool { return known[b.sha] || scan.Skip(b.path) })
	if len(l) == 0 {
		return nil, nil
	}
	var in bytes.Buffer
	for _, b := range l {
		in.WriteString(b.sha + "\n")
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { pw.CloseWithError(r.G.Stream(ctx, &in, pw, "cat-file", "--batch")) }()
	type job struct {
		b    blob
		text []byte
	}
	jobs, found := make(chan job, 64), []scan.Finding(nil)
	clean := []string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range max(1, runtime.NumCPU()-1) { // git needs one to read out the versions
		wg.Go(func() {
			for j := range jobs {
				f := scan.Secrets(j.b.path, j.text)
				mu.Lock()
				if found = append(found, f...); len(f) == 0 {
					clean = append(clean, j.b.sha)
				}
				mu.Unlock()
			}
		})
	}
	rd := bufio.NewReaderSize(pr, 1<<20)
	for _, b := range l {
		var head string
		if head, err = rd.ReadString('\n'); err != nil {
			break
		}
		f := strings.Fields(head)
		if len(f) != 3 {
			continue // missing
		}
		n, _ := strconv.ParseInt(f[2], 10, 64)
		if f[1] != "blob" || n > scan.MaxFile {
			_, err = io.CopyN(io.Discard, rd, n+1)
		} else {
			text := make([]byte, n+1)
			if _, err = io.ReadFull(rd, text); err == nil {
				jobs <- job{b, text[:n]}
			}
		}
		if err != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	if err != nil {
		return nil, fmt.Errorf("look for passwords: %w", err)
	}
	if tx, terr := e.DB.Begin(); terr == nil {
		for _, s := range clean {
			tx.Exec(`INSERT OR REPLACE INTO scanned(repo_id,sha,rules) VALUES(?,?,?)`, r.ID, s, scan.Version)
		}
		tx.Commit()
	}
	slices.SortFunc(found, func(a, b scan.Finding) int {
		return strings.Compare(a.Path+strconv.Itoa(a.Line+1e6), b.Path+strconv.Itoa(b.Line+1e6))
	})
	return found, nil
}

func secretWhat(f scan.Finding) string { return "secret " + f.Path + ":" + f.ID }

// judge splits findings into those that stop the work, those worth a look, and the unlikely rest. It knows what a person
// said about earlier ones in this project.
func (e *Engine) judge(r *Repo, l []scan.Finding) (stop, look, rest []scan.Finding) {
	t, _ := e.Trust()
	taught, real := scan.Teach(t.Lessons[r.ID]), map[string]bool{}
	for _, x := range t.Lessons[r.ID] {
		real[x.What] = x.Real
	}
	for _, f := range l {
		taught.Weigh(&f)
		switch {
		case t.Grants[r.ID][secretWhat(f)] != 0:
		case real[f.Path+":"+f.ID]:
			f.Sure, f.Maybe = true, false
			stop = append(stop, f)
		case f.Sure:
			stop = append(stop, f)
		case f.Maybe:
			rest = append(rest, f)
		default:
			look = append(look, f)
		}
	}
	return stop, look, rest
}

func (r *Repo) allFiles(ctx context.Context, commit string) ([]blob, error) {
	out, err := r.G.Run(ctx, nil, nil, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}
	var l []blob
	for _, x := range strings.Split(string(out), "\x00") {
		head, p, ok := strings.Cut(x, "\t")
		if f := strings.Fields(head); ok && len(f) == 3 && f[1] == "blob" {
			l = append(l, blob{f[2], p})
		}
	}
	return l, nil
}

// SecretsIn looks through every file of a commit.
func (e *Engine) SecretsIn(ctx context.Context, r *Repo, commit string) ([]scan.Finding, error) {
	l, err := r.allFiles(ctx, commit)
	if err != nil {
		return nil, err
	}
	return e.scanBlobs(ctx, r, l)
}

// scanPush looks through everything that would leave this computer for the first time, older commits included.
func (e *Engine) scanPush(ctx context.Context, r *Repo, revs ...string) error {
	out, err := r.G.Run(ctx, nil, nil, append([]string{"rev-list", "--objects"}, revs...)...)
	if err != nil {
		return err
	}
	var l []blob
	for _, x := range strings.Split(string(out), "\n") {
		if sha, p, ok := strings.Cut(x, " "); ok && p != "" {
			l = append(l, blob{sha, p})
		}
	}
	f, err := e.scanBlobs(ctx, r, l)
	if err != nil {
		return err
	}
	if stop, _, _ := e.judge(r, f); len(stop) > 0 {
		e.keysStopped(ctx, r, stop)
		return &SecretError{stop}
	}
	return nil
}

// SecretGrant turns the ID from a check's message into the permission for exactly that value in that file.
func (e *Engine) SecretGrant(ctx context.Context, r *Repo, id string) (string, error) {
	out, err := r.G.Run(ctx, nil, nil, "rev-list", "--objects", "--branches", "HEAD")
	if err != nil {
		return "", err
	}
	var l []blob
	for _, x := range strings.Split(string(out), "\n") {
		if sha, p, ok := strings.Cut(x, " "); ok && p != "" {
			l = append(l, blob{sha, p})
		}
	}
	f, err := e.scanBlobs(ctx, r, l)
	if err != nil {
		return "", err
	}
	for _, x := range f {
		if x.ID == id {
			return secretWhat(x), nil
		}
	}
	return "", fmt.Errorf("no password or key with the ID %s is in this project", id)
}

// scanCheck is what every full check does before the project's own steps. The notes do not fail it.
func (e *Engine) scanCheck(ctx context.Context, r *Repo, commit, src string) (notes []string, err error) {
	f, err := e.SecretsIn(ctx, r, commit)
	if err != nil {
		return nil, err
	}
	stop, look, _ := e.judge(r, f)
	if len(stop) > 0 {
		e.keysStopped(ctx, r, stop)
		return nil, &SecretError{stop}
	}
	if n := len(look); n > 0 {
		notes = append(notes, fmt.Sprintf("Look at %s:%d: this may be a password or key%s.", look[0].Path, look[0].Line, more(n-1, "place")))
	}
	l, err := r.allFiles(ctx, commit)
	if err != nil {
		return nil, err
	}
	var pk []scan.Package
	for _, b := range l {
		if scan.IsLock(b.path) {
			if t, err := os.ReadFile(filepath.Join(src, b.path)); err == nil {
				pk = append(pk, scan.Packages(b.path, t)...)
			}
		}
	}
	if s := scan.Strange(pk); len(s) > 0 {
		notes = append(notes, fmt.Sprintf("%s comes from %s and not from a package registry%s.", s[0], s[0].From, more(len(s)-1, "package")))
	}
	t, _ := e.Trust()
	var fresh, was []scan.Package
	if len(pk) > 0 && (t.Ripe || t.Packages == "online") {
		fresh, was = r.added(ctx, commit, pk)
	}
	if t.Ripe && len(fresh) > 0 {
		green, asked := e.tooNew(ctx, fresh)
		for _, x := range green {
			e.Guarded(ctx, r.ID, "package", x, x)
		}
		if len(green) > 0 {
			return nil, fmt.Errorf("These versions came out less than %d days ago: %s. Most harmful versions are found within days, so take the one before, or wait. The rule is in the app under Safety, Packages", ripeDays, strings.Join(green, ", "))
		}
		if !asked {
			notes = append(notes, "How old the new packages are could not be found out this time.")
		}
	}
	if t.Packages != "online" || len(pk) == 0 {
		return notes, nil
	}
	lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	v, err := scan.LookUp(lctx, pk)
	if err != nil {
		return append(notes, "The packages could not be looked up this time: "+err.Error()), nil
	}
	var bad, holes []string
	for _, x := range v {
		if s := x.Package.String(); x.Bad {
			bad = append(bad, s)
		} else {
			holes = append(holes, s)
		}
	}
	for _, x := range bad {
		e.Guarded(ctx, r.ID, "package", x, x)
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("These packages are reported as malicious: %s. Remove them, and change every password and key that was on a computer where they were installed", strings.Join(bad, ", "))
	}
	if len(fresh) > 0 {
		harm, look, open := e.newParts(ctx, fresh, was)
		for _, x := range harm {
			n, _, _ := strings.Cut(x, ": ")
			e.Guarded(ctx, r.ID, "package", n, n)
		}
		if len(harm) > 0 {
			return nil, fmt.Errorf("The code of a new package looks harmful. %s Do not install it. In the app under Safety, Before you install, you see the place and can let it in", strings.Join(harm, " "))
		}
		if len(look) > 0 {
			notes = append(notes, "Look at a new package. "+look[0]+more(len(look)-1, "package"))
		}
		if open > 0 {
			notes = append(notes, fmt.Sprintf("The code of %d new packages could not be read this time.", open))
		}
	}
	if len(holes) > 0 {
		s := holes
		if len(s) > 5 {
			s = s[:5]
		}
		notes = append(notes, fmt.Sprintf("Known security holes in %s%s. Update them.", strings.Join(s, ", "), more(len(holes)-len(s), "package")))
	}
	return notes, nil
}

const ripeDays = 3

// added lists the packages that a commit brings in, and those that were there before. The first commit brings in none.
func (r *Repo) added(ctx context.Context, commit string, pk []scan.Package) (fresh, was []scan.Package) {
	l, err := r.allFiles(ctx, commit+"^1")
	if err != nil {
		return nil, nil
	}
	had := map[string]bool{}
	var ask, name []string
	for _, b := range l {
		if scan.IsLock(b.path) {
			ask, name = append(ask, b.sha), append(name, b.path)
		}
	}
	if len(ask) > 0 {
		if text, err := r.batch(ctx, ask); err == nil {
			for i, b := range text {
				for _, p := range scan.Packages(name[i], b) {
					had[p.Eco+" "+p.String()] = true
					was = append(was, p)
				}
			}
		}
	}
	for _, p := range once(pk) {
		if !had[p.Eco+" "+p.String()] {
			fresh = append(fresh, p)
		}
	}
	return fresh, was
}

// tooNew lists the packages that were published only days ago. asked is false when a registry did not answer.
func (e *Engine) tooNew(ctx context.Context, fresh []scan.Package) (green []string, asked bool) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	asked = true
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range fresh[:min(len(fresh), 200)] {
		wg.Go(func() {
			gate <- true
			at, err := born(ctx, p)
			<-gate
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				asked = false
			} else if !at.IsZero() && time.Since(at) < ripeDays*24*time.Hour {
				green = append(green, p.String())
			}
		})
	}
	wg.Wait()
	slices.Sort(green)
	return green, asked
}

var (
	born = scan.Born
	gate = make(chan bool, 8) // so many questions to registries at once
)

func more(n int, what string) string {
	switch {
	case n < 1:
		return ""
	case n == 1:
		return " and 1 more " + what
	}
	return fmt.Sprintf(" and %d more %ss", n, what)
}
