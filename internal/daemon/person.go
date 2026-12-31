package daemon

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"revlock/internal/engine"
	"revlock/internal/remote"
	"revlock/internal/vault"
)

// What an agent must not decide needs proof that a person did. On this computer that is Touch ID or the password. In a
// browser elsewhere it is a passkey, which the phone only uses after a fingerprint, a face or its code. A program that
// can read every file here and press every button still has neither.

const askTTL = 2 * time.Minute

type question struct {
	what, web string // what is confirmed, and the browser that asked
	until     time.Time
}

// ConfirmError tells the page to use its passkey and send the same request again.
type ConfirmError struct {
	What      string   `json:"what"`
	Challenge string   `json:"challenge"`
	Keys      []string `json:"keys"`
}

func (c *ConfirmError) Error() string { return "confirm this with your passkey: " + c.What }

func random() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (d *Daemon) ask(what, web string) string {
	c := random()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.asked == nil {
		d.asked = map[string]question{}
	}
	for k, q := range d.asked {
		if time.Now().After(q.until) {
			delete(d.asked, k)
		}
	}
	d.asked[c] = question{what, web, time.Now().Add(askTTL)}
	return c
}

// person makes sure that a person agrees to what. r is nil for requests from a terminal.
func (d *Daemon) person(ctx context.Context, r *http.Request, what string) error {
	t, err := d.e.Trust()
	if err != nil {
		return err
	}
	web := ""
	if r != nil {
		web = r.Header.Get("X-Revlock-Web")
	}
	if web != "" && len(t.Passkeys) > 0 {
		d.mu.Lock()
		until := d.confirmed[web+"\n"+what]
		delete(d.confirmed, web+"\n"+what)
		d.mu.Unlock()
		if time.Now().Before(until) {
			return nil
		}
		c := &ConfirmError{What: what, Challenge: d.ask(what, web)}
		for _, k := range t.Passkeys {
			c.Keys = append(c.Keys, k.ID)
		}
		return c
	}
	if vault.CanAsk(d.e.Home) {
		return vault.Person(ctx, d.e.Home, what)
	}
	if len(t.Passkeys) > 0 {
		return vault.ErrNobody
	}
	return nil // a server without a screen and without a passkey: there is nobody to ask, see the docs
}

func rpID() (id, origin string) {
	if origin = serverOrigin(); origin == "" {
		origin = remote.HTTPOrigin(oldHost) // passkeys made there keep their name
	}
	u, _ := url.Parse(origin)
	return u.Hostname(), origin
}

// checkKey verifies a passkey's answer (WebAuthn, ES256): made for this site, for this question, with the person verified.
func checkKey(k *engine.Passkey, challenge string, client, auth, sig []byte) error {
	var c struct{ Type, Challenge, Origin string }
	id, origin := rpID()
	if json.Unmarshal(client, &c) != nil || c.Type != "webauthn.get" || c.Challenge != challenge || c.Origin != origin {
		return errors.New("the passkey answered a different question")
	}
	want := sha256.Sum256([]byte(id))
	if len(auth) < 37 || [32]byte(auth[:32]) != want {
		return errors.New("the passkey belongs to a different site")
	}
	if auth[32]&5 != 5 { // present and verified
		return errors.New("the device did not check that it is you")
	}
	pub, err := x509.ParsePKIXPublicKey(k.Key)
	if err != nil {
		return err
	}
	ec, ok := pub.(*ecdsa.PublicKey)
	if !ok {
		return errors.New("unknown kind of passkey")
	}
	ch := sha256.Sum256(client)
	sum := sha256.Sum256(append(append([]byte{}, auth...), ch[:]...))
	if !ecdsa.VerifyASN1(ec, sum[:], sig) {
		return errors.New("the passkey's signature is wrong")
	}
	n := binary.BigEndian.Uint32(auth[33:37])
	if n != 0 && n <= k.Count {
		return errors.New("this passkey seems to have been copied. Remove it and add a new one")
	}
	k.Count = n
	return nil
}

func (d *Daemon) take(challenge, web string) (question, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	q, ok := d.asked[challenge]
	delete(d.asked, challenge)
	if !ok || q.web != web || time.Now().After(q.until) {
		return q, errors.New("this took too long. Try again")
	}
	return q, nil
}

