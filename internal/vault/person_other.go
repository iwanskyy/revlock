//go:build !darwin

package vault

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

const pkexec = "/usr/bin/pkexec"

// Desktops ask for the password through polkit. A server has nobody in front of it: there a passkey does it.
func canAsk() bool {
	_, err := os.Stat(pkexec)
	return err == nil && (os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "")
}

func askPerson(ctx context.Context, _ string) error {
	if exec.CommandContext(ctx, pkexec, "/bin/true").Run() != nil {
		return errors.New("not confirmed on this computer")
	}
	return nil
}
