package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/mattn/go-isatty"

	"revlock/internal/engine"
)

// installCmd reads a package first and only then hands it to the tool that installs it, in exactly the version that was
// read, and without the programs that npm would run by itself.
func installCmd(ctx context.Context, e *engine.Engine, args []string) error {
	how := map[string]func(n, v string) []string{
		"npm": func(n, v string) []string {
			return []string{"npm", "install", "--ignore-scripts", "--save-exact", n + "@" + v}
		},
		"pnpm": func(n, v string) []string {
			return []string{"pnpm", "add", "--ignore-scripts", "--save-exact", n + "@" + v}
		},
		"yarn":   func(n, v string) []string { return []string{"yarn", "add", "--ignore-scripts", "--exact", n + "@" + v} },
		"pip":    func(n, v string) []string { return []string{"pip", "install", "--only-binary", ":all:", n + "==" + v} },
		"uv":     func(n, v string) []string { return []string{"uv", "add", "--no-build", n + "==" + v} },
		"crates": func(n, v string) []string { return []string{"cargo", "add", n + "@=" + v} },
	}
	if len(args) != 2 || how[args[0]] == nil {
		return errors.New("usage: revlock install npm|pnpm|yarn|pip|uv|crates NAME[@VERSION]")
	}
	eco := map[string]string{"pnpm": "npm", "yarn": "npm", "uv": "pip"}[args[0]]
	if eco == "" {
		eco = args[0]
	}
	x, err := e.LookInside(ctx, eco, args[1])
	if err != nil {
		return err
	}
	fmt.Print(x.Text())
	switch {
	case x.Let || x.Answer == "yes":
	case x.Answer == "no":
		fmt.Println(red("Not installed."))
		return errSilent
	case !isatty.IsTerminal(os.Stdin.Fd()):
		fmt.Println(yellow("Not installed: a person has to look first."))
		return errSilent
	default:
		fmt.Print("Install it all the same? [y/N] ")
		s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(s)); a != "y" && a != "yes" && a != "t" && a != "tak" {
			fmt.Println("Not installed.")
			return errSilent
		}
	}
	l := how[args[0]](x.Name, x.Version)
	fmt.Println(dim(strings.Join(l, " ")))
	c := exec.CommandContext(ctx, l[0], l[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return err
	}
	if x.Script != "" {
		fmt.Println(yellow("This package wants to run a program of its own after it is installed. That was left out: ") + x.Script)
	}
	return nil
}
