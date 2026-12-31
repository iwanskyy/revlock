package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/mattn/go-isatty"

	"revlock/internal/engine"
)

// publishSite asks first: what goes out can be read by everybody.
func publishSite(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	if !slices.Contains(args, "--yes") {
		l, err := e.Docs(ctx, r)
		if err != nil {
			return err
		}
		fmt.Printf("All %d documents of %s go to the gh-pages branch of your server. A website made from it can be read by everybody.\n", len(l), r.Name)
		if !isatty.IsTerminal(os.Stdin.Fd()) {
			fmt.Println(yellow("Not published: a person has to say yes, or add --yes."))
			return errSilent
		}
		fmt.Print("Publish? [y/N] ")
		s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(s)); a != "y" && a != "yes" && a != "t" && a != "tak" {
			fmt.Println("Not published.")
			return errSilent
		}
	}
	n, at, err := e.Publish(ctx, r, nil)
	if err != nil {
		return err
	}
	fmt.Printf("%s %d pages on the gh-pages branch.\n", green("Published:"), n)
	if at != "" {
		fmt.Println("On GitHub, turn on Pages for that branch once. The address is " + at)
	}
	return nil
}
