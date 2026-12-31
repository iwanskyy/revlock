package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"revlock/internal/tokens"
)

// Memory is what a project has learned about itself and how often that was right.
type Memory struct {
	At      int64            `json:"at"`
	Head    string           `json:"head"`
	Changes int              `json:"changes"` // past changes it learned from
	Asked   int              `json:"asked"`   // later changes it was tested on, none of which it had seen
	First   int              `json:"first"`   // of these: the first file named was right
	Five    int              `json:"five"`    // … one of the first five was right
	Plain   int              `json:"plain"`   // the same five by searching for the words alone
	Weight  [signs]float64   `json:"weight"`
	Signs   []MemorySign     `json:"signs"`
	Tried   []MemoryExample  `json:"tried"`
	Live    map[string]int64 `json:"live,omitempty"` // how it did for agents since: asked, right
}

type MemorySign struct {
	Name  string  `json:"name"`
	Share float64 `json:"share"`
}

type MemoryExample struct {
	Task  string   `json:"task"`
	Said  []string `json:"said"`
	Right []string `json:"right"`
	Hit   bool     `json:"hit"`
}

// signNames are the kinds of signs as a person reads them. Several weights belong to one kind.
var signNames = []struct {
	name string
	k    []int
}{
	{"words", []int{byBody, byCover, byPart}},
	{"names", []int{byName, byDeclared}},
	{"paths", []int{byPath, byBase}},
	{"past", []int{bySimilar, byLed, byFolder}},
	{"habit", []int{byOften, byLately}},
	{"links", []int{byNear, byAlong}},
}

// memoryOf reads what was learned, or nil.
func (e *Engine) memoryOf(ctx context.Context, r *Repo) *Memory {
	var raw string
	if e.DB.QueryRowContext(ctx, `SELECT data FROM memory WHERE repo_id=?`, r.ID).Scan(&raw) != nil {
		return nil
	}
	m := &Memory{}
	if json.Unmarshal([]byte(raw), m) != nil || len(m.Signs) == 0 {
		return nil
	}
	return m
}

const (
	testedOn  = 100
	learnFrom = 250
)

// Study lets the project learn from its own history, and tests honestly what that is worth: the code is taken as it stood
// before the last changes, the memory sees nothing newer, and then it is asked about each of these changes.
func (e *Engine) Study(ctx context.Context, r *Repo) (*Memory, error) {
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil, err
	}
	h, err := e.history(ctx, r)
	if err != nil {
		return nil, err
	}
	m := &Memory{At: time.Now().Unix(), Head: h.head, Changes: len(h.past), Weight: general}
	if n := min(testedOn, len(h.past)/3); n >= 5 {
		old, err := e.brainAt(ctx, r, h.past[n].sha)
		if err != nil {
			return nil, err
		}
		p := newPlaces(old, h.past)
		test, known := p.lessons(0, n), p.lessons(n, n+learnFrom)
		p.weight = learn(general, known, 60, 30)
		var plain [signs]float64
		plain[byBody], plain[byName], plain[byPath] = 1, 1, 1
		for _, l := range test {
			m.Asked++
			said := best(p.sum(l.signs), 5)
			hit := false
			for i, f := range said {
				if hasInt(l.right, f) {
					if hit = true; i == 0 {
						m.First++
					}
				}
			}
			if hit {
				m.Five++
			}
			w := p.weight
			p.weight = plain
			for _, f := range best(p.sum(l.signs), 5) {
				if hasInt(l.right, f) {
					m.Plain++
					break
				}
			}
			p.weight = w
			if len(m.Tried) < 12 {
				x := MemoryExample{Task: clip(l.task, 160), Hit: hit}
				for _, f := range said {
					x.Said = append(x.Said, p.files[f].Path)
				}
				for _, f := range l.right {
					x.Right = append(x.Right, p.files[f].Path)
				}
				m.Tried = append(m.Tried, x)
			}
		}
		m.Weight = learn(general, append(test, known...), 60, 30) // from now on it may use everything
	}
	// How much each kind of sign counts: its weight times how far it tells files apart.
	all := 0.0
	for _, s := range signNames {
		x := 0.0
		for _, k := range s.k {
			x += math.Abs(m.Weight[k])
		}
		m.Signs = append(m.Signs, MemorySign{s.name, x})
		all += x
	}
	for i := range m.Signs {
		m.Signs[i].Share = math.Round(m.Signs[i].Share/all*100) / 100
	}
	_ = b
	raw, _ := json.Marshal(m)
	if _, err := e.DB.ExecContext(ctx, `INSERT INTO memory(repo_id,at,head,data) VALUES(?,?,?,?) ON CONFLICT(repo_id) DO UPDATE SET at=excluded.at, head=excluded.head, data=excluded.data`, r.ID, m.At, m.Head, string(raw)); err != nil {
		return nil, err
	}
	e.publish("memory.changed", map[string]string{"repo_id": r.ID})
	return m, nil
}

