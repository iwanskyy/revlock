package main

import (
	"context"
	"fmt"

	"revlock/internal/engine"
)

const importHelp = `revlock import          what the AI tools here keep for this project, and what would come in. Nothing is saved
revlock import --yes    keep it: memory as notes in Brain, instructions and skills as documents
MCP servers are listed by name and program only. Connect them with revlock connect.`

// importCmd shows what the AI tools on this computer keep, and keeps it only when the person says yes.
func importCmd(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	f, _, err := flags(args, "yes")
	if err != nil {
		return err
	}
	found, err := e.FindImports(ctx, r)
	if err != nil {
		return err
	}
	if len(found.Items) == 0 && len(found.Servers) == 0 && len(found.Left) == 0 {
		fmt.Println("Nothing here to bring in. Revlock looks at Claude Code memory of this project, and at the instructions and skills of your tools.")
		return nil
	}
	for _, it := range found.Items {
		fmt.Printf("  %2s  %-10s %-20s %s\n", it.ID, it.Kind, it.Source, it.Title)
	}
	for _, s := range found.Servers {
		fmt.Printf("      server  %-16s %-12s runs %s\n", s.Name, s.Source, s.Program)
	}
	for _, l := range found.Left {
		fmt.Println(yellow("left out:"), l)
	}
	if len(found.Items) == 0 {
		fmt.Println()
		fmt.Println(importHelp)
		return nil
	}
	if f["yes"] == "" {
		fmt.Printf("\n%d can come in. Run revlock import --yes to keep them. Each one is kept as it is, and nothing is sent anywhere.\n", len(found.Items))
		return nil
	}
	kept, err := e.KeepImports(ctx, r, "person", found.Items)
	fmt.Printf("Kept %d new. %d were kept before.\n", kept, len(found.Items)-kept)
	return err
}
