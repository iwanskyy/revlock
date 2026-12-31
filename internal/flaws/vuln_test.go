package flaws

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestVuln writes what is found in the apps of Snyk's VulnBench 2.0. VULN_DIR is its folder "fixtures", VULN_OUT the file.
func TestVuln(t *testing.T) {
	dir := os.Getenv("VULN_DIR")
	if dir == "" {
		t.Skip("VULN_DIR is not set")
	}
	odd = func(p string, r any) { t.Errorf("%s: %v", p, r) }
	m, _ := filepath.Glob(filepath.Join(dir, "*", "findings-attacker-reachable.json"))
	res, files, took := map[string][]Flaw{}, 0, time.Duration(0)
	for _, f := range m {
		l := folder(t, filepath.Join(filepath.Dir(f), "project"))
		files += len(l)
		at := time.Now()
		found := Find(l)
		took += time.Since(at)
		res[filepath.Base(filepath.Dir(f))] = found
	}
	b, _ := json.Marshal(res)
	if err := os.WriteFile(os.Getenv("VULN_OUT"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Log(files, "files", took, strings.Repeat(".", len(m)))
}
