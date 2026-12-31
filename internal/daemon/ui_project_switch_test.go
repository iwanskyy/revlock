package daemon

import (
	"os/exec"
	"testing"
)

func TestUIProjectSwitch(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("UI regression tests need Node.js 22+")
	}
	cmd := exec.Command(node, "--test", "testdata/ui_project_switch.cjs")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("UI project-switch regression: %v\n%s", err, out)
	} else {
		t.Logf("%s", out)
	}
}
