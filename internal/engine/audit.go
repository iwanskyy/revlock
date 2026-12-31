package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"revlock/internal/vault"
)

// The log of what agents did and what people decided. Every row carries a code over itself and the row before it, made
// with a key that only Revlock can use, and the newest code is kept beside that key. So a row that is changed, removed or
// slipped in shows, and so does an end that was cut off or an older copy of the whole database.

type AuditRow struct {
	Seq  int64  `json:"seq"`
	At   int64  `json:"at"`
	Repo string `json:"repo_id"`
	Who  string `json:"who"`
	Kind string `json:"kind"`
	What string `json:"what"`
	Mac  string `json:"-"`
}

func (e *Engine) auditMAC(prev string, a AuditRow) string {
	return e.Vault.MAC("audit", prev, strconv.FormatInt(a.Seq, 10), strconv.FormatInt(a.At, 10), a.Repo, a.Who, a.Kind, a.What)
}

const auditAnchor = "audit"

// Audit writes one row. It never stops the work it describes, but a failure is returned for those who must know.
func (e *Engine) Audit(repo, who, kind string, what any) error {
	s, ok := what.(string)
	if !ok {
		b, _ := json.Marshal(what)
		s = string(b)
	}
	if len(s) > 8000 {
		s = strings.ToValidUTF8(s[:8000], "") + "…"
	}
	unlock, err := e.lock(context.Background(), &Repo{ID: "all"}, "audit")
	if err != nil {
		return err
	}
	defer unlock()
	a := AuditRow{At: time.Now().Unix(), Repo: repo, Who: who, Kind: kind, What: s}
	prev := ""
	e.DB.QueryRow(`SELECT seq,mac FROM audit ORDER BY seq DESC LIMIT 1`).Scan(&a.Seq, &prev)
	a.Seq++
	a.Mac = e.auditMAC(prev, a)
	// The anchor goes first. A crash in between leaves it one ahead with this very row's code, which Check knows.
	if err := e.Vault.SetAnchor(auditAnchor, fmt.Sprintf("%d %s", a.Seq, a.Mac)); err != nil {
		return err
	}
	_, err = e.DB.Exec(`INSERT INTO audit(seq,at,repo_id,who,kind,what,mac) VALUES(?,?,?,?,?,?,?)`, a.Seq, a.At, a.Repo, a.Who, a.Kind, a.What, a.Mac)
	return err
}

type AuditCheck struct {
	Rows int64  `json:"rows"`
	OK   bool   `json:"ok"`
	Bad  int64  `json:"bad,omitempty"` // the first row that is not as Revlock wrote it
	Why  string `json:"why,omitempty"`
}

func (e *Engine) CheckAudit(ctx context.Context) (AuditCheck, error) {
	var c AuditCheck
	unlock, err := e.lock(ctx, &Repo{ID: "all"}, "audit")
	if err != nil {
		return c, err
	}
	defer unlock()
	rows, err := e.DB.QueryContext(ctx, `SELECT seq,at,repo_id,who,kind,what,mac FROM audit ORDER BY seq`)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	prev := ""
	for rows.Next() {
		var a AuditRow
		if err := rows.Scan(&a.Seq, &a.At, &a.Repo, &a.Who, &a.Kind, &a.What, &a.Mac); err != nil {
			return c, err
		}
		c.Rows++
		if a.Seq != c.Rows {
			c.Bad, c.Why = c.Rows, fmt.Sprintf("Entry %d is missing.", c.Rows)
			return c, nil
		}
		if !vault.Same(a.Mac, e.auditMAC(prev, a)) {
			c.Bad, c.Why = a.Seq, fmt.Sprintf("Entry %d was changed after Revlock wrote it.", a.Seq)
			return c, nil
		}
		prev = a.Mac
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	at, err := e.Vault.Anchor(auditAnchor)
	if err != nil {
		return c, err
	}
	want := ""
	if c.Rows > 0 {
		want = fmt.Sprintf("%d %s", c.Rows, prev)
	}
	if at != want {
		n, _, _ := strings.Cut(at, " ")
		last, _ := strconv.ParseInt(n, 10, 64)
		c.Bad = c.Rows + 1
		c.Why = fmt.Sprintf("The log ends at entry %d, but Revlock wrote %d.", c.Rows, last)
		return c, nil
	}
	c.OK = true
	return c, nil
}

func (e *Engine) AuditRows(ctx context.Context, repo string, limit int) ([]map[string]any, error) {
	return e.DB.Rows(ctx, `SELECT seq,at,repo_id,who,kind,what FROM audit WHERE ?1='' OR repo_id=?1 OR repo_id='' ORDER BY seq DESC LIMIT ?2`, repo, limit)
}
