// Package daemon hosts the approval gate, the local web UI and the connection to the crash guard.
package daemon

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"revlock/internal/engine"
	"revlock/internal/mcp"
	"revlock/internal/runner"
	"revlock/internal/scan"
	"revlock/internal/store"
	"revlock/internal/tokens"
)

//go:embed ui
var uiFS embed.FS

const approvalTTL = 5 * time.Minute

type Daemon struct {
	e         *engine.Engine
	hub       *hub
	version   string
	token     string
	uiAddr    string
	mu        sync.Mutex
	waiting   map[string]chan decision
	told      told
	asked     map[string]question  // open questions to a passkey
	confirmed map[string]time.Time // answered ones, used once
	swarms    swarms
	glances   sync.Map        // what the lanes of a project looked like a moment ago
	running   map[string]live // agents at work
	starting  sync.Mutex
	guarding  sync.Mutex // the night watch and the tidying take one thing at a time
	picturing sync.Mutex // the site of a project is started twice for pictures, so one at a time
	routine   sync.Mutex // held while jobs that come back are looked at
	ctx       context.Context
	stop      context.CancelFunc
	chosen    sync.Map     // session -> folder of the project it picked
	upload    atomic.Value // the ZIP file waiting for the person's decision
	linkMu    sync.Mutex
	linkWake  chan struct{}
	linked    atomic.Bool
	api       http.Handler // what the page may ask for, here and over the line
	webs      sync.Map     // connection -> *webSession
	busy      atomic.Int64 // when an agent or a person at the terminal was last active
	tending   sync.Map
	github    signIn
}

type decision struct {
	ok   bool
	note string
}

type Info struct {
	PID     int    `json:"pid"`
	UI      string `json:"ui"`
	Token   string `json:"token"`
	Version string `json:"version"`
}

func Socket(home string) string { return filepath.Join(home, "daemon.sock") }

// AgentSocket takes tool calls and nothing else. It is all that an agent in a sandbox can reach.
func AgentSocket(home string) string { return filepath.Join(home, "agent.sock") }

func Run(ctx context.Context, uiAddr, version string) error {
	h := &hub{clients: map[chan []byte]bool{}}
	e, err := engine.New(h)
	if err != nil {
		return err
	}
	defer e.DB.Close()
	d := &Daemon{e: e, hub: h, version: version, uiAddr: uiAddr, waiting: map[string]chan decision{}, linkWake: make(chan struct{}, 1)}
	d.ctx, d.stop = context.WithCancel(ctx)
	defer d.stop()
	sock := Socket(e.Home)
	if c, err := net.DialTimeout("unix", sock, time.Second); err == nil {
		c.Close()
		return errors.New("the daemon is already running")
	}
	os.Remove(sock)
	ipcLn, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	defer os.Remove(sock)
	os.Chmod(sock, 0o600)
	os.Remove(AgentSocket(e.Home))
	agentLn, err := net.Listen("unix", AgentSocket(e.Home))
	if err != nil {
		return err
	}
	defer os.Remove(AgentSocket(e.Home))
	os.Chmod(AgentSocket(e.Home), 0o600)
	uiLn, err := net.Listen("tcp", uiAddr)
	if err != nil {
		// Another program holds the port; the daemon matters more than a fixed address.
		if uiLn, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return err
		}
	}
	d.uiAddr = uiLn.Addr().String()
	tf := filepath.Join(e.Home, "ui.token")
	if b, err := os.ReadFile(tf); err == nil && len(b) == 48 {
		d.token = string(b)
	} else {
		var b [24]byte
		rand.Read(b[:])
		d.token = hex.EncodeToString(b[:])
		if err := os.WriteFile(tf, []byte(d.token), 0o600); err != nil {
			return err
		}
	}
	e.DB.Exec(`DELETE FROM effects WHERE state='making'`)
	e.DB.Exec(`UPDATE agent_runs SET state='stopped', summary='Revlock was closed while it worked.', finished_at=? WHERE state='running'`, time.Now().Unix())
	e.DB.Exec(`UPDATE mcp_events SET approval='expired', note='daemon restarted' WHERE approval='pending'`)
	ipc := &http.Server{Handler: d.ipc(), ReadHeaderTimeout: 10 * time.Second}
	d.api = d.ui()
	ui := &http.Server{Handler: d.guard(d.api), ReadHeaderTimeout: 10 * time.Second}
	agent := &http.Server{Handler: d.agentIPC(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 3)
	go func() { errc <- agent.Serve(agentLn) }()
	go func() { errc <- ipc.Serve(ipcLn) }()
	go func() { errc <- ui.Serve(uiLn) }()
	go d.watch()
	go d.tend()
	go d.study()
	go d.listen()
	log.Printf("revlock %s daemon ready, UI on http://%s", version, d.uiAddr)
	select {
	case <-d.ctx.Done():
	case err = <-errc:
	}
	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if ipc.Shutdown(sctx) != nil {
		ipc.Close()
	}
	agent.Close()
	ui.Close()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

// --- event hub (one multiplexed SSE stream) ---

type hub struct {
	mu      sync.RWMutex
	clients map[chan []byte]bool
}

func (h *hub) Publish(ev string, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		return
	}
	msg := []byte("event: " + ev + "\ndata: " + string(b) + "\n\n")
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		select {
		case c <- msg:
		default: // a stalled tab must not slow down a build
		}
	}
}

