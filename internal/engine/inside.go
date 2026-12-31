package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"revlock/internal/scan"
)

// Inside is one answer about a package before it is installed.
type Inside struct {
	*scan.Inside
	Answer string         `json:"answer"` // no, look or yes
	Points []Point_       `json:"points"`
	Born   int64          `json:"born,omitempty"`
	Stand  *scan.Standing `json:"stand,omitempty"` // how well it is looked after
	Let    bool           `json:"let,omitempty"`   // a person read it and let it in
}

// Point_ is one thing that speaks for or against the package.
type Point_ struct {
	Level string `json:"level"` // sure, look, note or ok
	Text  string `json:"text"`
	At    string `json:"at,omitempty"`
	Code  string `json:"code,omitempty"`
}

var (
	unpack  = scan.Unpack
	latest  = scan.Latest
	standOf = scan.Judge
	ecoName = map[string]string{"npm": "npm", "pypi": "PyPI", "pip": "PyPI", "python": "PyPI", "crates.io": "crates.io", "crates": "crates.io", "cargo": "crates.io", "rust": "crates.io"}
	rePkg   = regexp.MustCompile(`^(@[a-zA-Z0-9~_.-]+/)?[a-zA-Z0-9_.-]{1,214}$`)
	reVer   = regexp.MustCompile(`^[0-9A-Za-z.+_~!-]{1,80}$`)
)

// inside reads the code of a published package. A version never changes, so once is enough.
func (e *Engine) inside(ctx context.Context, p scan.Package) (*scan.Inside, error) {
	key := "inside3 " + p.Eco + " " + p.String() + " " + p.From
	var in scan.Inside
	if e.advised(ctx, key, 60*24*time.Hour, &in) {
		return &in, nil
	}
	x, err := unpack(ctx, p)
	if err == nil {
		e.noteAdvice(ctx, key, x)
	}
	return x, err
}

