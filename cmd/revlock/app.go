package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// appCmd is what a double click on Revlock.app runs. It puts the program where the installer puts it too, and opens the
// app. There is no terminal, so what goes wrong is said in a window.
func appCmd(ctx context.Context) error {
	err := installSelf(ctx)
	if err != nil && runtime.GOOS == "darwin" {
		exec.Command("/usr/bin/osascript", "-e", "on run a", "-e", `display alert "Revlock could not start" message (item 1 of a)`, "-e", "end run", "--", err.Error()).Run()
	}
	return err
}

func installSelf(ctx context.Context) error {
	if runtime.GOOS == "darwin" && exec.Command("/usr/bin/xcode-select", "-p").Run() != nil && !anyOf("/opt/homebrew/bin/git", "/usr/local/bin/git") {
		exec.Command("/usr/bin/xcode-select", "--install").Start()
		return errors.New("Your Mac still needs Git, which keeps the history of projects. Apple's own window offers it now: press Install, wait until it is done, and open Revlock again.")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	to := filepath.Join(home, ".local", "bin", "revlock")
	have := ""
	if b, err := exec.CommandContext(ctx, to, "version").Output(); err == nil {
		have, _, _ = strings.Cut(strings.TrimPrefix(string(b), "revlock "), " ")
	}
	if have == "" || older(have, version) {
		if err := copySelf(self, to); err != nil {
			return err
		}
	}
	c := exec.CommandContext(ctx, to, "ui", "--open")
	if b, err := c.CombinedOutput(); err != nil {
		return errors.New(strings.TrimSpace(string(b)))
	}
	return nil
}

func anyOf(l ...string) bool {
	for _, p := range l {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// older compares versions such as v0.9.1 and 0.12.0. Something that is no version is never replaced.
func older(a, b string) bool {
	num := func(s string) (v [3]int, ok bool) {
		s, _, _ = strings.Cut(strings.TrimPrefix(s, "v"), "-")
		p := strings.Split(s, ".")
		if len(p) != 3 {
			return v, false
		}
		for i := range v {
			n, err := strconv.Atoi(p[i])
			if err != nil {
				return v, false
			}
			v[i] = n
		}
		return v, true
	}
	x, ok := num(a)
	y, ok2 := num(b)
	if !ok || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return false
}

func copySelf(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(to), ".revlock.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, in)
	if err == nil {
		err = tmp.Chmod(0o755)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), to) // a running copy stays intact
}
