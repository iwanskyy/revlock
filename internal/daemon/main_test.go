package daemon

import (
	"os"
	"testing"

	"revlock/internal/box"
)

func TestMain(m *testing.M) {
	box.Main()
	os.Exit(m.Run())
}