func (h *hub) join(c chan []byte)  { h.mu.Lock(); h.clients[c] = true; h.mu.Unlock() }
func (h *hub) leave(c chan []byte) { h.mu.Lock(); delete(h.clients, c); h.mu.Unlock() }

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c := make(chan []byte, 1024)
	h.join(c)
	defer h.leave(c)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	rc := http.NewResponseController(w)
	io.WriteString(w, "event: connected\ndata: {}\n\n")
	rc.Flush()
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case m := <-c:
			_, err = w.Write(m)
		case <-t.C:
			_, err = io.WriteString(w, ": ping\n\n")
		}
		if err != nil || rc.Flush() != nil {
			return
		}
	}
}

// --- approval gate ---

type ToolCall struct {
	Dir    string          `json:"dir"`
	Client string          `json:"client"`
	Tool   string          `json:"tool"`
	Args   json.RawMessage `json:"args"`
	// Session tells apart several agents that share a folder and a name.
	Session string `json:"session"`
}

func (d *Daemon) open(ctx context.Context, c ToolCall) (*engine.Repo, error) {
	// A run belongs to the project that started it, not a directory or a
	// project choice supplied by the agent.
	d.mu.Lock()
	x, assigned := d.running[c.Session]
	d.mu.Unlock()
	if assigned {
		r, err := d.e.ByID(ctx, x.repo)
		if err != nil {
			return nil, err
		}
		if x.dir != "" {
			r, err = d.e.Open(ctx, x.dir)
			if err != nil {
				return nil, err
			}
			if r.ID != x.repo {
				return nil, errAssignedProject
			}
		}
		return d.e.LaneRepo(ctx, r, c.Session)
	}
	if p, ok := d.chosen.Load(c.Session); ok && c.Session != "" {
		c.Dir = p.(string)
	}
	if in, err := d.e.Has(ctx, c.Dir); err == nil && !in {
		return nil, errors.New("this project is not in Revlock. Ask the person whether to add it, then call project_add. For another project call project_list")
	}
	r, err := d.e.Open(ctx, c.Dir)
	if errors.Is(err, engine.ErrLetGo) {
		return nil, errors.New("the person took this project out of Revlock. Ask them before you call project_add")
	}
	if err != nil {
		return nil, errors.New("you are not in a project: call project_list, then project_open or project_add")
	}
	return d.e.LaneRepo(ctx, r, c.Session)
}

type ToolResult struct {
	Text    string `json:"text"`
	IsError bool   `json:"is_error"`
}

