package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"revlock/internal/engine"
	"revlock/internal/vault"
)

func allow(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	f, pos, err := flags(args)
	if err != nil {
		return err
	}
	cmd := ""
	if len(pos) > 0 {
		cmd = pos[0]
	}
	switch cmd {
	case "list":
		t, err := e.Trust()
		if err != nil {
			return err
		}
		if len(t.Grants[r.ID]) == 0 {
			fmt.Println("Nothing. The checks stay in their container.")
		}
		for w, at := range t.Grants[r.ID] {
			fmt.Printf("%-40s %s  %s\n", w, engine.Plain(w), dim("since "+time.Unix(at, 0).Format("2006-01-02")))
		}
		return nil
	case "withdraw":
		if len(pos) < 2 {
			return errors.New("say what: see `revlock allow list`")
		}
		w := strings.Join(pos[1:], " ")
		if err := e.Withdraw(r, w); err != nil {
			return err
		}
		e.Audit(r.ID, "person", "withdrew", w)
		fmt.Println("Withdrawn.")
		return nil
	case "secret":
		if len(pos) != 2 {
			return errors.New("usage: revlock allow secret ID, with the ID from the check's message")
		}
		w, err := e.SecretGrant(ctx, r, pos[1])
		if err != nil {
			return err
		}
		if err := needPerson(ctx, f, "treat a value in %s as harmless", strings.TrimPrefix(w, "secret ")); err != nil {
			return err
		}
		e.Audit(r.ID, "person", "allowed", w)
		fmt.Println("Allowed.")
		if err := e.Grant(r, w); err != nil {
			return err
		}
		e.Decided(ctx, r, []string{w})
		return nil
	case "":
	default:
		return errors.New("usage: revlock allow [list | withdraw WHAT | secret ID]")
	}
	m := e.Missing(r)
	if len(m) == 0 {
		fmt.Println("revlock.toml asks for nothing that is not allowed already.")
		return nil
	}
	var words []string
	for _, w := range m {
		words = append(words, engine.Plain(w))
		fmt.Println("  " + engine.Plain(w))
	}
	if err := needPerson(ctx, f, "let the checks of %s %s", r.Name, strings.Join(words, " and ")); err != nil {
		return err
	}
	if err := e.Grant(r, m...); err != nil {
		return err
	}
	e.Audit(r.ID, "person", "allowed", strings.Join(m, ", "))
	fmt.Println(green("Allowed."))
	return nil
}

func logCmd(ctx context.Context, e *engine.Engine, r *engine.Repo, args []string) error {
	if len(args) > 0 && args[0] == "verify" {
		c, err := e.CheckAudit(ctx)
		if err != nil {
			return err
		}
		if !c.OK {
			fmt.Println(red("CHANGED") + "  " + c.Why)
			return errSilent
		}
		fmt.Printf("%s  %d entries, exactly as Revlock wrote them.\n", green("UNCHANGED"), c.Rows)
		return nil
	}
	l, err := e.AuditRows(ctx, r.ID, 50)
	if err != nil {
		return err
	}
	for i := len(l) - 1; i >= 0; i-- {
		x := l[i]
		s := []rune(strings.Join(strings.Fields(x["what"].(string)), " "))
		if len(s) > 110 {
			s = append(s[:110], '…')
		}
		fmt.Printf("%5d  %s  %-14s %-9s %s\n", x["seq"], time.Unix(x["at"].(int64), 0).Format("01-02 15:04"), x["who"], x["kind"], string(s))
	}
	return nil
}

func keyCmd(ctx context.Context, args []string) error {
	home, err := engine.Home()
	if err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "restore" {
		if !tty(os.Stdin) {
			return errors.New("type the key at a terminal")
		}
		fmt.Print("Key: ")
		s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if err := vault.Restore(home, s); err != nil {
			return err
		}
		fmt.Println(green("Restored."))
		return nil
	}
	if len(args) != 1 || args[0] != "show" {
		return errors.New("usage: revlock key show|restore")
	}
	if err := needPerson(ctx, nil, "show the master key"); err != nil {
		return err
	}
	e, err := engine.New(nil)
	if err != nil {
		return err
	}
	defer e.DB.Close()
	fmt.Println(e.Vault.Code())
	fmt.Fprintln(os.Stderr, yellow("Whoever has this can read Revlock's keys on this computer. Keep it in a password manager."))
	return nil
}
