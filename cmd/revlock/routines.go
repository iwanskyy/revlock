package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"revlock/internal/engine"
)

// askCmd puts a question to an AI tool, waits for the answer and prints it with the lines it rests on.
func askCmd(ctx context.Context, e *engine.Engine, r *engine.Repo, home string, args []string) error {
	q := strings.Join(args, " ")
	if strings.TrimSpace(q) == "" {
		return errors.New("usage: revlock ask \"question\"")
	}
	if _, err := ensureDaemon(ctx, home); err != nil {
		return err
	}
	var a engine.AgentRun
	if err := ipc(ctx, home, "POST", "/ask", map[string]string{"repo_id": r.ID, "question": q}, &a); err != nil {
		return err
	}
	fmt.Println(dim(a.Agent + " reads the project. This takes a minute or two."))
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		l, err := e.Replies(ctx, r, a.ID)
		if err != nil {
			return err
		}
		if len(l) == 0 {
			return errors.New("the question was taken away")
		}
		x := l[0]
		switch x.State {
		case "running":
			continue
		case "failed":
			return errors.New(x.Text)
		}
		fmt.Println("\n" + x.Text)
		for _, o := range x.Outdated {
			fmt.Printf("\n%s %s:%d says: %s\n  True is: %s\n", yellow("Out of date:"), place(o.File), o.Line, o.Says, o.But)
		}
		if len(x.Refs) > 0 {
			fmt.Println("\nWhere this is written")
		}
		for _, f := range x.Refs {
			fmt.Printf("  %s:%d  %s\n", place(f.File), f.Line, dim(f.Note))
		}
		return nil
	}
}

func place(file string) string {
	if id, ok := strings.CutPrefix(file, "doc:"); ok {
		return "document " + id
	}
	return file
}

func jobsCmd(ctx context.Context, e *engine.Engine, r *engine.Repo) error {
	l, err := e.Jobs(ctx, r)
	if err != nil {
		return err
	}
	if len(l) == 0 {
		fmt.Println("No work comes back by itself. Set one up under Routines in the app.")
	}
	for _, j := range l {
		s := "off"
		if j.On {
			s = "on"
		}
		fmt.Printf("%-4s %s  %s\n", s, j.Title, dim(fmt.Sprintf("up to $%.2f each time, $%.2f of $%.0f used this month", j.Each, j.Spent, j.Month)))
		if j.Last > 0 {
			fmt.Printf("     %s  %s\n", time.Unix(j.Last, 0).Format("2 Jan 15:04"), j.Note)
		}
	}
	return nil
}

func recipesCmd(ctx context.Context, e *engine.Engine, r *engine.Repo) error {
	l, err := e.Recipes(ctx, r)
	if err != nil {
		return err
	}
	n := 0
	for _, x := range l {
		if x.State != "kept" && x.State != "proposed" {
			continue
		}
		n++
		s := ""
		if x.State == "proposed" {
			s = yellow("  waits for your yes")
		}
		fmt.Printf("%s %s%s\n  %s\n", x.ID, x.Title, s, dim(x.When))
	}
	if n == 0 {
		fmt.Println("No recipes yet.")
	}
	return nil
}

// jotCmd writes a thought down from anywhere, also outside a project.
func jotCmd(ctx context.Context, e *engine.Engine, args []string) error {
	here := ""
	if wd, err := os.Getwd(); err == nil {
		if r, err := e.Open(ctx, wd); err == nil {
			here = r.ID
		}
	}
	t, err := e.Jot(ctx, "", strings.Join(args, " "), here)
	if err != nil {
		return err
	}
	if t.Repo == "" {
		fmt.Println("Kept. Revlock is not sure which project it is about. Choose one in the app under Now.")
	} else {
		fmt.Println("Kept in " + t.Name + ".")
	}
	return nil
}
