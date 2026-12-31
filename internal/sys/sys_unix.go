//go:build !windows

// Package sys holds what differs between Unix and Windows.
package sys

import (
	"os"
	"os/exec"
	"syscall"
)

// TryLock takes an exclusive lock on an open file without waiting. Closing the file gives it back.
func TryLock(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// Alive says whether a process with this number is running.
func Alive(pid int) bool { return syscall.Kill(pid, 0) != syscall.ESRCH }

// Group runs a command in a process group of its own, so that stopping it stops its children.
func Group(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// Detach lets a command outlive this one and its terminal.
func Detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// Shell runs the commands of revlock.toml.
func Shell() string { return "sh" }
