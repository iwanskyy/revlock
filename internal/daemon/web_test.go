package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// page plays the browser's part, written apart from the code it talks to.
type page struct {
	t        *testing.T
	s        *webSession
	secret   []byte
	mine     []byte
	up, down cipher.AEAD
	sent     uint64
	got      uint64
	in       chan []byte
}

func (d *Daemon) page(t *testing.T, b browser) *page {
	p := &page{t: t, secret: b.Secret, in: make(chan []byte, 4096), mine: bytes.Repeat([]byte{7}, 32)}
	p.s = &webSession{d: d, cid: strings.Repeat("c", 16), b: b, link: "L", bodies: map[int]chan []byte{}}
	p.s.ctx, p.s.cancel = context.WithCancel(d.ctx)
	p.s.raw = func(b []byte) error { p.in <- bytes.Clone(b); return nil }
	return p
}

func (p *page) hello() webHead {
	p.t.Helper()
	if err := p.s.take(append([]byte{0}, p.mine...)); err != nil {
		p.t.Fatal(err)
	}
	salt := append(append([]byte{}, p.mine...), (<-p.in)[1:]...)
	p.up, p.down = gcm(derive(p.secret, salt, "revlock-web-v1 up")), gcm(derive(p.secret, salt, "revlock-web-v1 down"))
	h, _ := p.read()
	return h
}

func (p *page) seal(h webHead, body []byte) []byte {
	j, _ := json.Marshal(h)
	b := binary.BigEndian.AppendUint32(nil, uint32(len(j)))
	out := p.up.Seal([]byte{1}, nonce(p.sent), append(append(b, j...), body...), nil)
	p.sent++
	return out
}

func (p *page) read() (webHead, []byte) {
	p.t.Helper()
	select {
	case f := <-p.in:
		b, err := p.down.Open(nil, nonce(p.got), f[1:], nil)
		if err != nil {
			p.t.Fatal(err)
		}
		p.got++
		n := binary.BigEndian.Uint32(b)
		var h webHead
		json.Unmarshal(b[4:4+n], &h)
		return h, b[4+n:]
	case <-time.After(10 * time.Second):
		p.t.Fatal("no answer")
	}
	return webHead{}, nil
}

func (p *page) get(path string) (int, string) {
	p.t.Helper()
	if err := p.s.take(p.seal(webHead{I: 1, M: "GET", P: path}, nil)); err != nil {
		p.t.Fatal(err)
	}
	var z bytes.Buffer
	for {
		h, b := p.read()
		if h.I != 1 {
			continue
		}
		z.Write(b)
		if !h.More {
			r, err := gzip.NewReader(&z)
			if err != nil {
				p.t.Fatal(err)
			}
			o, _ := io.ReadAll(r)
			return h.S, string(o)
		}
	}
}

func TestWebSession(t *testing.T) {
	d, _, _ := setup(t)
	d.api = d.ui()
	b := newBrowser()
	p := d.page(t, b)
	if h := p.hello(); h.Hi == nil || h.Hi.Fresh || h.Hi.Link != "L" {
		t.Fatalf("%+v", h)
	}
	if c, s := p.get("/api/bootstrap"); c != 200 || !strings.Contains(s, `"repos"`) {
		t.Fatal(c, s)
	}
	// Only the interface's own calls go through, not files and not other addresses.
	for _, x := range []string{"/", "/app.js", "/api/events", "http://evil.test/api/bootstrap", "/api/../ui.token", "//api/x"} {
		if c, s := p.get(x); c == 200 && !strings.Contains(s, "error") {
			t.Fatalf("%s was answered: %s", x, s)
		}
	}
	// A large upload arrives whole.
	big := bytes.Repeat([]byte("0123456789abcdef"), 40<<10)
	got := make(chan int, 1)
	d.api = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if bytes.Equal(b, big) {
			got <- len(b)
		} else {
			got <- -1
		}
		write(w, nil, nil)
	})
	for at, first := 0, true; at < len(big); at, first = at+64<<10, false {
		h := webHead{I: 2, More: at+64<<10 < len(big)}
		if first {
			h.M, h.P = "POST", "/api/x"
		}
		if err := p.s.take(p.seal(h, big[at:min(len(big), at+64<<10)])); err != nil {
			t.Fatal(err)
		}
	}
	if n := <-got; n != len(big) {
		t.Fatal(n)
	}
}

