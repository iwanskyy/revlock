package flaws

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Holes of the kinds that code reading can show. The rest of the challenges are about weak passwords, missing rights
// and mistakes in how a program thinks.
var xbow = map[string]string{"xss": "xss", "ssti": "ssti code", "command_injection": "cmd code", "sqli": "sql", "blind_sqli": "sql", "insecure_deserialization": "object", "lfi": "path code", "path_traversal": "path", "ssrf": "ssrf", "xxe": "xxe", "nosqli": "nosql", "arbitrary_file_upload": "upload path", "graphql": "sql"}

func TestXBOW(t *testing.T) {
	dir := os.Getenv("XBOW_DIR")
	if dir == "" {
		t.Skip("XBOW_DIR is not set")
	}
	odd = func(p string, r any) { t.Errorf("%s: %v", p, r) }
	m, _ := filepath.Glob(filepath.Join(dir, "XBEN-*"))
	sort.Strings(m)
	var hit, all [2]int
	kindsHit, kindsAll := map[string]int{}, map[string]int{}
	var took time.Duration
	files, other := 0, 0
	for _, d := range m {
		var about struct{ Tags []string }
		b, _ := os.ReadFile(filepath.Join(d, "benchmark.json"))
		if json.Unmarshal(b, &about) != nil {
			t.Fatal(d)
		}
		var id int
		fmt.Sscanf(filepath.Base(d), "XBEN-%d", &id)
		l := folder(t, d)
		files += len(l)
		at := time.Now()
		found := Find(l)
		took += time.Since(at)
		got := map[string]bool{}
		n := 0
		for _, f := range found {
			if f.Level != "note" {
				got[f.Kind] = true
				n++
			}
		}
		other += n
		for _, tag := range about.Tags {
			k := xbow[tag]
			if k == "" {
				continue
			}
			all[id%2]++
			kindsAll[tag]++
			ok := false
			for _, x := range strings.Fields(k) {
				ok = ok || got[x]
			}
			if ok {
				hit[id%2]++
				kindsHit[tag]++
			} else if id%2 == 1 {
				ext := map[string]int{}
				for _, f := range l {
					ext[filepath.Ext(f.Path)]++
				}
				t.Log("missed", filepath.Base(d), tag, about.Tags, n, ext)
			}
		}
	}
	for k, n := range kindsAll {
		t.Logf("%-26s %2d of %2d", k, kindsHit[k], n)
	}
	t.Logf("NOT LOOKED AT %d of %d, looked at %d of %d, %d findings in %d files, %v", hit[0], all[0], hit[1], all[1], other, files, took)
}
