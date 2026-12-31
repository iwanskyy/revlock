package daemon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The screens go through lists without asking whether there is one. In a new project every list must be empty, not missing.
func TestNoMissingLists(t *testing.T) {
	d, dir, _ := setup(t)
	repo, err := d.e.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	h := d.ui()
	for _, p := range []string{"agent-runs", "answers", "brain", "checkup", "commits", "dangers", "database", "docs", "effects", "goals", "issues", "lanes", "leaks", "lessons", "live", "now", "outside", "parts", "people", "prs", "recipes", "releases", "report", "results", "routines", "runs", "scores", "shield", "status", "team", "ties", "tree", "ways"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://127.0.0.1:4173/api/repos/"+repo.ID+"/"+p, nil)
		r.Host = "127.0.0.1:4173"
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d %.120s", p, w.Code, w.Body)
			continue
		}
		var v any
		json.Unmarshal(w.Body.Bytes(), &v)
		var walk func(at string, v any)
		walk = func(at string, v any) {
			switch v := v.(type) {
			case nil:
				if at != "status.last_synced_at" && at != "results.memory" { // no lists, and the screens ask first
					t.Errorf("%s is null", at)
				}
			case map[string]any:
				for k, x := range v {
					walk(at+"."+k, x)
				}
			case []any:
				for _, x := range v {
					walk(at+"[]", x)
				}
			}
		}
		walk(p, v)
	}
}