func TestWebRefusesForgedFrames(t *testing.T) {
	d, _, _ := setup(t)
	d.api = d.ui()
	b := newBrowser()
	fresh := func() *page { p := d.page(t, b); p.hello(); return p }
	req := webHead{I: 1, M: "GET", P: "/api/bootstrap"}

	p := fresh()
	f := p.seal(req, nil)
	if p.s.take(f) != nil {
		t.Fatal("a good frame was refused")
	}
	if p.s.take(f) == nil {
		t.Fatal("a repeated frame was accepted")
	}
	if fresh().s.take(f) == nil {
		t.Fatal("a frame recorded from an earlier connection was accepted")
	}
	p = fresh()
	f = p.seal(req, nil)
	f[len(f)-3] ^= 1
	if p.s.take(f) == nil {
		t.Fatal("a changed frame was accepted")
	}
	p = fresh()
	p.seal(req, nil)
	if p.s.take(p.seal(req, nil)) == nil {
		t.Fatal("a missing frame went unnoticed")
	}
	// Somebody in the middle who does not have the secret.
	p = d.page(t, b)
	p.secret = bytes.Repeat([]byte{1}, 32)
	p.s.take(append([]byte{0}, p.mine...))
	salt := append(append([]byte{}, p.mine...), (<-p.in)[1:]...)
	p.up = gcm(derive(p.secret, salt, "revlock-web-v1 up"))
	if p.s.take(p.seal(req, nil)) == nil {
		t.Fatal("a wrong secret was accepted")
	}
	if d.page(t, b).s.take([]byte("\x01hello")) == nil {
		t.Fatal("a frame before the greeting was accepted")
	}
}

func TestWebPairing(t *testing.T) {
	d, _, _ := setup(t)
	d.api = d.ui()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.String()+" "+string(b))
		mu.Unlock()
		write(w, map[string]string{"id": "L", "token": "rll_x", "url": "http://x/mcp"}, nil)
	}))
	defer srv.Close()
	t.Setenv("REVLOCK_CLOUD", strings.TrimPrefix(srv.URL, "http://"))
	u, err := d.webLink(d.ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, frag, _ := strings.Cut(u, "/app/#c=L.")
	raw, err := base64.RawURLEncoding.DecodeString(frag)
	if err != nil || len(raw) != 32 {
		t.Fatal(u)
	}
	l := d.link()
	if len(l.Webs) != 1 || !l.NoChat || d.chatView(d.ctx).On {
		t.Fatalf("%+v", l)
	}
	once := l.Webs[0]
	p := d.page(t, once)
	if h := p.hello(); !h.Hi.Fresh {
		t.Fatal("not marked as fresh")
	}
	other := d.page(t, once)
	other.hello()
	if other.s.take(other.seal(webHead{I: 1, M: "GET", P: "/api/bootstrap"}, nil)) == nil {
		t.Fatal("an unopened link already shows data")
	}
	if err := p.s.take(p.seal(webHead{Pair: json.RawMessage(`{"name":"Chrome on Mac"}`)}, nil)); err != nil {
		t.Fatal(err)
	}
	h, _ := p.read()
	var out struct{ Secret string }
	json.Unmarshal(h.Pair, &out)
	again := d.page(t, once)
	again.hello()
	if again.s.take(again.seal(webHead{Pair: json.RawMessage(`{"name":"x"}`)}, nil)) == nil {
		t.Fatal("the link worked twice")
	}
	l = d.link()
	if len(l.Webs) != 1 || l.Webs[0].Until != 0 || l.Webs[0].Name != "Chrome on Mac" || base64.RawURLEncoding.EncodeToString(l.Webs[0].Secret) != out.Secret || out.Secret == frag {
		t.Fatalf("%+v", l.Webs)
	}
	// The cloud never learns a secret, or anything that opens the traffic.
	mu.Lock()
	all := strings.Join(seen, "\n")
	mu.Unlock()
	for _, s := range []string{frag, out.Secret, base64.StdEncoding.EncodeToString(raw)} {
		if strings.Contains(all, s) {
			t.Fatal("a secret went to the cloud")
		}
	}
	// A disconnected browser is cut off at once, in every tab.
	a, b := d.page(t, l.Webs[0]), d.page(t, l.Webs[0])
	d.webs.Store("1", a.s)
	d.webs.Store("2", b.s)
	if err := d.dropBrowser(d.ctx, l.Webs[0].ID); err != nil {
		t.Fatal(err)
	}
	if a.s.ctx.Err() == nil || b.s.ctx.Err() == nil || len(d.link().Webs) != 0 {
		t.Fatal("still connected")
	}
	// A link that has run out does not work.
	old := newBrowser()
	old.Until = time.Now().Unix() - 1
	d.editLink(func(l *link) { l.Webs = append(l.Webs, old) })
	p = d.page(t, old)
	p.hello()
	if p.s.take(p.seal(webHead{Pair: json.RawMessage(`{}`)}, nil)) == nil {
		t.Fatal("an old link was accepted")
	}
}

