package scan

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNeeds(t *testing.T) {
	for p, x := range map[string][2]string{
		"package-lock.json": {`{"packages":{"node_modules/a":{"version":"1","dependencies":{"b":"1"}},"node_modules/b":{"version":"1"},"node_modules/a/node_modules/b":{"version":"2"},"node_modules/c":{"version":"3"},"node_modules/a/node_modules/@x/y":{"version":"1","dependencies":{"c":"1","b":"1"}}}}`, "npm @x/y 1>npm b 2 npm @x/y 1>npm c 3 npm a 1>npm b 2"},
		"Cargo.lock":        {"[[package]]\nname='a'\nversion='1'\ndependencies=['b 1.0','c']\n", "crates.io a>crates.io b crates.io a>crates.io c"},
		"uv.lock":           {"[[package]]\nname='A_b'\nversion='1'\ndependencies=[{name='c'}]\n", "PyPI a-b>PyPI c"},
		"poetry.lock":       {"[[package]]\nname='a'\nversion='1'\n[package.dependencies]\nC='>1'\n", "PyPI a>PyPI c"},
	} {
		var l []string
		Needs(p, []byte(x[0]), func(a, b string) { l = append(l, a+">"+b) }, func(string, string) {})
		slices.Sort(l)
		if s := strings.Join(l, " "); s != x[1] {
			t.Error(p, s)
		}
	}
}

func TestMembers(t *testing.T) {
	get := func(f, s string, p Package) string {
		var l []string
		Members(f, []byte(s), p, func(n string, _ int) { l = append(l, n) })
		slices.Sort(l)
		return strings.Join(slices.Compact(l), " ")
	}
	if s := get("a.ts", "import _, {pick as p, type Omit} from 'lodash'\nimport * as f from 'lodash/fp'\nconst {x} = require('other')\nconst w = _.chain(1)\nw.value()\n_.map(1); f.set(2); a._.no()", Package{Eco: "npm", Name: "lodash"}); s != "Omit chain map pick set value" {
		t.Error(s)
	}
	if s := get("a.py", "import yaml as y\nfrom yaml import (load,\n  dump)\nfrom os import path\ny.safe_load(1)\n", Package{Eco: "PyPI", Name: "PyYAML"}); s != "dump load safe_load" {
		t.Error(s)
	}
}

func TestStanding(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.EscapedPath(); {
		case strings.Contains(p, "/versions/"):
			w.Write([]byte(`{"publishedAt":"2020-01-01T00:00:00Z","licenses":["MIT"],"advisoryKeys":[{"id":"A"}],"relatedProjects":[{"projectKey":{"id":"github.com/a/b"},"relationType":"SOURCE_REPO"}]}`))
		case strings.HasSuffix(p, "/projects/github.com%2Fa%2Fb"):
			w.Write([]byte(`{"starsCount":999,"scorecard":{"overallScore":5}}`))
		default:
			w.Write([]byte(`{"versions":[{"publishedAt":"2018-01-01T00:00:00Z"},{"publishedAt":"2020-01-01T00:00:00Z"}]}`))
		}
	}))
	defer s.Close()
	x, err := judgeAt(context.Background(), s.URL+"/", Package{Eco: "npm", Name: "@a/b", Version: "1.0.0"}, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || x.Known != 100 || x.Score != 44 || x.Repo != "github.com/a/b" { // 3+10+4+5+12+10 of 100
		t.Fatalf("%+v %v", x, err)
	}
}

func TestStandingLive(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip()
	}
	for _, p := range []Package{{Eco: "npm", Name: "express", Version: "4.19.2"}, {Eco: "npm", Name: "request", Version: "2.88.2"}, {Eco: "PyPI", Name: "requests", Version: "2.32.3"}, {Eco: "crates.io", Name: "serde", Version: "1.0.200"}, {Eco: "npm", Name: "@types/node", Version: "22.0.0"}, {Eco: "npm", Name: "event-stream", Version: "4.0.1"}} {
		x, err := Judge(context.Background(), p)
		if err != nil {
			t.Error(p, err)
			continue
		}
		t.Log(p, x.Score, "known", x.Known, x.Points)
	}
}
