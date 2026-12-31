package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"revlock/internal/remote"
)

// The app on revlock.app shows what is on this machine. The browser and this machine share a secret that travels only
// in the part of a link that browsers never send. The cloud passes sealed frames between them and cannot open them.

const (
	webTTL   = 10 * time.Minute    // for opening a link
	webIdle  = 30 * 24 * time.Hour // a browser not used for so long has to be let in again
	webChunk = 512 << 10
	cidLen   = 16
)

// browser is one that may show this machine. Until is set while its link waits to be opened.
type browser struct {
	ID      string `json:"id"`
	Secret  []byte `json:"secret"`
	Name    string `json:"name"`
	Created int64  `json:"created_at"`
	Used    int64  `json:"used_at"`
	Until   int64  `json:"until,omitempty"`
}

func newBrowser() browser {
	id, s := make([]byte, 8), make([]byte, 32)
	rand.Read(id)
	rand.Read(s)
	return browser{ID: hex.EncodeToString(id), Secret: s, Created: time.Now().Unix(), Used: time.Now().Unix()}
}

func derive(secret, salt []byte, info string) []byte {
	k, err := hkdf.Key(sha256.New, secret, salt, info, 32)
	if err != nil {
		panic(err) // only for impossible lengths
	}
	return k
}

// tokenHash is what the cloud gets to recognise the browser. It says nothing about the secret.
func (b browser) tokenHash() string {
	h := sha256.Sum256([]byte(hex.EncodeToString(derive(b.Secret, nil, "revlock-web-token"))))
	return hex.EncodeToString(h[:])
}

func (l *link) browser(id string) *browser {
	for i := range l.Webs {
		if l.Webs[i].ID == id {
			return &l.Webs[i]
		}
	}
	return nil
}

func (d *Daemon) saveLink(l *link) error {
	b, _ := json.Marshal(l)
	return d.e.Vault.Write(linkFile, b)
}

// editLink changes the stored line under its lock.
func (d *Daemon) editLink(f func(*link)) error {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	l := d.link()
	if l == nil {
		return errUnlinked
	}
	f(l)
	return d.saveLink(l)
}

// webLink makes a link that connects one browser, once.
func (d *Daemon) webLink(ctx context.Context) (string, error) {
	b := newBrowser()
	b.Until = time.Now().Add(webTTL).Unix()
	reg := map[string]any{"id": b.ID, "token_hash": b.tokenHash(), "fresh": true}
	l, err := d.linkOn(ctx, false)
	if err != nil {
		return "", err
	}
	err = l.api(ctx, "POST", "/web", reg, nil)
	if errors.Is(err, errUnlinked) { // the cloud no longer knows this machine: start over
		d.dropLink()
		if l, err = d.linkOn(ctx, false); err == nil {
			err = l.api(ctx, "POST", "/web", reg, nil)
		}
	}
	if err != nil {
		return "", err
	}
	err = d.editLink(func(l *link) {
		keep := l.Webs[:0]
		for _, x := range l.Webs {
			if x.Until == 0 || x.Until > time.Now().Unix() {
				keep = append(keep, x)
			}
		}
		l.Webs = append(keep, b)
	})
	return remote.HTTPOrigin(l.Host) + "/app/#c=" + l.ID + "." + base64.RawURLEncoding.EncodeToString(b.Secret), err
}

func (d *Daemon) dropBrowser(ctx context.Context, id string) error {
	l := d.link()
	if l == nil || l.browser(id) == nil {
		return errors.New("this browser is not connected")
	}
	// Forgotten here first, so it is shut out even when the cloud cannot be reached.
	if err := d.editLink(func(l *link) {
		for i, x := range l.Webs {
			if x.ID == id {
				l.Webs = append(l.Webs[:i], l.Webs[i+1:]...)
				break
			}
		}
	}); err != nil {
		return err
	}
	d.webs.Range(func(_, v any) bool { // every tab of it
		if s := v.(*webSession); s.b.ID == id {
			s.cancel()
		}
		return true
	})
	return l.api(ctx, "DELETE", "/web/"+id, nil, nil)
}

type computerView struct {
	Host     string        `json:"host"`
	Version  string        `json:"version"`
	Web      string        `json:"web"` // where the app is
	Browsers []browserView `json:"browsers"`
	Starts   bool          `json:"autostart"` // Revlock starts when the person logs in
}

