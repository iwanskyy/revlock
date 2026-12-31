package vault

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVault(t *testing.T) {
	h := t.TempDir()
	os.MkdirAll(filepath.Join(h, "locks"), 0o700)
	os.WriteFile(filepath.Join(h, "identity.key"), []byte("secret"), 0o600)
	v, err := Open(h, "identity.key")
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(h, "identity.key")); string(raw) == "secret" {
		t.Fatal("still in the open")
	}
	if b, err := v.Read("identity.key"); err != nil || string(b) != "secret" {
		t.Fatal(string(b), err)
	}
	// Somebody writes a key of their own, or copies one sealed file over another.
	raw, _ := os.ReadFile(filepath.Join(h, "identity.key"))
	os.WriteFile(filepath.Join(h, "other"), raw, 0o600)
	if _, err := v.Read("other"); err == nil {
		t.Fatal("a swapped file opened")
	}
	os.WriteFile(filepath.Join(h, "identity.key"), []byte("mine"), 0o600)
	if v, err = Open(h, "identity.key"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Read("identity.key"); err == nil {
		t.Fatal("a plain file was accepted after sealing")
	}
	os.WriteFile(filepath.Join(h, "identity.key"), raw, 0o600)
	code := v.Code()
	os.Remove(filepath.Join(h, "master.key"))
	if _, err := Open(h, "identity.key"); err == nil {
		t.Fatal("a lost key was replaced quietly")
	}
	if Restore(h, code[:len(code)-1]+"A") == nil && Restore(h, code[:len(code)-1]+"B") == nil {
		t.Fatal("a mistyped key was taken")
	}
	if err := Restore(h, code); err != nil {
		t.Fatal(err)
	}
	if v, err = Open(h, "identity.key"); err != nil {
		t.Fatal(err)
	}
	if b, _ := v.Read("identity.key"); string(b) != "secret" {
		t.Fatal("restore did not open it")
	}
	t.Log("this computer can ask a person:", canAsk())
}
