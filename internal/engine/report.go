package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"slices"
	"sort"
	"strings"
	"time"
)

// Demand is one point of a standard and what this look at the project says about it.
type Demand struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	State string   `json:"state"` // open, look, clean, unseen
	At    []string `json:"at,omitempty"`
	N     int      `json:"n"`
	Why   string   `json:"why,omitempty"`
}

type Standard struct {
	Name  string   `json:"name"`
	Rules []Demand `json:"rules"`
	Clean int      `json:"clean"`
	Seen  int      `json:"seen"`
}

// Paper is what a customer, a boss or an auditor asks for.
type Paper struct {
	Project   string     `json:"project"`
	Commit    string     `json:"commit"`
	At        int64      `json:"at"`
	Files     int        `json:"files"`
	Packages  int        `json:"packages"`
	Counts    [3]int     `json:"counts"` // sure, look, note
	Standards []Standard `json:"standards"`
	Ways      *WaysIn    `json:"ways"`
	Trend     []Day      `json:"trend"`
	Signed    int        `json:"signed"` // checks that passed in the last 30 days
	Failed    int        `json:"failed"`
	Keys      int        `json:"keys"`
	List      []Danger   `json:"-"`
}

type Day struct {
	Day  string `json:"day"`
	Sure int    `json:"sure"`
	Look int    `json:"look"`
}

type point struct {
	id, name string
	cwe      []int
	needs    string // packages: only the public list can answer it; keys: the look at leaks; checks: the signed checks
}

// The points of each standard that can be read from code, packages and settings. The rest needs people and paper.
var standards = []struct {
	name   string
	points []point
}{
	{"OWASP Top 10 (2021)", []point{
		{"A01", "Broken access control", []int{22, 284, 352, 548, 601, 668, 732, 862, 863, 639}, ""},
		{"A02", "Weak encryption", []int{295, 311, 319, 326, 327, 328, 330, 338}, ""},
		{"A03", "Injection", []int{77, 78, 79, 89, 90, 94, 113, 116, 643, 943, 1336, 434}, ""},
		{"A04", "Insecure design", []int{209, 269, 501, 522, 1333, 1321}, ""},
		{"A05", "Wrong settings", []int{16, 250, 489, 611, 614, 693, 942, 1004, 1021, 1032}, ""},
		{"A06", "Old and unsafe parts", []int{1104, 1395}, "packages"},
		{"A07", "Weak sign-in", []int{259, 287, 306, 307, 347, 384, 798}, "keys"},
		{"A08", "Code and data nobody checked", []int{345, 353, 426, 494, 502, 829, 915, 1357}, ""},
		{"A09", "Gaps in logging", []int{117, 532, 778}, ""},
		{"A10", "Requests the server is tricked into", []int{918}, ""},
	}},
	{"SOC 2 (common criteria)", []point{
		{"CC6.1", "Access to data and systems is limited", []int{250, 269, 284, 287, 347, 639, 732, 798, 862, 863, 942}, "keys"},
		{"CC6.6", "Protected against people from outside", []int{22, 78, 79, 89, 90, 94, 352, 434, 502, 611, 643, 668, 918, 943, 1336}, ""},
		{"CC6.7", "Data is protected on the way", []int{295, 311, 319, 326, 327, 614}, ""},
		{"CC6.8", "Harmful software is kept out", []int{494, 829, 1357}, "packages"},
		{"CC7.1", "Known holes are looked for", []int{1104, 1395}, "packages"},
		{"CC8.1", "Changes are checked before they go live", nil, "checks"},
	}},
	{"ISO 27001:2022 (annex A)", []point{
		{"5.17", "Passwords and keys", []int{522, 798}, "keys"},
		{"5.21", "Safety of parts from others", []int{494, 829, 1357}, "packages"},
		{"8.2", "Special rights", []int{250, 269}, ""},
		{"8.3", "Limits on access", []int{284, 639, 732, 862, 863}, ""},
		{"8.8", "Technical weaknesses", []int{1104, 1395}, "packages"},
		{"8.9", "Settings", []int{16, 489, 548, 614, 693, 942}, ""},
		{"8.20", "Safety of networks", []int{319, 668, 918}, ""},
		{"8.24", "Use of encryption", []int{295, 311, 326, 327, 328, 330}, ""},
		{"8.28", "Safe programming", []int{22, 78, 79, 89, 90, 94, 113, 117, 352, 434, 502, 601, 611, 643, 943, 1321, 1333, 1336}, ""},
		{"8.29", "Tests before release", nil, "checks"},
	}},
}

