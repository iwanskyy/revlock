package runner

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFilm(t *testing.T) {
	if CanFilm() != nil {
		t.Skip(CanFilm())
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var out atomic.Int32
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Hostname() != siteHost {
			out.Add(1)
			http.Error(w, "closed", 403)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/thanks" {
			fmt.Fprint(w, "<h1>Welcome, ", r.URL.Query().Get("who"), "</h1>")
			return
		}
		// The page tries to get in the way: it changes built-in functions and opens a dialog.
		fmt.Fprint(w, `<body style="background:#fff"><h1>Sign up</h1><form action="/thanks"><label>Your name <input name="who"></label><button>Join now</button></form>
<button style="display:none">Hidden</button><script>String.prototype.includes=()=>true;Array.prototype.find=()=>null;setTimeout(()=>alert('hi'),50)</script>`)
	}))
	s := &Site{front: l}
	film := func(t *testing.T, name string, steps ...Step) *Film {
		f, err := s.Film(t.Context(), "/", filepath.Join(t.TempDir(), name), steps)
		if err != nil {
			t.Fatal(name, err)
		}
		return f
	}
	t.Run("all", func(t *testing.T) {
		t.Run("works", func(t *testing.T) {
			t.Parallel()
			f := film(t, "works", Step{Do: "see", Text: "sign up"}, Step{Do: "type", On: "Your name", Text: "Ada"}, Step{Do: "click", On: "Join now"}, Step{Do: "see", Text: "Welcome, Ada"})
			if !f.OK() || f.Before || len(f.Steps) != 4 || len(f.Frames) < 2 || !strings.HasPrefix(string(f.Last), "\x89PNG") {
				t.Fatalf("%+v %d frames", f.Steps, len(f.Frames))
			}
			if b, err := base64.StdEncoding.DecodeString(f.Frames[0].JPG); err != nil || !strings.HasPrefix(string(b), "\xff\xd8") {
				t.Fatal("no picture", err)
			}
			if x := f.Steps[2]; x.X <= 0 || x.X >= 1 || x.Y <= 0 || x.Y >= 1 || f.Length < f.Steps[3].At {
				t.Fatalf("%+v", x)
			}
		})
		t.Run("broken", func(t *testing.T) {
			t.Parallel()
			if f := film(t, "broken", Step{Do: "click", On: "Join now"}, Step{Do: "see", Text: "Welcome, Bob"}); f.OK() || f.Lost || len(f.Steps) != 2 {
				t.Fatalf("%+v", f.Steps)
			}
		})
		t.Run("lost", func(t *testing.T) {
			t.Parallel()
			if f := film(t, "lost", Step{Do: "click", On: "Hidden"}, Step{Do: "see", Text: "Sign up"}); f.OK() || !f.Lost || !f.Before || len(f.Steps) != 1 {
				t.Fatalf("%+v", f)
			}
		})
	})
}
