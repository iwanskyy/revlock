package flaws

import (
	"encoding/csv"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"testing"
	"time"
)

func folder(t testing.TB, dir string) (l []File) {
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && Wanted(p) {
			if b, err := os.ReadFile(p); err == nil {
				r, _ := filepath.Rel(dir, p)
				l = append(l, File{r, b})
			}
		}
		return nil
	})
	return
}

var owasp = map[string]string{"cmdi": "cmd", "codeinj": "code", "deserialization": "object", "ldapi": "ldap", "pathtraver": "path", "securecookie": "cookie", "sqli": "sql", "trustbound": "trust", "weakrand": "random", "xpathi": "xpath"}

// TestOWASP measures against the OWASP Benchmark. The rules were made while looking at the odd tests only, so the even
// ones say how good they are on what nobody looked at. OWASP_DIR is the folder with the benchmark, OWASP_SHOW lists misses.
func TestOWASP(t *testing.T) {
	dir := os.Getenv("OWASP_DIR")
	if dir == "" {
		t.Skip("OWASP_DIR is not set")
	}
	l := folder(t, dir)
	odd = func(p string, r any) { t.Errorf("%s: %v\n%s", p, r, debug.Stack()) }
	at := time.Now()
	found := Find(l)
	took := time.Since(at)
	nameRe := regexp.MustCompile(`BenchmarkTest\d{5}`)
	got := map[string]*Flaw{}
	for i, f := range found {
		n := nameRe.FindString(f.Path)
		if n == "" && f.From != nil {
			n = nameRe.FindString(f.From.Path)
		}
		if n != "" {
			got[n+f.Kind] = &found[i]
		}
	}
	m, _ := filepath.Glob(filepath.Join(dir, "expectedresults*.csv"))
	b, err := os.Open(m[0])
	if err != nil {
		t.Fatal(err)
	}
	r := csv.NewReader(b)
	r.Comment, r.FieldsPerRecord = '#', -1
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	type sum struct{ tp, p, fp, n int }
	parts := [2]map[string]*sum{{}, {}}
	show := strings.Split(os.Getenv("OWASP_SHOW"), ",")
	for _, x := range rows {
		var id int
		fmt.Sscanf(x[0], "BenchmarkTest%d", &id)
		k := owasp[x[1]]
		if k == "" {
			k = x[1]
		}
		s := parts[id%2][x[1]]
		if s == nil {
			s = &sum{}
			parts[id%2][x[1]] = s
		}
		hit := got[x[0]+k] != nil
		if x[2] == "true" {
			s.p++
			if hit {
				s.tp++
			} else if id%2 == 1 && (show[0] == "all" || contains(x[1], strings.Join(show, " "))) {
				t.Log("missed", x[0], x[1])
			}
		} else {
			s.n++
			if hit {
				s.fp++
				if id%2 == 1 && (show[0] == "all" || contains(x[1], strings.Join(show, " "))) {
					t.Log("wrong ", x[0], x[1], got[x[0]+k].Line, got[x[0]+k].Text)
				}
			}
		}
	}
	for half, m := range parts {
		names := []string{}
		for k := range m {
			names = append(names, k)
		}
		sort.Strings(names)
		tpr, fpr := 0.0, 0.0
		for _, k := range names {
			s := m[k]
			a, b := float64(s.tp)/float64(max(1, s.p)), float64(s.fp)/float64(max(1, s.n))
			tpr, fpr = tpr+a, fpr+b
			t.Logf("%-16s found %3d of %3d  wrong %3d of %3d  score %5.1f", k, s.tp, s.p, s.fp, s.n, 100*(a-b))
		}
		n := float64(len(names))
		t.Logf("%s: found %.1f%%, wrong %.1f%%, score %.1f", []string{"NOT LOOKED AT", "looked at"}[half], 100*tpr/n, 100*fpr/n, 100*(tpr-fpr)/n)
	}
	t.Logf("%d files in %v", len(l), took)
}
