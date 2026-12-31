package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"revlock/internal/config"
	"revlock/internal/gitx"
	"revlock/internal/runner"
	"revlock/internal/store"
)

// An effect is what a piece of work did, told for somebody who does not read code: one sentence, and the page before and
// after. The pictures are taken by Revlock itself, of the two versions, in clean containers.

type Pair struct {
	Page   string     `json:"page"`
	Before string     `json:"before,omitempty"` // of a kept picture. Empty when the page is new
	After  string     `json:"after,omitempty"`  // empty when the page is gone
	Box    [4]float64 `json:"box"`              // where they differ: left, top, width, height, as parts of the whole
}

type Effect struct {
	ID     string   `json:"id"` // of the lane
	Title  string   `json:"title"`
	Plain  string   `json:"plain,omitempty"`
	Who    string   `json:"who"`
	State  string   `json:"state"` // ready or landed
	At     string   `json:"at"`
	Issue  string   `json:"issue,omitempty"`
	Points []Point  `json:"points"`
	Pics   string   `json:"pics"` // "", making, done, same or failed
	Note   string   `json:"note,omitempty"`
	Pairs  []Pair   `json:"pairs"`
	Undo   string   `json:"undo,omitempty"` // "yes" when it can be taken back, "asked" and "done" when somebody did
	DB     []string `json:"db,omitempty"`   // what changes in the database
	Undoes bool     `json:"undoes,omitempty"`
}

const maxPages = 4

// SetPlain keeps the sentence that says what is different now for whoever uses the product.
func (e *Engine) SetPlain(ctx context.Context, r *Repo, l *Lane, s string) error {
	_, err := e.setLane(ctx, r, l, map[string]string{"plain": clip(strings.Join(strings.Fields(s), " "), 300)})
	return err
}

