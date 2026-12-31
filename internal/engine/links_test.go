package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWayAndTies(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := filled(t, e, map[string]string{
		"web/page.js":     "import { pay } from './pay'\nexport const page = () => pay()\n",
		"web/pay.js":      "import { save } from '../db/save'\nexport const pay = () => save()\n",
		"db/save.js":      "export const save = () => 1\n",
		"lonely.js":       "export const nobody = 1\n",
		"docs/plan.md":    "# Plan\nSee [[web/pay.js]] and [[howto]]\n",
		"docs/howto.md":   "# How\n",
		"game/main.lua":   "local u = require(\"game.util\")\n",
		"game/util.lua":   "local function add(a) end\n",
		"infra/main.tf":   "resource \"aws_s3_bucket\" \"logs\" {\n}\n",
		"lib/mix.ex":      "defmodule Shop.Cart do\n  def total(x), do: x\nend\n",
		"contracts/a.sol": "import \"./b.sol\";\ncontract Token {}\n",
		"contracts/b.sol": "contract Base {}\n",
	})
	for _, c := range [][3]string{
		{"web/page.js", "db/save.js", "web/page.js\n  uses web/pay.js (line 1: import { pay } from './pay')\n  uses db/save.js (line 1: import { save } from '../db/save')\n"},
		{"save", "page", "db/save.js\n  is used by web/pay.js (line 1: import { save } from '../db/save')\n  is used by web/page.js (line 1: import { pay } from './pay')\n"},
		{"docs/plan.md", "db/save.js", "docs/plan.md\n  uses web/pay.js (line 2: See [[web/pay.js]] and [[howto]])\n  uses db/save.js (line 1: import { save } from '../db/save')\n"},
		{"game/main.lua", "game/util.lua", "game/main.lua\n  uses game/util.lua (line 1: local u = require(\"game.util\"))\n"},
		{"Token", "Base", "contracts/a.sol\n  uses contracts/b.sol (line 1: import \"./b.sol\";)\n"},
		{"lonely.js", "web/pay.js", "lonely.js and web/pay.js are not connected"},
	} {
		w, err := e.Way(ctx, r, c[0], c[1])
		if err != nil || !strings.HasPrefix(w.Text(), c[2]) {
			t.Errorf("%s to %s: %v\n%s", c[0], c[1], err, w.Text())
		}
	}
	b := must[*Brain](t)(e.Brain(ctx, r))
	for q, want := range map[string]string{"aws_s3_bucket.logs": "infra/main.tf", "Shop.Cart": "lib/mix.ex"} {
		if f, err := b.find(q); err != nil || f.Path != want {
			t.Error(q, f, err)
		}
	}

	d := must[*Doc](t)(e.SaveDoc(ctx, r, "", "Prices", "Decided in [[Money is in cents]]."))
	n := must[*Object](t)(e.Remember(ctx, r, "", "decision", "Money is in cents", "Because of rounding. See [[prices]], [[web/pay.js|the payment]] and [[nothing]].", nil))
	x := must[*Ties](t)(e.Ties(ctx, r))
	if l := x.To["note:"+n.ID]; len(l) != 3 || l[0].Kind != "doc" || l[0].ID != d.ID || l[1].ID != "web/pay.js" || l[2].ID != "" {
		t.Errorf("%+v", l)
	}
	if l := x.From["note:"+n.ID]; len(l) != 1 || l[0].ID != d.ID || x.From["file:web/pay.js"][0].ID != n.ID {
		t.Errorf("%+v", x.From)
	}
}

func TestShapeRule(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := filled(t, e, map[string]string{"a.js": "console.log('old')\nlog(() => { console.log('fine') })\n"})
	x := must[*ShapeTry](t)(e.TryShape(ctx, r, "console.log(...)", "log(() => {...})"))
	if x.Places != 1 || x.List[0].Line != 1 {
		t.Fatalf("%+v", x)
	}
	if _, err := e.AddRule(ctx, r, "", RuleOpts{Kind: "shape", A: "console.log("}); err == nil {
		t.Fatal("an open bracket is accepted")
	}
	o := must[*Object](t)(e.AddRule(ctx, r, "", RuleOpts{Kind: "shape", A: "console.log(...)", Text: "We have our own log"}))
	if o.Fields["title"] != "No new code like console.log(...). We have our own log" {
		t.Fatal(o.Fields["title"])
	}
	from := must[string](t)(r.G.Commit(ctx, "HEAD"))
	os.WriteFile(filepath.Join(r.Path, "a.js"), []byte("\n\nconsole.log('old')\nlog(() => { console.log('fine') })\nconsole.log( 'new' )\n"), 0o644)
	must[string](t)(r.G.Out(ctx, "commit", "-am", "more"))
	ps := must[[]Problem](t)(e.structure(ctx, r, from, must[string](t)(r.G.Commit(ctx, "HEAD")), false))
	if len(ps) != 1 || ps[0].Line != 5 || !strings.HasSuffix(ps[0].Text, "It says: console.log( 'new' )") {
		t.Fatalf("%+v", ps)
	}
}

func filled(t *testing.T, e *Engine, files map[string]string) *Repo {
	r := laneProject(t, e)
	write(t, r.Path, files)
	must[string](t)(r.G.Out(context.Background(), "add", "-A"))
	must[string](t)(r.G.Out(context.Background(), "commit", "-m", "files"))
	return r
}
