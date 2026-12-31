package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"revlock/internal/daemon"
	"revlock/internal/engine"
)

// recallCmd prints what the project remembers. Claude Code runs it at every start and around the shortening of a long
// conversation. There it must never get in the way: when anything is wrong it says nothing.
func recallCmd(ctx context.Context, home string, args []string) error {
	f, _, err := flags(args, "hook", "before")
	if err != nil {
		return err
	}
	quiet := f["hook"] != "" || f["before"] != ""
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	var in struct {
		Cwd, Source string
	}
	if quiet {
		b, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		json.Unmarshal(b, &in)
		if in.Cwd != "" {
			dir = in.Cwd
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client := "you"
	if quiet {
		client = "claude-code"
	} else if _, err := ensureDaemon(ctx, home); err != nil {
		return err
	}
	var res daemon.ToolResult
	err = ipcAt(ctx, daemon.AgentSocket(home), "POST", "/tool", daemon.ToolCall{Dir: dir, Client: client, Tool: "brain_recall", Args: json.RawMessage("{}"), Session: os.Getenv("REVLOCK_SESSION")}, &res)
	switch {
	case quiet && (err != nil || res.IsError):
		return nil // no project of Revlock, or Revlock is not running
	case err != nil:
		return err
	case res.IsError:
		return fmt.Errorf("%s", res.Text)
	case f["before"] != "":
		fmt.Println(engine.BeforeShortening)
		return nil
	}
	if in.Source == "compact" {
		res.Text += engine.AfterShortening
	}
	fmt.Println(strings.TrimSpace(res.Text))
	return nil
}

func nowCmd(ctx context.Context, e *engine.Engine, r *engine.Repo) error {
	n, err := e.Now(ctx, r)
	if err != nil {
		return err
	}
	fmt.Println(n.Text)
	if n.More != "" {
		fmt.Println(dim(n.More))
	}
	if n.Next != nil {
		fmt.Printf("\n%s %s\n%s\n", yellow("next"), n.Next.Title, dim("     "+n.Next.Text))
	}
	for _, x := range []struct {
		name string
		l    []engine.Line
	}{{"Going on", n.Doing}, {"Stands still", n.Still}, {"Done today", n.Done}} {
		if len(x.l) == 0 {
			continue
		}
		fmt.Println("\n" + x.name)
		for _, l := range x.l {
			fmt.Printf("  %s  %s\n", l.Text, dim(l.Dim))
		}
	}
	return nil
}
