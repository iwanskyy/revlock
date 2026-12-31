package daemon

import (
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"revlock/internal/engine"
)

func scopeProject(t *testing.T, marker string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "scope.go"), []byte("package example\nfunc ScopeMarker() string { return \""+marker+"\" }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-ec", "git init -q -b main && git add . && git -c user.name=t -c user.email=t@t commit -qm fixture")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	return dir
}

func scopeArgs(t *testing.T, key, value string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]string{key: value})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func scopeEvent(t *testing.T, d *Daemon, client, tool string, isError bool) {
	t.Helper()
	var count int
	if err := d.e.DB.QueryRow(`SELECT COUNT(*) FROM mcp_events WHERE client=? AND tool=? AND is_error=? AND duration_ms IS NOT NULL`, client, tool, isError).Scan(&count); err != nil || count != 1 {
		t.Errorf("completed %s events = %d, err = %v", tool, count, err)
	}
	if tool != "project_list" {
		for _, kind := range []string{"asked", "did"} {
			if err := d.e.DB.QueryRow(`SELECT COUNT(*) FROM audit WHERE who=? AND kind=? AND what LIKE ?`, client, kind, "%"+tool+"%").Scan(&count); err != nil || count != 1 {
				t.Errorf("%s audit rows for %s = %d, err = %v", kind, tool, count, err)
			}
		}
	}
}