type browserView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Created int64  `json:"created_at"`
	Used    int64  `json:"used_at"`
	Me      bool   `json:"me"`
}

func hostName() string {
	h, _ := os.Hostname()
	if h = strings.TrimSuffix(h, ".local"); h == "" {
		h = "your computer"
	}
	return h
}

func (d *Daemon) webRoutes(m *http.ServeMux) {
	view := func(r *http.Request) computerView {
		v := computerView{Host: hostName(), Version: d.version, Browsers: []browserView{}, Starts: autostarts()}
		if o := serverOrigin(); o != "" {
			v.Web = o + "/app/"
		}
		if l := d.link(); l != nil {
			for _, b := range l.Webs {
				if b.Until == 0 {
					v.Browsers = append(v.Browsers, browserView{b.ID, b.Name, b.Created, b.Used, b.ID == r.Header.Get("X-Revlock-Web")})
				}
			}
		}
		return v
	}
	m.HandleFunc("GET /api/computer", func(w http.ResponseWriter, r *http.Request) { write(w, view(r), nil) })
	m.HandleFunc("POST /api/computer/link", func(w http.ResponseWriter, r *http.Request) {
		u, err := d.webLink(r.Context())
		write(w, map[string]string{"url": u}, err)
	})
	m.HandleFunc("POST /api/computer/autostart", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ On bool }
		err := read(r, &b)
		if err == nil {
			err = setAutostart(b.On, d.e.Home)
		}
		write(w, view(r), err)
	})
	m.HandleFunc("POST /api/computer/forget", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Revlock-Web") == "" {
			err := d.linkForget(r.Context())
			write(w, view(r), err)
			return
		}
		// The answer goes over the line that is about to be cut, so it goes first.
		time.AfterFunc(time.Second, func() {
			ctx, cancel := context.WithTimeout(d.ctx, 30*time.Second)
			defer cancel()
			if err := d.linkForget(ctx); err != nil {
				log.Printf("forget this computer: %v", err)
			}
		})
		write(w, view(r), nil)
	})
	m.HandleFunc("POST /api/computer/drop", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ ID string }
		err := read(r, &b)
		if err == nil {
			err = d.dropBrowser(context.WithoutCancel(r.Context()), b.ID)
		}
		write(w, view(r), err)
	})
}

// --- one open browser ---

type webSession struct {
	d      *Daemon
	cid    string
	b      browser
	link   string
	ctx    context.Context
	cancel context.CancelFunc
	raw    func([]byte) error // sends to the browser through the cloud

	mu       sync.Mutex // orders what is sent
	down     cipher.AEAD
	sent     uint64
	up       cipher.AEAD // used only by the reading loop
	got      uint64
	bodyMu   sync.Mutex
	bodies   map[int]chan []byte
	greeting bool
}

type webHead struct {
	I    int             `json:"i,omitempty"`
	M    string          `json:"m,omitempty"` // starts a request
	P    string          `json:"p,omitempty"`
	T    string          `json:"t,omitempty"`
	S    int             `json:"s,omitempty"` // starts an answer
	More bool            `json:"more,omitempty"`
	Ack  bool            `json:"ack,omitempty"`
	E    string          `json:"e,omitempty"` // an event as the page's event stream would get it
	Hi   *webHi          `json:"hi,omitempty"`
	Pair json.RawMessage `json:"pair,omitempty"`
}

type webHi struct {
	Link    string `json:"link"`
	Host    string `json:"host"`
	Version string `json:"version"`
	Fresh   bool   `json:"fresh"` // the page has to ask for a secret of its own first
}

func gcm(key []byte) cipher.AEAD {
	b, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	g, _ := cipher.NewGCM(b)
	return g
}

func nonce(n uint64) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[4:], n)
	return b
}

func (s *webSession) send(h webHead, body []byte) error {
	j, _ := json.Marshal(h)
	p := make([]byte, 4, 4+len(j)+len(body))
	binary.BigEndian.PutUint32(p, uint32(len(j)))
	p = append(append(p, j...), body...)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.down.Seal([]byte{1}, nonce(s.sent), p, nil)
	s.sent++
	return s.raw(out)
}

