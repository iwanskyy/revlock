package mcp

import (
	"encoding/json"
	"testing"

	"revlock/internal/tokens"
)

func TestToolsAreFew(t *testing.T) {
	if len(Shown(true)) != len(Tools) || len(Shown(false)) != len(Tools)-2 {
		t.Fatal("the wrong tools are shown")
	}
	b, _ := json.Marshal(Shown(false))
	if n := tokens.Count(string(b)) + tokens.Count(instructions); n > 5000 { // paid for in every conversation
		t.Fatal("the tools take", n, "tokens")
	} else {
		t.Log(n)
	}
}
