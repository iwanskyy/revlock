package vault

import (
	"os"
	"path/filepath"
	"testing"
)

// Tests and agents can set $HOME. Neither may reach the person's keychain, or talk Revlock out of asking, that way.
func TestDefaultIgnoresEnvironment(t *testing.T) {
	real, _ := os.UserHomeDir()
	t.Setenv("HOME", t.TempDir())
	if Default(filepath.Join(os.Getenv("HOME"), ".revlock")) {
		t.Fatal("a folder from $HOME counts as the person's own")
	}
	if !Default(filepath.Join(real, ".revlock")) {
		t.Fatal("the person's own folder was not recognised")
	}
}
