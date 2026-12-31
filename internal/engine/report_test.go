package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReport(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(r.Path, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if p := must[*Paper](t)(e.Paper(ctx, r)); len(p.Ways.Ways) != 0 || p.Counts[0] != 0 {
		t.Fatalf("a clean project: %+v", p.Ways)
	}
	write("web.js", "const { exec } = require('child_process')\napp.get('/a', (req, res) => {\n  exec('ping ' + req.query.h)\n})\napp.get('/b', (req, res) => {\n  exec('dig ' + req.query.h)\n})\n")
	write("docker-compose.yml", "services:\n  web:\n    image: node:24.1.0\n    privileged: true\n")
	p := must[*Paper](t)(e.Paper(ctx, r))
	n := 0
	for _, w := range p.Ways.Ways {
		if w.Goal == goalComputer && len(w.Steps) == 2 && strings.HasPrefix(w.Steps[0].At, "web.js:") && strings.HasPrefix(w.Steps[1].At, "docker-compose.yml:") {
			n++
		}
	}
	if n != 2 || len(p.Ways.First) == 0 || p.Ways.First[0].Ways != 2 {
		t.Fatalf("%d of two ways. %+v", n, p.Ways)
	}
	for _, s := range p.Standards {
		for _, x := range s.Rules {
			if x.ID == "A03" && x.State != "open" || x.ID == "A06" && x.State != "unseen" || x.ID == "A10" && x.State != "clean" || x.ID == "CC8.1" && x.State != "unseen" {
				t.Errorf("%s: %+v", s.Name, x)
			}
		}
	}
	write("<b>x.js", "app.get('/a', (req, res) => {\n  require('child_process').exec('ping ' + req.query.h)\n})\n")
	b := must[[]byte](t)(must[*Paper](t)(e.Paper(ctx, r)).HTML())
	if s := string(b); !strings.Contains(s, "Take over the computer") || strings.Contains(s, "<b>x.js") || len(p.Trend) != 1 {
		t.Fatal(s)
	}
}
