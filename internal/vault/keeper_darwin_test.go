package vault

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ebitengine/purego"
)

var variant = "revlock-keeper-try-version-one" // changed in the file itself, which makes it another program for macOS

// The child of TestKeeper: one signed program that asks for the key.
func TestKeeperChild(t *testing.T) {
	do := os.Getenv("REVLOCK_KEEPER_CHILD")
	if do == "" {
		t.Skip()
	}
	k := &keeper{path: os.Getenv("REVLOCK_KEEPER_PATH"), chain: os.Getenv("REVLOCK_KEEPER_CHAIN"), quiet: true}
	say := func(b []byte, err error) {
		if errors.Is(err, errNone) {
			err = errors.New("none")
		}
		fmt.Printf("SAYS %s genuine=%v %q %v\n", variant[len(variant)-3:], genuine(), b, err)
	}
	switch do {
	case "get":
		say(k.ask(opGet, "master", nil))
	case "set":
		say(k.ask(opSet, "master", []byte("the key")))
		say(k.ask(opSet, "master", []byte("the newer key")))
		k.stop() // as if it had ended
		say(k.ask(opGet, "master", nil))
	case "del":
		say(k.ask(opDel, "master", nil))
	}
}

// Needs the signing key, and makes a keychain of its own. It never touches the person's.
func TestKeeper(t *testing.T) {
	home, _ := os.UserHomeDir()
	if _, err := os.Stat(filepath.Join(home, ".config/revlock/sign.key")); err != nil || os.Getenv("REVLOCK_KEEPER_TEST") == "" {
		t.Skip("only where Revlock is released: REVLOCK_KEEPER_TEST=1")
	}
	run := func(env []string, name string, a ...string) string {
		c := exec.Command(name, a...)
		c.Env = append(os.Environ(), env...)
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, a, err, b)
		}
		return string(b)
	}
	dir := t.TempDir()
	chain := filepath.Join(home, "Library/Keychains", fmt.Sprintf("revlock-try-%d.keychain-db", os.Getpid()))
	run(nil, "security", "create-keychain", "-p", "x", chain)
	t.Cleanup(func() { exec.Command("security", "delete-keychain", chain).Run() })
	run(nil, "security", "unlock-keychain", "-p", "x", chain)
	self, _ := os.ReadFile(os.Args[0])
	one, two, fake := filepath.Join(dir, "one"), filepath.Join(dir, "two"), filepath.Join(dir, "fake")
	os.WriteFile(one, self, 0o700)
	os.WriteFile(two, bytes.ReplaceAll(self, []byte("try-version-one"), []byte("try-version-two")), 0o700)
	os.WriteFile(fake, self, 0o700)
	run([]string{"REVLOCK_SIGN=own"}, "sh", "../../scripts/sign.sh", one)
	run([]string{"REVLOCK_SIGN=own"}, "sh", "../../scripts/sign.sh", two)
	run(nil, "codesign", "-f", "-s", "-", "-i", "app.revlock", fake)
	ask := func(p, do, keeperAt string) string {
		out := run([]string{"REVLOCK_KEEPER_CHILD=" + do, "REVLOCK_KEEPER_CHAIN=" + chain, "REVLOCK_KEEPER_PATH=" + keeperAt}, p, "-test.run=^TestKeeperChild$", "-test.v")
		var l []string
		for _, x := range strings.Split(out, "\n") {
			if s, ok := strings.CutPrefix(x, "SAYS "); ok {
				l = append(l, s)
			}
		}
		t.Log(do, l)
		return strings.Join(l, "\n")
	}
	k := filepath.Join(dir, "keeper")
	for _, x := range []struct{ prog, do, at, want string }{
		{one, "get", k, `one genuine=true "" none`},
		{one, "set", k, `one genuine=true "the newer key" <nil>`},
		{two, "get", k, `two genuine=true "the newer key" <nil>`}, // the next version, without a window
		{two, "get", filepath.Join(dir, "elsewhere"), `"the newer key"`},
		{fake, "get", k, `genuine=false "" this copy of Revlock is not signed`},
		{fake, "del", k, `not signed`},
		{two, "del", k, `<nil>`},
		{one, "get", k, `none`},
	} {
		if got := ask(x.prog, x.do, x.at); !strings.Contains(got, x.want) {
			t.Fatalf("%s: %s, not %s", x.do, got, x.want)
		}
	}
	// A program that took the keeper's place is noticed before anything is said to it.
	if !strings.Contains(ask(one, "set", k), "newer") {
		t.Fatal("not stored")
	}
	os.WriteFile(k, []byte("#!/bin/sh\nsleep 5\n"), 0o700)
	if got := ask(two, "get", k); !strings.Contains(got, "the newer key") {
		t.Fatal(got) // it was put right first
	}
}