// take handles one frame. An error ends the session: frames that are lost, repeated, reordered or changed do not open.
func (s *webSession) take(f []byte) error {
	if len(f) == 33 && f[0] == 0 && s.up == nil {
		mine := make([]byte, 32)
		rand.Read(mine)
		salt := append(append([]byte{}, f[1:]...), mine...)
		s.up, s.down = gcm(derive(s.b.Secret, salt, "revlock-web-v1 up")), gcm(derive(s.b.Secret, salt, "revlock-web-v1 down"))
		if err := s.raw(append([]byte{0}, mine...)); err != nil {
			return err
		}
		return s.send(webHead{Hi: &webHi{s.link, hostName(), s.d.version, s.b.Until > 0}}, nil)
	}
	if s.up == nil || len(f) < 1 || f[0] != 1 {
		return errors.New("unexpected frame")
	}
	p, err := s.up.Open(nil, nonce(s.got), f[1:], nil)
	if err != nil || len(p) < 4 {
		return errors.New("a frame did not open")
	}
	s.got++
	n := binary.BigEndian.Uint32(p)
	var h webHead
	if uint64(n)+4 > uint64(len(p)) || json.Unmarshal(p[4:4+n], &h) != nil {
		return errors.New("bad frame")
	}
	body := p[4+n:]
	if s.b.Until > 0 {
		if h.Pair == nil {
			return errors.New("not paired yet")
		}
		return s.pair(h.Pair)
	}
	if !s.greeting {
		s.greeting = true
		go s.events()
		if time.Now().Unix()-s.b.Used > 300 {
			s.d.editLink(func(l *link) {
				if b := l.browser(s.b.ID); b != nil {
					b.Used = time.Now().Unix()
				}
			})
		}
	}
	s.bodyMu.Lock()
	defer s.bodyMu.Unlock()
	c := s.bodies[h.I]
	if h.M != "" {
		if c != nil || len(s.bodies) >= 100 {
			return errors.New("too many requests")
		}
		c = make(chan []byte, 32)
		s.bodies[h.I] = c
		go s.serve(h, c)
	} else if c == nil {
		return nil // the rest of a request that was already answered
	}
	if len(body) > 0 {
		select {
		case c <- body:
		default:
			return errors.New("sent too fast")
		}
	}
	if !h.More {
		close(c)
		s.bodies[h.I] = nil // later pieces are ignored; the number is freed with the answer
	}
	return nil
}

// pair swaps the secret of a link, which may linger in some history, for one that only this browser gets.
func (s *webSession) pair(raw json.RawMessage) error {
	if s.b.Until < time.Now().Unix() {
		return errors.New("the link has run out")
	}
	var in struct{ Name string }
	json.Unmarshal(raw, &in)
	n := newBrowser()
	if n.Name = strings.TrimSpace(in.Name); n.Name == "" {
		n.Name = "A browser"
	} else if r := []rune(n.Name); len(r) > 60 {
		n.Name = string(r[:60])
	}
	ctx := context.WithoutCancel(s.ctx)
	l := s.d.link()
	if l == nil {
		return errUnlinked
	}
	// Taken out before anything else, so that a link works for one browser only.
	ok := false
	if err := s.d.editLink(func(l *link) {
		for i, x := range l.Webs {
			if x.ID == s.b.ID {
				l.Webs, ok = append(l.Webs[:i], l.Webs[i+1:]...), true
				break
			}
		}
	}); err != nil || !ok {
		return errors.New("the link was used already")
	}
	if err := l.api(ctx, "POST", "/web", map[string]any{"id": n.ID, "token_hash": n.tokenHash(), "replaces": s.b.ID}, nil); err != nil {
		return err
	}
	if err := s.d.editLink(func(l *link) { l.Webs = append(l.Webs, n) }); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"secret": base64.RawURLEncoding.EncodeToString(n.Secret)})
	s.d.hub.Publish("computer.changed", map[string]string{"name": n.Name})
	return s.send(webHead{Pair: b}, nil)
}

type answer struct {
	h    http.Header
	code int
	bytes.Buffer
}

func (a *answer) Header() http.Header { return a.h }
func (a *answer) WriteHeader(c int) {
	if a.code == 0 {
		a.code = c
	}
}

type pieces struct {
	s    *webSession
	i    int
	c    chan []byte
	rest []byte
}

