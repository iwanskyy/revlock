package engine

import (
	"context"
	"log"
	"time"

	"revlock/internal/scan"
)

// The ledger counts what Revlock spared and stopped. Every number comes from something that happened here; nothing is
// estimated ahead and nothing leaves the computer.

// Saved notes that an agent got `given` tokens where it would have read `whole` otherwise.
func (e *Engine) Saved(ctx context.Context, r *Repo, what string, given, whole int) {
	if whole <= given {
		return
	}
	if _, err := e.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO saved(repo_id,day,what,times,given,whole) VALUES(?,?,?,1,?,?)
		ON CONFLICT(repo_id,day,what) DO UPDATE SET times=times+1, given=given+excluded.given, whole=whole+excluded.whole`,
		r.ID, time.Now().Format("2006-01-02"), what, given, whole); err != nil {
		log.Print("ledger: ", err)
	}
}

func (e *Engine) keysStopped(ctx context.Context, r *Repo, l []scan.Finding) {
	for _, f := range l {
		e.Guarded(ctx, r.ID, "key", f.ID, f.About+" in "+f.Path)
	}
}

// Guarded notes that something was stopped. thing keeps the same event from being counted twice.
func (e *Engine) Guarded(ctx context.Context, repo, what, thing, note string) {
	now := time.Now().Unix()
	if _, err := e.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO guarded(repo_id,what,thing,first,last,times,note) VALUES(?,?,?,?,?,1,?)
		ON CONFLICT(repo_id,what,thing) DO UPDATE SET last=excluded.last, times=times+1, note=excluded.note`, repo, what, thing, now, now, clip(note, 300)); err != nil {
		log.Print("ledger: ", err)
	}
}
