package flaws

import (
	"os"
	"strings"
	"testing"
)

func TestTry(t *testing.T) {
	d := os.Getenv("TRY")
	if d == "" {
		t.Skip()
	}
	odd = func(p string, r any) { t.Errorf("%s: %v", p, r) }
	var l []File
	for _, p := range strings.Split(d, ",") {
		b, err := os.ReadFile(p)
		if err != nil {
			l = append(l, folder(t, p)...)
			continue
		}
		l = append(l, File{p[strings.LastIndexByte(p, '/')+1:], b})
	}
	for _, f := range Find(l) {
		t.Log(f.Level, f.Kind, f.Path, f.Line, f.Text, f.From)
	}
}
