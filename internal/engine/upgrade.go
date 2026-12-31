package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"revlock/internal/scan"
)

// Upgrade says what a newer version of a package would change for this project, before anybody installs it.
type Upgrade struct {
	Name  string     `json:"name"`
	From  string     `json:"from"`
	To    string     `json:"to"`
	Uses  int        `json:"uses"`  // parts of the package that the project uses
	Gone  []GoneName `json:"gone"`  // of those, what is no longer in the new version
	News  []string   `json:"news"`  // what the new one can do that the old one could not
	Major bool       `json:"major"` // the makers say themselves that something may break
	Open  bool       `json:"open"`  // a part of the package was too big to read
	Harm  []string   `json:"harm,omitempty"`
}

type GoneName struct {
	Name string `json:"name"`
	At   string `json:"at"`
}

var readPackage = scan.Read

func (e *Engine) Upgrade(ctx context.Context, r *Repo, name, to string) (*Upgrade, error) {
	if !rePkg.MatchString(name) || strings.Contains(name, "..") || to != "" && !reVer.MatchString(to) {
		return nil, fmt.Errorf("write the name of a package of this project")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, err := r.G.Run(ctx, nil, nil, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	names := strings.Split(string(out), "\x00")
	read := func(n string) []byte {
		p := filepath.Join(r.Path, filepath.FromSlash(n))
		if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() || st.Size() > scan.MaxFile {
			return nil
		}
		b, _ := os.ReadFile(p)
		return b
	}
	var p scan.Package
	for _, n := range names {
		if !scan.IsLock(n) {
			continue
		}
		for _, x := range scan.Packages(n, read(n)) {
			if x.Name == name && scan.CanUnpack(x) && (p.Name == "" || p.Deep && !x.Deep) {
				p = x
			}
		}
	}
	if p.Name == "" {
		return nil, fmt.Errorf("%s is not in a lock file here, or its code cannot be read", name)
	}
	if to == "" {
		if to, err = latest(ctx, p.Eco, p.Name); err != nil {
			return nil, err
		}
	}
	if !reVer.MatchString(to) || strings.Contains(to, "..") {
		return nil, fmt.Errorf("that is not a version")
	}
	u := &Upgrade{Name: name, From: p.Version, To: to, Gone: []GoneName{}, News: []string{}}
	major := func(s string) string { m, _, _ := strings.Cut(strings.TrimPrefix(s, "v"), "."); return m }
	u.Major = major(u.From) != major(to)
	if u.From == to {
		return u, nil
	}
	var a, b *scan.Inside
	var aw, bw *scan.Words
	var aerr, berr error
	var wg sync.WaitGroup
	wg.Go(func() { a, aw, aerr = readPackage(ctx, p) })
	wg.Go(func() { b, bw, berr = readPackage(ctx, scan.Package{Eco: p.Eco, Name: p.Name, Version: to}) })
	wg.Wait()
	if aerr != nil {
		return nil, aerr
	}
	if berr != nil {
		return nil, berr
	}
	seen := map[string]string{}
	for _, n := range names {
		if scan.Reads(n) {
			scan.Members(n, read(n), p, func(m string, line int) {
				if seen[m] == "" {
					seen[m] = fmt.Sprintf("%s:%d", n, line)
				}
			})
		}
	}
	u.Open = !aw.All || !bw.All
	for m, at := range seen {
		if !aw.Has(m) {
			continue // a method of every object, or in a file nobody could read
		}
		u.Uses++
		if !bw.Has(m) {
			u.Gone = append(u.Gone, GoneName{m, at})
		}
	}
	slices.SortFunc(u.Gone, func(x, y GoneName) int { return strings.Compare(x.Name, y.Name) })
	u.News = append(u.News, b.News(a)...)
	if b.Level == "sure" {
		u.Harm = b.Why
	}
	return u, nil
}

func (u *Upgrade) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s → %s\n", u.Name, u.From, u.To)
	for _, x := range u.Harm {
		b.WriteString("- Do not install it: " + x + "\n")
	}
	for _, g := range u.Gone {
		fmt.Fprintf(&b, "- %s is gone. The project uses it at %s\n", g.Name, g.At)
	}
	for _, n := range u.News {
		b.WriteString("- The new version " + n + ". The old one did not.\n")
	}
	if u.Major {
		b.WriteString("- Its makers changed the first number: they expect that something breaks.\n")
	}
	if u.Open {
		b.WriteString("- A part of the package was too big to read, so this is not everything.\n")
	}
	fmt.Fprintf(&b, "%d parts of it are used here, %d of them are gone. Names were compared, not what they do. Run your checks after the change.\n", u.Uses, len(u.Gone))
	return b.String()
}
