package daemon

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"revlock/internal/engine"
	"revlock/internal/mcp"
)

var strict = map[string]int{"": 0, "allow": 0, "ask": 1, "deny": 2}

// rule says what an agent may do with a tool. Agents tell their own name, so the rule for everyone is the least that
// applies and one for a name can only be stricter.
func (d *Daemon) rule(client, tool string) string {
	k := mcp.Kind(tool)
	if k == "" {
		return "allow"
	}
	t, err := d.e.Trust()
	if err != nil {
		return "deny" // the file was tampered with
	}
	a, b := t.Rules["*"][k], t.Rules[agentName(client)][k]
	if strict[b] > strict[a] {
		a = b
	}
	if a == "" {
		return "allow"
	}
	return a
}

func agentName(client string) string {
	c, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(client)), " ")
	return c
}

func pushGrant(r *engine.Repo) string { return "push " + r.Cfg.Project.Remote }

// mayPush asks once per address before code goes there, so a changed address in revlock.toml cannot carry it away.
func (d *Daemon) mayPush(ctx context.Context, r *http.Request, p *engine.Repo) error {
	if p.Cfg == nil || p.Cfg.Project.Remote == "" || d.e.Granted(p, pushGrant(p)) {
		return nil
	}
	if err := d.person(ctx, r, "send the code of "+p.Name+" to "+p.Cfg.Project.Remote); err != nil {
		return err
	}
	d.e.Audit(p.ID, "person", "allowed", pushGrant(p))
	return d.e.Grant(p, pushGrant(p))
}

type grantView struct {
	What  string `json:"what"`
	Words string `json:"words"`
	Since int64  `json:"since,omitempty"`
}

func (d *Daemon) trustRoutes(m *http.ServeMux) {
	repo := func(pat string, f func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error)) {
		method, path, _ := strings.Cut(pat, " ")
		m.HandleFunc(method+" /api/repos/{id}"+path, func(w http.ResponseWriter, r *http.Request) {
			p, err := d.e.ByID(r.Context(), r.PathValue("id"))
			if err != nil {
				write(w, nil, err)
				return
			}
			v, err := f(r.Context(), p, r)
			write(w, v, err)
		})
	}
	view := func(p *engine.Repo) (any, error) {
		t, err := d.e.Trust()
		given, asks := []grantView{}, []grantView{}
		for w, at := range t.Grants[p.ID] {
			given = append(given, grantView{w, engine.Plain(w), at})
		}
		slices.SortFunc(given, func(a, b grantView) int { return strings.Compare(a.What, b.What) })
		for _, w := range d.e.Missing(p) {
			asks = append(asks, grantView{What: w, Words: engine.Plain(w)})
		}
		return map[string]any{"given": given, "asks": asks}, err
	}
	repo("GET /trust", func(_ context.Context, p *engine.Repo, _ *http.Request) (any, error) { return view(p) })
	repo("POST /trust/{act}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ What []string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if len(b.What) == 0 || len(b.What) > 50 {
			return nil, errors.New("nothing was chosen")
		}
		if r.PathValue("act") == "withdraw" {
			for _, w := range b.What {
				if err := d.e.Withdraw(p, w); err != nil {
					return nil, err
				}
			}
			d.e.Audit(p.ID, "person", "withdrew", strings.Join(b.What, ", "))
			return view(p)
		}
		if r.PathValue("act") == "real" { // a person says that this finding is a real password or key
			if err := d.person(ctx, r, "treat a value in "+p.Name+" as a real password or key"); err != nil {
				return nil, err
			}
			for _, w := range b.What {
				if err := d.e.Teach(ctx, p, w, true); err != nil {
					return nil, err
				}
			}
			d.e.Audit(p.ID, "person", "called real", strings.Join(b.What, ", "))
			return view(p)
		}
		miss := d.e.Missing(p)
		var words []string
		for _, w := range b.What {
			if !slices.Contains(miss, w) && !strings.HasPrefix(w, "secret ") {
				return nil, errors.New("revlock.toml does not ask for this")
			}
			words = append(words, engine.Plain(w))
		}
		if err := d.person(ctx, r, "let the checks of "+p.Name+" "+strings.Join(words, " and ")); err != nil {
			return nil, err
		}
		d.e.Audit(p.ID, "person", "allowed", strings.Join(b.What, ", "))
		if err := d.e.Grant(p, b.What...); err != nil {
			return nil, err
		}
		d.e.Decided(ctx, p, b.What)
		return view(p)
	})
	repo("GET /audit", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if n < 1 || n > 1000 {
			n = 200
		}
		rows, err := d.e.AuditRows(ctx, p.ID, n)
		if err != nil {
			return nil, err
		}
		c, err := d.e.CheckAudit(ctx)
		return map[string]any{"rows": rows, "check": c}, err
	})
	rules := func() (any, error) {
		t, err := d.e.Trust()
		rows, rerr := d.e.DB.Rows(d.ctx, `SELECT client, MAX(requested_at) AS seen FROM mcp_events GROUP BY client ORDER BY seen DESC LIMIT 30`)
		names := []string{}
		for _, x := range rows {
			if n := agentName(x["client"].(string)); n != "" && !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		type kind struct {
			ID     string `json:"id"`
			Title  string `json:"title"`
			About  string `json:"about"`
			Always bool   `json:"always_asks"`
		}
		var kinds []kind
		for _, k := range mcp.Kinds {
			kinds = append(kinds, kind{k.ID, k.Title, k.About, k.ID == "release" || k.ID == "share"})
		}
		return map[string]any{"rules": t.Rules, "agents": names, "kinds": kinds, "packages": t.Packages, "ripe": t.Ripe}, errors.Join(err, rerr)
	}
	m.HandleFunc("GET /api/rules", func(w http.ResponseWriter, r *http.Request) { v, err := rules(); write(w, v, err) })
	m.HandleFunc("POST /api/rules", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Agent, Kind, Rule string }
		err := read(r, &b)
		if b.Agent = agentName(b.Agent); err == nil && (b.Agent == "" || !slices.ContainsFunc(mcp.Kinds, func(k struct {
			ID, Title, About string
			Tools            []string
		}) bool {
			return k.ID == b.Kind
		})) {
			err = errors.New("unknown agent or kind of step")
		}
		if _, ok := strict[b.Rule]; err == nil && !ok {
			err = errors.New("say allow, ask or deny")
		}
		if err == nil {
			var t engine.Trust
			if t, err = d.e.Trust(); err == nil && strict[b.Rule] < strict[t.Rules[b.Agent][b.Kind]] {
				who := b.Agent
				if who == "*" {
					who = "every AI tool"
				}
				err = d.person(r.Context(), r, "give "+who+" more freedom")
			}
		}
		if err == nil {
			err = d.e.EditTrust(func(t *engine.Trust) error {
				if t.Rules[b.Agent] == nil {
					t.Rules[b.Agent] = map[string]string{}
				}
				t.Rules[b.Agent][b.Kind] = b.Rule
				return nil
			})
		}
		if err == nil {
			d.e.Audit("", "person", "rule", b)
		}
		v, verr := rules()
		write(w, v, errors.Join(err, verr))
	})
	m.HandleFunc("POST /api/packages", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ On, Ripe *bool }
		err := read(r, &b)
		if err == nil {
			err = d.e.EditTrust(func(t *engine.Trust) error {
				if b.Ripe != nil {
					t.Ripe = *b.Ripe
				}
				if b.On != nil {
					if t.Packages = ""; *b.On {
						t.Packages = "online"
					}
				}
				return nil
			})
		}
		v, verr := rules()
		write(w, v, errors.Join(err, verr))
	})
}
