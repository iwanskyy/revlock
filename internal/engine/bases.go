package engine

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"revlock/internal/flaws"
	"revlock/internal/scan"
)

// BaseSeen is one image a container could be built on, and what is known to be wrong in it today.
type BaseSeen struct {
	Name     string `json:"name"`
	Digest   string `json:"digest,omitempty"`
	MB       int64  `json:"mb"`
	Packages int    `json:"packages"`
	Holes    int    `json:"holes"`
	Heavy    int    `json:"heavy"` // packages with a critical or high hole
	Signed   string `json:"signed,omitempty"`
	Signer   string `json:"signer,omitempty"`   // who signed it. This was checked
	Before   string `json:"before,omitempty"`   // somebody else signed it last time
	Unsigned string `json:"unsigned,omitempty"` // why its signature could not be confirmed
	Unsure   bool   `json:"unsure,omitempty"`   // its packages cannot be compared
	Problem  string `json:"problem,omitempty"`
}

// Base is what one Dockerfile starts from, with what it could start from instead.
type Base struct {
	Path   string     `json:"path"`
	Line   int        `json:"line"`
	Now    BaseSeen   `json:"now"`
	Others []BaseSeen `json:"others"`
	Ended  string     `json:"ended,omitempty"` // since when its version gets no more repairs
	Best   string     `json:"best,omitempty"`  // fewer known holes than now
}

type Bases struct {
	At   int64  `json:"at"`
	List []Base `json:"list"`
}

var (
	fromRe   = regexp.MustCompile(`(?i)^\s*FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?`)
	argRe    = regexp.MustCompile(`(?i)^\s*ARG\s+(\w+)=["']?([^\s"']+)`)
	useArgRe = regexp.MustCompile(`\$\{?(\w+)(?::-([^}]*))?\}?`)
)

// lastBase is the image the finished container stands on. static says that it only carries a program that was built before.
func lastBase(text string) (name string, line int, static bool) {
	arg, stage := map[string]string{}, map[string]string{}
	built := false
	for i, l := range strings.Split(text, "\n") {
		if m := argRe.FindStringSubmatch(l); m != nil && name == "" {
			arg[m[1]] = m[2]
		}
		m := fromRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		n := useArgRe.ReplaceAllStringFunc(m[1], func(s string) string {
			x := useArgRe.FindStringSubmatch(s)
			return cmp.Or(arg[x[1]], x[2])
		})
		if s, ok := stage[strings.ToLower(n)]; ok {
			n = s
		}
		if name != "" && (strings.Contains(name, "golang") || strings.Contains(name, "rust")) {
			built = true
		}
		if m[2] != "" {
			stage[strings.ToLower(m[2])] = n
		}
		name, line = n, i+1
	}
	return name, line, built
}

var verRe = regexp.MustCompile(`^(?:docker\.io/)?(?:library/)?([a-z]+):v?(\d+(?:\.\d+)?)`)

// newer names the same image in a version that is looked after, when the one in use no longer is.
func newer(name string) (since, next string) {
	m := verRe.FindStringSubmatch(name)
	if m == nil {
		return "", ""
	}
	since, next = flaws.Ended(m[1], m[2])
	if since == "" {
		return "", ""
	}
	v := next[strings.LastIndex(next, " ")+1:]
	for _, k := range []string{"alpine", "slim"} {
		if strings.Contains(name, "-"+k) {
			v += "-" + k
			break
		}
	}
	return since, m[1] + ":" + v
}

func isDockerfile(n string) bool {
	b := strings.ToLower(path.Base(n))
	return b == "dockerfile" || b == "containerfile" || strings.HasPrefix(b, "dockerfile.") || strings.HasSuffix(b, ".dockerfile")
}

// LastBases is the last comparison, without asking anybody.
func (e *Engine) LastBases(ctx context.Context, r *Repo) *Bases {
	var b Bases
	if !e.advised(ctx, "bases "+r.ID, 60*24*time.Hour, &b) {
		return nil
	}
	return &b
}

// CompareBases reads the images behind FROM where they lie, and smaller ones that do the same, and counts the known holes.
func (e *Engine) CompareBases(ctx context.Context, r *Repo) (*Bases, error) {
	if t, _ := e.Trust(); t.Packages != "online" {
		return nil, errors.New("turn on the comparison with the public list of holes under Packages first")
	}
	return e.compareBases(ctx, r, scan.ReadRemote)
}

