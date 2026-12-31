// Package sys holds what differs between Unix and Windows.
package sys

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

// TryLock takes an exclusive lock on an open file without waiting. Closing the file gives it back.
func TryLock(f *os.File) bool {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}) == nil
}

// Alive says whether a process with this number is running.
func Alive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err == windows.ERROR_ACCESS_DENIED
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) != nil || code == 259 // STILL_ACTIVE
}

// Group makes stopping a command stop its children too.
func Group(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	cmd.Cancel = func() error {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	}
}

// Detach lets a command outlive this one and its terminal.
func Detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS, HideWindow: true}
}

// Shell runs the commands of revlock.toml. Git for Windows brings one, but does not put it on the PATH.
func Shell() string {
	if p, err := exec.LookPath("sh"); err == nil {
		return p
	}
	if g, err := exec.LookPath("git"); err == nil {
		p := filepath.Join(filepath.Dir(filepath.Dir(g)), "bin", "sh.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "sh"
}
