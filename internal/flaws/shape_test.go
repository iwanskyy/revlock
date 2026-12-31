package flaws

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestShape(t *testing.T) {
	for _, c := range []struct{ shape, file, code, lines string }{
		{"exec(...)", "a.js", "exec('ls')\nfoo.exec(x)\n// exec(1)\nexec(\n a, [b, c],\n)", "[{1 1} {4 6}]"},
		{"exec($X + ...)", "a.js", "exec('ls')\nexec(a.b(c, d) + 'x')\nexec(a, b + c)", "[{2 2}]"},
		{`db.query("..." + $X)`, "a.js", "db.query('select ' + id)\ndb.query('select ?', [id])", "[{1 1}]"},
		{"$X == $X", "a.py", "if a.b == a.b:\n  pass\nif a == b:\n  pass", "[{1 1}]"},
		{"print(...)", "a.py", "x = 1 # print(2)\nprint('it''s')\nself.print(3)", "[{2 2}]"},
		{"requests.get($URL, ..., verify=False, ...)", "a.py", "requests.get(u, verify=False)\nrequests.get(u, timeout=3, verify=False)\nrequests.get(u, verify=True)", "[{1 1} {2 2}]"},
		{"$F = open(...)", "a.rb", "f = open(\"x\")\nwith_open(1)", "[{1 1}]"},
		{"unsafe { ... }", "a.rs", "fn f<'a>(x: &'a u8) { unsafe { g(x) } }", "[{1 1}]"},
		{"System.out.println(...);", "A.kt", "System.out.println(\"a\")", "[{1 1}]"},
		{"DROP TABLE $T", "a.sql", "-- DROP TABLE a\nDROP TABLE b;", "[{2 2}]"},
		{`fetch("http://...")`, "a.js", "fetch('http://...')\nfetch('http://a')", "[{1 1}]"},
	} {
		h, err := NewShape(c.shape)
		if err != nil {
			t.Errorf("%s: %v", c.shape, err)
			continue
		}
		if got := fmt.Sprint(h.In(c.file, c.code)); got != c.lines {
			t.Errorf("%s: %s, want %s", c.shape, got, c.lines)
		}
	}
	for _, bad := range []string{"", "...", "$X", "$X + $Y", "exec(", "a)", strings.Repeat("a b ", 60)} {
		if _, err := NewShape(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	h, _ := NewShape("f(..., $A, ..., $B, ..., g(...))") // nobody may stop it with an odd file
	at := time.Now()
	h.In("a.js", "g;"+strings.Repeat("f(a,", 20000))
	if d := time.Since(at); d > 5*time.Second {
		t.Error("too slow", d)
	}
}

func TestShapeStaysQuick(t *testing.T) {
	h, err := NewShape("$A ... $B ... $C ... $D == nothing_here")
	if err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	h.In("a.js", strings.Repeat("a(b, c[d], { e: f }) + g; ", 60000)+"nothing_here")
	if d := time.Since(begin); d > 3*time.Second {
		t.Fatal(d)
	}
}