func (e *Engine) compareBases(ctx context.Context, r *Repo, get func(context.Context, string, string) (*scan.Remote, error)) (*Bases, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	out, err := r.G.Run(ctx, nil, nil, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	res := &Bases{At: time.Now().Unix(), List: []Base{}}
	ask := map[string]*BaseSeen{}
	for _, n := range strings.Split(string(out), "\x00") {
		if !isDockerfile(n) || len(res.List) == 5 {
			continue
		}
		p := filepath.Join(r.Path, filepath.FromSlash(n))
		if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
			continue
		}
		b, _ := os.ReadFile(p)
		name, line, static := lastBase(string(b))
		if _, err := scan.ReadRef(name); name == "" || strings.EqualFold(name, "scratch") || err != nil {
			continue
		}
		x := Base{Path: n, Line: line, Now: BaseSeen{Name: name}}
		ask[name] = &BaseSeen{Name: name}
		others := scan.Smaller(name, static)
		if since, next := newer(name); since != "" { // another flavour of a dead version is no help
			x.Ended, others = since, append(scan.Smaller(next, static), next)
		}
		for _, s := range others {
			x.Others = append(x.Others, BaseSeen{Name: s})
			ask[s] = &BaseSeen{Name: s}
		}
		res.List = append(res.List, x)
	}
	if len(res.List) == 0 {
		return nil, errors.New("there is no Dockerfile here that starts from a public image")
	}
	var wg sync.WaitGroup
	gate := make(chan struct{}, 3)
	for _, s := range ask {
		wg.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			e.weighBase(ctx, s, get)
		})
	}
	wg.Wait()
	for i := range res.List {
		b := &res.List[i]
		b.Now = *ask[b.Now.Name]
		for j := range b.Others {
			b.Others[j] = *ask[b.Others[j].Name]
		}
		b.Others = slices.DeleteFunc(b.Others, func(s BaseSeen) bool { return s.Problem != "" }) // such a version does not exist
		less := func(x, y BaseSeen) int {
			return cmp.Or(cmp.Compare(x.Heavy, y.Heavy), cmp.Compare(x.Holes, y.Holes), cmp.Compare(x.MB, y.MB))
		}
		slices.SortStableFunc(b.Others, less)
		if b.Now.Problem != "" || b.Now.Unsure {
			continue
		}
		for _, s := range b.Others {
			if !s.Unsure && (b.Ended != "" || s.Holes < b.Now.Holes && s.Heavy <= b.Now.Heavy) {
				b.Best = s.Name
				break
			}
		}
	}
	e.noteAdvice(ctx, "bases "+r.ID, res)
	return res, nil
}

func (e *Engine) weighBase(ctx context.Context, s *BaseSeen, get func(context.Context, string, string) (*scan.Remote, error)) {
	key := "base signed " + s.Name
	var was BaseSeen
	if e.advised(ctx, key, 6*time.Hour, &was) {
		*s = was
		return
	}
	im, err := get(ctx, s.Name, "amd64")
	if err != nil {
		s.Problem = Clip(err.Error(), 200)
		return
	}
	s.Digest, s.MB, s.Signed, s.Packages = im.Digest, im.Size>>20, im.Signed, len(im.Packages)
	s.Signer, s.Unsigned = im.Signer, im.Forged
	if s.Signer != "" { // the same image should always come from the same place
		repo, _, _ := strings.Cut(strings.Split(s.Name, "@")[0], ":")
		who, _, _ := strings.Cut(s.Signer, "@refs/")
		var first string
		if !e.advised(ctx, "signer "+repo, 10*365*24*time.Hour, &first) {
			e.noteAdvice(ctx, "signer "+repo, who)
		} else if first != who {
			s.Before = first
		}
	}
	s.Unsure = im.Unlisted || im.Unread > 0 || len(im.Packages) == 0
	var pk []scan.Package
	where := map[string]string{}
	for _, p := range im.Packages {
		pk = append(pk, p.Package)
		where[p.String()] = p.Path
	}
	if len(pk) > 0 {
		l, err := e.known(ctx, pk, where, nil, nil)
		if err != nil {
			s.Problem = Clip(err.Error(), 200)
			return
		}
		seen := map[string]bool{}
		for _, d := range l {
			if d.Weight == "critical" || d.Weight == "high" {
				s.Heavy++
			}
			for _, k := range d.Known {
				id, _, _ := strings.Cut(k, ":")
				seen[id] = true
			}
		}
		s.Holes = len(seen)
	}
	e.noteAdvice(ctx, key, *s)
}
