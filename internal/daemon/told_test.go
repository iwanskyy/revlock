package daemon

import (
	"strings"
	"testing"
)

func TestToldOnlyOnce(t *testing.T) {
	var d told
	var l []string
	for i := range 80 {
		l = append(l, "line "+strings.Repeat(string(rune('a'+i%26)), 20))
	}
	text := strings.Join(l, "\n")
	if d.short("a", "brain", text) != text || d.short("b", "brain", text) != text || d.short("a", "other", text) != text {
		t.Fatal("somebody was told less who had not heard it")
	}
	if s := d.short("a", "brain", text); len(s) > 300 {
		t.Error("said twice:", len(s))
	}
	if d.short("a", "brain", text) != text {
		t.Error("asked again, and the whole of it did not come")
	}
	l[40] = "something else"
	if s := d.short("a", "brain", strings.Join(l, "\n")); !strings.Contains(s, "something else") || len(s) > len(text)/2 {
		t.Error(s)
	}
	if d.short("a", "x", "short") != "short" || d.short("a", "x", "short") != "short" {
		t.Error("a short answer was held back")
	}
}
