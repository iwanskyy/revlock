package main

import "testing"

func TestOlder(t *testing.T) {
	for _, x := range []struct {
		a, b string
		want bool
	}{{"v0.9.1", "v0.12.0", true}, {"0.12.0", "v0.12.0", false}, {"v1.0.0", "v0.12.0", false}, {"dev", "v0.12.0", false}, {"v0.11.0", "dev", false}} {
		if older(x.a, x.b) != x.want {
			t.Error(x)
		}
	}
}