// LookInside says whether a package can be installed: what its code does, who warns of it, how old it is and whether the
// name is a trap. It downloads the package and reads it in memory. Nothing of it is installed or run.
func (e *Engine) LookInside(ctx context.Context, eco, name string) (*Inside, error) {
	p := scan.Package{Eco: ecoName[strings.ToLower(eco)], Name: strings.TrimSpace(name)}
	if p.Eco == "" {
		return nil, errors.New("say where the package comes from: npm, PyPI or crates.io")
	}
	if i := strings.LastIndex(p.Name, "@"); i > 0 {
		p.Name, p.Version = p.Name[:i], p.Name[i+1:]
	} else if n, v, ok := strings.Cut(p.Name, "=="); ok {
		p.Name, p.Version = n, v
	}
	if !rePkg.MatchString(p.Name) || strings.Contains(p.Name, "..") {
		return nil, errors.New("write only the name of the package, for example express or express@4.19.2")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if p.Version == "" || p.Version == "latest" {
		v, err := latest(ctx, p.Eco, p.Name)
		if err != nil {
			return nil, err
		}
		p.Version = v
	}
	if !reVer.MatchString(p.Version) || strings.Contains(p.Version, "..") {
		return nil, errors.New("that is not a version")
	}
	out := &Inside{Answer: "yes"}
	if t, err := e.Trust(); err == nil {
		out.Let = t.Read[p.Eco+" "+p.String()]
	}
	var wg sync.WaitGroup
	var err, lerr error
	var v []scan.Verdict
	var at time.Time
	wg.Go(func() { out.Inside, err = e.inside(ctx, p) })
	wg.Go(func() { v, lerr = lookUp(ctx, []scan.Package{p}) })
	wg.Go(func() { at, _ = born(ctx, p) })
	var stand *scan.Standing
	wg.Go(func() { stand, _ = standOf(ctx, p) })
	wg.Wait()
	if err != nil {
		return nil, err
	}
	out.Stand = stand
	add := func(level, text, at, code string) {
		out.Points = append(out.Points, Point_{level, text, at, code})
		if level == "sure" {
			out.Answer = "no"
		} else if level == "look" && out.Answer == "yes" {
			out.Answer = "look"
		}
	}
	for _, x := range v {
		if x.Bad {
			add("sure", "It is on the public list of harmful packages.", "", "")
		} else {
			add("look", fmt.Sprintf("Known holes: %s.", strings.Join(x.IDs[:min(3, len(x.IDs))], ", ")), "", "")
		}
	}
	for _, w := range out.Why {
		add(out.Level, w, "", "")
	}
	if f := scan.Pretends(p); f != "" {
		add("look", "The name is one letter away from "+f+". Check that you did not mean that one.", "", "")
	}
	if !at.IsZero() {
		out.Born = at.Unix()
		if time.Since(at) < ripeDays*24*time.Hour {
			add("look", fmt.Sprintf("This version is younger than %d days. Most harmful versions are found within days.", ripeDays), "", "")
		}
	}
	if out.Script != "" {
		add("note", "It runs something of its own while it is installed.", "", out.Script)
	}
	for _, t := range out.Can {
		add("note", "It "+scan.Traits[t.Kind]+map[bool]string{true: " while it is installed.", false: "."}[t.Install], t.At, t.Text)
	}
	if lerr != nil {
		add("look", "The public list of harmful packages did not answer, so that part is open.", "", "")
	} else if len(v) == 0 {
		add("ok", "Nobody warns of this version.", "", "")
	}
	return out, nil
}

// LetPackage notes that a person read a package that looked harmful and wants it. One on the public list stays out all the same.
func (e *Engine) LetPackage(eco, name, version string) error {
	if ecoName[strings.ToLower(eco)] == "" || !rePkg.MatchString(name) || !reVer.MatchString(version) {
		return errors.New("that is not a package")
	}
	return e.EditTrust(func(t *Trust) error {
		if t.Read == nil {
			t.Read = map[string]bool{}
		}
		t.Read[ecoName[strings.ToLower(eco)]+" "+scan.Package{Name: name, Version: version}.String()] = true
		return nil
	})
}

// Text is the answer for an AI and for the terminal.
func (x *Inside) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s@%s: %s\n", x.Eco, x.Name, x.Version, map[string]string{"no": "do not install it", "look": "look first", "yes": "nothing speaks against it"}[x.Answer])
	for _, p := range x.Points {
		b.WriteString("- " + p.Text)
		if p.At != "" {
			b.WriteString(" (" + p.At + ")")
		}
		b.WriteString("\n")
	}
	if x.Stand != nil {
		fmt.Fprintf(&b, "How well it is looked after: %d of 100\n", x.Stand.Score)
		for _, p := range x.Stand.Points {
			fmt.Fprintf(&b, "  %2d/%-2d %s\n", p.Got, p.Of, p.Text)
		}
	}
	fmt.Fprintf(&b, "%d files read. Nothing was installed or run.\n", x.Files)
	return b.String()
}

var lookUp = scan.LookUp

// newParts reads the code of the packages that a commit adds. For one that was there in another version it also says what
// the new version can do that the old one could not.
func (e *Engine) newParts(ctx context.Context, fresh, was []scan.Package) (bad, look []string, open int) {
	old := map[string]scan.Package{}
	for _, p := range was {
		old[p.Eco+" "+p.Name] = p
	}
	t, _ := e.Trust()
	var l []scan.Package
	for _, p := range fresh {
		if scan.CanUnpack(p) && !t.Read[p.Eco+" "+p.String()] {
			l = append(l, p)
		}
	}
	slices.SortStableFunc(l, func(a, b scan.Package) int { // what the project names itself comes first
		switch {
		case a.Deep == b.Deep:
			return 0
		case b.Deep:
			return -1
		}
		return 1
	})
	if len(l) > 60 {
		open, l = len(l)-60, l[:60]
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	few := make(chan bool, 4)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range l {
		wg.Go(func() {
			few <- true
			defer func() { <-few }()
			in, err := e.inside(ctx, p)
			var news []string
			if o, ok := old[p.Eco+" "+p.Name]; err == nil && ok && scan.CanUnpack(o) {
				if x, err := e.inside(ctx, o); err == nil {
					news = in.News(x)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				open++
			case in.Level == "sure":
				bad = append(bad, p.String()+": "+strings.Join(in.Why, " "))
			case in.Level == "look":
				look = append(look, p.String()+": "+strings.Join(in.Why, " "))
			case len(news) > 0:
				look = append(look, p.String()+": the new version "+strings.Join(news, " and ")+". The old one did not.")
			}
		})
	}
	wg.Wait()
	slices.Sort(bad)
	slices.Sort(look)
	return
}
