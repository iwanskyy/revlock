package scan

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOlder(t *testing.T) {
	for _, l := range [][]string{ // each one older than the next
		{"1.0.0-alpha.1", "1.0.0-beta", "1.0.0-rc1", "1.0.0", "1.0.1", "1.2", "1.10.0", "v2.0.0"},
		{"2.0rc1", "2.0", "2.0.post1", "2.0.1"},
		{"31.1-jre", "32.0.0-jre"},
	} {
		for i := range l {
			for j := range l {
				if got := Older(l[i], l[j]); got != (i < j) && !(strings.Contains(l[max(i, j)], "post") && i != j) {
					t.Error(l[i], l[j], got)
				}
			}
		}
	}
}

func TestAdvice(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":"GHSA-1","summary":"Bad","aliases":["CVE-2026-1"],"severity":[{"type":"CVSS_V3","score":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}],
		"affected":[{"package":{"name":"a"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"1.4.2"},{"introduced":"2.0.0"},{"fixed":"2.3.0"}]}]}]}`)
	}))
	defer s.Close()
	have := map[string]Advice{}
	if err := advise(context.Background(), s.URL+"/", []string{"GHSA-1", "GHSA-1"}, have); err != nil {
		t.Fatal(err)
	}
	a := have["GHSA-1"]
	if a.CVE != "CVE-2026-1" || a.Weight != "critical" {
		t.Error(a)
	}
	for v, want := range map[string]string{"1.0.0": "1.4.2", "2.1.0": "2.3.0", "3.0.0": ""} {
		if got := a.Fix(Package{Name: "a", Version: v}); got != want {
			t.Error(v, got)
		}
	}
	for v, want := range map[string]string{ // the numbers published for them: 5.3, 7.5, 6.1, 9.9, 3.1
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:L": "medium", "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:H": "high", "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N": "medium",
		"CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:C/C:H/I:H/A:H": "critical", "CVSS:3.1/AV:N/AC:H/PR:N/UI:R/S:U/C:L/I:N/A:N": "low",
	} {
		if got := weigh(v); got != want {
			t.Error(v, got, want)
		}
	}
}

func TestUsed(t *testing.T) {
	u := map[string]bool{}
	for p, s := range map[string]string{
		"a.ts": "import x from 'lodash/get'\nconst y = require(\"@a/b\")\nimport './own.js'\nexport * from \"zod\"",
		"a.py": "import os, yaml\nfrom google.protobuf import x\n", "a.go": "import (\n\t\"fmt\"\n\th \"golang.org/x/net/http2\"\n)\n", "a.rs": "use serde_json::Value;",
	} {
		Uses(p, []byte(s), func(n string) { u[n] = true })
	}
	for _, c := range []struct{ eco, name, want string }{{"npm", "lodash", "yes"}, {"npm", "@a/b", "yes"}, {"npm", "zod", "yes"}, {"npm", "left-pad", "no"}, {"PyPI", "PyYAML", "yes"}, {"PyPI", "protobuf", "yes"}, {"PyPI", "flask", "no"},
		{"Go", "golang.org/x/net", "yes"}, {"Go", "golang.org/x/text", "no"}, {"crates.io", "serde-json", "yes"}, {"Maven", "a:b", ""}} {
		if got := Used(Package{Eco: c.eco, Name: c.name}, Advice{}, u); got != c.want {
			t.Error(c, got)
		}
	}
	if Used(Package{Eco: "Go", Name: "golang.org/x/net"}, Advice{Imports: []string{"golang.org/x/net/html"}}, u) != "no" {
		t.Error("another part of the package has the hole")
	}
}

func TestPretends(t *testing.T) {
	for n, want := range map[string]string{"lodahs": "lodash", "expresss": "express", "reqeusts": "requests", "lodash": "", "redis": "", "mochas": "", "preact": "", "@x/lodahs": "", "react-router": ""} {
		if got := Pretends(Package{Eco: "npm", Name: n}); got != want {
			t.Error(n, got)
		}
	}
	for l, want := range map[string]bool{"MIT": false, "GPL-3.0": true, "LGPL-2.1": false, "(MIT OR GPL-3.0)": false, "AGPL-3.0-only": true, "": false} {
		if Copyleft(l) != want {
			t.Error(l)
		}
	}
}

func TestParts(t *testing.T) {
	b := Parts("shop", []Package{{Eco: "npm", Name: "@a/b", Version: "1.0.0", License: "MIT"}, {Eco: "Maven", Name: "g:a", Version: "2"}, {Eco: "npm", Name: "@a/b", Version: "1.0.0"}}, time.Unix(0, 0))
	var x struct {
		BomFormat, SpecVersion string
		Components             []struct{ Purl string }
	}
	if err := json.Unmarshal(b, &x); err != nil || x.BomFormat != "CycloneDX" || len(x.Components) != 2 || x.Components[1].Purl != "pkg:npm/%40a/b@1.0.0" || x.Components[0].Purl != "pkg:maven/g/a@2" {
		t.Fatal(err, string(b))
	}
}