// StudyWhenDue learns again when enough has happened since. It is called now and then in the background.
func (e *Engine) StudyWhenDue(ctx context.Context, r *Repo) error {
	h, err := e.history(ctx, r)
	if err != nil || h.head == "" {
		return err
	}
	if m := e.memoryOf(ctx, r); m != nil && (m.Head == h.head || time.Now().Unix()-m.At < 86400 && len(h.past)-m.Changes < 20) {
		return nil
	}
	_, err = e.Study(ctx, r)
	return err
}

func hasInt(l []int, x int) bool {
	for _, y := range l {
		if x == y {
			return true
		}
	}
	return false
}

// brainAt reads the project as it stood at an earlier commit, without touching any file.
func (e *Engine) brainAt(ctx context.Context, r *Repo, sha string) (*Brain, error) {
	out, err := r.G.Run(ctx, nil, nil, "ls-tree", "-r", "-l", "-z", sha)
	if err != nil {
		return nil, err
	}
	b := &Brain{Files: map[string]*BrainFile{}}
	var in bytes.Buffer
	var names []string
	for _, l := range strings.Split(string(out), "\x00") {
		meta, n, ok := strings.Cut(l, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 4 || f[1] != "blob" || len(names) == brainMaxFiles || generated.MatchString(n) || langs[strings.ToLower(path.Ext(n))] == "" {
			continue
		}
		size := 0
		if fmt.Sscan(f[3], &size); size > brainMaxSize {
			continue
		}
		in.WriteString(f[2] + "\n")
		names = append(names, n)
	}
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { pw.CloseWithError(r.G.Stream(ctx, &in, pw, "cat-file", "--batch")) }()
	type job struct {
		name string
		src  []byte
	}
	jobs := make(chan job, 32)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for j := range jobs {
				p := parseFile(j.name, j.src)
				mu.Lock()
				b.Files[j.name] = &BrainFile{Path: j.name, Area: area(j.name), Test: isTest(j.name), Lines: p.lines, Symbols: p.symbols, src: p}
				mu.Unlock()
			}
		})
	}
	rd := bufio.NewReaderSize(pr, 1<<20)
	for _, n := range names {
		var head string
		if head, err = rd.ReadString('\n'); err != nil {
			break
		}
		var id, kind string
		size := 0
		if k, _ := fmt.Sscan(head, &id, &kind, &size); k != 3 {
			continue
		}
		src := make([]byte, size+1)
		if _, err = io.ReadFull(rd, src); err != nil {
			break
		}
		if src = src[:size]; !bytes.Contains(src[:min(size, 800)], []byte{0}) {
			jobs <- job{n, src}
		}
	}
	close(jobs)
	wg.Wait()
	if err != nil {
		return nil, err
	}
	b.connect(r.Path)
	return b, nil
}

