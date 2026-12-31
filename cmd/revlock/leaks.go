package main

import (
	"context"
	"fmt"

	"revlock/internal/engine"
)

func leaks(ctx context.Context, e *engine.Engine, r *engine.Repo) error {
	l, err := e.Leaks(ctx, r)
	if err != nil {
		return err
	}
	show := func(title string, x []engine.Leak) {
		if len(x) == 0 {
			return
		}
		fmt.Println(title)
		for _, f := range x {
			where := ""
			if f.Old {
				where = "  only in older versions"
			} else if f.New {
				where = "  not committed yet"
			}
			fmt.Printf("  %s:%d  %s  %s%s\n", f.Path, f.Line, f.Shown, dim(f.About+"  ID "+f.ID), where)
		}
	}
	show(red("Passwords or keys"), l.Sure)
	show("Worth a look", l.Look)
	if len(l.Holes) > 0 {
		fmt.Println("Places where a key can get out")
		for _, h := range l.Holes {
			fmt.Printf("  %s:%d  %s  %s\n", h.Path, h.Line, engine.HoleText(h.Kind), dim(h.Text))
		}
	}
	if n := len(l.Rest); n > 0 {
		fmt.Println(dim(fmt.Sprintf("%d more places are very unlikely. Safety, Leaks in the app shows them.", n)))
	}
	fmt.Printf("%d versions of files in %.1f s\n", l.Files, l.Took)
	if len(l.Sure) > 0 {
		fmt.Println("Make a new key at the service it belongs to first, then take the old one out. Deleting the line is not enough: it stays in the history.")
		return errSilent
	}
	if len(l.Look)+len(l.Holes) == 0 {
		fmt.Println(green("Nothing found."))
	}
	return nil
}
