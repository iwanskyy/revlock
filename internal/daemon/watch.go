package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"revlock/internal/engine"
	"revlock/internal/remote"
)

// watch keeps one connection per project that reports crashes, so the guard can reach this machine.
func (d *Daemon) watch() {
	active := map[string]context.CancelFunc{}
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		seen := map[string]bool{}
		rows, _ := d.e.DB.Rows(d.ctx, `SELECT id FROM repos`)
		for _, x := range rows {
			id := x["id"].(string)
			r, err := d.e.ByID(d.ctx, id)
			if err != nil || r.Cfg == nil || r.Cfg.Ingest.Endpoint == "" || d.e.Creds(r.Cfg.Ingest.Endpoint).Token == "" {
				continue
			}
			k := id + " " + r.Cfg.Ingest.Endpoint
			seen[k] = true
			if active[k] == nil {
				ctx, cancel := context.WithCancel(d.ctx)
				active[k] = cancel
				go d.follow(ctx, id, r.Cfg.Ingest.Endpoint)
			}
		}
		for k, c := range active {
			if !seen[k] {
				c()
				delete(active, k)
			}
		}
		select {
		case <-d.ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (d *Daemon) follow(ctx context.Context, id, ep string) {
	wait := time.Second
	for ctx.Err() == nil {
		t0 := time.Now()
		err := d.stream(ctx, id, ep)
		if ctx.Err() != nil {
			return
		}
		if time.Since(t0) > time.Minute {
			wait = time.Second
		}
		log.Printf("crash stream %s: %v, retrying in %s", ep, err, wait)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		if wait *= 2; wait > time.Minute {
			wait = time.Minute
		}
	}
}

func (d *Daemon) stream(ctx context.Context, id, ep string) error {
	base, err := remote.Base(ep)
	if err != nil {
		return err
	}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(base, "http")+"/stream", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + d.e.Creds(ep).Token}}})
	cancel()
	if err != nil {
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	go d.reconcile(ctx, id)
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
				// Answered by the edge without waking the project, so an idle connection costs nothing.
				c.Write(sctx, websocket.MessageText, []byte("ping"))
			}
		}
	}()
	for {
		rctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		_, b, err := c.Read(rctx)
		cancel()
		if err != nil {
			return err
		}
		if string(b) == "pong" {
			continue
		}
		var m struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if json.Unmarshal(b, &m) == nil {
			go d.onEdge(ctx, id, m.Event, m.Data)
		}
	}
}

func (d *Daemon) onEdge(ctx context.Context, id, ev string, data json.RawMessage) {
	r, err := d.e.ByID(ctx, id)
	if err != nil {
		return
	}
	switch ev {
	case "crash":
		var x struct {
			Group     engine.CrashGroup `json:"group"`
			Regressed bool              `json:"regressed"`
		}
		if json.Unmarshal(data, &x) == nil {
			var o *engine.Object
			if o, err = d.e.IssueFromCrash(ctx, r, x.Group, x.Regressed); err == nil {
				if t, terr := time.Parse(time.RFC3339, o.CreatedAt); x.Regressed || terr == nil && time.Since(t) < time.Minute {
					d.notify(r.Name, "People run into an error: "+o.Fields["title"], "issues")
				}
				d.fixCrash(r, o.ID)
			}
		}
	case "rollback_required":
		var x engine.RollbackEvent
		if json.Unmarshal(data, &x) == nil {
			var took bool
			took, err = d.e.GuardRollback(ctx, r, x)
			log.Printf("guard rollback %s %s -> %s: handled=%v err=%v", x.Environment, x.BadRelease, x.RollbackTo, took, err)
		}
	case "alert":
		var x struct {
			Kind, Name string
			Now, Usual float64
		}
		if json.Unmarshal(data, &x) == nil {
			s := fmt.Sprintf("%s takes %.0f ms, usual are %.0f ms", x.Name, x.Now, x.Usual)
			if x.Kind == "errors" {
				s = fmt.Sprintf("%.0f errors in a minute, usual are %g", x.Now, x.Usual)
			}
			d.hub.Publish("live.alert", map[string]string{"repo_id": id, "text": s})
			d.notify(r.Name, s, "live")
		}
	case "guard_triage":
		var x engine.RollbackEvent
		if json.Unmarshal(data, &x) == nil {
			d.reconcile(ctx, id)
		}
	}
	if err != nil {
		log.Printf("%s: %v", ev, err)
	}
}

// reconcile catches up on whatever happened while this machine was away.
func (d *Daemon) reconcile(ctx context.Context, id string) {
	r, err := d.e.ByID(ctx, id)
	if err != nil {
		return
	}
	rep, err := d.e.Crashes(ctx, r)
	if err != nil {
		log.Printf("crash report: %v", err)
		return
	}
	n := 0
	for _, g := range rep.Groups {
		if g.Status == "resolved" || g.Status == "ignored" || n >= 50 {
			continue
		}
		n++
		if _, err := d.e.IssueFromCrash(ctx, r, g, g.Status == "regressed"); err != nil {
			log.Printf("crash issue: %v", err)
		}
	}
	for _, ev := range rep.Rollbacks {
		if ev.Status == "failed" {
			if err := d.e.NoteMissedRollback(ctx, r, ev); err != nil {
				log.Printf("missed rollback: %v", err)
			}
		}
		if ev.Status == "webhook_sent" {
			if err := d.e.ApplyEdgeRollback(ctx, r, ev); err != nil {
				log.Printf("edge rollback: %v", err)
			}
		}
	}
}

