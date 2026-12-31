package engine

import (
	"context"
	"time"
)

// Results is what Revlock did for a project, in numbers it counted itself.
type Results struct {
	Since   int64          `json:"since"` // the first thing that was counted
	Given   int            `json:"given"` // tokens an AI was given
	Whole   int            `json:"whole"` // … and what it would have read instead
	Times   int            `json:"times"`
	Kinds   []SavedKind    `json:"kinds"`
	Days    []SavedDay     `json:"days"` // the last thirty, oldest first
	Guarded []GuardedKind  `json:"guarded"`
	Memory  *Memory        `json:"memory"`
	Lessons LessonsSummary `json:"lessons"`
}

type SavedKind struct {
	What  string `json:"what"`
	Times int    `json:"times"`
	Given int    `json:"given"`
	Whole int    `json:"whole"`
}

type SavedDay struct {
	Day   string `json:"day"`
	Given int    `json:"given"`
	Whole int    `json:"whole"`
}

type GuardedKind struct {
	What   string         `json:"what"`
	Things int            `json:"things"` // different ones
	Times  int            `json:"times"`
	Last   int64          `json:"last"`
	Some   []GuardedThing `json:"some"` // the latest
}

type GuardedThing struct {
	Note  string `json:"note"`
	Last  int64  `json:"last"`
	Times int    `json:"times"`
}

type LessonsSummary struct {
	Harmless int `json:"harmless"`
	Real     int `json:"real"`
}

func (e *Engine) Results(ctx context.Context, r *Repo) (*Results, error) {
	x := &Results{Kinds: []SavedKind{}, Days: []SavedDay{}, Guarded: []GuardedKind{}}
	rows, err := e.DB.QueryContext(ctx, `SELECT what,SUM(times),SUM(given),SUM(whole) FROM saved WHERE repo_id=? GROUP BY what ORDER BY SUM(whole)-SUM(given) DESC`, r.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k SavedKind
		if err := rows.Scan(&k.What, &k.Times, &k.Given, &k.Whole); err != nil {
			rows.Close()
			return nil, err
		}
		x.Kinds = append(x.Kinds, k)
		x.Given, x.Whole, x.Times = x.Given+k.Given, x.Whole+k.Whole, x.Times+k.Times
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	days := map[string]SavedDay{}
	if rows, err = e.DB.QueryContext(ctx, `SELECT day,SUM(given),SUM(whole) FROM saved WHERE repo_id=? GROUP BY day ORDER BY day`, r.ID); err != nil {
		return nil, err
	}
	for rows.Next() {
		var d SavedDay
		if err := rows.Scan(&d.Day, &d.Given, &d.Whole); err != nil {
			rows.Close()
			return nil, err
		}
		if x.Since == 0 {
			if t, err := time.ParseInLocation(time.DateOnly, d.Day, time.Local); err == nil {
				x.Since = t.Unix()
			}
		}
		days[d.Day] = d
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := 29; i >= 0; i-- {
		n := time.Now().AddDate(0, 0, -i).Format(time.DateOnly)
		d := days[n]
		d.Day = n
		x.Days = append(x.Days, d)
	}
	if rows, err = e.DB.QueryContext(ctx, `SELECT what,note,first,last,times FROM guarded WHERE repo_id=? ORDER BY last DESC, rowid DESC`, r.ID); err != nil {
		return nil, err
	}
	at := map[string]int{}
	for rows.Next() {
		var what, note string
		var first, last int64
		var times int
		if err := rows.Scan(&what, &note, &first, &last, &times); err != nil {
			rows.Close()
			return nil, err
		}
		i, ok := at[what]
		if !ok {
			i = len(x.Guarded)
			at[what] = i
			x.Guarded = append(x.Guarded, GuardedKind{What: what, Last: last, Some: []GuardedThing{}})
		}
		g := &x.Guarded[i]
		g.Things++
		g.Times += times
		if len(g.Some) < 8 {
			g.Some = append(g.Some, GuardedThing{note, last, times})
		}
		if x.Since == 0 || first < x.Since {
			x.Since = first
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if x.Memory = e.memoryOf(ctx, r); x.Memory != nil {
		var asked, right int64
		if e.DB.QueryRowContext(ctx, `SELECT COUNT(hit),COALESCE(SUM(hit),0) FROM packs WHERE repo_id=?`, r.ID).Scan(&asked, &right) == nil {
			x.Memory.Live = map[string]int64{"asked": asked, "right": right}
		}
	}
	if t, err := e.Trust(); err == nil {
		for _, l := range t.Lessons[r.ID] {
			if l.Real {
				x.Lessons.Real++
			} else {
				x.Lessons.Harmless++
			}
		}
	}
	return x, nil
}
