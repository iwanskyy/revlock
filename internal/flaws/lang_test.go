package flaws

import (
	"os"
	"strings"
	"testing"
	"time"
)

// LANG_DIR=folder,folder: counts what the light reader says about whole projects.
func TestLangs(t *testing.T) {
	d := os.Getenv("LANG_DIR")
	if d == "" {
		t.Skip()
	}
	for _, p := range strings.Split(d, ",") {
		l := folder(t, p)
		at := time.Now()
		out := lightly(l)
		n := 0
		for _, f := range l {
			if light(f.Path) != nil {
				n++
			}
		}
		t.Logf("== %s: %d files, %.2f s, %d", p[strings.LastIndexByte(p, '/')+1:], n, time.Since(at).Seconds(), len(out))
		for i, f := range out {
			if i < 28 {
				t.Logf("%s %s %s:%d %.110s", f.Level, f.Kind, f.Path, f.Line, f.Text)
			}
		}
	}
}
