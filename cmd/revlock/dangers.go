package main

import (
	"context"
	"encoding/json"
	"fmt"

	"revlock/internal/engine"
)

func dangers(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	f, _, err := flags(args, "all", "json", "sarif")
	if err != nil {
		return err
	}
	x, err := e.Dangers(ctx, r)
	if err != nil {
		return err
	}
	if f["sarif"] != "" {
		fmt.Println(string(x.Sarif(version)))
		return nil
	}
	if f["json"] != "" {
		b, _ := json.MarshalIndent(x, "", " ")
		fmt.Println(string(b))
		return nil
	}
	sure, notes := 0, 0
	title := ""
	for _, d := range x.List {
		if d.Level == "note" && f["all"] == "" {
			notes++
			continue
		}
		t := map[string]string{"sure": red("Close these"), "look": "Worth a look", "note": "Good to know"}[d.Level]
		if t != title {
			fmt.Println(t)
			title = t
		}
		if d.Level == "sure" {
			sure++
		}
		at := d.Path
		if d.Line > 0 {
			at = fmt.Sprintf("%s:%d", d.Path, d.Line)
		}
		what := d.Text
		if d.Kind == "known" {
			what = d.Package
		}
		fmt.Printf("  %s  %s\n    %s\n", d.Name, dim(at), dim(what))
		if d.From != "" {
			fmt.Println(dim("    comes in at " + d.From))
		}
		fmt.Println("    " + d.Fix)
	}
	if notes > 0 {
		fmt.Println(dim(fmt.Sprintf("%d smaller things: revlock holes --all", notes)))
	}
	if x.Problem != "" {
		fmt.Println("The packages could not be compared completely: " + x.Problem)
	} else if !x.Online && x.Packages > 0 {
		fmt.Println(dim("Packages were not compared with the public list of holes. Turn it on in the app: Safety, Packages."))
	}
	fmt.Printf("%d files and %d packages in %.1f s\n", x.Files, x.Packages, x.Took)
	if sure > 0 {
		return errSilent
	}
	if notes == len(x.List) {
		fmt.Println(green("Nothing that needs you."))
	}
	return nil
}
