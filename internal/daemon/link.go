package daemon

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"

	"revlock/internal/engine"
	"revlock/internal/remote"
)

// CloudHost is the server that joins this machine to browsers and chats elsewhere. Empty means there is none, and Revlock
// works on this computer only. Whoever runs a server of their own (see cloud/) names it in REVLOCK_CLOUD.
var CloudHost = ""

// oldHost ran such a server for everybody up to version 0.14.
const oldHost = "revlock.app"

var errNoServer = errors.New("Revlock works on this computer only. To reach it from elsewhere, run a server of your own and name it in REVLOCK_CLOUD")

func serverHost() string {
	if h := os.Getenv("REVLOCK_CLOUD"); h != "" {
		return h
	}
	return CloudHost
}

// serverOrigin is the address of the server, or empty when there is none.
func serverOrigin() string {
	if h := serverHost(); h != "" {
		return remote.HTTPOrigin(h)
	}
	return ""
}

// link is this machine's end of the line that browser chats and the app on the web use. It exists only after a person switched it on.
type link struct {
	Host   string    `json:"host"`
	ID     string    `json:"id"`
	Token  string    `json:"token"`
	Key    []byte    `json:"key"` // opens what was sent while this machine was off
	URL    string    `json:"url"`
	NoChat bool      `json:"no_chat,omitempty"` // only the app uses it
	Webs   []browser `json:"webs,omitempty"`
}

type grant struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Host    string `json:"host"`
	Created int64  `json:"created_at"`
	Used    int64  `json:"used_at"`
}

var errUnlinked = errors.New("this computer is not linked any more")

const linkFile = "chat.json"

func (d *Daemon) dropLink() error { return os.Remove(filepath.Join(d.e.Home, linkFile)) }

func (d *Daemon) link() *link {
	b, err := d.e.Vault.Read(linkFile)
	var l link
	if err != nil || json.Unmarshal(b, &l) != nil || l.Token == "" {
		return nil
	}
	if l.Host == oldHost && serverHost() != oldHost { // nobody answers there any more
		return nil
	}
	return &l
}

