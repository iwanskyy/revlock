package netgate

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
)

func TestGate(t *testing.T) {
	big := make([]byte, 5<<20)
	rand.Read(big)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			io.Copy(w, r.Body)
			return
		}
		w.Write(big)
	})
	plain, sec := httptest.NewServer(h), httptest.NewTLSServer(h)
	defer plain.Close()
	defer sec.Close()
	var blocked []string
	p := &Proxy{Allow: []string{"127.0.0.1"}, Local: true, Blocked: func(h string) { blocked = append(blocked, h) }}
	r1, w1 := io.Pipe()
	r2, w2 := io.Pipe()
	inside, outside := New(r1, w2), New(r2, w1)
	go p.Serve(outside)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { s, _ := inside.Open(); Pipe(c, s) }()
		}
	}()
	u, _ := url.Parse("http://" + l.Addr().String())
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, MaxConnsPerHost: 20}}
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := plain.URL
			if i%2 == 0 {
				a = sec.URL
			}
			var resp *http.Response
			var err error
			if i%3 == 0 {
				resp, err = c.Post(a, "x", bytes.NewReader(big))
			} else {
				resp, err = c.Get(a)
			}
			if err != nil {
				t.Error(err)
				return
			}
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil || !bytes.Equal(b, big) {
				t.Error("changed on the way", len(b), err)
			}
		}()
	}
	wg.Wait()
	for range 2 {
		if resp, err := c.Get("http://evil.example/x"); err != nil || resp.StatusCode != 403 {
			t.Fatal(resp, err)
		}
	}
	if _, err := c.Get("https://evil.example/x"); err == nil {
		t.Fatal("got through")
	}
	if !slices.Equal(blocked, []string{"evil.example"}) {
		t.Fatal(blocked)
	}
	p.Local = false
	if resp, _ := c.Get("http://127.0.0.1:80/"); resp.StatusCode != 502 {
		t.Fatal("reached this machine", resp.StatusCode)
	}
}

func TestMatch(t *testing.T) {
	l := []string{"a.com", "*.b.com"}
	for h, want := range map[string]bool{"a.com": true, "A.com.": true, "x.a.com": false, "b.com": false, "x.b.com": true, "xb.com": false, "a.com.evil.org": false} {
		if Match(l, h) != want {
			t.Error(h)
		}
	}
}

func TestGoRedirect(t *testing.T) {
	for u, want := range map[string]bool{
		"https://storage.googleapis.com/proxy-golang-org-prod/x?sig=1":   true,
		"https://storage.googleapis.com/mine/x":                          false,
		"https://storage.googleapis.com/proxy-golang-org-prod/../mine/x": false,
		"https://evil.example/proxy-golang-org-prod/":                    false,
		"http://proxy.golang.org/x":                                      false,
	} {
		r, _ := http.NewRequest("GET", u, nil)
		if (goRedirect(r, nil) == nil) != want {
			t.Error(u)
		}
	}
}
