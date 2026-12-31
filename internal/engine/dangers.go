package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"revlock/internal/flaws"
	"revlock/internal/scan"
)

// Danger is something in a project that an attacker could use: in its own code, in a package, or in its settings.
type Danger struct {
	ID    string `json:"id"`
	Group string `json:"group"` // code, package, setting, site, image, cloud, server
	Level string `json:"level"` // sure, look, note
	Kind  string `json:"kind"`
	Name  string `json:"name"` // what can happen
	Fix   string `json:"fix"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Text  string `json:"text"`
	CWE   int    `json:"cwe,omitempty"`
	From  string `json:"from,omitempty"` // where a stranger's value comes in: path:line
	Entry string `json:"entry,omitempty"`

	Package string   `json:"package,omitempty"`
	To      string   `json:"to,omitempty"` // the version without the holes
	Weight  string   `json:"weight,omitempty"`
	Used    string   `json:"used,omitempty"`    // whether the project's own code brings it in: yes, no, or not known
	Called  string   `json:"called,omitempty"`  // where the project calls the function with the hole, no, or unclear
	Funcs   []string `json:"funcs,omitempty"`   // the functions with the holes, when the list names them
	Through []string `json:"through,omitempty"` // the packages that lead there from the project's own code
	Read    bool     `json:"read,omitempty"`    // every step of that way was read in the code, not only in the lock file
	funcs   []string
	Dev     bool     `json:"dev,omitempty"`
	Deep    bool     `json:"deep,omitempty"`
	Known   []string `json:"known,omitempty"` // CVE-…: what it is about
	Issue   string   `json:"issue,omitempty"`
	Second  string   `json:"second,omitempty"` // what an AI that read the place says: real, harmless or unsure
	Why     string   `json:"why,omitempty"`    // and why
}

// Dangers is the result of one look at a project as it lies in the folder.
type Dangers struct {
	Files    int          `json:"files"`
	Packages int          `json:"packages"`
	Took     float64      `json:"took"`
	Online   bool         `json:"online"` // packages were compared with the public list
	Problem  string       `json:"problem,omitempty"`
	List     []Danger     `json:"list"`
	Left     int          `json:"left"` // a person said they are harmless
	Site     *SiteSeen    `json:"site,omitempty"`
	Image    *ImageSeen   `json:"image,omitempty"`
	Cloud    *OutsideSeen `json:"cloud,omitempty"`
	Server   *OutsideSeen `json:"server,omitempty"`
}

// SiteSeen is the last look at the running page.
type SiteSeen struct {
	Address string   `json:"address"`
	At      int64    `json:"at"`
	Asked   int      `json:"asked"`
	Raw     []Danger `json:"raw,omitempty"`
}

// LookAtSite asks the page the person named the questions a stranger would ask. It only reads.
func (e *Engine) LookAtSite(ctx context.Context, r *Repo, address string) error {
	if strings.TrimSpace(address) == "" {
		e.DB.ExecContext(ctx, `DELETE FROM advice WHERE id=?`, "site "+r.ID)
		return e.EditTrust(func(t *Trust) error { delete(t.Sites, r.ID); return nil })
	}
	u, err := scan.SiteAddress(address)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	x, err := scan.Site(ctx, u)
	if err != nil {
		return err
	}
	s := SiteSeen{Address: u.String(), At: time.Now().Unix(), Asked: x.Asked, Raw: []Danger{}}
	for _, f := range x.Flaws {
		s.Raw = append(s.Raw, Danger{ID: dangerID("site", f.Kind, f.At, f.Text), Group: "site", Level: f.Level, Kind: f.Kind, Name: f.Name, Fix: f.Fix, Path: f.At, Text: clip(f.Text, 240), CWE: f.CWE})
	}
	if err := e.EditTrust(func(t *Trust) error {
		if t.Sites == nil {
			t.Sites = map[string]string{}
		}
		t.Sites[r.ID] = u.String()
		return nil
	}); err != nil {
		return err
	}
	e.noteAdvice(ctx, "site "+r.ID, s)
	return nil
}

func dangerID(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:6])
}

func fromFlaw(group string, f flaws.Flaw) Danger {
	d := Danger{ID: dangerID(f.Kind, f.Path, f.Text), Group: group, Level: f.Level, Kind: f.Kind, Name: f.Name, Fix: f.Fix, Path: f.Path, Line: f.Line, Text: clip(f.Text, 240), CWE: f.CWE}
	if f.From != nil && (f.From.Path != f.Path || f.From.Line != f.Line) {
		d.From, d.Entry = fmt.Sprintf("%s:%d", f.From.Path, f.From.Line), clip(f.From.Text, 240)
	}
	return d
}

// inCode finds what is wrong in the code and the settings. The same line is told once per kind.
func inCode(l []flaws.File) (out []Danger) {
	seen := map[string]bool{}
	for i, fs := range [][]flaws.Flaw{flaws.Find(l), flaws.Settings(l)} {
		for _, f := range fs {
			if d := fromFlaw([]string{"code", "setting"}[i], f); !seen[d.ID] {
				seen[d.ID] = true
				out = append(out, d)
			}
		}
	}
	return
}

func wanted(p string) bool { return flaws.Wanted(p) || flaws.IsSetting(p) }

// Dangers looks through the code, the packages and the settings of a project.
func (e *Engine) Dangers(ctx context.Context, r *Repo) (*Dangers, error) {
	begin := time.Now()
	out, err := r.G.Run(ctx, nil, nil, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	names := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	slices.Sort(names)
	names = slices.DeleteFunc(slices.Compact(names), func(n string) bool { return n == "" || !wanted(n) && !scan.IsLock(n) && !scan.Reads(n) })
	text := make([][]byte, len(names))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(names) && ctx.Err() == nil; i = int(next.Add(1)) - 1 {
				p := filepath.Join(r.Path, filepath.FromSlash(names[i]))
				if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() && st.Size() <= scan.MaxFile {
					text[i], _ = os.ReadFile(p)
				}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	res := &Dangers{List: []Danger{}}
	var l []flaws.File
	var pk []scan.Package
	where, uses := map[string]string{}, map[string][]int{}
	net := newWeb(r.Path)
	for i, n := range names {
		if text[i] == nil {
			continue
		}
		res.Files++
		if wanted(n) {
			l = append(l, flaws.File{Path: n, Text: text[i]})
		}
		if scan.IsLock(n) {
			net.add(n, text[i])
			for _, p := range scan.Packages(n, text[i]) {
				if where[p.String()] == "" {
					where[p.String()] = n
				}
				pk = append(pk, p)
			}
		}
		if scan.Reads(n) && !isTest(n) {
			scan.Uses(n, text[i], func(s string) {
				if l := uses[s]; len(l) == 0 || l[len(l)-1] != i {
					uses[s] = append(l, i)
				}
			})
		}
	}
	res.List = append(res.List, inCode(l)...)
	pk = once(pk)
	res.Packages = len(pk)
	res.List = append(res.List, oddParts(pk, where)...)
	t, _ := e.Trust()
	if t.Packages == "online" && len(pk) > 0 {
		res.Online = true
		lctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		known, err := e.known(lctx, pk, where, uses, func(l []int, funcs []string) string {
			for _, i := range l {
				if _, n := scan.Call(funcs, text[i]); n > 0 {
					return fmt.Sprintf("%s:%d", names[i], n)
				}
			}
			return ""
		})
		cancel()
		if err != nil {
			res.Problem = err.Error()
		}
		net.reach(known, pk, uses)
		res.List = append(res.List, known...)
	}
	var site SiteSeen
	if a := t.Sites[r.ID]; a != "" && e.advised(ctx, "site "+r.ID, 60*24*time.Hour, &site) && site.Address == a {
		res.List = append(res.List, site.Raw...)
		site.Raw = nil
		res.Site = &site
	}
	var image ImageSeen
	if n := t.Images[r.ID]; n != "" && e.advised(ctx, "image "+r.ID, 60*24*time.Hour, &image) && image.Name == n {
		res.List = append(res.List, image.Raw...)
		image.Raw = nil
		res.Image = &image
	}
	for g, to := range map[string]**OutsideSeen{"cloud": &res.Cloud, "server": &res.Server} {
		var s OutsideSeen
		if e.advised(ctx, g+" "+r.ID, 60*24*time.Hour, &s) {
			res.List = append(res.List, s.Raw...)
			s.Raw = nil
			*to = &s
		}
	}
	work := map[string]string{}
	if rows, err := e.DB.QueryContext(ctx, `SELECT key,issue FROM tidy_work WHERE repo_id=? AND key LIKE 'danger %'`, r.ID); err == nil {
		for rows.Next() {
			var k, i string
			if rows.Scan(&k, &i) == nil {
				work[strings.TrimPrefix(k, "danger ")] = i
			}
		}
		rows.Close()
	}
	keep := res.List[:0]
	for _, d := range res.List {
		if t.Grants[r.ID]["danger "+d.ID] != 0 {
			res.Left++
			continue
		}
		d.Issue = work[d.ID]
		keep = append(keep, d)
	}
	res.List = keep
	rank := func(d Danger) int {
		return 10*slices.Index([]string{"sure", "look", "note"}, d.Level) + slices.Index([]string{"critical", "high", "medium", "low", ""}, d.Weight)
	}
	sort.SliceStable(res.List, func(i, j int) bool {
		a, b := res.List[i], res.List[j]
		if x, y := rank(a), rank(b); x != y {
			return x < y
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	res.Took = time.Since(begin).Seconds()
	e.sorted(ctx, r, res.List)
	return res, nil
}

// once drops packages that several lock files name. One that is needed to run wins over one that is only for tests.
func once(l []scan.Package) (out []scan.Package) {
	at := map[string]int{}
	for _, p := range l {
		k := p.Eco + " " + p.String()
		if i, ok := at[k]; ok {
			out[i].Dev, out[i].Deep = out[i].Dev && p.Dev, out[i].Deep && p.Deep
			continue
		}
		at[k] = len(out)
		out = append(out, p)
	}
	return
}

// oddParts are the warnings that need no network: strange sources, names that imitate others, licences that ask for something.
func oddParts(pk []scan.Package, where map[string]string) (out []Danger) {
	add := func(p scan.Package, kind, level, name, fix, text string, cwe int) {
		out = append(out, Danger{ID: dangerID(kind, p.Eco, p.Name), Group: "package", Level: level, Kind: kind, Name: name, Fix: fix, Path: where[p.String()], Text: text, CWE: cwe, Package: p.String(), Dev: p.Dev, Deep: p.Deep})
	}
	for _, p := range scan.Strange(pk) {
		add(p, "source", "look", "This package does not come from a package registry", "Take it from the registry, or make sure that you know this address.", p.From, 829)
	}
	for _, p := range pk {
		if f := scan.Pretends(p); f != "" {
			add(p, "pretends", "look", "The name is one letter away from "+f, "Check that you did not mean "+f+". Imitated names are a common trap.", p.String(), 1357)
		}
		if scan.Copyleft(p.License) && !p.Dev {
			add(p, "licence", "look", "The licence can oblige you to publish your own code", "Ask somebody who knows licences, or take another package.", p.License, 0)
		}
		if p.Script {
			add(p, "script", "note", "Runs a program of its own while it is installed", "Fine for packages that have to build something. It is also how harmful packages get in.", p.String(), 829)
		}
	}
	return
}

// known compares the packages with the public list and says which version is without the holes.
func (e *Engine) known(ctx context.Context, pk []scan.Package, where map[string]string, uses map[string][]int, call func([]int, []string) string) ([]Danger, error) {
	var names []string
	for _, p := range pk {
		names = append(names, p.Eco+" "+p.String())
	}
	sort.Strings(names)
	key := "look " + dangerID(names...)
	var v []scan.Verdict
	if !e.advised(ctx, key, 6*time.Hour, &v) {
		var err error
		if v, err = scan.LookUp(ctx, pk); err != nil {
			return nil, err
		}
		e.noteAdvice(ctx, key, v)
	}
	have, fresh := map[string]scan.Advice{}, []string{}
	for _, x := range v {
		for _, id := range x.IDs {
			var a scan.Advice
			if e.advised(ctx, "advice2 "+id, 30*24*time.Hour, &a) {
				have[id] = a
			} else {
				fresh = append(fresh, id)
			}
		}
	}
	err := scan.Advise(ctx, fresh, have)
	for _, id := range fresh {
		if a, ok := have[id]; ok {
			e.noteAdvice(ctx, "advice2 "+id, a)
		}
	}
	by := map[string]scan.Package{}
	for _, p := range pk {
		by[p.Eco+" "+p.String()] = p
	}
	var out []Danger
	for _, x := range v {
		p, ok := by[x.Package.Eco+" "+x.Package.String()]
		if !ok {
			continue
		}
		d := Danger{ID: dangerID("known", p.Eco, p.String()), Group: "package", Kind: "known", Path: where[p.String()], Package: p.String(), Dev: p.Dev, Deep: p.Deep, CWE: 1395, Text: p.String()}
		if x.Bad {
			d.Kind, d.Level, d.Weight, d.Used = "bad", "sure", "critical", ""
			if uses != nil {
				d.Used = scan.Used(p, scan.Advice{}, uses)
			}
			d.Name, d.Fix = "This package is reported as malicious", "Remove it, and change every password and key that was on a computer where it was installed."
			out = append(out, d)
			continue
		}
		seen, open := map[string]bool{}, false
		silent, exact := true, true // no function with a hole is called
		for _, id := range x.IDs {
			a := have[id]
			name := a.CVE
			if name == "" {
				name = id
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			d.Known = append(d.Known, strings.TrimSuffix(name+": "+a.Text, ": "))
			if u := scan.Used(p, a, uses); uses != nil && d.Used != "yes" {
				d.Used = u
			}
			for _, f := range a.Funcs {
				if len(d.funcs) < 12 && !slices.Contains(d.funcs, f) {
					d.funcs = append(d.funcs, f)
				}
			}
			var in []int // files that bring the package in
			for _, k := range scan.Keys(p, a, uses) {
				in = append(in, uses[k]...)
			}
			slices.Sort(in)
			if len(in) > 0 && len(a.Funcs) == 0 {
				silent = false
			} else if len(in) > 0 {
				exact = exact && a.Exact
				for _, f := range a.Funcs {
					if len(d.Funcs) < 6 && !slices.Contains(d.Funcs, f) {
						d.Funcs = append(d.Funcs, f)
					}
				}
				if at := call(slices.Compact(in), a.Funcs); at != "" {
					silent = false
					if d.Called == "" {
						d.Called = at
					}
				}
			}
			if f := a.Fix(p); f == "" {
				open = true
			} else if d.To == "" || scan.Older(d.To, f) {
				d.To = f
			}
			if w := []string{"", "low", "medium", "high", "critical"}; slices.Index(w, a.Weight) > slices.Index(w, d.Weight) {
				d.Weight = a.Weight
			}
		}
		if silent && d.Used == "yes" {
			d.Called = "unclear"
			if exact {
				d.Called = "no"
			}
		}
		d.Name = fmt.Sprintf("%d known holes in %s", len(seen), p.Name)
		if len(seen) == 1 {
			d.Name = "A known hole in " + p.Name
		}
		switch {
		case d.To == "":
			d.Fix = "There is no version without it yet. Check whether you need the package."
		case open:
			d.Fix = "Move to " + d.To + " or newer. That closes all but those that nobody has fixed yet."
		default:
			d.Fix = "Move to " + d.To + " or newer."
		}
		switch {
		case uses == nil && d.To == "": // in an image, where nobody can say what is used
			d.Level = "note"
		case uses == nil && (d.Weight == "critical" || d.Weight == "high"):
			d.Level = "sure"
		case d.Dev || d.Used == "no" && d.Weight != "critical" || d.Weight == "low":
			d.Level = "note"
		case d.Called == "no" && d.Weight != "critical":
			d.Level = "note"
		case d.Called == "no":
			d.Level = "look"
		case d.Used == "yes" && (d.Weight == "critical" || d.Weight == "high"):
			d.Level = "sure"
		default:
			d.Level = "look"
		}
		out = append(out, d)
	}
	return out, err
}

func (e *Engine) advised(ctx context.Context, key string, long time.Duration, into any) bool {
	var s string
	err := e.DB.QueryRowContext(ctx, `SELECT data FROM advice WHERE id=? AND at>?`, key, time.Now().Add(-long).Unix()).Scan(&s)
	return err == nil && json.Unmarshal([]byte(s), into) == nil
}

func (e *Engine) noteAdvice(ctx context.Context, key string, v any) {
	e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO advice(id,at,data) VALUES(?,?,?)`, key, time.Now().Unix(), jsonOf(v))
	e.DB.ExecContext(ctx, `DELETE FROM advice WHERE at<?`, time.Now().Add(-60*24*time.Hour).Unix())
}

