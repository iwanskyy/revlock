package scan

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestTold(t *testing.T) {
	for text, want := range map[string]string{
		"`lodash` versions prior to 4.17.21 are vulnerable to Command Injection via the template function.":                 "template",
		"Prototype pollution in the `zipObjectDeep` function.":                                                              "zipObjectDeep",
		"Affected are `trim()` and the function `_.trimEnd(string)`.":                                                       "trim trimEnd",
		"The sandbox allows an escape. The `str.format_map` method could be used.":                                          "format_map",
		"All versions of this package are vulnerable. The affected function is used everywhere, also in the main function.": "",
	} {
		l := told(text)
		slices.Sort(l)
		if got := strings.Join(l, " "); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestCall(t *testing.T) {
	b := []byte("import _ from 'lodash'\n\nconst templates = 1\nexport const a = _.template(x)\n")
	if n, l := Call([]string{"zipObjectDeep", "template"}, b); n != "template" || l != 4 {
		t.Error(n, l)
	}
	if n, l := Call([]string{"zipObjectDeep"}, b); n != "" || l != 0 {
		t.Error(n, l)
	}
}

// TestToldLive asks the public list about holes everybody knows. It runs only when LIVE is set.
func TestToldLive(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("LIVE is not set")
	}
	have := map[string]Advice{}
	err := Advise(t.Context(), strings.Fields("GHSA-35jh-r3h4-6jhm GO-2024-2611 GHSA-462w-v97r-4m45 GHSA-p6mc-m468-83gw GHSA-jf85-cpcp-j695 GHSA-rv95-896h-c2vc GHSA-29mw-wpgm-hmr9 GHSA-8q59-q68h-6hv4 GHSA-3f63-hfp8-52jq GHSA-h75v-3vvj-5mfj GHSA-wf5p-g6vw-rhxx GHSA-c2qf-rxjj-qqgw GHSA-xvch-5gv4-984h GO-2023-2102 GO-2022-1059"), have)
	for id, a := range have {
		t.Log(id, a.Exact, a.Funcs, "|", a.Text)
	}
	if err != nil {
		t.Error(err)
	}
}