// tend looks after the lanes of every project, and shares who does what with the team where a person switched that on.
func (d *Daemon) tend() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		if err := d.daily(time.Now()); err != nil && d.ctx.Err() == nil {
			log.Printf("messages of the day: %v", err)
		}
		ids := map[string]bool{}
		rows, _ := d.e.DB.Rows(d.ctx, `SELECT DISTINCT repo_id FROM lanes`)
		for _, x := range rows {
			ids[x["repo_id"].(string)] = true
		}
		if t, err := d.e.Trust(); err == nil {
			for k := range t.Goals {
				id, _, _ := strings.Cut(k, "/")
				ids[id] = true
			}
			for id := range t.Jobs {
				ids[id] = true
			}
			for id, c := range t.Checkups {
				if c.On {
					ids[id] = true
				}
			}
			for id, p := range t.Prefs {
				if p.Live || p.GitHub || p.Night || p.Clean {
					ids[id] = true
				}
			}
		}
		for id := range ids {
			go d.tendOne(id, false)
		}
		select {
		case <-d.ctx.Done():
			return
		case <-t.C:
		}
	}
}

type tending struct {
	mu    sync.Mutex
	again atomic.Bool // asked for while a round was running
	sync  time.Time   // next one
	wait  time.Time   // after a failure
	gh    time.Time   // next round with GitHub
}

func (d *Daemon) tendOne(id string, now bool) {
	v, _ := d.tending.LoadOrStore(id, &tending{})
	s := v.(*tending)
	if !s.mu.TryLock() {
		if now {
			s.again.Store(true)
		}
		return
	}
	defer s.mu.Unlock()
	now = s.again.Swap(false) || now
	if !now && time.Now().Before(s.wait) {
		return
	}
	r, err := d.e.ByID(d.ctx, id)
	if err != nil {
		return
	}
	if err := d.e.Tend(d.ctx, r); err != nil && d.ctx.Err() == nil {
		log.Printf("lanes of %s: %v", r.Name, err)
		s.wait = time.Now().Add(time.Minute)
	}
	d.e.CloseMerged(d.ctx, r)
	d.followUp(r)
	d.drive(r)
	d.jobs(r)
	d.checkup(r)
	d.nightWatch(r)
	d.clean(r)
	d.pictures(r)
	d.gitHub(r, s)
	if !d.e.Prefs(d.ctx, r).Live || r.Cfg == nil || r.Cfg.Project.Remote == "" || !d.e.Granted(r, pushGrant(r)) || (!now && time.Now().Before(s.sync)) {
		return
	}
	if err := d.e.ShareContracts(d.ctx, r); err != nil && d.ctx.Err() == nil {
		log.Printf("lanes of %s: %v", r.Name, err)
	}
	if _, err := d.e.Sync(d.ctx, r, engine.SyncOpts{Push: true, Live: true}); err != nil && d.ctx.Err() == nil {
		log.Printf("live sync of %s: %v", r.Name, err)
	}
	// Often while somebody is here, rarely otherwise.
	every := 10 * time.Minute
	if d.hub.watched() || time.Now().Unix()-d.busy.Load() < 900 {
		every = 30 * time.Second
	}
	s.sync = time.Now().Add(every)
}

// gitHub keeps issues and requests the same here and there, where a person turned that on.
func (d *Daemon) gitHub(r *engine.Repo, s *tending) {
	if !d.e.Prefs(d.ctx, r).GitHub || time.Now().Before(s.gh) {
		return
	}
	every := 15 * time.Minute
	if d.hub.watched() || time.Now().Unix()-d.busy.Load() < 900 {
		every = 2 * time.Minute
	}
	if err := d.e.GitHubBoth(d.ctx, r); err != nil && d.ctx.Err() == nil {
		log.Printf("GitHub of %s: %v", r.Name, err)
		every = 15 * time.Minute
	}
	s.gh = time.Now().Add(every)
}

func (h *hub) watched() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients) > 0
}

// study lets every project that is worked on learn from what happened in it, one after the other and out of the way.
func (d *Daemon) study() {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-t.C:
		}
		rows, _ := d.e.DB.Rows(d.ctx, `SELECT id FROM repos`)
		for _, x := range rows {
			if d.ctx.Err() != nil {
				return
			}
			r, err := d.e.ByID(d.ctx, x["id"].(string))
			if err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(d.ctx, 2*time.Minute)
			if err := d.e.StudyWhenDue(ctx, r); err != nil && d.ctx.Err() == nil {
				log.Printf("learn from the history of %s: %v", r.Name, err)
			}
			cancel()
		}
		t.Reset(15 * time.Minute)
	}
}
