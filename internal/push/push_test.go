package push

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The other side, as a browser does it.
func open(t *testing.T, k *ecdh.PrivateKey, auth, b []byte) string {
	t.Helper()
	salt, mine := b[:16], b[21:21+65]
	pub, err := ecdh.P256().NewPublicKey(mine)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := k.ECDH(pub)
	ikm, _ := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(k.PublicKey().Bytes())+string(mine), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	c, _ := aes.NewCipher(cek)
	g, _ := cipher.NewGCM(c)
	p, err := g.Open(nil, nonce, b[86:], nil)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.TrimRight(string(p), "\x00")
	if !strings.HasSuffix(s, "\x02") {
		t.Fatal("no end mark")
	}
	return strings.TrimSuffix(s, "\x02")
}

func TestSend(t *testing.T) {
	dev, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	var body []byte
	var head http.Header
	code := 201
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		head = r.Header
		w.WriteHeader(code)
	}))
	defer srv.Close()
	key := NewKey()
	s := Sub{Endpoint: srv.URL + "/x", P256dh: b64.EncodeToString(dev.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)}
	if err := send(context.Background(), key, "https://revlock.app", s, map[string]string{"t": "Żółw"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := open(t, dev, auth, body); got != `{"t":"Żółw"}` {
		t.Fatal(got)
	}
	if a := head.Get("Authorization"); !strings.HasPrefix(a, "vapid t=") || !strings.HasSuffix(a, ", k="+Public(key)) || head.Get("TTL") != "60" {
		t.Fatal(head)
	}
	code = 410
	if err := send(context.Background(), key, "", s, 1, 0); err != ErrGone {
		t.Fatal(err)
	}
	for u, ok := range map[string]bool{"https://web.push.apple.com/a": true, "https://fcm.googleapis.com/fcm/send/x": true, "http://web.push.apple.com/a": false,
		"https://evil.example/": false, "https://evilpush.apple.com/": false, "https://127.0.0.1/": false, "https://fcm.googleapis.com:8080/": false} {
		if Known(u) != ok {
			t.Error(u)
		}
	}
}