// Pack answers "what do I need to know to do this?" with as few tokens as possible.
func (e *Engine) Pack(ctx context.Context, r *Repo, task string, most int) (string, error) {
	if len(strings.TrimSpace(task)) < 3 {
		return "", errors.New("say in one or two sentences what you are going to do")
	}
	if most <= 0 {
		most = 3000
	}
	most = min(max(most, 600), 20000)
	b, err := e.Brain(ctx, r)
	if err != nil {
		return "", err
	}
	h, err := e.history(ctx, r)
	if err != nil {
		return "", err
	}
	p := newPlaces(b, h.past)
	if m := e.memoryOf(ctx, r); m != nil {
		p.weight = m.Weight
	}
	if len(p.files) == 0 {
		return "This project has no code yet.", nil
	}
	o := p.look(task, 0)
	sum := p.sum(o)
	order := best(sum, 8)
	if o[order[0]][byBody] == 0 && o[order[0]][byPath] == 0 && o[order[0]][byLed] == 0 {
		return "Nothing here speaks of that. Say it with the words this project uses, or look at brain_map.", nil
	}
	q := wordsIn(task)
	var said []string
	for _, i := range order {
		said = append(said, p.files[i].Path)
	}
	// Texts and guides change with almost everything, and there is no function in them to show. They come last, by name.
	var plain []int
	order = nil
	for _, i := range best(sum, 24) {
		if len(p.files[i].Symbols) == 0 {
			plain = append(plain, i)
		} else if len(order) < 8 {
			order = append(order, i)
		}
	}
	if len(order) == 0 {
		order, plain = plain[:min(len(plain), 8)], nil
	}
	all, share := 0.0, map[int]float64{}
	for _, i := range best(sum, 60) {
		if len(plain) > 0 && len(p.files[i].Symbols) == 0 {
			continue
		}
		x := math.Exp(sum[i] - sum[order[0]])
		share[i] = x
		all += x
	}
	var out, more strings.Builder
	whole, used := 0, 0
	var code []string
	for rank, i := range order {
		f := p.files[i]
		sure := int(math.Round(100 * share[i] / all))
		if rank > 0 && sure < 2 && rank > 4 {
			break
		}
		code = append(code, f.Path)
		head := fmt.Sprintf("%s (%d%%%s)\n", f.Path, sure, whyText(o[i]))
		src, err := os.ReadFile(filepath.Join(r.Path, filepath.FromSlash(f.Path)))
		if err != nil {
			continue
		}
		// The likelier a file, the more of it is shown. Whoever has to find out reads the first files whole.
		room := (most - used) * min(70, 25+sure) / 100
		if rank > 0 && sure < 8 || room < 80 {
			more.WriteString(head)
			continue
		}
		whole += tokens.About(string(src))
		out.WriteString("== " + head)
		used += tokens.About(head)
		l := strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")
		type part struct {
			i     int
			score float64
		}
		var parts []part
		for k := range f.Symbols {
			if k >= len(f.src.parts) || f.Symbols[k].Line < 1 || f.Symbols[k].Line > len(l) {
				continue
			}
			s, n := 0.0, 0.0
			for _, w := range f.src.parts[k] {
				n += float64(w.n)
			}
			for w := range q {
				if c := float64(countOf(f.src.parts[k], w)); c > 0 {
					s += p.rare(w) * c * 2.2 / (c + 1.2*(0.4+0.6*n/120))
				}
			}
			eachWord(f.Symbols[k].Name, func(w string) {
				if q[hashWord(w)] {
					s += 1.5 * p.rare(hashWord(w))
				}
			})
			if s > 0 {
				parts = append(parts, part{k, s})
			}
		}
		sort.SliceStable(parts, func(a, b int) bool { return parts[a].score > parts[b].score })
		shown := map[int]bool{}
		var names []string
		for n, x := range parts {
			if n > 5 || n > 0 && x.score < parts[0].score*0.45 {
				break
			}
			from, to := partOf(l, f.Symbols, x.i)
			if shown[from] {
				continue
			}
			var t strings.Builder
			for k := from; k < to; k++ {
				fmt.Fprintf(&t, "%d\t%s\n", k+1, l[k])
			}
			c := tokens.About(t.String())
			if c > room {
				names = append(names, fmt.Sprintf("%s:%d-%d", f.Symbols[x.i].Name, from+1, to))
				continue
			}
			room -= c
			used += c
			shown[from] = true
			out.WriteString(t.String())
		}
		if len(shown) == 0 && len(names) == 0 {
			for k, s := range f.Symbols {
				if k == 12 {
					break
				}
				names = append(names, fmt.Sprintf("%s:%d", s.Name, s.Line))
			}
		}
		if len(names) > 0 {
			t := "also here: " + strings.Join(names, ", ") + "\n"
			used += tokens.About(t)
			out.WriteString(t)
		}
	}
	if more.Len() > 0 {
		out.WriteString("== Less likely, look only if it is not above\n" + more.String())
	}
	if len(plain) > 0 && sum[plain[0]] > sum[order[0]]-3 {
		out.WriteString("== Often changes with such work, look at it at the end\n")
		for _, i := range plain[:min(3, len(plain))] {
			if sum[i] > sum[order[0]]-3 {
				fmt.Fprintf(&out, "%s%s\n", p.files[i].Path, linesWith(filepath.Join(r.Path, filepath.FromSlash(p.files[i].Path)), q, p))
			}
		}
	}
	if t := e.packNotes(ctx, r, b, task, said); t != "" {
		out.WriteString(t)
	}
	if t := b.testsFor(code[:min(3, len(code))]); len(t) > 0 {
		out.WriteString("== Tests that reach this\n" + strings.Join(t, "\n") + "\n")
	}
	text := out.String()
	used = tokens.About(text)
	if whole > used {
		e.Saved(ctx, r, "pack", used, whole)
	}
	files, _ := json.Marshal(said)
	if l, err := e.LaneAt(ctx, r); err == nil {
		e.DB.ExecContext(ctx, `INSERT INTO packs(repo_id,lane,at,task,files) VALUES(?,?,?,?,?)`, r.ID, l.ID, time.Now().Unix(), clip(task, 300), string(files))
	}
	return text + "Read more of a file with brain_code. Percent: how likely the change belongs there, learned from this project's history.\n", nil
}