// Effects lists finished work, newest first.
func (e *Engine) Effects(ctx context.Context, r *Repo) ([]*Effect, error) {
	all, err := e.List(ctx, r, Lanes, "", nil)
	if err != nil {
		return nil, err
	}
	rows, err := e.DB.QueryContext(ctx, `SELECT lane,state,note,pairs FROM effects WHERE repo_id=?`, r.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type kept struct{ state, note, pairs string }
	pics := map[string]kept{}
	for rows.Next() {
		var uid string
		var k kept
		if err := rows.Scan(&uid, &k.state, &k.note, &k.pairs); err != nil {
			return nil, err
		}
		pics[uid] = k
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	keys, err := e.Trusted(ctx, r)
	if err != nil {
		return nil, err
	}
	undone := map[string]string{}
	for _, o := range all {
		if u := o.Fields["undoes"]; u != "" && o.Fields["state"] != laneDropped && undone[u] != "done" {
			undone[u] = map[bool]string{true: "done", false: "asked"}[o.Fields["state"] == laneLanded]
		}
	}
	out := []*Effect{}
	for _, o := range all {
		f := o.Fields
		if f["state"] != laneLanded && f["state"] != laneReady {
			continue
		}
		x := &Effect{ID: o.ID, Title: f["title"], Plain: f["plain"], Who: f["agent"], State: f["state"], At: o.UpdatedAt, Issue: f["issue"], Points: []Point{}, Pairs: []Pair{}, Undoes: f["undoes"] != "", DB: lines(f["db"])}
		if x.Who == "" {
			x.Who = person(f["owner"])
		}
		if v := e.readReview(f["review"], f["uid"], keys); v != nil && v.Head == f["head"] {
			x.Points = v.Points
		}
		if k, ok := pics[f["uid"]]; ok {
			x.Pics, x.Note = k.state, k.note
			unJSON(k.pairs, &x.Pairs)
		}
		if x.State == laneLanded && f["pr"] != "" {
			if x.Undo = undone[o.ID]; x.Undo == "" {
				x.Undo = "yes"
			}
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b *Effect) int { return strings.Compare(b.At, a.At) })
	return out[:min(len(out), 60)], nil
}

// sides finds the two versions a piece of work lies between.
func (e *Engine) sides(ctx context.Context, r *Repo, f map[string]string) (before, after string, err error) {
	after = f["merge"]
	if f["state"] == laneLanded {
		o, err := e.Get(ctx, r, PRs, f["pr"])
		if err != nil {
			return "", "", err
		}
		after = o.Fields["merge_sha"]
	}
	if after == "" || !r.G.Has(ctx, after) {
		return "", "", errors.New("this version is not on this computer")
	}
	before, err = r.G.Commit(ctx, after+"^1")
	return before, after, err
}

// WantsPictures lists finished work of this computer that nobody took pictures of yet. A site has to be set up for that.
func (e *Engine) WantsPictures(ctx context.Context, r *Repo) (ids []string) {
	if r.Cfg == nil || r.Cfg.Preview.Command == "" || r.Cfg.Runner.Engine == "host" || len(e.Missing(r)) > 0 {
		return nil
	}
	all, err := e.List(ctx, r, Lanes, "", map[string]string{"state": laneReady})
	if err != nil {
		return nil
	}
	for _, o := range all {
		if f := o.Fields; f["owner"] == owner() {
			var head string
			e.DB.QueryRowContext(ctx, `SELECT head FROM effects WHERE repo_id=? AND lane=?`, r.ID, f["uid"]).Scan(&head)
			if head != f["head"] {
				ids = append(ids, o.ID)
			}
		}
	}
	return
}

// Pictures starts the site twice, as it was before a piece of work and as it is with it, and keeps what looks different.
func (e *Engine) Pictures(ctx context.Context, r *Repo, id string) error {
	o, err := e.Get(ctx, r, Lanes, id)
	if err != nil {
		return err
	}
	f := o.Fields
	if f["state"] != laneReady && f["state"] != laneLanded {
		return errors.New("this work is not finished yet")
	}
	keep := func(state, note string, l []Pair) error {
		if l == nil {
			l = []Pair{}
		}
		_, err := e.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO effects(repo_id,lane,head,at,state,note,pairs) VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(repo_id,lane) DO UPDATE SET head=excluded.head,at=excluded.at,state=excluded.state,note=excluded.note,pairs=excluded.pairs`,
			r.ID, f["uid"], f["head"], time.Now().Unix(), state, clip(note, 600), jsonOf(l))
		e.laneChanged(r, id)
		return err
	}
	if err := keep("making", "", nil); err != nil {
		return err
	}
	pairs, err := e.pictures(ctx, r, f)
	switch {
	case err != nil:
		keep("failed", err.Error(), nil)
		return err
	case len(pairs) == 0:
		return keep("same", "", nil)
	}
	return keep("done", "", pairs)
}

func (e *Engine) pictures(ctx context.Context, r *Repo, f map[string]string) ([]Pair, error) {
	before, after, err := e.sides(ctx, r, f)
	if err != nil {
		return nil, err
	}
	raw, err := r.G.Run(ctx, nil, nil, "show", after+":"+config.FileName)
	if err != nil {
		return nil, config.ErrMissing
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		return nil, err
	}
	c := *r
	c.Cfg = cfg
	switch {
	case cfg.Preview.Command == "":
		return nil, errors.New("revlock.toml does not say how to start the site")
	case cfg.Runner.Engine == "host" || cfg.Runner.Image == "":
		return nil, errors.New("pictures are taken only of a site in a container, and this project's checks use none")
	}
	if m := e.Missing(&c); len(m) > 0 {
		return nil, &PermissionError{m}
	}
	pages := []string{}
	add := func(p string) {
		if p != "" && len(pages) < maxPages && !slices.Contains(pages, p) {
			pages = append(pages, p)
		}
	}
	keys, err := e.Trusted(ctx, r)
	if err != nil {
		return nil, err
	}
	if v := e.readReview(f["review"], f["uid"], keys); v != nil {
		for _, p := range v.Points {
			add(p.Page)
		}
	}
	for _, p := range cfg.Preview.Pages {
		add(p)
	}
	add("/")
	release, err := e.slot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, config.Dur(cfg.Runner.Timeout, 15*time.Minute))
	defer cancel()
	now, err := e.look(ctx, &c, after, pages)
	if err != nil {
		return nil, err
	}
	was, err := e.look(ctx, &c, before, pages)
	if err != nil { // the site may not have run at all before this
		was = map[string][]byte{}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	var out []Pair
	for _, p := range pages {
		a, b := was[p], now[p]
		if a == nil && b == nil {
			continue
		}
		x := Pair{Page: p}
		if a != nil && b != nil {
			var differs bool
			if x.Box, differs = differ(a, b); !differs {
				continue
			}
		}
		if x.Before, err = e.keepShot(a); err == nil {
			x.After, err = e.keepShot(b)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// look takes a picture of each page of one version. A page that the site says it does not have is left out.
func (e *Engine) look(ctx context.Context, r *Repo, sha string, pages []string) (map[string][]byte, error) {
	work := filepath.Join(e.Home, "work", store.NewID())
	defer os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return nil, err
	}
	src := filepath.Join(work, "src")
	if err := r.materialize(ctx, sha, src); err != nil {
		return nil, err
	}
	sb, err := runner.Start(ctx, r.Cfg, r.ID, src)
	if err != nil {
		return nil, err
	}
	defer sb.Close()
	for _, s := range r.Cfg.Check { // they install and build. A failed test is no reason against a picture
		if _, err := sb.Exec(ctx, s.Run, io.Discard); err != nil {
			return nil, fmt.Errorf("getting ready broke off: %w", err)
		}
	}
	site, err := runner.Preview(ctx, sb, r.Cfg.Preview.Command, r.Cfg.Preview.Port)
	if err != nil {
		return nil, err
	}
	defer site.Close()
	out := map[string][]byte{}
	for i, p := range pages {
		if !site.Has(p) {
			continue
		}
		b, err := site.Shot(ctx, p, filepath.Join(work, fmt.Sprintf("chrome%d", i)))
		if err != nil {
			return nil, err
		}
		out[p] = b
	}
	return out, nil
}

func (e *Engine) keepShot(b []byte) (string, error) {
	if b == nil {
		return "", nil
	}
	h := sha256.Sum256(b)
	n := hex.EncodeToString(h[:])
	if err := os.MkdirAll(filepath.Join(e.Home, "shots"), 0o700); err != nil {
		return "", err
	}
	return n, os.WriteFile(filepath.Join(e.Home, "shots", n+".png"), b, 0o600)
}

// differ says where two pictures are not the same. A handful of points, such as a blinking cursor, does not count.
func differ(a, b []byte) (box [4]float64, yes bool) {
	if bytes.Equal(a, b) {
		return
	}
	x, err1 := png.Decode(bytes.NewReader(a))
	y, err2 := png.Decode(bytes.NewReader(b))
	if err1 != nil || err2 != nil || x.Bounds() != y.Bounds() {
		return [4]float64{0, 0, 1, 1}, true
	}
	r, n := x.Bounds(), 0
	in := image.Rectangle{Min: r.Max, Max: r.Min}
	for j := r.Min.Y; j < r.Max.Y; j++ {
		for i := r.Min.X; i < r.Max.X; i++ {
			r1, g1, b1, _ := x.At(i, j).RGBA()
			r2, g2, b2, _ := y.At(i, j).RGBA()
			if far(r1, r2) || far(g1, g2) || far(b1, b2) {
				n++
				in.Min.X, in.Min.Y = min(in.Min.X, i), min(in.Min.Y, j)
				in.Max.X, in.Max.Y = max(in.Max.X, i+1), max(in.Max.Y, j+1)
			}
		}
	}
	if n < 60 {
		return
	}
	w, h := float64(r.Dx()), float64(r.Dy())
	return [4]float64{float64(in.Min.X-r.Min.X) / w, float64(in.Min.Y-r.Min.Y) / h, float64(in.Dx()) / w, float64(in.Dy()) / h}, true
}

func far(a, b uint32) bool { return max(a, b)-min(a, b) > 12<<8 }

// --- the way back ---

// UndoWork prepares a change that takes a landed piece of work out again and leaves everything after it in place. It goes
// in the way every change does: it is checked first, and the person adds it.
func (e *Engine) UndoWork(ctx context.Context, r *Repo, id string) (*Lane, error) {
	r, err := e.mainRepo(ctx, r)
	if err != nil {
		return nil, err
	}
	o, err := e.Get(ctx, r, Lanes, id)
	if err != nil {
		return nil, err
	}
	if o.Fields["state"] != laneLanded || o.Fields["pr"] == "" {
		return nil, errors.New("only work that went into the main code can be taken back")
	}
	all, err := e.List(ctx, r, Lanes, "", map[string]string{"undoes": o.ID})
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		if s := x.Fields["state"]; s != laneDropped {
			return nil, errors.New("this was taken back already, or is about to be")
		}
	}
	pr, err := e.Get(ctx, r, PRs, o.Fields["pr"])
	if err != nil {
		return nil, err
	}
	m := pr.Fields["merge_sha"]
	_, tip, err := r.target(ctx)
	if err != nil {
		return nil, err
	}
	if m == "" || !r.G.Has(ctx, m) || !r.G.IsAncestor(ctx, m, tip) {
		return nil, errors.New("this work is not in the main code of this computer")
	}
	l, _, err := e.WorkStart(ctx, r, WorkOpts{Title: "Take back: " + o.Fields["title"]})
	if err != nil {
		return nil, err
	}
	g := gitx.Git{Dir: l.Path}
	fail := func(err error) (*Lane, error) {
		g.Out(ctx, "revert", "--abort")
		g.Out(ctx, "reset", "--hard", "--quiet", l.Base)
		e.Drop(context.WithoutCancel(ctx), r, "", l.ID)
		return nil, err
	}
	if _, err := g.Out(ctx, "merge", "--ff-only", "--quiet", tip); err != nil {
		return fail(err)
	}
	args := []string{"revert", "--no-edit", m}
	if _, err := r.G.Commit(ctx, m+"^2"); err == nil {
		args = []string{"revert", "--no-edit", "-m", "1", m}
	}
	if _, err := g.Out(ctx, args...); err != nil {
		return fail(errors.New("later work builds on this, so it cannot simply be taken out. Write an issue that says what should be different, and let an agent do it"))
	}
	if _, err := e.setLane(ctx, r, l, map[string]string{"undoes": o.ID}); err != nil {
		return fail(err)
	}
	return e.Lane(ctx, r, l.ID)
}
