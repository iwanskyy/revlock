package scan

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestSite(t *testing.T) {
	bad := true
	m := http.NewServeMux()
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !bad {
			for k, v := range map[string]string{"Content-Security-Policy": "default-src 'self'; frame-ancestors 'none'", "X-Content-Type-Options": "nosniff"} {
				w.Header().Set(k, v)
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "x", HttpOnly: true, Secure: true})
		} else {
			w.Header().Set("X-Powered-By", "PHP/7.4.1")
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "x"})
			if o := r.Header.Get("Origin"); o != "" {
				w.Header().Set("Access-Control-Allow-Origin", o)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
		}
		// Like many apps, it answers every address with its page. That is not an open file.
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>Shop</title><script src="/app.js"></script>`)
	})
	m.HandleFunc("/app.js", func(w http.ResponseWriter, r *http.Request) {
		if bad {
			fmt.Fprint(w, "const k='sk_"+"live_"+"4eC39HqLyjWDarjtT1zdp7dcXq2bV8nM';\n//# sourceMappingURL=app.js.map")
		}
	})
	m.HandleFunc("/app.js.map", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"version":3,"sources":["a.ts"],"mappings":"AAAA"}`)
	})
	m.HandleFunc("/.env", func(w http.ResponseWriter, r *http.Request) {
		if !bad {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "DB_PASSWORD=abc\n")
	})
	s := httptest.NewServer(m)
	defer s.Close()
	u, _ := url.Parse(s.URL + "/")
	kinds := func() string {
		x, err := Site(context.Background(), u)
		if err != nil {
			t.Fatal(err)
		}
		var l []string
		for _, f := range x.Flaws {
			l = append(l, f.Kind+":"+f.Level)
			if f.Name == "" || f.Fix == "" || f.At == "" || strings.Contains(f.Text, "LyjWDarj") {
				t.Errorf("%+v", f)
			}
		}
		return " " + strings.Join(l, " ") + " "
	}
	got := kinds()
	for _, w := range []string{"open:sure", "key:sure", "map:look", "cors:sure", "cookie:look", "csp:look", "frame:look", "sniff:note", "version:note"} {
		if strings.Count(got, " "+w+" ") != 1 {
			t.Errorf("%s is not there once: %s", w, got)
		}
	}
	bad = false
	if got = kinds(); strings.TrimSpace(got) != "" {
		t.Error("a page that does it right:", got)
	}
}

func TestSiteAddress(t *testing.T) {
	for in, want := range map[string]string{"example.com": "https://example.com/", " https://a.example/x?y=1 ": "https://a.example/x/", "localhost:3000": "http://localhost:3000/", "ftp://a.b": "", "hello": "", "https://u:p@a.b": "", "": ""} {
		u, err := SiteAddress(in)
		if got := fmt.Sprint(u); (err != nil) != (want == "") || err == nil && got != want {
			t.Error(in, got, err)
		}
	}
	for ip, want := range map[string]bool{"8.8.8.8": true, "192.168.1.1": false, "10.0.0.1": false, "169.254.169.254": false, "127.0.0.1": true, "::ffff:192.168.1.1": false} {
		if reachable(netip.MustParseAddr(ip)) != want {
			t.Error(ip)
		}
	}
}
