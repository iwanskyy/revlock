package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShield(t *testing.T) {
	dir, _ := filepath.Abs("shield")
	for _, lang := range []string{"node", "python3", "ruby"} {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			bin, err := exec.LookPath(lang)
			if err != nil {
				t.Skip("not installed")
			}
			got := make(chan string, 20)
			home := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				b, _ := io.ReadAll(q.Body)
				got <- q.URL.String() + " " + string(b)
			}))
			defer home.Close()
			c := exec.Command(bin, "-r", filepath.Join(dir, "revlock-shield.cjs"), "testdata/shield/app.js")
			if lang == "python3" {
				c = exec.Command(bin, "testdata/shield/app.py")
			}
			if lang == "ruby" {
				c = exec.Command(bin, "testdata/shield/app.rb")
			}
			c.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1", "SHIELD="+dir, "REVLOCK_SHIELD=block", "REVLOCK_DSN="+strings.Replace(home.URL, "http://", "http://key@", 1)+"/1234567890")
			out, _ := c.StdoutPipe()
			if err := c.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { c.Process.Kill(); c.Wait() }()
			line, _ := bufio.NewReader(out).ReadString('\n')
			port, ok := strings.CutPrefix(strings.TrimSpace(line), "up ")
			if !ok {
				t.Skipf("the test program did not start here: %q", line)
			}
			n := 0
			for _, x := range []struct {
				path, val string
				bad       bool
			}{
				{"/sql", "ana", false}, {"/sql", "x' or 1=1-- ", true}, {"/sql", "' union select 1 --", true}, {"/order", "n desc", false}, {"/order", "(select 1)", true},
				{"/safe", "x' or 1=1--", false}, {"/cmd", "hello world", false}, {"/cmd", "a;id", true}, {"/cmd", "$(id)", true}, {"/file", "a.txt", false}, {"/file", "../app.js", true},
				{"/body", "ana", false}, {"/body", "' or '1'='1", true}, {"/url", "http://169.254.169.254/latest", true},
			} {
				u := "http://127.0.0.1:" + port + x.path
				var resp *http.Response
				if x.path == "/body" {
					b, _ := json.Marshal(map[string]string{"n": x.val})
					resp, err = http.Post(u, "application/json", strings.NewReader(string(b)))
				} else {
					resp, err = http.Get(u + "?n=" + url.QueryEscape(x.val))
				}
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if want := map[bool]int{false: 200, true: 403}[x.bad]; resp.StatusCode != want {
					t.Errorf("%s %q: %d %s", x.path, x.val, resp.StatusCode, b)
				}
				if x.bad {
					n++
				}
			}
			kinds := map[string]bool{}
			for end := time.After(5 * time.Second); len(kinds) < 6; {
				select {
				case s := <-got:
					if strings.Contains(s, "union") || strings.Contains(s, "$(id)") || !strings.HasPrefix(s, "/api/1234567890/store/?sentry_key=key ") {
						t.Errorf("the report says too much or goes elsewhere: %s", s)
					}
					_, s, _ = strings.Cut(s, `"fingerprint"`)
					kinds[s[:min(len(s), 60)]] = true
				case <-end:
					t.Fatalf("only %d reports: %v", len(kinds), kinds)
				}
			}
			at := time.Now()
			for range 300 {
				resp, err := http.Get("http://127.0.0.1:" + port + "/quiet?n=hello")
				if err != nil {
					t.Fatal(err)
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}
			t.Logf("%.2f ms for a request", float64(time.Since(at).Microseconds())/300/1000)
		})
	}
}

func TestPutShield(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	if _, err := e.PutShield(ctx, r, "node"); err == nil {
		t.Fatal("there is no program for it")
	}
	os.WriteFile(filepath.Join(r.Path, "package.json"), []byte("{}"), 0o644)
	x, err := e.PutShield(ctx, r, "node")
	if err != nil || !x.Have {
		t.Fatal(err)
	}
	s, err := e.ShieldState(ctx, r)
	if err != nil || len(s.List) != 1 || !s.List[0].Have || s.List[0].Old {
		t.Fatalf("%+v %v", s, err)
	}
}