// The child of TestByApple: reads or writes with the keychain it is given, and never opens a window.
func TestByAppleChild(t *testing.T) {
	do := os.Getenv("REVLOCK_APPLE_CHILD")
	if do == "" {
		t.Skip()
	}
	if err := load(); err != nil {
		t.Fatal(err)
	}
	sec, _ := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW)
	var open func(string, *uintptr) int32
	var windows func(bool) int32
	purego.RegisterLibFunc(&open, sec, "SecKeychainOpen")
	purego.RegisterLibFunc(&windows, sec, "SecKeychainSetUserInteractionAllowed")
	windows(false)
	if open(os.Getenv("REVLOCK_APPLE_CHAIN"), &chainForTests) != 0 || chainForTests == 0 {
		t.Fatal("no keychain")
	}
	var b []byte
	var err error
	if do == "set" {
		err = ownSet("master", []byte("the key"))
	} else if do == "steal" {
		b, err = kcGet(svcByApple, "master")
	} else {
		b, err = ownGet("master")
	}
	fmt.Printf("SAYS %s apple=%v %q %v\n", variant[len(variant)-3:], byApple(), b, err)
}

// The next version reads what the one before it stored, without a window. Another program does not.
func TestByApple(t *testing.T) {
	home, _ := os.UserHomeDir()
	if _, err := os.Stat(filepath.Join(home, ".config/revlock/apple.key")); err != nil || os.Getenv("REVLOCK_KEEPER_TEST") == "" {
		t.Skip("only where Revlock is released: REVLOCK_KEEPER_TEST=1")
	}
	run := func(env []string, name string, a ...string) string {
		c := exec.Command(name, a...)
		c.Env = append(os.Environ(), env...)
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, a, err, b)
		}
		return string(b)
	}
	dir := t.TempDir()
	chain := filepath.Join(home, "Library/Keychains", fmt.Sprintf("revlock-apple-%d.keychain-db", os.Getpid()))
	run(nil, "security", "create-keychain", "-p", "x", chain)
	t.Cleanup(func() { exec.Command("security", "delete-keychain", chain).Run() })
	run(nil, "security", "unlock-keychain", "-p", "x", chain)
	self, _ := os.ReadFile(os.Args[0])
	one, two, fake := filepath.Join(dir, "one"), filepath.Join(dir, "two"), filepath.Join(dir, "fake")
	os.WriteFile(one, self, 0o700)
	os.WriteFile(two, bytes.ReplaceAll(self, []byte("try-version-one"), []byte("try-version-two")), 0o700)
	os.WriteFile(fake, self, 0o700)
	run(nil, "sh", "../../scripts/sign.sh", one, two)
	run(nil, "codesign", "-f", "-s", "-", "-i", "app.revlock", fake)
	for _, x := range []struct{ prog, do, want string }{
		{one, "set", `one apple=true "" <nil>`},
		{one, "get", `one apple=true "the key" <nil>`},
		{two, "get", `two apple=true "the key" <nil>`},
		{fake, "steal", `one apple=false "" the keychain did not give`},
	} {
		out := run([]string{"REVLOCK_APPLE_CHILD=" + x.do, "REVLOCK_APPLE_CHAIN=" + chain}, x.prog, "-test.run=^TestByAppleChild$", "-test.v")
		if !strings.Contains(out, "SAYS "+x.want) {
			t.Errorf("%s: want %s, got\n%s", x.do, x.want, out)
		}
	}
}