// linesWith names the lines of a text that speak most of what is asked.
func linesWith(name string, q map[wordOf]bool, p *places) string {
	src, err := os.ReadFile(name)
	if err != nil || len(src) > 2<<20 {
		return ""
	}
	type line struct {
		n int
		s float64
	}
	var l []line
	for i, t := range strings.Split(string(src), "\n") {
		s, seen := 0.0, map[wordOf]bool{}
		eachWord(clip(t, 2000), func(w string) {
			if h := hashWord(w); q[h] && !seen[h] {
				seen[h] = true
				s += p.rare(h)
			}
		})
		if len(seen) > 1 {
			l = append(l, line{i + 1, s})
		}
	}
	sort.SliceStable(l, func(a, b int) bool { return l[a].s > l[b].s })
	t := ""
	for i, x := range l[:min(3, len(l))] {
		t += map[bool]string{true: ", line ", false: ", "}[i == 0] + fmt.Sprint(x.n)
	}
	return t
}

// whyText names the two strongest reasons.
func whyText(o [signs]float64) string {
	type reason struct {
		s float64
		t string
	}
	l := []reason{{o[byBody], "uses these words"}, {o[byName] * 1.2, "names in it match"}, {o[byPath] * 1.5, "its path matches"}, {o[byDeclared] * 2, "declares a name you wrote"},
		{o[bySimilar], "similar changes were here"}, {o[byLed], "these words led here before"}, {o[byAlong] * 0.6, "changes together with the ones above"}, {o[byNear] * 0.5, "linked to the ones above"}, {o[byLately] * 0.4, "changed lately"}}
	sort.SliceStable(l, func(i, j int) bool { return l[i].s > l[j].s })
	t := ""
	for _, x := range l[:2] {
		if x.s >= 0.3 {
			t += ", " + x.t
		}
	}
	return t
}