func weighUp(l []Danger, keys, signed, failed int, online bool) (out []Standard) {
	for _, s := range standards {
		st := Standard{Name: s.name}
		for _, p := range s.points {
			r := Demand{ID: p.id, Name: p.name, State: "clean"}
			for _, d := range l {
				if d.Level == "note" || !slices.Contains(p.cwe, d.CWE) {
					continue
				}
				if r.N++; d.Level == "sure" {
					r.State = "open"
				} else if r.State == "clean" {
					r.State = "look"
				}
				at := d.Path
				if d.Package != "" {
					at = d.Package
				} else if d.Line > 0 {
					at = fmt.Sprintf("%s:%d", d.Path, d.Line)
				}
				if len(r.At) < 5 && !slices.Contains(r.At, at) {
					r.At = append(r.At, at)
				}
			}
			switch p.needs {
			case "keys":
				if keys > 0 {
					r.State, r.N, r.Why = "open", r.N+keys, "Passwords or keys are in the files or in their history."
				}
			case "packages":
				if !online && r.State == "clean" {
					r.State, r.Why = "unseen", "The packages were not compared with the public list of holes."
				}
			case "checks":
				if r.Why = fmt.Sprintf("%d checks passed and %d failed in the last 30 days.", signed, failed); signed == 0 {
					r.State, r.Why = "unseen", "No check passed in the last 30 days."
				}
			}
			if r.State != "unseen" {
				st.Seen++
			}
			if r.State == "clean" {
				st.Clean++
			}
			st.Rules = append(st.Rules, r)
		}
		out = append(out, st)
	}
	return
}

func (e *Engine) Paper(ctx context.Context, r *Repo) (*Paper, error) {
	x, err := e.Dangers(ctx, r)
	if err != nil {
		return nil, err
	}
	l, err := e.Leaks(ctx, r)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	p := &Paper{Project: r.Name, At: now.Unix(), Files: x.Files, Packages: x.Packages, List: x.List, Keys: len(l.Sure), Trend: []Day{}}
	p.Commit, _ = r.G.Commit(ctx, "HEAD")
	for _, d := range x.List {
		if i := slices.Index([]string{"sure", "look", "note"}, d.Level); i >= 0 {
			p.Counts[i]++
		}
	}
	rows, err := e.DB.QueryContext(ctx, `SELECT status,count(*) FROM ci_runs WHERE repo_id=? AND started_at>? GROUP BY status`, r.ID, now.Add(-30*24*time.Hour).Unix())
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s string
		var n int
		if rows.Scan(&s, &n) == nil {
			if s == "passed" {
				p.Signed += n
			} else if s == "failed" {
				p.Failed += n
			}
		}
	}
	rows.Close()
	p.Standards = weighUp(x.List, p.Keys, p.Signed, p.Failed, x.Online && x.Problem == "")
	p.Ways = waysIn(x.List, l.Sure)
	p.Ways.Stops = notSeen(x)
	// One number a day is kept, so that a report can show whether it gets better.
	e.noteAdvice(ctx, "day "+r.ID+" "+now.Format("2006-01-02"), Day{now.Format("2006-01-02"), p.Counts[0] + p.Keys, p.Counts[1]})
	if rows, err = e.DB.QueryContext(ctx, `SELECT data FROM advice WHERE id>=? AND id<? ORDER BY id`, "day "+r.ID+" ", "day "+r.ID+"!"); err == nil {
		for rows.Next() {
			var s string
			var d Day
			if rows.Scan(&s) == nil && json.Unmarshal([]byte(s), &d) == nil {
				p.Trend = append(p.Trend, d)
			}
		}
		rows.Close()
	}
	sort.SliceStable(p.Trend, func(i, j int) bool { return p.Trend[i].Day < p.Trend[j].Day })
	return p, nil
}

