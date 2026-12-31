package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStartingOneTooMany(t *testing.T) {
	d, dir, _ := setup(t)
	ctx := context.Background()
	r, err := d.e.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	h := d.guard(d.ui())
	call := func(path string, body any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		q := httptest.NewRequest("POST", "http://127.0.0.1:7777/api"+path, bytes.NewReader(b))
		q.Header.Set("Content-Type", "application/json")
		q.Header.Set("Cookie", "revlock="+d.token)
		q.Header.Set("X-Revlock-UI", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, q)
		var v map[string]any
		json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, v
	}
	d.e.SetLimit(1)
	a, b := d.issue(t, r, "One"), d.issue(t, r, "Two")
	base := "/repos/" + r.ID
	if c, v := call(base+"/issues/"+a+"/start", map[string]any{}); c != http.StatusOK {
		t.Fatal(c, v)
	}
	c, v := call(base+"/issues/"+b+"/start", map[string]any{})
	full, _ := v["full"].(map[string]any)
	if c == http.StatusOK || full == nil || len(full["open"].([]any)) != 1 {
		t.Fatal(c, v)
	}
	if c, v := call(base+"/away", map[string]any{"kind": "issue", "id": a}); c != http.StatusOK {
		t.Fatal(c, v)
	}
	if c, v := call(base+"/issues/"+b+"/start", map[string]any{}); c != http.StatusOK {
		t.Fatal(c, v)
	}
	if c, _ := call(base+"/away", map[string]any{"kind": "issue", "id": a, "back": true}); c == http.StatusOK {
		t.Fatal("there is no room for it")
	}
	if c, v := call(base+"/away", map[string]any{"kind": "issue", "id": a, "back": true, "anyway": true}); c != http.StatusOK {
		t.Fatal(c, v)
	}
	if f, _ := d.e.Focus(ctx, r.ID); len(f.Open) != 2 || len(f.Away) != 0 {
		t.Fatalf("%+v", f)
	}
	if c, v := call("/thoughts", map[string]any{"text": "a longer thought", "repo": r.ID}); c != http.StatusOK || v["repo"] != r.ID {
		t.Fatal("with one project there is nothing to ask", c, v)
	}
}

func TestNewsWaitsForItsHour(t *testing.T) {
	d, _, _ := setup(t)
	count := func() int {
		l, err := d.e.DB.Rows(d.ctx, `SELECT id FROM bundled`)
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	d.news("shop", "done", "team")
	if count() != 0 {
		t.Fatal("nobody asked for messages")
	}
	d.bundle("shop", "done", "team")
	now := time.Now()
	d.setCalm(false, 17)
	day := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location())
	d.e.DB.Exec(`UPDATE bundled SET at=?`, day.Unix())
	if d.daily(day.Add(4 * time.Hour)); count() != 1 {
		t.Fatal("it came too early")
	}
	if d.daily(day.Add(6 * time.Hour)); count() != 0 {
		t.Fatal("it did not come")
	}
	if err := d.setCalm(false, 24); err == nil {
		t.Fatal("there is no such hour")
	}
}