// Parts is the list of all packages in the format that customers and authorities ask for.
func (e *Engine) Parts(ctx context.Context, r *Repo) ([]byte, error) {
	out, err := r.G.Run(ctx, nil, nil, "ls-files", "-co", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var pk []scan.Package
	for _, n := range strings.Split(string(out), "\x00") {
		if n != "" && scan.IsLock(n) {
			p := filepath.Join(r.Path, filepath.FromSlash(n))
			if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
				if b, err := os.ReadFile(p); err == nil {
					pk = append(pk, scan.Packages(n, b)...)
				}
			}
		}
	}
	return scan.Parts(r.Name, once(pk), time.Now()), nil
}

// DangerIssue writes one danger down as a task with points an agent has to meet.
func (e *Engine) DangerIssue(ctx context.Context, r *Repo, author, id string) (*Object, error) {
	x, err := e.Dangers(ctx, r)
	if err != nil {
		return nil, err
	}
	for _, d := range x.List {
		if d.ID != id {
			continue
		}
		if d.Issue != "" {
			if o, err := e.Get(ctx, r, Issues, d.Issue); err == nil {
				return o, nil
			}
		}
		at := d.Path
		if d.Line > 0 {
			at = fmt.Sprintf("%s:%d", d.Path, d.Line)
		}
		body := d.Name + ".\n\nWhere: " + at + "\n\n```\n" + strings.ReplaceAll(d.Text, "```", "") + "\n```\n"
		if d.From != "" {
			body += "\nWhat a stranger sends comes in at " + d.From + ":\n\n```\n" + strings.ReplaceAll(d.Entry, "```", "") + "\n```\n"
		}
		if len(d.Known) > 0 {
			body += "\nKnown:\n- " + strings.Join(d.Known, "\n- ") + "\n"
		}
		body += "\nHow to close it: " + d.Fix
		var points string
		if d.Group == "cloud" || d.Group == "server" {
			points = "The files in this project that set this up are changed, or the summary tells the person step by step what to change themselves\nNothing was changed at the cloud or on the server by the AI"
		} else if d.Group == "site" {
			points = "The settings in this project that make the running page behave like this are changed, or the summary says where the person has to change them\nThe page still works"
		} else if d.Group == "image" {
			points = "The Dockerfile and what belongs to it are changed so that a newly built image does not have this any more\nThe image can be built, and the program in it starts"
		} else if d.Group == "package" {
			points = "The package is on a version without the hole, or gone\nThe project builds and the check passes, and no test was changed to get there"
		} else {
			body += "\n\nFirst make sure that it is a real hole. If it is not, change nothing and say why in the summary. Look for the same mistake in other places and close those too."
			points = "A test sends what an attacker would send, fails without the change and passes with it, or the summary says why a test is not possible\nWhat worked before still works\nThe check passes, and no other test was changed to get there"
		}
		prio := map[string]string{"sure": "high", "look": "medium"}[d.Level]
		if prio == "" {
			prio = "low"
		}
		o, err := e.IssueCreate(ctx, r, author, "Close a hole: "+d.Name, body, prio, "manual")
		if err != nil {
			return nil, err
		}
		if o, err = e.SetPoints(ctx, r, author, o.ID, points, true); err != nil {
			return nil, err
		}
		_, err = e.DB.ExecContext(ctx, `INSERT OR REPLACE INTO tidy_work(repo_id,key,issue) VALUES(?,?,?)`, r.ID, "danger "+d.ID, o.ID)
		return o, err
	}
	return nil, fmt.Errorf("this is not on the list any more")
}