var reportPage = template.Must(template.New("").Funcs(template.FuncMap{
	"date": func(t int64) string { return time.Unix(t, 0).Format("2 January 2006, 15:04") },
	"state": func(s string) string {
		return map[string]string{"open": "Open", "look": "Look at it", "clean": "Nothing found", "unseen": "Not looked at"}[s]
	},
	"short": func(s string) string { return s[:min(12, len(s))] },
	"join":  func(l []string) string { return strings.Join(l, ", ") },
	"level": func(s string) string { return map[string]string{"sure": "Close it", "look": "Look at it"}[s] },
	"inc":   func(i int) int { return i + 1 },
}).Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Security report: {{.Project}}</title>
<style>body{font:15px/1.55 system-ui,sans-serif;color:#16181d;max-width:860px;margin:48px auto;padding:0 24px}h1{font-size:30px;line-height:1.15;margin:0 0 6px;letter-spacing:-.02em}h2{font-size:19px;margin:40px 0 10px}h3{font-size:15px;margin:22px 0 4px}p{margin:6px 0}.f{color:#5b616e}.n{display:flex;gap:44px;margin:28px 0;flex-wrap:wrap}.n b{display:block;font-size:32px;line-height:1.1;font-weight:600}table{border-collapse:collapse;width:100%}td,th{text-align:left;vertical-align:top;padding:8px 14px 8px 0;border-bottom:1px solid #e3e5ea}th{font-weight:600}td:first-child{white-space:nowrap}.open,.sure{color:#b3261e}.look{color:#8a5300}.clean{color:#1b6e3c}.unseen{color:#5b616e}code{font:13px ui-monospace,monospace;overflow-wrap:anywhere}ol{margin:4px 0;padding-left:22px}@media print{body{margin:0;max-width:none}h2{break-after:avoid}tr,.w{break-inside:avoid}}</style>
<h1>Security report</h1><p class="f">{{.Project}}, version <code>{{short .Commit}}</code> and what was in the folder on {{date .At}}</p>
<div class="n"><div><b class="sure">{{index .Counts 0}}</b>holes to close</div><div><b class="sure">{{.Keys}}</b>passwords or keys</div><div><b>{{index .Counts 1}}</b>places to look at</div><div><b>{{len .Ways.Ways}}</b>ways in</div></div>
<p>{{.Files}} files and {{.Packages}} packages were read. {{.Signed}} checks passed and {{.Failed}} failed in the last 30 days.</p>
{{range .Ways.Stops}}<p class="unseen">{{.}}</p>{{end}}
{{if .Ways.First}}<h2>Close these first</h2><ol>{{range .Ways.First}}<li>{{.What}} <code>{{.At}}</code>. {{.Fix}} <span class="f">Closes {{.Ways}} of {{len $.Ways.Ways}} ways in.</span></li>{{end}}</ol>{{end}}
{{if .Ways.Ways}}<h2>Ways in</h2><p class="f">Worked out from what was found. Nobody tried them out.</p>{{range $i,$w := .Ways.Ways}}{{if lt $i 30}}<div class="w"><h3 class="{{.Level}}">{{.Goal}}</h3><ol>{{range .Steps}}<li>{{.What}} <code>{{.At}}</code></li>{{end}}</ol></div>{{end}}{{end}}{{end}}
{{if gt (len .Trend) 1}}<h2>Over time</h2><table><tr><th>Day<th>To close<th>To look at</tr>{{range .Trend}}<tr><td>{{.Day}}<td>{{.Sure}}<td>{{.Look}}</tr>{{end}}</table>{{end}}
{{range .Standards}}<h2>{{.Name}}</h2><p class="f">Nothing found in {{.Clean}} of {{.Seen}} points that could be looked at.</p><table>{{range .Rules}}<tr><td><code>{{.ID}}</code><td>{{.Name}}{{if .Why}}<div class="f">{{.Why}}</div>{{end}}{{if .At}}<div class="f"><code>{{join .At}}</code></div>{{end}}<td class="{{.State}}">{{state .State}}{{if .N}} ({{.N}}){{end}}</tr>{{end}}</table>{{end}}
{{if .List}}<h2>Everything that was found</h2><table>{{range .List}}{{if ne .Level "note"}}<tr><td class="{{.Level}}">{{level .Level}}<td>{{.Name}}<div class="f"><code>{{if .Package}}{{.Package}}{{else}}{{.Path}}{{if .Line}}:{{.Line}}{{end}}{{end}}</code></div><div class="f">{{.Fix}}</div></tr>{{end}}{{end}}</table>{{end}}
<h2>What this report is</h2><p>A program read the code, the packages, the settings and the history of the project. It covers only the points of the standards that can be read there. It is not a certificate, and a clean point is no proof that there is no hole. Passwords and keys are counted here, never shown.</p><p class="f">Made with Revlock on this computer. Nothing was sent anywhere to make it.</p></html>`))

func (p *Paper) HTML() ([]byte, error) {
	var b bytes.Buffer
	err := reportPage.Execute(&b, p)
	return b.Bytes(), err
}
