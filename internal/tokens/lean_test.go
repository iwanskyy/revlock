package tokens

import (
	"fmt"
	"strings"
	"testing"
)

func TestLean(t *testing.T) {
	var b strings.Builder
	b.WriteString("\x1b[32mstarting\x1b[0m\n")
	for i := range 400 {
		fmt.Fprintf(&b, "2026-01-02T10:00:%02d.123Z GET /item/%d 200 %d ms\n", i%60, i, i*3)
	}
	b.WriteString("10%\r50%\r100% done\n")
	b.WriteString("--- FAIL: TestCart (0.01s)\n    cart_test.go:14: got 3, want 4\n")
	for i := range 300 {
		fmt.Fprintf(&b, "ok  package/%s\t0.%ds\n", strings.Repeat(string(rune('a'+i%26)), i/26+1), i)
	}
	b.WriteString("exit status 1\n")
	s := Lean(b.String(), 600)
	for _, w := range []string{"starting", "GET /item/0 200", "398 more like this", "100% done", "cart_test.go:14: got 3, want 4", "exit status 1", "lines left out"} {
		if !strings.Contains(s, w) {
			t.Errorf("%q is missing in\n%s", w, s)
		}
	}
	if strings.Contains(s, "\x1b") || strings.Contains(s, "50%") || About(s) > 700 {
		t.Errorf("%d tokens\n%s", About(s), s)
	}
	if x := "one\ntwo\nthree"; Lean(x, 0) != x {
		t.Error(Lean(x, 0))
	}
}

func TestChange(t *testing.T) {
	var l []string
	for i := range 80 {
		l = append(l, fmt.Sprintf("line %d of the answer", i))
	}
	old := strings.Join(l, "\n")
	l[40] = "something else"
	l = append(l[:60], l[61:]...)
	c := Change(old, strings.Join(l, "\n"))
	if want := "@ line 41\n-line 40 of the answer\n+something else\n@ line 61\n-line 60 of the answer\n"; c != want {
		t.Errorf("%q", c)
	}
	if Change("a\nb\nc", "x\ny\nz") != "" {
		t.Error("a new text is better told whole")
	}
}