// packNotes adds what was decided or did not work, in few words.
func (e *Engine) packNotes(ctx context.Context, r *Repo, b *Brain, task string, files []string) string {
	var ws []string
	for _, w := range ftsWord.FindAllString(strings.ToLower(task), 30) {
		if len(w) > 2 && !stop[w] && !has(ws, w) {
			ws = append(ws, w)
		}
	}
	if len(ws) == 0 {
		return ""
	}
	l, err := e.searchAny(ctx, r, Notes, ws, 4)
	if err != nil || len(l) == 0 {
		return ""
	}
	e.Doubt(ctx, r, l)
	var out strings.Builder
	for _, o := range l {
		fmt.Fprintf(&out, "%s: %s", kindName(o.Fields["kind"]), o.Fields["title"])
		if t := strings.Join(strings.Fields(o.Fields["body"]), " "); t != "" {
			out.WriteString(". " + clip(t, 220))
		}
		if t := o.Fields["doubt"]; t != "" {
			out.WriteString(" (" + t + ")")
		}
		out.WriteString("\n")
	}
	return "== Decided or tried before\n" + out.String()
}

func (b *Brain) testsFor(files []string) (out []string) {
	for _, f := range files {
		t := b.testsOf(f)
		name := strings.TrimSuffix(path.Base(f), path.Ext(f))
		far := func(x string) int {
			switch {
			case strings.Contains(path.Base(x), name):
				return 0
			case path.Dir(x) == path.Dir(f):
				return 1
			}
			return 2
		}
		sort.Slice(t, func(i, j int) bool {
			if far(t[i]) != far(t[j]) {
				return far(t[i]) < far(t[j])
			}
			return t[i] < t[j]
		})
		for _, x := range t {
			if !has(out, x) && len(out) < 6 {
				out = append(out, x)
			}
		}
	}
	return
}

// packRight notes for the packs of a lane whether the change really went where they said.
func (e *Engine) packRight(ctx context.Context, r *Repo, lane string, changed []string) {
	rows, err := e.DB.QueryContext(ctx, `SELECT rowid, files FROM packs WHERE repo_id=? AND lane=? AND hit IS NULL`, r.ID, lane)
	if err != nil {
		return
	}
	set := map[int64]bool{}
	for rows.Next() {
		var id int64
		var raw string
		var files []string
		if rows.Scan(&id, &raw); json.Unmarshal([]byte(raw), &files) != nil {
			continue
		}
		hit := false
		for _, f := range files[:min(5, len(files))] {
			hit = hit || has(changed, f)
		}
		set[id] = hit
	}
	rows.Close()
	for id, hit := range set {
		if _, err := e.DB.ExecContext(ctx, `UPDATE packs SET hit=? WHERE rowid=?`, hit, id); err != nil {
			log.Print(err)
		}
	}
}

// Likely names the few files a task will most probably change, so that two agents are not sent to the same ones.
// Nothing when the words of the task point nowhere.
func (e *Engine) Likely(ctx context.Context, r *Repo, task string) []string {
	b, err := e.Brain(ctx, r)
	if err != nil {
		return nil
	}
	h, err := e.history(ctx, r)
	if err != nil {
		return nil
	}
	p := newPlaces(b, h.past)
	if len(p.files) == 0 {
		return nil
	}
	o := p.look(task, 0)
	sum := p.sum(o)
	var out []string
	for _, i := range best(sum, 3) {
		// Only what is nearly as likely as the first: a long tail would keep every task waiting for every other.
		if (o[i][byBody] > 0 || o[i][byPath] > 0 || o[i][byLed] > 0) && (len(out) == 0 || sum[i] > sum[best(sum, 1)[0]]-1) {
			out = append(out, p.files[i].Path)
		}
	}
	return out
}
