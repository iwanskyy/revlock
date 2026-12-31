package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"revlock/internal/scan"
)

const laptopKey = "laptop"

// LookAtLaptop reads what is installed on this computer and how it is protected. Only on request.
func (e *Engine) LookAtLaptop(ctx context.Context) (*scan.Laptop, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	look := scan.LookUp
	if t, _ := e.Trust(); t.Packages != "online" {
		look = nil
	}
	x := scan.LookAtLaptop(ctx, home, "", func(ctx context.Context, name string, args ...string) (string, error) {
		p := name
		if !filepath.IsAbs(name) {
			var err error
			if p, err = tool(name); err != nil {
				return "", err
			}
		}
		c := exec.CommandContext(ctx, p, args...)
		c.WaitDelay = time.Second
		b, err := c.CombinedOutput() // some of them answer on the other line
		return string(b), err
	}, look)
	e.noteAdvice(ctx, laptopKey, x)
	return x, nil
}

func (e *Engine) LaptopSeen(ctx context.Context) *scan.Laptop {
	var x scan.Laptop
	if e.advised(ctx, laptopKey, 60*24*time.Hour, &x) {
		return &x
	}
	return nil
}
