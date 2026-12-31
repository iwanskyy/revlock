package engine

import "testing"

func TestVerdicts(t *testing.T) {
	v := verdicts("Here is what I read.\nab12cd34 | harmless | esc() escapes it first\n- `ff00ee11` | real | the name goes into the query as it is\n99887766 | maybe | no such word\n")
	if len(v) != 2 || v["ab12cd34"][0] != "harmless" || v["ff00ee11"][0] != "real" {
		t.Fatal(v)
	}
}
