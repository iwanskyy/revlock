package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"revlock/internal/flaws"
)

// ShapeTry says where a rule about code would speak up today.
type ShapeTry struct {
	Files  int       `json:"files"`
	Places int       `json:"places"`
	List   []Problem `json:"list"` // the first of them
}

// ruleShape reads a rule: code that must not come in, and what makes it fine.
func ruleShape(a, fine string) (func(name string, src []byte) []flaws.Seen, error) {
	h, err := flaws.NewShape(a)
	if err != nil {
		return nil, err
	}
	var but *flaws.Shape
	if strings.TrimSpace(fine) != "" {
		if but, err = flaws.NewShape(fine); err != nil {
			return nil, errors.New("the exception cannot be read: " + err.Error())
		}
	}
	return func(name string, src []byte) []flaws.Seen {
		l := h.In(name, string(src))
		if but == nil || len(l) == 0 {
			return l
		}
		ok := but.In(name, string(src))
		return slices.DeleteFunc(l, func(s flaws.Seen) bool { // fine when it lies within the exception
			return slices.ContainsFunc(ok, func(o flaws.Seen) bool { return o.Line <= s.Line && o.End >= s.End })
		})
	}, nil
}

func (e *Engine) addShape(ctx context.Context, r *Repo, author string, o RuleOpts) (*Object, error) {
	o.A, o.B = strings.TrimSpace(o.A), strings.TrimSpace(o.B)
	if len(o.A)+len(o.B) > 1000 {
		return nil, errors.New("that is too long. One line of code is enough")
	}
	if _, err := ruleShape(o.A, o.B); err != nil {
		return nil, err
	}
	why := clip(strings.ReplaceAll(o.Text, "\n", " "), 200)
	o.Text = "No new code like " + strings.Join(strings.Fields(o.A), " ")
	if o.B != "" {
		o.Text += ", except " + strings.Join(strings.Fields(o.B), " ")
	}
	if why != "" {
		o.Text += ". " + why
	}
	return e.keepRule(ctx, r, author, o)
}

// TryShape looks for the code in the project as it is, before the rule holds.
func (e *Engine) TryShape(ctx context.Context, r *Repo, a, fine string) (*ShapeTry, error) {
	find, err := ruleShape(a, fine)
	if err != nil {
		return nil, err
	}
	out, err := r.G.Run(ctx, nil, nil, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	x := &ShapeTry{List: []Problem{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	few := make(chan bool, runtime.NumCPU())
	for _, n := range strings.Split(string(out), "\x00") {
		if n == "" || vendored(n) || langs[strings.ToLower(filepath.Ext(n))] == "" {
			continue
		}
		wg.Go(func() {
			few <- true
			defer func() { <-few }()
			p := filepath.Join(r.Path, filepath.FromSlash(n))
			if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() || st.Size() > brainMaxSize || ctx.Err() != nil {
				return
			}
			src, _ := os.ReadFile(p)
			l := find(n, src)
			mu.Lock()
			defer mu.Unlock()
			x.Files++
			x.Places += len(l)
			for _, s := range l {
				x.List = append(x.List, Problem{"shape", n, s.Line, lineAt(src, s.Line)})
			}
		})
	}
	wg.Wait()
	slices.SortFunc(x.List, func(a, b Problem) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	x.List = x.List[:min(len(x.List), 50)]
	return x, ctx.Err()
}

func lineAt(src []byte, n int) string {
	for l := range strings.SplitSeq(string(src), "\n") {
		if n--; n == 0 {
			return clip(strings.TrimSpace(l), 160)
		}
	}
	return ""
}
