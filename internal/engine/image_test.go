package engine

import (
	"testing"

	"revlock/internal/scan"
)

func TestImageDangers(t *testing.T) {
	im := &scan.Image{OS: "alpine", Release: "3.18", Root: true, History: []string{"app/.git"}, Secrets: []scan.ImageSecret{
		{Finding: scan.Finding{Path: "app/.env", Sure: true, Shown: "ab…"}, Gone: true}, {Finding: scan.Finding{Path: "x", Maybe: true}}}}
	got := map[string]string{}
	for _, d := range inImage(im) {
		got[d.Kind] = d.Level
	}
	if len(got) != 4 || got["imagekey"] != "sure" || got["imagegit"] != "look" || got["imageold"] != "look" || got["imageroot"] != "note" {
		t.Error(got)
	}
	l := sorted([]Danger{{Kind: "known", Package: "openssl 1", To: "2", Weight: "medium", Known: []string{"a"}}, {Kind: "known", Package: "musl 1", To: "2", Weight: "critical", Known: []string{"a", "b"}},
		{Kind: "known", Package: "perl 5", Weight: "critical"}, {Kind: "known", Package: "lodash 4", To: "5", Level: "sure"}}, map[string]bool{"openssl 1": true, "musl 1": true, "perl 5": true})
	if len(l) != 3 || l[0].Package != "lodash 4" || l[1].Level != "sure" || l[1].Known[0] != "musl 1 → 2 (2)" || l[2].Level != "note" {
		t.Errorf("%+v", l)
	}
}
