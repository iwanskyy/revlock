package main

import (
	"context"
	"os"
	"testing"
)

// An agent can point stdin at any device, so only a real terminal may count as a person.
func TestDevicesAreNotPeople(t *testing.T) {
	for _, n := range []string{"/dev/null", "/dev/zero"} {
		f, err := os.Open(n)
		if err != nil {
			t.Fatal(err)
		}
		if tty(f) {
			t.Errorf("%s was taken for a terminal", n)
		}
		f.Close()
	}
	t.Setenv("REVLOCK_HOME", t.TempDir())
	t.Setenv("REVLOCK_TEST_PERSON", "no")
	if needTTY(nil, "x") == nil && !tty(os.Stdin) || needPerson(context.Background(), map[string]string{"yes": "1"}, "x") != nil {
		t.Error("allowed without a person")
	}
}
