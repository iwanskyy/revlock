package main

import (
	"errors"
	"flag"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"revlock/internal/agents"
	"revlock/internal/daemon"
	"revlock/internal/engine"
)

const agentHelp = `revlock agent                                      which AI tools can work here
revlock agent add NAME --like claude-code --model haiku        the same tool with another model
revlock agent add NAME [--host H] [--dir D] [--env V] -- PROGRAM ... {prompt}   any program at all
revlock agent allow NAME HOST                      let one reach another address
revlock agent remove NAME
revlock agent at-once N                            how many may work at once`

type many []string

func (m *many) String() string     { return strings.Join(*m, ",") }
func (m *many) Set(v string) error { *m = append(*m, v); return nil }

func agentCmd(e *engine.Engine, args []string) error {
	s, err := agents.Read(e.Home)
	if err != nil {
		return fmt.Errorf("agents.toml: %w", err)
	}
	if len(args) == 0 {
		for _, t := range daemon.Tools(e.Home) {
			mark := "not installed"
			if _, err := exec.LookPath(t.Bin); err == nil {
				mark = "installed"
			}
			fmt.Printf("  %-14s %-16s %-14s %s\n", t.ID, t.Title, mark, t.Bin)
		}
		fmt.Printf("\nAt once: %d\n\n%s\n", s.AtOnce, agentHelp)
		return nil
	}
	switch {
	case args[0] == "add" && len(args) > 2:
		a := agents.Own{Name: args[1]}
		rest := args[2:]
		if i := slices.Index(rest, "--"); i >= 0 {
			a.Command, rest = rest[i+1:], rest[:i]
		}
		f := flag.NewFlagSet("agent add", flag.ContinueOnError)
		f.StringVar(&a.Like, "like", "", "the same tool as this one")
		f.StringVar(&a.Model, "model", "", "with this model")
		f.Var((*many)(&a.Hosts), "host", "an address it may reach")
		f.Var((*many)(&a.Dirs), "dir", "its settings folder, inside your home folder")
		f.Var((*many)(&a.Env), "env", "a variable to pass on")
		if err := f.Parse(rest); err != nil {
			return err
		}
		known := daemon.Tools(e.Home)
		if slices.ContainsFunc(known, func(t daemon.Tool) bool { return t.ID == a.Name }) {
			return fmt.Errorf("%s is taken: pick another name", a.Name)
		}
		if a.Like != "" && !slices.ContainsFunc(known, func(t daemon.Tool) bool { return t.ID == a.Like }) {
			return fmt.Errorf("there is no agent called %s", a.Like)
		}
		s.Agent = append(s.Agent, a)
	case args[0] == "remove" && len(args) == 2:
		n := len(s.Agent)
		if s.Agent = slices.DeleteFunc(s.Agent, func(a agents.Own) bool { return a.Name == args[1] }); n == len(s.Agent) {
			return errors.New("only your own agents can be removed")
		}
	case args[0] == "allow" && len(args) == 3:
		if s.Allow == nil {
			s.Allow = map[string][]string{}
		}
		s.Allow[args[1]] = append(s.Allow[args[1]], args[2])
	case args[0] == "at-once" && len(args) == 2:
		if s.AtOnce, err = strconv.Atoi(args[1]); err != nil || s.AtOnce < 1 {
			return errors.New("a number from 1 to " + strconv.Itoa(agents.Most))
		}
	default:
		return errors.New(agentHelp)
	}
	if err := agents.Write(e.Home, s); err != nil {
		return err
	}
	fmt.Println("Done.")
	return nil
}
