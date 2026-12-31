//go:build !darwin && !linux

package box

import (
	"context"
	"errors"
	"os/exec"
)

// Available says why agents cannot be started here. Starting one without walls would be worse than not at all.
func Available() error {
	return errors.New("Revlock can start agents by itself on macOS and Linux. On Windows, run Revlock inside WSL, or copy the prompt and start the agent yourself")
}

func Command(context.Context, Options, ...string) (*exec.Cmd, func(), error) {
	return nil, nil, Available()
}

// Main is for systems where a helper runs inside the box.
func Main() {}
