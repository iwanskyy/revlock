package engine

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"revlock/internal/remote"
)

func TestLive(t *testing.T) {
	e, r, _ := two(t)
	if x, err := e.Live(t.Context(), r, 24); err != nil || x.On {
		t.Fatalf("a project without a place in the cloud: %+v %v", x, err)
	}
	var asked []string
	var askedMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		askedMu.Lock()
		asked = append(asked, q.Method+" "+q.URL.RequestURI())
		askedMu.Unlock()
		switch {
		case strings.Contains(q.URL.Path, "/crashes"):
			w.Write([]byte(`{"groups":[{"title":"boom","occurrences":3}]}`))
		case strings.HasSuffix(q.URL.Path, "/live/visits"):
			w.WriteHeader(404)
		default:
			w.Write([]byte(`{"pages":[]}`))
		}
	}))
	defer srv.Close()
	r.Cfg.Ingest.Endpoint = "revlock://" + strings.TrimPrefix(srv.URL, "http://") + "/1"
	if err := e.SaveCreds(r.Cfg.Ingest.Endpoint, remote.Creds{Token: "x", DSN: "https://key@host/1"}); err != nil {
		t.Fatal(err)
	}
	x, err := e.Live(t.Context(), r, 24)
	if err != nil || !x.On || !x.Old || len(x.Errors.Groups) != 1 || string(x.Speed) != `{"pages":[]}` || x.DSN == "" {
		t.Fatalf("%+v %v", x, err)
	}
	askedMu.Lock()
	n := len(asked)
	askedMu.Unlock()
	if n != 3 {
		t.Fatalf("got %d live requests, want 3", n)
	}
	for _, id := range []string{"", "../../guard", strings.Repeat("a", 31), strings.Repeat("A", 32)} {
		if _, err := e.LiveMore(t.Context(), r, "visit", url.Values{"id": {id}}); err == nil {
			t.Errorf("%q was asked for", id)
		}
		if e.ForgetVisit(t.Context(), r, id) == nil {
			t.Errorf("%q was deleted", id)
		}
	}
	askedMu.Lock()
	defer askedMu.Unlock()
	if len(asked) != n {
		t.Fatalf("asked with a wrong name: %v", asked[n:])
	}
}
