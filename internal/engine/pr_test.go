package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLookAtPR(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	t.Setenv("GH_TOKEN", "test")
	up := t.TempDir()
	w := func(n, s string) { os.WriteFile(filepath.Join(up, n), []byte(s), 0o644) }
	old := "const cp = require('child_process')\nmodule.exports = (req, res) => {\n  cp.exec('ls ' + req.query.dir)\n}\n"
	w("a.js", old)
	sh(t, up, "git init -q -b main && git config user.name t && git config user.email t@t && git add . && git commit -qm one && git checkout -qb feature")
	w("a.js", old+"exports.b = (req, res) => {\n  cp.exec('cat ' + req.query.file)\n}\n")
	w("b.rb", "def a\n  system(\"ls #{params[:x]}\")\nend\n")
	sh(t, up, "git add . && git commit -qm two && git update-ref refs/pull/3/head HEAD && git checkout -q main")
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, q *http.Request) {
		var v any
		switch {
		case q.Method == "POST" && q.URL.Path == "/repos/o/r/pulls/3/reviews":
			var b struct {
				Event    string
				Comments []struct {
					Path string
					Line int
					Body string
				}
			}
			json.NewDecoder(q.Body).Decode(&b)
			if b.Event != "COMMENT" {
				t.Error("it must never approve or refuse for a person")
			}
			for _, c := range b.Comments {
				sent = append(sent, c.Body)
			}
			v = map[string]any{}
		case q.URL.Path == "/repos/o/r/pulls/3":
			v = map[string]any{"number": 3, "head": map[string]any{"ref": "feature", "sha": strings.Repeat("a", 40)}, "base": map[string]any{"ref": "main"}}
		case q.URL.Path == "/repos/o/r/pulls/3/comments":
			l := []any{}
			for _, s := range sent {
				l = append(l, map[string]any{"body": s})
			}
			v = l
		case q.URL.Path == "/repos/o/r/pulls":
			v = []any{map[string]any{"number": 3, "title": "Two", "user": map[string]any{"login": "ana"}}}
		default:
			rw.WriteHeader(404)
			return
		}
		json.NewEncoder(rw).Encode(v)
	}))
	defer srv.Close()
	was := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = was }()
	dir := filepath.Join(t.TempDir(), "r")
	sh(t, up, fmt.Sprintf("git clone -q '%s' '%s'", up, dir))
	sh(t, dir, fmt.Sprintf("git remote set-url origin https://github.com/o/r.git && git config url.'%s'.insteadOf https://github.com/o/r.git", up))
	r := must[*Repo](t)(e.Open(ctx, dir))
	l, err := e.OpenPRs(ctx, r)
	if err != nil || len(l) != 1 || l[0].Who != "ana" {
		t.Fatal(l, err)
	}
	x, err := e.LookAtPR(ctx, r, 3, false)
	if err != nil {
		t.Fatal(err)
	}
	at := []string{}
	for _, n := range x.Notes {
		at = append(at, fmt.Sprintf("%s:%d", n.Path, n.Line))
	}
	if s := strings.Join(at, " "); !strings.Contains(s, "a.js:6") || !strings.Contains(s, "b.rb:2") || strings.Contains(s, "a.js:3") || len(sent) != 0 {
		t.Fatalf("%q, sent %d", s, len(sent))
	}
	if x, err = e.LookAtPR(ctx, r, 3, true); err != nil || x.Sent != len(at) || len(sent) != len(at) {
		t.Fatalf("%+v %v", x, err)
	}
	if x, err = e.LookAtPR(ctx, r, 3, true); err != nil || x.Sent != 0 || !x.Notes[0].There {
		t.Fatalf("written twice: %+v %v", x, err)
	}
	if _, err = e.LookAtPR(ctx, r, 9, false); err == nil {
		t.Fatal("no such request")
	}
}

func TestNewLines(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	from := must[string](t)(r.G.Commit(ctx, "HEAD"))
	os.WriteFile(filepath.Join(r.Path, "a b.txt"), []byte("one\n+++ b/evil\n@@ -1 +1 @@\nfour\n"), 0o644)
	os.Remove(filepath.Join(r.Path, "user.txt"))
	sh(t, r.Path, "git add -A && git commit -qm x")
	l, err := r.newLines(ctx, from, "HEAD")
	if err != nil || len(l) != 1 || len(l["a b.txt"]) != 4 {
		t.Fatal(l, err)
	}
}

func TestSarif(t *testing.T) {
	x := &Dangers{List: []Danger{{ID: "1", Group: "code", Kind: "sql", Level: "sure", Name: "n", Fix: "f", Path: "a.js", CWE: 89}, {ID: "2", Group: "site", Kind: "x"}}}
	var v struct {
		Runs []struct {
			Results []struct {
				RuleID    string
				Locations []struct {
					PhysicalLocation struct{ Region struct{ StartLine int } }
				}
			}
		}
	}
	if err := json.Unmarshal(x.Sarif("1"), &v); err != nil || len(v.Runs[0].Results) != 1 || v.Runs[0].Results[0].Locations[0].PhysicalLocation.Region.StartLine != 1 {
		t.Fatalf("%+v %v", v, err)
	}
}