func TestProjectToolsAssignedScope(t *testing.T) {
	for _, role := range []string{"ask", "plan", "review", ""} {
		t.Run("role="+role, func(t *testing.T) {
			d, dir, _ := setup(t)
			r, err := d.e.Open(d.ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			other := scopeProject(t, "other-project-marker")
			if _, err := d.e.Open(d.ctx, other); err != nil {
				t.Fatal(err)
			}
			unregistered := scopeProject(t, "unregistered-project-marker")
			head := exec.Command("git", "-C", unregistered, "rev-parse", "HEAD")
			before, err := head.Output()
			if err != nil {
				t.Fatal(err)
			}
			d.running = map[string]live{"assigned": {repo: r.ID, role: role}}
			for _, x := range []struct {
				tool, key, value string
			}{
				{"project_add", "source", unregistered},
				{"project_open", "project", other},
			} {
				c := ToolCall{Dir: dir, Client: x.tool, Session: "assigned", Tool: x.tool, Args: scopeArgs(t, x.key, x.value)}
				got := d.call(d.ctx, c)
				if !got.IsError {
					t.Errorf("%s escaped assigned project: %s", x.tool, got.Text)
				}
				scopeEvent(t, d, c.Client, c.Tool, true)
			}
			if in, err := d.e.Has(d.ctx, unregistered); err != nil || in {
				t.Errorf("unregistered project imported: %v, %v", in, err)
			}
			if _, err := os.Stat(filepath.Join(unregistered, "revlock.toml")); !os.IsNotExist(err) {
				t.Errorf("import wrote configuration: %v", err)
			}
			after, err := exec.Command("git", "-C", unregistered, "rev-parse", "HEAD").Output()
			if err != nil || string(after) != string(before) {
				t.Errorf("import committed in another project: before %s, after %s, err %v", before, after, err)
			}
			if _, ok := d.chosen.Load("assigned"); ok {
				t.Error("assigned session changed projects")
			}
			list := d.call(d.ctx, ToolCall{Dir: dir, Client: "list", Session: "assigned", Tool: "project_list", Args: json.RawMessage(`{}`)})
			if list.IsError || !strings.Contains(list.Text, dir) || strings.Contains(list.Text, other) {
				t.Errorf("assigned project list: %+v", list)
			}
			scopeEvent(t, d, "list", "project_list", false)
			// Even a stale choice and a supplied foreign working directory cannot
			// move an internal session away from its assigned repository.
			d.chosen.Store("assigned", other)
			opened, err := d.open(d.ctx, ToolCall{Dir: other, Session: "assigned"})
			if err != nil || opened.ID != r.ID {
				t.Errorf("foreign directory opened: %+v, %v", opened, err)
			}
		})
	}
}

func TestProjectToolsPermissionAndBootstrap(t *testing.T) {
	for _, tool := range []string{"project_add", "project_open"} {
		for _, rule := range []string{"allow", "deny", "approve", "reject"} {
			t.Run(tool+"/"+rule, func(t *testing.T) {
				d, _, _ := setup(t)
				target := scopeProject(t, "outside-project-marker")
				key := "source"
				if tool == "project_open" {
					key = "project"
					if _, err := d.e.Open(d.ctx, target); err != nil {
						t.Fatal(err)
					}
				}
				trustRule := rule
				if rule == "approve" || rule == "reject" {
					trustRule = "ask"
				}
				if err := d.e.EditTrust(func(tr *engine.Trust) error {
					tr.Rules["*"] = map[string]string{"write": trustRule}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				c := ToolCall{Dir: t.TempDir(), Client: "outside", Session: "outside", Tool: tool, Args: scopeArgs(t, key, target)}
				var got ToolResult
				if trustRule == "ask" {
					done := make(chan ToolResult, 1)
					go func() { done <- d.call(d.ctx, c) }()
					id := d.waitPending(t)
					var repo sql.NullString
					if err := d.e.DB.QueryRow(`SELECT repo_id FROM mcp_events WHERE id=?`, id).Scan(&repo); err != nil || repo.Valid {
						t.Errorf("bootstrap event should have no project: %+v, %v", repo, err)
					}
					if _, ok := d.chosen.Load(c.Session); ok {
						t.Error("project selected before approval")
					}
					if tool == "project_add" {
						if in, err := d.e.Has(d.ctx, target); err != nil || in {
							t.Errorf("import before approval: %v, %v", in, err)
						}
					}
					if err := d.resolve(id, rule == "approve", "fixture decision"); err != nil {
						t.Fatal(err)
					}
					got = <-done
				} else {
					got = d.call(d.ctx, c)
				}
				blocked := rule == "deny" || rule == "reject"
				if got.IsError != blocked {
					t.Errorf("%s returned %+v", rule, got)
				}
				if _, ok := d.chosen.Load(c.Session); ok == blocked {
					t.Errorf("project selection after %s: %v", rule, ok)
				}
				if tool == "project_add" {
					if in, err := d.e.Has(d.ctx, target); err != nil || in == blocked {
						t.Errorf("project registration after %s: %v, %v", rule, in, err)
					}
				}
				scopeEvent(t, d, c.Client, tool, blocked)
			})
		}
	}
}

func TestProjectToolsReadOnlyRuleDoesNotLeavePending(t *testing.T) {
	d, dir, _ := setup(t)
	r, err := d.e.Open(d.ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	d.running = map[string]live{"reader": {repo: r.ID, role: "ask"}}
	if err := d.e.EditTrust(func(tr *engine.Trust) error {
		tr.Rules["*"] = map[string]string{"write": "ask"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := d.call(d.ctx, ToolCall{Dir: dir, Client: "reader", Session: "reader", Tool: "project_add", Args: scopeArgs(t, "source", scopeProject(t, "not-imported"))})
	if !got.IsError || !strings.Contains(got.Text, "only look") {
		t.Fatalf("read-only role was not checked: %+v", got)
	}
	if p, err := d.pending(d.ctx); err != nil || len(p) != 0 {
		t.Fatalf("denied role left pending approval: %+v, %v", p, err)
	}
	scopeEvent(t, d, "reader", "project_add", true)
}

func TestProjectToolsListOutsideProjectIsLogged(t *testing.T) {
	d, _, _ := setup(t)
	got := d.call(d.ctx, ToolCall{Dir: t.TempDir(), Client: "outside-list", Session: "outside", Tool: "project_list", Args: json.RawMessage(`{}`)})
	if got.IsError {
		t.Fatal(got.Text)
	}
	scopeEvent(t, d, "outside-list", "project_list", false)
}

func TestProjectToolsKeepAssignedSnapshot(t *testing.T) {
	d, dir, _ := setup(t)
	defer d.quiet()
	r, err := d.e.Open(d.ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	fake(t, untilTold)
	a, err := d.start(r, job{title: "Look at the assigned snapshot", role: "ask", by: "person"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(d.e.Home, "work", "look-"+a.ID)
	other := scopeProject(t, "not-assigned")
	d.chosen.Store(a.ID, other)
	got, err := d.open(d.ctx, ToolCall{Dir: other, Session: a.ID})
	if err != nil || got.ID != r.ID || got.Path != snapshot {
		t.Fatalf("lost assigned snapshot: %+v, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(snapshot, "told"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	d.ended(t, r, a.ID)
}

func TestProjectToolsDeniedInsideProject(t *testing.T) {
	for _, tool := range []string{"project_add", "project_open"} {
		t.Run(tool, func(t *testing.T) {
			d, dir, _ := setup(t)
			r, err := d.e.Open(d.ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			target := scopeProject(t, "not-selected")
			key := "source"
			if tool == "project_open" {
				key = "project"
				if _, err := d.e.Open(d.ctx, target); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.e.EditTrust(func(tr *engine.Trust) error {
				tr.Rules["*"] = map[string]string{"write": "deny"}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			c := ToolCall{Dir: dir, Client: "inside", Session: "inside", Tool: tool, Args: scopeArgs(t, key, target)}
			got := d.call(d.ctx, c)
			if !got.IsError || !strings.Contains(got.Text, "does not allow") {
				t.Errorf("project permission not checked: %+v", got)
			}
			scopeEvent(t, d, c.Client, tool, true)
			var repo string
			if err := d.e.DB.QueryRow(`SELECT repo_id FROM mcp_events WHERE client=?`, c.Client).Scan(&repo); err != nil || repo != r.ID {
				t.Errorf("event not scoped to caller project: %q, %v", repo, err)
			}
			if _, ok := d.chosen.Load(c.Session); ok {
				t.Fatal("deny still selected a project")
			}
		})
	}
}