func (l *link) api(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, remote.HTTPOrigin(l.Host)+"/api/v1/link"+path, body)
	if err != nil {
		return err
	}
	if l.Token != "" {
		req.Header.Set("Authorization", "Bearer "+l.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s cannot be reached right now", l.Host)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 401 {
		return errUnlinked
	}
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return errors.New(l.Host + ": " + e.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// linkOn opens the line for the app, or also for chats.
func (d *Daemon) linkOn(ctx context.Context, chat bool) (*link, error) {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	if l := d.link(); l != nil {
		if chat && l.NoChat {
			l.NoChat = false
			return l, d.saveLink(l)
		}
		return l, nil
	}
	host := serverHost()
	if host == "" {
		return nil, errNoServer
	}
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	l := &link{Host: host, Key: k.Bytes(), NoChat: !chat}
	var r struct{ ID, Token, URL string }
	if err := l.api(ctx, "POST", "", map[string]string{"pubkey": base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())}, &r); err != nil {
		return nil, err
	}
	l.ID, l.Token, l.URL = r.ID, r.Token, r.URL
	if err := d.saveLink(l); err != nil {
		return nil, err
	}
	d.relink()
	return l, nil
}

// linkOff ends what chats may do. The line itself stays while the app uses it.
func (d *Daemon) linkOff(ctx context.Context) error {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	l := d.link()
	if l == nil {
		return nil
	}
	if len(l.Webs) > 0 {
		var g []grant
		if err := l.api(ctx, "GET", "/grants", nil, &g); err != nil {
			return err
		}
		for _, x := range g {
			if err := l.api(ctx, "DELETE", "/grants/"+x.ID, nil, nil); err != nil {
				return err
			}
		}
		l.NoChat = true
		return d.saveLink(l)
	}
	if err := l.api(ctx, "DELETE", "", nil, nil); err != nil && !errors.Is(err, errUnlinked) {
		return err
	}
	err := d.dropLink()
	d.relink()
	return err
}

// linkForget erases what the service knows about this computer: its number, its browsers and its chats.
func (d *Daemon) linkForget(ctx context.Context) error {
	d.linkMu.Lock()
	defer d.linkMu.Unlock()
	l := d.link()
	if l == nil {
		return nil
	}
	if err := l.api(ctx, "DELETE", "", nil, nil); err != nil && !errors.Is(err, errUnlinked) {
		return err
	}
	err := d.dropLink()
	d.webs.Range(func(_, v any) bool {
		v.(*webSession).cancel()
		return true
	})
	d.relink()
	return err
}

func (d *Daemon) relink() {
	select {
	case d.linkWake <- struct{}{}:
	default:
	}
}

// listen keeps the line open for as long as chats are switched on.
func (d *Daemon) listen() {
	wait := time.Second
	for d.ctx.Err() == nil {
		l := d.link()
		if l == nil {
			select {
			case <-d.ctx.Done():
			case <-d.linkWake:
			}
			continue
		}
		ctx, cancel := context.WithCancel(d.ctx)
		end := make(chan error, 1)
		t0 := time.Now()
		go func() { end <- d.hear(ctx, l) }()
		var err error
		select {
		case err = <-end:
		case <-d.linkWake:
			cancel()
			<-end
		}
		cancel()
		d.linked.Store(false)
		d.hub.Publish("chat.link", map[string]bool{"online": false})
		if err == nil {
			wait = time.Second
			continue
		}
		if time.Since(t0) > time.Minute {
			wait = time.Second
		}
		log.Printf("chat line: %v, retrying in %s", err, wait)
		select {
		case <-d.ctx.Done():
		case <-d.linkWake:
		case <-time.After(wait):
		}
		wait = min(wait*2, time.Minute)
	}
}

func (d *Daemon) hear(ctx context.Context, l *link) error {
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	c, _, err := websocket.Dial(dctx, "ws"+strings.TrimPrefix(remote.HTTPOrigin(l.Host), "http")+"/api/v1/link/stream", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + l.Token}}})
	cancel()
	if err != nil {
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(32 << 20)
	d.linked.Store(true)
	d.hub.Publish("chat.link", map[string]bool{"online": true})
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				c.Write(ctx, websocket.MessageText, []byte("ping"))
			}
		}
	}()
	web := &webLine{d: d, ctx: ctx, c: c, open: map[string]*webSession{}}
	defer func() {
		for cid := range web.open {
			web.shut(cid)
		}
	}()
	for {
		rctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		kind, b, err := c.Read(rctx)
		cancel()
		if err != nil {
			return err
		}
		if kind == websocket.MessageBinary {
			web.frame(b)
			continue
		}
		if string(b) == "pong" {
			continue
		}
		var m struct {
			engine.ChatCall
			ID     string `json:"id"`
			Queued int64  `json:"queued"`
			Sealed []byte `json:"sealed"`
			Web    string `json:"web"`
			CID    string `json:"cid"`
			WID    string `json:"wid"`
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.Web != "" {
			web.control(m.Web, m.CID, m.WID)
			continue
		}
		if m.Queued > 0 { // one at a time, in the order they were sent
			if s, err := unseal(l.Key, m.Sealed); err != nil || json.Unmarshal(s, &m.ChatCall) != nil {
				log.Printf("a waiting file could not be opened: %v", err)
			} else if _, err := d.chat(m.ChatCall); err != nil {
				d.hub.Publish("chat.failed", map[string]string{"client": m.Client, "error": err.Error()})
			}
			a, _ := json.Marshal(map[string]any{"ack": m.Queued})
			c.Write(ctx, websocket.MessageText, a)
			continue
		}
		go func() {
			out, err := d.chat(m.ChatCall)
			r := map[string]any{"id": m.ID, "text": out}
			if err != nil {
				r["text"], r["error"] = err.Error(), true
			}
			a, _ := json.Marshal(r)
			c.Write(ctx, websocket.MessageText, a)
		}()
	}
}

func (d *Daemon) chat(c engine.ChatCall) (string, error) {
	d.busy.Store(time.Now().Unix())
	out, later, err := d.e.Chat(d.ctx, c)
	if err != nil {
		log.Printf("%s, %s: %v", c.Client, c.Tool, err)
		return "", err
	}
	if later != nil {
		go later(d.ctx)
	}
	if c.Tool == "project_send" || c.Tool == "issue_create" {
		d.hub.Publish("chat.sent", map[string]string{"client": c.Client, "tool": c.Tool})
	}
	return out, nil
}

// unseal opens what the cloud sealed for this machine's key: X25519, HKDF, AES-GCM.
func unseal(key, b []byte) ([]byte, error) {
	if len(b) < 44+16 {
		return nil, errors.New("too short")
	}
	k, err := ecdh.X25519().NewPrivateKey(key)
	if err != nil {
		return nil, err
	}
	pub, err := ecdh.X25519().NewPublicKey(b[:32])
	if err != nil {
		return nil, err
	}
	shared, err := k.ECDH(pub)
	if err != nil {
		return nil, err
	}
	ak, err := hkdf.Key(sha256.New, shared, b[:32], "revlock-chat-v1", 32)
	if err != nil {
		return nil, err
	}
	bl, err := aes.NewCipher(ak)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(bl)
	if err != nil {
		return nil, err
	}
	return g.Open(nil, b[32:44], b[44:], nil)
}
