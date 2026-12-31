package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForeseeAndCode(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	write := func(name, text string) {
		p := filepath.Join(r.Path, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	save := func(msg string) string {
		must[string](t)(r.G.Out(ctx, "add", "-A"))
		must[string](t)(r.G.Out(ctx, "commit", "-m", msg))
		return must[string](t)(r.G.Commit(ctx, "HEAD"))
	}
	money := "// price adds the tax.\nexport function price(n: number) {\n  return n * 2;\n}\n\n/** A cart. */\nexport class Cart {\n  add(n: number) {\n    return n;\n  }\n}\n\nexport function other() {\n  return 1;\n}\n"
	for i := range 5 {
		write("src/money.ts", money+strings.Repeat("// "+string(rune('a'+i))+"\n", i+1))
		write("docs/rates.ts", "export const rate = "+string(rune('1'+i))+";\n")
		save("rates")
	}
	write("src/shop.ts", "import { price } from './money';\nexport const total = price(3);\n")
	from := save("shop")

	c := must[string](t)(e.Code(ctx, r, []string{"price", "src/money.ts#Cart", "nothing"}, 0))
	if !strings.Contains(c, "// price adds the tax.") || !strings.Contains(c, "return n * 2") || !strings.Contains(c, "add(n: number)") || strings.Contains(c, "other()") || !strings.Contains(c, `no "nothing" here`) {
		t.Fatal(c)
	}
	if c = must[string](t)(e.Code(ctx, r, []string{"price", "Cart"}, 40)); !strings.Contains(c, "left out") {
		t.Fatal(c)
	}

	write("src/money.ts", strings.Replace(money, "price(n: number)", "price(n: number, tax: number)", 1))
	o := must[*Outlook](t)(e.Foresee(ctx, r, from, save("tax"), ""))
	text := o.Text()
	for _, w := range []string{"price in src/money.ts is now", "src/shop.ts:2", "usually changes together with docs/rates.ts", "no test reaches src/money.ts"} {
		if !strings.Contains(text, w) {
			t.Errorf("%q is missing in\n%s", w, text)
		}
	}
	// Whoever adjusts the other side is not warned about it.
	write("src/shop.ts", "import { price } from './money';\nexport const total = price(3, 1);\n")
	write("docs/rates.ts", "export const rate = 9;\n")
	write("src/shop.test.ts", "import { total } from './shop';\ntest('total', () => total);\n")
	if o = must[*Outlook](t)(e.Foresee(ctx, r, from, save("all"), "")); len(o.Watch) != 0 || o.Tests != 1 || o.Added != 1 {
		t.Fatalf("%+v", o)
	}
	// Trouble counts only when it is a habit.
	past(t, e, r, "One", "src/money.ts", laneLanded, 1, 1, map[string]string{"fails": "yes"})
	at := must[string](t)(r.G.Commit(ctx, "HEAD"))
	if o = must[*Outlook](t)(e.Foresee(ctx, r, from, at, "")); len(o.Watch) != 0 {
		t.Fatalf("%+v", o.Watch)
	}
	past(t, e, r, "Two", "src/money.ts", laneLanded, 1, 1, map[string]string{"fails": "yes"})
	if o = must[*Outlook](t)(e.Foresee(ctx, r, from, at, "")); len(o.Watch) != 1 || o.Watch[0].Kind != "past" || o.Watch[0].Times != 2 {
		t.Fatalf("%+v", o.Watch)
	}
}

func TestLeaksInFilesAndHistory(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	put := func(name, text string) {
		if err := os.WriteFile(filepath.Join(r.Path, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	save := func() {
		must[string](t)(r.G.Out(ctx, "add", "-A"))
		must[string](t)(r.G.Out(ctx, "commit", "-m", "x"))
	}
	old, now, next := "ghp_"+"wWPw5k4aXcaT4fNP0UcnZwJUVFk6LO0pINUx", "ghp_"+"Zq8Rk2LmX7vB4nT9cYw1HsD5gJf3PaUe6QoS", "ghp_"+"M3xK9dVb7QwE1rTz5LpN8cHj2GyF6sAu4RiO"
	put("a.js", "const a = '"+old+"'\n")
	save()
	put("a.js", "console.log(process.env)\n")
	put("b.js", "const b = '"+now+"'\n")
	save()
	put("c.js", "const c = '"+next+"'\n")
	l := must[*Leaks](t)(e.Leaks(ctx, r))
	got := map[string]string{}
	for _, x := range l.Sure {
		got[x.Path] = map[bool]string{true: "old"}[x.Old] + map[bool]string{true: "new"}[x.New]
	}
	if len(l.Sure) != 3 || got["a.js"] != "old" || got["b.js"] != "" || got["c.js"] != "new" || len(l.Holes) != 1 || l.Holes[0].Kind != "printed" {
		t.Fatalf("%+v %+v", got, l.Holes)
	}
}