func (p *pieces) Read(b []byte) (int, error) {
	if len(p.rest) == 0 {
		select {
		case x, ok := <-p.c:
			if !ok {
				return 0, io.EOF
			}
			p.rest = x
			p.s.send(webHead{I: p.i, Ack: true}, nil)
		case <-p.s.ctx.Done():
			return 0, p.s.ctx.Err()
		}
	}
	n := copy(b, p.rest)
	p.rest = p.rest[n:]
	return n, nil
}

// serve answers one request with the same handlers that the page on this machine uses.
func (s *webSession) serve(h webHead, c chan []byte) {
	a := &answer{h: http.Header{}}
	func() {
		defer func() {
			if e := recover(); e != nil {
				log.Printf("%s %s: %v", h.M, h.P, e)
				a.Reset()
				a.code = 500
				a.WriteString(`{"error":"something went wrong"}`)
			}
		}()
		u, err := url.ParseRequestURI(h.P)
		if err != nil || !strings.HasPrefix(u.Path, "/api/") || u.Path == "/api/events" || u.Host != "" || (h.M != "GET" && h.M != "POST") {
			write(a, nil, errors.New("unknown request"))
			return
		}
		req := (&http.Request{Method: h.M, URL: u, Header: http.Header{"Content-Type": {h.T}, "X-Revlock-Web": {s.b.ID}}, Body: io.NopCloser(&pieces{s: s, i: h.I, c: c}), Host: "127.0.0.1", ContentLength: -1}).WithContext(s.ctx)
		s.d.api.ServeHTTP(a, req)
	}()
	s.bodyMu.Lock()
	delete(s.bodies, h.I)
	s.bodyMu.Unlock()
	if a.code == 0 {
		a.code = 200
	}
	var z bytes.Buffer
	w, _ := gzip.NewWriterLevel(&z, gzip.BestSpeed)
	w.Write(a.Bytes())
	w.Close()
	for b := z.Bytes(); ; {
		n := min(len(b), webChunk)
		if s.send(webHead{I: h.I, S: a.code, More: n < len(b)}, b[:n]) != nil {
			return
		}
		if b = b[n:]; len(b) == 0 {
			return
		}
	}
}

func (s *webSession) events() {
	c := make(chan []byte, 1024)
	s.d.hub.join(c)
	defer s.d.hub.leave(c)
	for {
		select {
		case <-s.ctx.Done():
			return
		case m := <-c:
			if s.send(webHead{E: string(m)}, nil) != nil {
				return
			}
		}
	}
}

// webLine keeps the browsers of one connection to the cloud.
type webLine struct {
	d    *Daemon
	ctx  context.Context
	c    *websocket.Conn
	open map[string]*webSession
}

func (w *webLine) shut(cid string) {
	if s := w.open[cid]; s != nil {
		s.cancel()
		delete(w.open, cid)
		w.d.webs.Delete(cid)
	}
}

func (w *webLine) refuse(cid string) {
	w.shut(cid)
	b, _ := json.Marshal(map[string]string{"web": "close", "cid": cid})
	w.c.Write(w.ctx, websocket.MessageText, b)
}

func (w *webLine) control(what, cid, wid string) {
	w.shut(cid)
	if what != "open" || len(cid) != cidLen {
		return
	}
	l := w.d.link()
	if l == nil || l.browser(wid) == nil {
		w.refuse(cid)
		return
	}
	if l.browser(wid).Used < time.Now().Add(-webIdle).Unix() {
		go w.d.dropBrowser(w.d.ctx, wid)
		w.refuse(cid)
		return
	}
	s := &webSession{d: w.d, cid: cid, b: *l.browser(wid), link: l.ID, bodies: map[int]chan []byte{}}
	s.ctx, s.cancel = context.WithCancel(w.ctx)
	s.raw = func(b []byte) error {
		if s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		ctx, cancel := context.WithTimeout(w.ctx, time.Minute)
		defer cancel()
		return w.c.Write(ctx, websocket.MessageBinary, append([]byte(cid), b...))
	}
	w.open[cid] = s
	w.d.webs.Store(cid, s)
}

func (w *webLine) frame(b []byte) {
	if len(b) <= cidLen {
		return
	}
	cid := string(b[:cidLen])
	s := w.open[cid]
	if s == nil {
		return
	}
	if err := s.ctx.Err(); err != nil {
		w.refuse(cid)
	} else if err := s.take(b[cidLen:]); err != nil {
		log.Printf("browser %s: %v", s.b.ID, err)
		w.refuse(cid)
	}
}
