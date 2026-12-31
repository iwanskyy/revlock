// Package push sends a short, sealed message straight to a phone or browser, through the push service that its maker
// runs (RFC 8291 and 8292). That service passes it on and cannot read it. The sealing follows webpush-go by Sherclock
// Holmes (MIT), rewritten on Go's own crypto/ecdh and crypto/hkdf.
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Sub struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
	Name     string `json:"name"`
}

var ErrGone = errors.New("this device does not take messages any more")

var b64 = base64.RawURLEncoding

func decode(s string) ([]byte, error) { return b64.DecodeString(strings.TrimRight(s, "=")) }

// NewKey makes the key that messages of this computer are signed with.
func NewKey() string {
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	return b64.EncodeToString(k.Bytes())
}

// Public is what a browser needs to accept messages from the holder of key.
func Public(key string) string {
	b, _ := decode(key)
	k, err := ecdh.P256().NewPrivateKey(b)
	if err != nil {
		return ""
	}
	return b64.EncodeToString(k.PublicKey().Bytes())
}

// Known says whether an address belongs to a push service of a browser maker. Nothing is sent anywhere else.
func Known(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Port() != "" || u.User != nil {
		return false
	}
	for _, h := range []string{"fcm.googleapis.com", ".push.apple.com", "updates.push.services.mozilla.com", ".notify.windows.com"} {
		if u.Host == h || h[0] == '.' && strings.HasSuffix(u.Host, h) {
			return true
		}
	}
	return false
}

func seal(s Sub, msg []byte) ([]byte, error) {
	auth, err := decode(s.Auth)
	if err != nil {
		return nil, err
	}
	raw, err := decode(s.P256dh)
	if err != nil {
		return nil, err
	}
	dev, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, err
	}
	once, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := once.ECDH(dev)
	if err != nil {
		return nil, err
	}
	mine := once.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(raw)+string(mine), 32)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	c, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(c)
	if err != nil {
		return nil, err
	}
	// Always the same length, so its size tells the service nothing either.
	plain := make([]byte, 2048)
	if len(msg) > len(plain)-1 {
		return nil, errors.New("the message is too long")
	}
	plain[copy(plain, msg)] = 2
	out := binary.BigEndian.AppendUint32(bytes.Clone(salt), 4096)
	out = append(append(out, byte(len(mine))), mine...)
	return g.Seal(out, nonce, plain, nil), nil
}

func signer(key, endpoint, site string) (string, error) {
	b, err := decode(key)
	if err != nil {
		return "", err
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), b)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": time.Now().Add(12 * time.Hour).Unix(), "sub": site})
	t := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	h := sha256.Sum256([]byte(t))
	r, s, err := ecdsa.Sign(rand.Reader, k, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + t + "." + b64.EncodeToString(sig) + ", k=" + Public(key), nil
}

// Send delivers v as JSON. The service keeps it for ttl when the device is offline. site says who sends it.
func Send(ctx context.Context, key, site string, s Sub, v any, ttl time.Duration) error {
	if !Known(s.Endpoint) {
		return errors.New("unknown push service")
	}
	return send(ctx, key, site, s, v, ttl)
}

func send(ctx context.Context, key, site string, s Sub, v any, ttl time.Duration) error {
	msg, err := json.Marshal(v)
	if err != nil {
		return err
	}
	body, err := seal(s, msg)
	if err != nil {
		return err
	}
	auth, err := signer(key, s.Endpoint, site)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Urgency", "high")
	c := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	why, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	switch {
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		return ErrGone
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("the push service answered %s: %s", resp.Status, why)
	}
	return nil
}