func (d *Daemon) personRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/confirm", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Challenge, ID     string
			Client, Auth, Sig []byte
		}
		err := read(r, &b)
		web := r.Header.Get("X-Revlock-Web")
		var q question
		if err == nil {
			q, err = d.take(b.Challenge, web)
		}
		if err == nil {
			err = d.e.EditTrust(func(t *engine.Trust) error {
				for i := range t.Passkeys {
					if t.Passkeys[i].ID == b.ID {
						return checkKey(&t.Passkeys[i], b.Challenge, b.Client, b.Auth, b.Sig)
					}
				}
				return errors.New("this passkey is not known here")
			})
		}
		if err == nil {
			d.mu.Lock()
			if d.confirmed == nil {
				d.confirmed = map[string]time.Time{}
			}
			d.confirmed[web+"\n"+q.what] = time.Now().Add(time.Minute)
			d.mu.Unlock()
		}
		write(w, map[string]bool{"ok": true}, err)
	})
	type view struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Created int64  `json:"created_at"`
	}
	list := func() (any, error) {
		t, err := d.e.Trust()
		l := []view{}
		for _, k := range t.Passkeys {
			l = append(l, view{k.ID, k.Name, k.Created})
		}
		return map[string]any{"keys": l, "ask_here": vault.CanAsk(d.e.Home), "server": serverHost() != ""}, err
	}
	m.HandleFunc("GET /api/passkeys", func(w http.ResponseWriter, r *http.Request) { v, err := list(); write(w, v, err) })
	// A new key needs a person at this computer, so a stolen browser link cannot add its own.
	m.HandleFunc("POST /api/passkeys/new", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Name string }
		web := r.Header.Get("X-Revlock-Web")
		err := read(r, &b)
		if b.Name = strings.TrimSpace(b.Name); b.Name == "" || len(b.Name) > 60 {
			b.Name = "a browser"
		}
		if err == nil && web == "" {
			err = errors.New("a passkey is added from a browser that a server of your own joined to this computer. Here Touch ID or your password is used already")
		}
		if err == nil {
			err = vault.Person(r.Context(), d.e.Home, "let "+b.Name+" approve deployments")
		}
		id, _ := rpID()
		write(w, map[string]string{"challenge": d.ask("add "+b.Name, web), "rp": id, "host": hostName()}, err)
	})
	m.HandleFunc("POST /api/passkeys/add", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Challenge, ID string
			Client, Key   []byte
		}
		err := read(r, &b)
		var q question
		if err == nil {
			q, err = d.take(b.Challenge, r.Header.Get("X-Revlock-Web"))
		}
		name, adding := strings.CutPrefix(q.what, "add ")
		if err == nil {
			var c struct{ Type, Challenge, Origin string }
			_, origin := rpID()
			pub, kerr := x509.ParsePKIXPublicKey(b.Key)
			_, ec := pub.(*ecdsa.PublicKey)
			if !adding || json.Unmarshal(b.Client, &c) != nil || c.Type != "webauthn.create" || c.Challenge != b.Challenge || c.Origin != origin || kerr != nil || !ec || b.ID == "" {
				err = errors.New("this passkey cannot be used")
			}
		}
		if err == nil {
			err = d.e.EditTrust(func(t *engine.Trust) error {
				t.Passkeys = append(t.Passkeys, engine.Passkey{ID: b.ID, Name: name, Key: b.Key, Created: time.Now().Unix()})
				return nil
			})
		}
		if err == nil {
			d.e.Audit("", "person", "passkey_added", name)
		}
		v, lerr := list()
		write(w, v, errors.Join(err, lerr))
	})
	m.HandleFunc("POST /api/passkeys/drop", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ ID string }
		err := read(r, &b)
		if err == nil { // taking the last key away weakens the gate, so this asks too
			err = d.person(r.Context(), r, "remove a passkey")
		}
		if err == nil {
			err = d.e.EditTrust(func(t *engine.Trust) error {
				for i, k := range t.Passkeys {
					if k.ID == b.ID {
						t.Passkeys = append(t.Passkeys[:i], t.Passkeys[i+1:]...)
						return nil
					}
				}
				return errors.New("this passkey is not known here")
			})
		}
		if err == nil {
			d.e.Audit("", "person", "passkey_removed", b.ID)
		}
		v, lerr := list()
		write(w, v, errors.Join(err, lerr))
	})
}

func deployWords(r *engine.Repo, version, env, commit string) string {
	return fmt.Sprintf("deploy %s of %s to %s (commit %.10s)", version, r.Name, env, commit)
}
