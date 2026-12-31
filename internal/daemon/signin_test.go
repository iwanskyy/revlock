package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"revlock/internal/engine"
)

func TestSignInIsRenewedOnce(t *testing.T) {
	dir := t.TempDir()
	d, _, _ := setup(t)
	tool := filepath.Join(dir, "tool")
	os.WriteFile(tool, []byte("#!/bin/sh\necho \"$1\" >> "+dir+"/calls\n"), 0o755)
	const gone = "Failed to authenticate. API Error: 401 OAuth access token has expired. Re-authenticate to continue."
	for name, c := range map[string]struct {
		fails, runs int
		cost        float64
		text        string
		renew       []string
		state, says string
	}{
		"renewed":            {1, 2, 0, gone, []string{"ok"}, "running", ""},
		"still signed out":   {9, 2, 0, gone, []string{"ok"}, "failed", "sign in, then start this again"},
		"cannot renew":       {9, 1, 0, gone, nil, "failed", "sign in, then start this again"},
		"another failure":    {9, 1, 0, "the disk is full", []string{"ok"}, "failed", "the disk is full"},
		"it did work before": {9, 1, 0.2, "the test says: token expired", []string{"ok"}, "failed", "the test says"},
	} {
		a, n := &engine.AgentRun{ID: name, State: "running"}, 0
		err := d.signedIn(context.Background(), a, &maker{title: "Tool", renew: c.renew}, tool, func() error {
			if n++; n <= c.fails {
				a.State, a.Summary, a.Cost = "failed", c.text, c.cost
				return errors.New("exit status 1")
			}
			return nil
		})
		if n != c.runs || a.State != c.state || !strings.Contains(a.Summary, c.says) || c.state == "running" && err != nil {
			t.Errorf("%s: %d runs, %s %q %v", name, n, a.State, a.Summary, err)
		}
	}
}