// newDangers are the holes in code and settings that a change brings in. It reads both versions whole, because a value
// can travel through files that the change leaves alone.
func (e *Engine) newDangers(ctx context.Context, r *Repo, from, to string, files []string) ([]Danger, error) {
	if !slices.ContainsFunc(files, wanted) {
		return nil, nil
	}
	at := func(c string) (map[string]Danger, error) {
		l, err := r.allFiles(ctx, c)
		if err != nil {
			return nil, err
		}
		var ask, name []string
		for _, b := range l {
			if wanted(b.path) {
				ask, name = append(ask, b.sha), append(name, b.path)
			}
		}
		if len(ask) == 0 {
			return nil, nil
		}
		if len(ask) > 6000 { // too much to hold twice, so only what the change touches
			ask, name = nil, nil
			for _, b := range l {
				if wanted(b.path) && slices.Contains(files, b.path) {
					ask, name = append(ask, b.sha), append(name, b.path)
				}
			}
			if len(ask) == 0 {
				return nil, nil
			}
		}
		text, err := r.batch(ctx, ask)
		if err != nil {
			return nil, err
		}
		fs := make([]flaws.File, len(ask))
		for i := range ask {
			fs[i] = flaws.File{Path: name[i], Text: text[i]}
		}
		m := map[string]Danger{}
		for _, d := range inCode(fs) {
			m[d.ID] = d
		}
		return m, nil
	}
	now, err := at(to)
	if err != nil {
		return nil, err
	}
	if !func() bool {
		for _, d := range now {
			if d.Level != "note" {
				return true
			}
		}
		return false
	}() {
		return nil, nil
	}
	was, err := at(from)
	if err != nil {
		return nil, err
	}
	t, _ := e.Trust()
	var out []Danger
	for id, d := range now {
		if _, old := was[id]; !old && d.Level != "note" && t.Grants[r.ID]["danger "+id] == 0 {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return out[i].Level == "sure"
		}
		return out[i].Path+fmt.Sprintf("%7d", out[i].Line) < out[j].Path+fmt.Sprintf("%7d", out[j].Line)
	})
	return out, nil
}