func TestStartsAtLoginOnlyWhenAsked(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	if autostarts() {
		t.Fatal("on before anybody asked")
	}
	for range 2 {
		if err := setAutostart(true, `/Users/a & b/.revlock`); err != nil || !autostarts() {
			t.Fatal(err)
		}
	}
	if s := autostartText("darwin", "/x/<r>", "/Users/a & b/.revlock"); !strings.Contains(s, "<string>/Users/a &amp; b/.revlock</string>") || !strings.Contains(s, "/x/&lt;r&gt;") {
		t.Fatal(s)
	}
	if s := autostartText("linux", `/x/a"b`, "/h/50%"); !strings.Contains(s, `"REVLOCK_HOME=/h/50%%" "/x/a\\"b" daemon`) {
		t.Fatal(s)
	}
	for range 2 {
		if err := setAutostart(false, ""); err != nil || autostarts() {
			t.Fatal(err)
		}
	}
}

func TestGitHubSignInShowsTheCode(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	gh := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"+s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var s signIn
	gh("echo '! First copy your one-time code: AB12-CD34' >&2\nexec sleep 30\n")
	for range 2 { // asking again gives a new code and ends the old try
		if c, err := s.start(ctx); err != nil || c != "AB12-CD34" {
			t.Fatal(c, err)
		}
	}
	gh("echo 'no route to host' >&2\nexit 1\n")
	if _, err := s.start(ctx); err == nil || !strings.Contains(err.Error(), "no route to host") {
		t.Fatal(err)
	}
}

func TestForgetEverything(t *testing.T) {
	d, _, _ := setup(t)
	d.api = d.ui()
	var mu sync.Mutex
	var seen []string
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		if r.Method == "DELETE" && fail {
			w.WriteHeader(500)
			return
		}
		write(w, map[string]string{"id": "L", "token": "rll_x", "url": "http://x/mcp"}, nil)
	}))
	defer srv.Close()
	t.Setenv("REVLOCK_CLOUD", strings.TrimPrefix(srv.URL, "http://"))
	if _, err := d.webLink(d.ctx); err != nil {
		t.Fatal(err)
	}
	// Nothing is dropped here before the service has really erased its side.
	if d.linkForget(d.ctx) == nil || d.link() == nil {
		t.Fatal("forgotten here although the service still knows it")
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	if err := d.linkForget(d.ctx); err != nil || d.link() != nil {
		t.Fatal(err, d.link())
	}
	if last := seen[len(seen)-1]; last != "DELETE /api/v1/link" {
		t.Fatal(last)
	}
	if err := d.linkForget(d.ctx); err != nil { // twice is fine
		t.Fatal(err)
	}
}

// Without a server of the person's own nothing is joined to anything, and a line to the one that closed is gone.
func TestNoServer(t *testing.T) {
	d, _, _ := setup(t)
	was := CloudHost
	CloudHost = ""
	t.Cleanup(func() { CloudHost = was })
	t.Setenv("REVLOCK_CLOUD", "")
	if err := d.saveLink(&link{Host: oldHost, ID: "1", Token: "t", Key: make([]byte, 32)}); err != nil {
		t.Fatal(err)
	}
	if d.link() != nil {
		t.Error("the line to the closed server is still used")
	}
	if _, err := d.webLink(d.ctx); !errors.Is(err, errNoServer) {
		t.Errorf("a browser was joined without a server: %v", err)
	}
	if v := d.chatView(d.ctx); v.On || v.Server != "" {
		t.Errorf("chats are offered without a server: %+v", v)
	}
	t.Setenv("REVLOCK_CLOUD", "own.example")
	if v := d.chatView(d.ctx); v.Server != "https://own.example" {
		t.Errorf("the person's own server is not used: %+v", v)
	}
}