func (d *Daemon) call(ctx context.Context, c ToolCall) ToolResult {
	fail := func(err error) ToolResult { return ToolResult{err.Error(), true} }
	d.busy.Store(time.Now().Unix())
	project := strings.HasPrefix(c.Tool, "project_")
	r, err := d.open(ctx, c)
	if err != nil {
		if !project || d.ours(c.Session) {
			return fail(err)
		}
		// A person's own agent can discover and add its first project.
		// Its calls still pass through the gate and the logs below.
		r, err = nil, nil
	}
	var a mcp.Args
	if len(c.Args) == 0 || string(c.Args) == "null" {
		c.Args = json.RawMessage("{}")
	}
	if k := mcp.Missing(c.Tool, c.Args); k != "" {
		return ToolResult{Text: k + " is required", IsError: true}
	}
	if err := json.Unmarshal(c.Args, &a); err != nil {
		return fail(fmt.Errorf("invalid arguments: %w", err))
	}
	if c.Tool == "project_add" {
		// Show the same source to the person that projectTool will import.
		if a.Source == "" {
			a.Source = c.Dir
		} else if strings.HasPrefix(a.Source, "./") || a.Source == "." || strings.HasPrefix(a.Source, "../") {
			a.Source = filepath.Join(c.Dir, a.Source)
		}
	}
	if c.Tool == "goal_start" {
		if d.ours(c.Session) {
			return fail(errors.New("only the agent that talks with the person asks for this. Do your own task"))
		}
		if len(startable()) == 0 {
			return fail(errors.New("Revlock needs Claude Code or Codex on this computer, on macOS or Linux, to carry a goal out. The plan is kept: tell the person, and do the tasks yourself one by one if they want that"))
		}
		if a.Budget == 0 { // settled before the question, so the person says yes to the number they see
			g, gerr := d.e.Goal(ctx, r, a.GoalID)
			if gerr != nil {
				return fail(gerr)
			}
			a.Budget = g.UsualBudget()
		}
	}
	id, begin := store.NewID(), time.Now()
	rule := d.rule(c.Client, c.Tool)
	quiet := mcp.ReadOnly(c.Tool)
	if !quiet && d.checking(c.Session) && c.Tool != d.answersWith(c.Session) {
		err = errors.New("you only look and change nothing. Tell the result with " + d.answersWith(c.Session))
	}
	if err == nil && project && c.Tool != "project_list" && d.ours(c.Session) {
		err = errAssignedProject
	}
	gated := err == nil && rule != "deny" && (mcp.Gated(r, c.Tool, a) || rule == "ask")
	state, impact := "auto", ""
	var expires int64
	if gated {
		if impact, err = mcp.Impact(ctx, d.e, r, c.Tool, a); err != nil {
			gated = false // refused by the checks: log it, bother nobody
		} else {
			state, expires = "pending", begin.Add(approvalTTL).Unix()
		}
	}
	agreed := impact // what is compared again after the yes
	if gated && c.Tool == "goal_start" && d.e.Room(ctx, r.ID, "goal", a.GoalID) != nil {
		impact += "\n\nYou have as many things open as you wanted to have at once. A yes adds one more."
	}
	if len(c.Client) > 60 {
		c.Client = c.Client[:60]
	}
	ch := make(chan decision, 1)
	if gated { // before anybody can see the request, or a quick answer would be lost
		d.mu.Lock()
		d.waiting[id] = ch
		d.mu.Unlock()
		defer func() { d.mu.Lock(); delete(d.waiting, id); d.mu.Unlock() }()
	}
	rid, rname := "", "Revlock"
	var eventRepo any // NULL for a call made outside any registered project.
	if r != nil {
		rid, rname, eventRepo = r.ID, r.Name, r.ID
	}
	if _, derr := d.e.DB.Exec(`INSERT INTO mcp_events(id,repo_id,client,tool,arguments,impact,approval,requested_at,expires_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		id, eventRepo, c.Client, c.Tool, string(c.Args), impact, state, begin.Unix(), expires); derr != nil {
		return fail(derr)
	}
	d.hub.Publish("mcp.event", map[string]string{"repo_id": rid, "id": id, "tool": c.Tool})
	if !quiet {
		if aerr := d.e.Audit(rid, c.Client, "asked", map[string]any{"id": id, "tool": c.Tool, "args": c.Args, "impact": impact}); aerr != nil {
			return fail(fmt.Errorf("the log cannot be written, so nothing was run: %w", aerr))
		}
	}
	res := ToolResult{}
	if err == nil && rule == "deny" {
		if r != nil {
			d.e.Guarded(ctx, rid, "action", id, c.Client+": "+c.Tool)
		}
		err = errors.New("the person does not allow you to use " + c.Tool + " in " + rname)
	}
	if err == nil && gated {
		if res, err = d.await(ctx, ch, id, r, c, impact); err == nil && !res.IsError {
			// The branch or the plan may have moved while the request was open.
			if r != nil {
				r, err = d.open(ctx, c)
			}
			if err == nil {
				var now string
				if now, err = mcp.Impact(ctx, d.e, r, c.Tool, a); err == nil && now != agreed {
					err = errors.New("the repository changed while this was waiting for approval, so nothing was run; ask again")
				}
			}
		}
	}
	if err == nil && !res.IsError {
		if gated {
			// Once approved, a dropped agent connection must not kill a deploy halfway.
			ctx = d.ctx
		}
		rest := d.alive(c.Session)
		if c.Tool == "ask_person" {
			res.Text, err = d.askPerson(ctx, r, c, a)
		} else if project {
			res.Text, err = d.projectTool(ctx, c, r)
		} else {
			res.Text, err = mcp.Run(ctx, d.e, r, c.Client, c.Session, c.Tool, a)
			if err == nil {
				d.handedIn(c)
				if c.Tool == "goal_start" {
					d.e.Audit(rid, "person", "goal_start", map[string]any{"goal": a.GoalID, "asked_by": c.Client, "impact": impact})
					go d.tendOne(rid, true)
				}
			}
		}
		rest()
	}
	if err != nil {
		res = fail(err)
	}
	notes := ""
	if r != nil && !project && !strings.HasPrefix(c.Tool, "work_drop") {
		notes = mcp.Notices(ctx, d.e, r, c.Tool)
	}
	// What an AI reads usually leaves this computer, and what it was told is kept in the log. Neither may hold a password.
	notes, _ = scan.Hide("", notes)
	if t, l := scan.Hidden("", res.Text); len(l) > 0 {
		res.Text = t + "\n\n(Revlock took out what looks like passwords or keys, " + strconv.Itoa(len(l)) + " in all. Do not write the placeholder into a file. If you need a value, read it from the environment.)"
		for _, f := range l {
			if r != nil {
				d.e.Guarded(ctx, rid, "hidden", f.ID, c.Client+" asked with "+c.Tool)
			}
		}
	}
	if quiet && !res.IsError && r != nil {
		full := res.Text
		if res.Text = d.told.short(c.Session+"\x00"+c.Client+"\x00"+c.Dir, c.Tool+string(c.Args), full); res.Text != full {
			d.e.Saved(ctx, r, "repeat", tokens.About(res.Text), tokens.About(full))
		}
	}
	res.Text += notes
	sum := res.Text
	if len(sum) > 4000 {
		sum = strings.ToValidUTF8(sum[:4000], "") + "…"
	}
	if !quiet {
		d.e.Audit(rid, c.Client, "did", map[string]any{"id": id, "tool": c.Tool, "error": res.IsError, "result": sum})
	}
	d.e.DB.Exec(`UPDATE mcp_events SET result=?, is_error=?, duration_ms=? WHERE id=?`, sum, res.IsError, time.Since(begin).Milliseconds(), id)
	d.hub.Publish("mcp.event", map[string]string{"repo_id": rid, "id": id, "tool": c.Tool})
	return res
}

func (d *Daemon) await(ctx context.Context, ch chan decision, id string, r *engine.Repo, c ToolCall, impact string) (ToolResult, error) {
	rid, rname := "", "Revlock"
	if r != nil {
		rid, rname = r.ID, r.Name
	}
	d.hub.Publish("mcp.approval_required", map[string]any{"id": id, "repo_id": rid, "repo": rname, "client": c.Client, "tool": c.Tool, "impact": impact})
	d.notify(rname, c.Client+" waits for your yes: "+strings.SplitN(impact, "\n", 2)[0], "agents")
	log.Printf("%s asks for approval: %s (%s)", c.Client, strings.SplitN(impact, "\n", 2)[0], id)
	t := time.NewTimer(approvalTTL)
	defer t.Stop()
	state, note := "expired", ""
	select {
	case v := <-ch:
		state, note = "rejected", v.note
		if v.ok {
			state = "approved"
		}
	case <-t.C:
	case <-ctx.Done():
		note = "the agent stopped waiting"
	}
	d.mu.Lock()
	delete(d.waiting, id)
	d.mu.Unlock()
	if state != "approved" && r != nil {
		d.e.Guarded(ctx, rid, "action", id, c.Client+": "+strings.SplitN(impact, "\n", 2)[0])
	}
	if _, err := d.e.DB.Exec(`UPDATE mcp_events SET approval=?, note=?, decided_at=? WHERE id=?`, state, note, time.Now().Unix(), id); err != nil {
		return ToolResult{}, err
	}
	who := "person"
	if state == "expired" {
		who = "revlock"
	}
	d.e.Audit(rid, who, state, map[string]string{"id": id, "tool": c.Tool, "impact": impact, "note": note})
	d.hub.Publish("mcp.approval_resolved", map[string]string{"id": id, "status": state})
	switch state {
	case "approved":
		return ToolResult{}, nil
	case "rejected":
		if note == "" {
			note = "no reason given"
		}
		return ToolResult{"Rejected by a person: " + note, true}, nil
	}
	if c.Tool == "goal_start" {
		return ToolResult{"Nobody answered within 5 minutes. The plan is kept and waits in Revlock under Now, where one press starts it. Tell the person that and stop. Do not do the tasks yourself.", true}, nil
	}
	return ToolResult{"Nobody approved this within 5 minutes, so nothing was run.", true}, nil
}

func (d *Daemon) resolve(id string, ok bool, note string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	ch := d.waiting[id]
	if ch == nil {
		return errors.New("this request is no longer waiting")
	}
	delete(d.waiting, id)
	ch <- decision{ok, strings.TrimSpace(note)}
	return nil
}

func (d *Daemon) pending(ctx context.Context) ([]map[string]any, error) {
	return d.e.DB.Rows(ctx, `SELECT m.id,COALESCE(m.repo_id,'') AS repo_id,COALESCE(r.name,'Revlock') AS repo,client,tool,arguments,impact,requested_at,expires_at FROM mcp_events m LEFT JOIN repos r ON r.id=m.repo_id WHERE approval='pending' ORDER BY requested_at`)
}

// --- IPC over a unix socket that only this user can open ---

func write(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		v = map[string]string{"error": err.Error()}
		if c := (*ConfirmError)(nil); errors.As(err, &c) {
			v = map[string]any{"error": err.Error(), "confirm": c}
		}
		if p := (*engine.PermissionError)(nil); errors.As(err, &p) {
			v = map[string]any{"error": err.Error(), "wants": p.Wants}
		}
		if x := (*engine.ReviewError)(nil); errors.As(err, &x) {
			v = map[string]any{"error": err.Error(), "anyway": true, "data": x.Data}
		}
		if x := (*engine.FullError)(nil); errors.As(err, &x) {
			v = map[string]any{"error": err.Error(), "full": x}
		}
	}
	json.NewEncoder(w).Encode(v)
}

func read(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(v)
}

type approvalBody struct {
	ID       string `json:"id"`
	Approved bool   `json:"approved"`
	Note     string `json:"note"`
}

func (d *Daemon) toolRoute(m *http.ServeMux) {
	m.HandleFunc("POST /tool", func(w http.ResponseWriter, r *http.Request) {
		var c ToolCall
		if err := read(r, &c); err != nil {
			write(w, nil, err)
			return
		}
		write(w, d.call(r.Context(), c), nil)
	})
}

func (d *Daemon) agentIPC() http.Handler {
	m := http.NewServeMux()
	d.toolRoute(m)
	return m
}

// approve lets a waiting step go on once a person proved to be there. Saying no needs no proof.
func (d *Daemon) approve(ctx context.Context, r *http.Request, b approvalBody) error {
	if b.Approved {
		var client, impact, repo string
		if err := d.e.DB.QueryRowContext(ctx, `SELECT m.client,m.impact,COALESCE(r.name,'Revlock') FROM mcp_events m LEFT JOIN repos r ON r.id=m.repo_id WHERE m.id=? AND m.approval='pending'`, b.ID).Scan(&client, &impact, &repo); err != nil {
			return errors.New("this request is no longer waiting")
		}
		if err := d.person(ctx, r, "allow this in "+repo+": "+strings.SplitN(impact, "\n", 2)[0]); err != nil {
			return err
		}
	}
	return d.resolve(b.ID, b.Approved, b.Note)
}

func (d *Daemon) ipc() http.Handler {
	m := http.NewServeMux()
	d.toolRoute(m)
	m.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		write(w, Info{os.Getpid(), "http://" + d.uiAddr, d.token, d.version}, nil)
	})
	m.HandleFunc("POST /stop", func(w http.ResponseWriter, r *http.Request) { write(w, map[string]bool{"ok": true}, nil); d.stop() })
	m.HandleFunc("POST /publish", func(w http.ResponseWriter, r *http.Request) {
		var l []struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
		}
		if err := read(r, &l); err != nil {
			write(w, nil, err)
			return
		}
		for _, x := range l {
			d.hub.Publish(x.Event, x.Data)
		}
		write(w, map[string]bool{"ok": true}, nil)
	})
	m.HandleFunc("POST /awake", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Repo string `json:"repo_id"`
		}
		err := read(r, &b)
		if err == nil {
			d.busy.Store(time.Now().Unix())
			go d.tendOne(b.Repo, true)
		}
		write(w, map[string]bool{"ok": true}, err)
	})
	m.HandleFunc("POST /web", func(w http.ResponseWriter, r *http.Request) {
		u, err := d.webLink(r.Context())
		write(w, map[string]string{"url": u}, err)
	})
	m.HandleFunc("POST /ask", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Repo     string `json:"repo_id"`
			Question string `json:"question"`
		}
		if err := read(r, &b); err != nil {
			write(w, nil, err)
			return
		}
		p, err := d.e.ByID(r.Context(), b.Repo)
		if err != nil {
			write(w, nil, err)
			return
		}
		a, err := d.question(p, b.Question, "", "")
		write(w, a, err)
	})
	m.HandleFunc("GET /pending", func(w http.ResponseWriter, r *http.Request) { p, err := d.pending(r.Context()); write(w, p, err) })
	m.HandleFunc("POST /approve", func(w http.ResponseWriter, r *http.Request) {
		var b approvalBody
		err := read(r, &b)
		if err == nil {
			err = d.approve(r.Context(), nil, b)
		}
		write(w, map[string]bool{"ok": true}, err)
	})
	return m
}

// --- UI ---

// guard blocks DNS rebinding and cross-site requests, and requires the token that `revlock ui` hands out,
// so other users and web pages cannot read code or press Ship.
func (d *Daemon) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("Cache-Control", "no-cache")
		eq := func(s string) bool { return subtle.ConstantTimeCompare([]byte(s), []byte(d.token)) == 1 }
		if t := r.URL.Query().Get("token"); r.Method == "GET" && r.URL.Path == "/" && t != "" && eq(t) {
			http.SetCookie(w, &http.Cookie{Name: "revlock", Value: d.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 31536000})
			// A plain redirect from another site would drop the Strict cookie, so let the page navigate itself.
			h.Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<!doctype html><meta http-equiv="refresh" content="0;url=/"><title>Revlock</title>`)
			return
		}
		if c, err := r.Cookie("revlock"); err != nil || !eq(c.Value) {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, "Open the UI with `revlock ui` in a terminal.\n")
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-Revlock-UI") != "1" {
			http.Error(w, "missing X-Revlock-UI header", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (d *Daemon) ui() http.Handler {
	m := http.NewServeMux()
	sub, _ := fs.Sub(uiFS, "ui")
	files := http.FileServer(http.FS(sub))
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(sub, strings.TrimPrefix(r.URL.Path, "/")); err != nil {
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
	m.Handle("GET /api/events", d.hub)
	m.HandleFunc("GET /api/bootstrap", func(w http.ResponseWriter, r *http.Request) {
		repos, err := d.e.DB.Rows(r.Context(), `SELECT id,name,local_path FROM repos ORDER BY name`)
		live := repos[:0]
		for _, x := range repos {
			if engine.Present(x["local_path"].(string)) {
				live = append(live, x)
			}
		}
		p, _ := d.pending(r.Context())
		write(w, map[string]any{"version": d.version, "key_id": d.e.KeyID, "repos": live, "pending": p}, err)
	})
	m.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) {
		v, err := d.e.Projects(r.Context())
		write(w, v, err)
	})
	d.addRoutes(m)
	d.webRoutes(m)
	d.personRoutes(m)
	d.pushRoutes(m)
	type H = func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error)
	on := func(pat string, f H) {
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
	d.trustRoutes(m)
	d.runRoutes(on)
	d.focusRoutes(m, on)
	on("GET /status", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		s, err := d.e.Status(ctx, p)
		if err != nil {
			return nil, err
		}
		return struct {
			Weeks int `json:"weeks"`
			*engine.Status
			Database bool `json:"database"`
		}{p.CycleWeeks(), s, d.e.HasDatabase(ctx, p)}, nil
	})
	on("GET /commits", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		return d.e.Log(ctx, p, "", n, nil)
	})
	on("GET /diff", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		q := r.URL.Query()
		o := engine.DiffOpts{Base: q.Get("base"), Target: q.Get("target"), Full: q.Get("full") == "1", MaxBytes: 2 << 20}
		if f := q.Get("path"); f != "" {
			o.Paths = []string{":(literal)" + f}
		}
		s, err := d.e.Diff(ctx, p, o)
		v := map[string]any{"diff": s}
		if err == nil && len(s) > o.MaxBytes { // cut: the names of all files still arrive, and each opens on its own
			v["files"], err = d.e.DiffFiles(ctx, p, o)
		}
		return v, err
	})
	live := func(x *engine.Live, err error) (any, error) {
		if x != nil {
			x.Server = serverHost() != ""
		}
		return x, err
	}
	on("GET /live", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		n, _ := strconv.Atoi(r.URL.Query().Get("hours"))
		if n == 0 {
			n = 24
		}
		return live(d.e.Live(ctx, p, n))
	})
	on("POST /live/on", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		host := serverHost()
		if host == "" {
			return nil, errNoServer
		}
		if _, err := d.e.CloudCreate(ctx, p, host); err != nil {
			return nil, err
		}
		p, err := d.e.ByID(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		return live(d.e.Live(ctx, p, 24))
	})
	for _, w := range []string{"slow", "logs", "visit"} {
		on("GET /live/"+w, func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
			return d.e.LiveMore(ctx, p, w, r.URL.Query())
		})
	}
	on("POST /live/forget", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ ID string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, d.e.ForgetVisit(ctx, p, b.ID)
	})
	on("GET /shield", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.ShieldState(ctx, p)
	})
	on("POST /shield", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Kind string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if _, err := d.e.PutShield(ctx, p, b.Kind); err != nil {
			return nil, err
		}
		return d.e.ShieldState(ctx, p)
	})
	on("GET /laptop", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return map[string]any{"seen": d.e.LaptopSeen(ctx)}, nil
	})
	on("POST /laptop", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		x, err := d.e.LookAtLaptop(ctx)
		return map[string]any{"seen": x}, err
	})
	on("GET /prs", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.List(ctx, p, engine.PRs, "", nil)
	})
	on("GET /prs/{n}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.PRRead(ctx, p, r.PathValue("n"), 2<<20)
	})
	on("POST /prs/{n}/{act}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		n := r.PathValue("n")
		switch r.PathValue("act") {
		case "comment":
			var b mcp.Args
			if err := read(r, &b); err != nil {
				return nil, err
			}
			return d.e.PRComment(ctx, p, me, n, b.File, b.Line, b.Body)
		case "merge":
			var b struct{ Anyway bool }
			if err := read(r, &b); err != nil && err != io.EOF {
				return nil, err
			}
			if err := d.e.Gate(ctx, p, n); err != nil {
				if !b.Anyway {
					return nil, err
				}
				d.e.Audit(p.ID, "person", "let_in_anyway", map[string]string{"change": n, "although": err.Error()})
			}
			return d.e.PRMerge(ctx, p, me, n)
		case "reviewer":
			var b mcp.Args
			if err := read(r, &b); err != nil {
				return nil, err
			}
			return d.e.PRAsk(ctx, p, me, n, b.Reviewer)
		case "close":
			return d.e.PRClose(ctx, p, me, n)
		}
		return nil, errors.New("unknown action")
	})
	on("GET /issues", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		q := r.URL.Query()
		return d.e.Issues(ctx, p, q.Get("q"), map[string]string{"state": q.Get("state"), "source": q.Get("source")})
	})
	on("POST /issues", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b mcp.Args
		if err := read(r, &b); err != nil {
			return nil, err
		}
		o, err := d.e.IssueCreate(ctx, p, me, b.Title, b.Body, b.Priority, "manual")
		if err == nil && len(b.Points) > 0 {
			o, err = d.e.SetPoints(ctx, p, me, o.ID, strings.Join(b.Points, "\n"), true)
		}
		if err == nil && b.Recipe != nil && *b.Recipe != "" {
			o, err = d.e.Follow(ctx, p, me, o.ID, *b.Recipe)
		}
		return o, err
	})
	on("GET /issues/{n}/context", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.IssueContext(ctx, p, r.PathValue("n"), 100000)
	})
	on("POST /issues/{n}/start", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Anyway bool }
		if err := read(r, &b); err != nil && err != io.EOF {
			return nil, err
		}
		if err := d.begin(ctx, p, "issue", r.PathValue("n"), b.Anyway); err != nil {
			return nil, err
		}
		o, sw, err := d.e.IssueStart(ctx, p, me, r.PathValue("n"))
		return map[string]any{"issue": o, "switched": sw}, err
	})
	on("POST /issues/{n}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct {
			mcp.Args
			Due, Cycle, Estimate *string
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		set := map[string]string{}
		for k, v := range map[string]*string{"due": b.Due, "cycle": b.Cycle, "estimate": b.Estimate} {
			if v != nil {
				set[k] = *v
			}
		}
		if b.State != "" {
			set["state"] = b.State
		}
		if b.Priority != "" {
			set["priority"] = b.Priority
		}
		if b.Assignee != nil {
			set["assignee"] = *b.Assignee
		}
		if b.Points != nil {
			return d.e.SetPoints(ctx, p, me, r.PathValue("n"), strings.Join(b.Points, "\n"), true)
		}
		if b.Recipe != nil {
			return d.e.Follow(ctx, p, me, r.PathValue("n"), *b.Recipe)
		}
		return d.e.IssueUpdate(ctx, p, me, r.PathValue("n"), set, b.Body)
	})
	on("GET /brain", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.BrainMap(ctx, p) })
	on("GET /brain/file", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.BrainFile(ctx, p, r.URL.Query().Get("path"))
	})
	on("GET /results", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Results(ctx, p) })
	on("GET /leaks", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Leaks(ctx, p) })
	on("GET /dangers", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Dangers(ctx, p) })
	on("GET /parts", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		b, err := d.e.Parts(ctx, p)
		return json.RawMessage(b), err
	})
	on("POST /site", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Address string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if err := d.e.LookAtSite(ctx, p, b.Address); err != nil {
			return nil, err
		}
		return d.e.Dangers(ctx, p)
	})
	on("GET /brain/way", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.Way(ctx, p, r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	})
	on("GET /ties", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Ties(ctx, p) })
	on("POST /rules/try", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b engine.RuleOpts
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.e.TryShape(ctx, p, b.A, b.B)
	})
	on("POST /inside", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct {
			Eco, Name, Version string
			Let                bool
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if b.Let {
			if err := d.person(ctx, r, "let the package "+engine.Clip(b.Name, 80)+"@"+engine.Clip(b.Version, 40)+" in, although its code looks harmful"); err != nil {
				return nil, err
			}
			if err := d.e.LetPackage(b.Eco, b.Name, b.Version); err != nil {
				return nil, err
			}
			d.e.Audit(p.ID, "person", "let_package", b.Name+"@"+b.Version)
			b.Name += "@" + b.Version
		}
		return d.e.LookInside(ctx, b.Eco, b.Name)
	})
	on("GET /ways", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.WaysIn(ctx, p) })
	on("GET /report", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		x, err := d.e.Paper(ctx, p)
		if err != nil {
			return nil, err
		}
		b, err := x.HTML()
		return struct {
			*engine.Paper
			HTML string `json:"html"`
		}{x, string(b)}, err
	})
	on("GET /outside", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return map[string]any{"clouds": engine.CloudTools()}, nil
	})
	on("POST /outside", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ What, Name string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		var err error
		switch b.What {
		case "cloud":
			err = d.e.LookAtCloud(ctx, p, b.Name)
		case "server":
			err = d.e.LookAtServer(ctx, p, strings.TrimSpace(b.Name))
		default:
			err = errNotThere
		}
		if err != nil {
			return nil, err
		}
		return d.e.Dangers(ctx, p)
	})
	on("GET /bases", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.LastBases(ctx, p), nil
	})
	on("POST /bases", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.CompareBases(ctx, p)
	})
	on("POST /upgrade", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Name, To string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.e.Upgrade(ctx, p, b.Name, b.To)
	})
	on("GET /pr-look", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.OpenPRs(ctx, p) })
	on("POST /pr-look", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct {
			Number int
			Send   bool
		}
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.e.LookAtPR(ctx, p, b.Number, b.Send)
	})
	on("GET /images", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return runner.Images(ctx)
	})
	on("POST /image", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Name string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		if err := d.e.LookAtImage(ctx, p, b.Name); err != nil {
			return nil, err
		}
		return d.e.Dangers(ctx, p)
	})
	on("POST /dangers-sort", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		if _, err := d.e.SortBrief(ctx, p, ""); err != nil {
			return nil, err
		}
		title := engine.SortTitle
		if strings.HasPrefix(r.Header.Get("Accept-Language"), "pl") || r.URL.Query().Get("lang") == "pl" {
			title += " (pl)"
		}
		return d.question(p, title, "", "")
	})
	on("POST /dangers/{n}/{act}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		act := r.PathValue("act")
		if act != "agent" && act != "task" {
			return nil, errNotThere
		}
		o, err := d.e.DangerIssue(ctx, p, me, r.PathValue("n"))
		if err != nil || act == "task" {
			return o, err
		}
		return d.startRun(p, o.ID, "", "person")
	})
	on("GET /brain/ask", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.Ask(ctx, p, r.URL.Query().Get("q"))
	})
	on("GET /folders", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Folders(ctx, p) })
	on("POST /hide", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Paths []string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return nil, d.e.Hide(ctx, p.ID, b.Paths)
	})
	on("GET /tree", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Tree(ctx, p) })
	on("POST /features", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b mcp.Args
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.e.PlaceFeature(ctx, p, me, engine.FeatureOpts{ID: b.FeatureID, Title: b.Title, About: b.About, Role: b.Role, Parent: b.Parent, State: b.State, Files: b.Files})
	})
	on("POST /notes", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b mcp.Args
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return d.e.Remember(ctx, p, me, b.Kind, b.Title, b.Body, b.Files)
	})
	on("POST /notes/{n}/forget", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return map[string]bool{"ok": true}, d.e.Forget(ctx, p, me, r.PathValue("n"))
	})
	on("GET /lanes", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Lanes(ctx, p) })
	on("POST /lanes", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b mcp.Args
		if err := read(r, &b); err != nil {
			return nil, err
		}
		l, hints, err := d.e.WorkStart(ctx, p, engine.WorkOpts{Title: b.Title, Issue: b.IssueID, Areas: b.Areas})
		return map[string]any{"lane": l, "hints": hints}, err
	})
	on("POST /lanes/{n}/{act}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		n := r.PathValue("n")
		switch r.PathValue("act") {
		case "land":
			var b struct{ Anyway bool }
			if err := read(r, &b); err != nil && err != io.EOF {
				return nil, err
			}
			if !b.Anyway {
				return d.e.Land(d.ctx, p, me, n, "ui")
			}
			d.e.Audit(p.ID, "person", "let_in_anyway", map[string]string{"lane": n})
			return d.e.Land(d.ctx, p, me, n, "anyway")
		case "drop":
			return d.e.Drop(d.ctx, p, me, n)
		case "finish":
			l, err := d.e.Lane(ctx, p, n)
			if err != nil {
				return nil, err
			}
			return d.e.WorkFinish(d.ctx, p, l, "", "ui")
		case "say":
			var b mcp.Args
			if err := read(r, &b); err != nil {
				return nil, err
			}
			return map[string]bool{"ok": true}, d.e.Say(ctx, p, me, n, b.Body)
		}
		return nil, errors.New("unknown action")
	})
	on("GET /team", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		l, err := d.e.People(ctx, p)
		return map[string]any{"people": l, "prefs": d.e.Prefs(ctx, p), "remote": p.Cfg != nil && p.Cfg.Project.Remote != "", "weeks": p.CycleWeeks()}, err
	})
	on("POST /cycle", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Weeks int }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, d.e.SetCycle(p, b.Weeks)
	})
	on("GET /people", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.Keys(ctx, p)
	})
	on("POST /people", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ ID, Role string }
		if err := read(r, &b); err != nil {
			return nil, err
		}
		what := "make a computer an " + b.Role
		if b.Role == "" {
			what = "end the access of a computer"
		} else if b.Role == "member" {
			what = "make a computer an ordinary member"
		}
		if err := d.person(ctx, r, what+" in "+p.Name); err != nil {
			return nil, err
		}
		var err error
		if b.Role == "" {
			err = d.e.RevokeKey(ctx, p, b.ID)
		} else {
			err = d.e.SetRole(ctx, p, b.ID, b.Role)
		}
		if err != nil {
			return nil, err
		}
		return d.e.Keys(ctx, p)
	})
	on("GET /github", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.GitHubState(ctx, p), nil
	})
	on("POST /prefs", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b engine.Prefs
		if err := read(r, &b); err != nil {
			return nil, err
		}
		old := d.e.Prefs(ctx, p)
		for _, x := range []struct {
			on   bool
			what string
		}{{b.Autoland && !old.Autoland, "merge finished work without asking"}, {b.Live && !old.Live, "share who works on what with the team"}, {b.Autofix && !old.Autofix, "hand crashes to an AI agent"},
			{b.Second && !old.Second, "let a second AI look at finished work"}, {old.Second && !b.Second, "let work in without a second AI looking at it"}, {old.Structure && !b.Structure, "let work in that repeats what is there"}, {b.Relay && !old.Relay, "let another AI go on when one runs out of its limit"}, {b.Night && !old.Night, fmt.Sprintf("have an AI agent repair what breaks, up to %d times a day with up to $%.0f each, and let small proven repairs in without asking", maxAuto, runBudget)}, {b.Clean && !old.Clean, "look for mess once a week"}, {b.GitHub && !old.GitHub, "send what you do with issues to GitHub"}} {
			if x.on {
				if err := d.person(ctx, r, x.what+" in "+p.Name); err != nil {
					return nil, err
				}
			}
		}
		if b.GitHub != old.GitHub {
			if err := d.e.GitHubBegin(p, b.GitHub); err != nil {
				return nil, err
			}
			d.tending.Delete(p.ID)
		}
		err := d.e.SetPrefs(ctx, p, b)
		d.e.Audit(p.ID, "person", "choices", b)
		go d.tendOne(p.ID, true)
		return b, err
	})
	on("POST /invite", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b struct{ Look bool }
		if err := read(r, &b); err != nil && err != io.EOF {
			return nil, err
		}
		if err := d.person(ctx, r, "show the invite to "+p.Name+", which gives access to its code"); err != nil {
			return nil, err
		}
		d.e.Audit(p.ID, "person", "invited", map[bool]string{true: "somebody who can only look", false: "somebody who can change things"}[b.Look])
		s, err := d.e.Invite(ctx, p, b.Look)
		return map[string]string{"invite": s}, err
	})
	on("GET /runs", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) { return d.e.Runs(ctx, p, 30) })
	on("GET /runs/{n}/logs", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		_, l, err := d.e.Logs(ctx, p, r.PathValue("n"), r.URL.Query().Get("only_errors") == "true")
		return l, err
	})
	on("POST /ci/run", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		id, errc := make(chan string, 1), make(chan error, 1)
		go func() {
			_, err := d.e.Check(d.ctx, p, "ui", nil, func(s string) { id <- s })
			errc <- err
		}()
		select {
		case s := <-id:
			return map[string]string{"run_id": s}, nil
		case err := <-errc:
			return nil, err
		}
	})
	on("GET /releases", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		x, err := d.e.Releases(ctx, p)
		if err != nil {
			return nil, err
		}
		targets := []string{}
		if p.Cfg != nil {
			for n := range p.Cfg.Deploy {
				targets = append(targets, n)
			}
		}
		x["targets"] = targets
		return x, nil
	})
	on("POST /releases/{act}", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		var b mcp.Args
		if err := read(r, &b); err != nil {
			return nil, err
		}
		switch r.PathValue("act") {
		case "plan":
			return d.e.PlanShip(ctx, p, b.Version, b.Target, b.Notes)
		case "ship":
			l, err := d.e.PlanShip(ctx, p, b.Version, b.Target, b.Notes)
			if err != nil {
				return nil, err
			}
			if err := d.person(ctx, r, deployWords(p, l.Version, l.Env, l.Commit)); err != nil {
				return nil, err
			}
			d.e.Audit(p.ID, "person", "deploy", deployWords(p, l.Version, l.Env, l.Commit))
			return d.e.Ship(d.ctx, p, b.Version, b.Target, b.Notes)
		case "rollback":
			to, err := d.e.RollbackTarget(ctx, p, b.Target, b.ToVersion)
			if err != nil {
				return nil, err
			}
			b.ToVersion = to
			if err := d.person(ctx, r, "take "+p.Name+" on "+b.Target+" back to "+to); err != nil {
				return nil, err
			}
			d.e.Audit(p.ID, "person", "rollback", b.Target+" to "+to)
			return d.e.Rollback(d.ctx, p, b.Target, b.ToVersion, "Rolled back from the UI")
		}
		return nil, errors.New("unknown action")
	})
	on("POST /sync", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		if err := d.mayPush(ctx, r, p); err != nil {
			return nil, err
		}
		return d.e.Sync(d.ctx, p, engine.SyncOpts{Push: true})
	})
	on("GET /mcp", func(ctx context.Context, p *engine.Repo, r *http.Request) (any, error) {
		return d.e.DB.Rows(ctx, `SELECT id,client,tool,arguments,impact,approval,note,result,is_error,requested_at,expires_at,decided_at,duration_ms FROM mcp_events WHERE repo_id=? ORDER BY approval='pending' DESC, id DESC LIMIT 100`, p.ID)
	})
	m.HandleFunc("POST /api/mcp/approvals/{id}", func(w http.ResponseWriter, r *http.Request) {
		var b approvalBody
		err := read(r, &b)
		if err == nil {
			b.ID = r.PathValue("id")
			err = d.approve(r.Context(), r, b)
		}
		write(w, map[string]bool{"ok": true}, err)
	})
	return m
}
