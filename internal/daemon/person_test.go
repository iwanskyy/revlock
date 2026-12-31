package daemon

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"revlock/internal/engine"
)

func post(d *Daemon, h http.Handler, web, path string, in any) (int, map[string]any) {
	b, _ := json.Marshal(in)
	r := httptest.NewRequest("POST", path, bytes.NewReader(b))
	r.Header.Set("X-Revlock-Web", web)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// An agent that runs as the same user can reach every socket and every token. None of it may replace the person.
func TestAgentCannotApproveItself(t *testing.T) {
	d, dir, live := setup(t)
	ctx := context.Background()
	if r := d.call(ctx, ToolCall{Dir: dir, Client: "a", Tool: "ci_run"}); r.IsError {
		t.Fatal(r.Text)
	}
	t.Setenv("REVLOCK_TEST_PERSON", "no")
	done := make(chan ToolResult, 1)
	go func() {
		done <- d.call(ctx, ToolCall{Dir: dir, Client: "a", Tool: "release_ship", Args: json.RawMessage(`{"version":"v1.0.0","target":"prod"}`)})
	}()
	id := d.waitPending(t)
	if c, _ := post(d, d.ipc(), "", "/approve", approvalBody{ID: id, Approved: true}); c == 200 {
		t.Fatal("approved through the socket")
	}
	if c, _ := post(d, d.ui(), "", "/api/mcp/approvals/"+id, approvalBody{Approved: true}); c == 200 {
		t.Fatal("approved through the page")
	}
	if c, _ := post(d, d.agentIPC(), "", "/approve", approvalBody{ID: id, Approved: true}); c != 404 {
		t.Fatal("the agents' socket answers more than tools")
	}
	r, _ := d.e.Open(ctx, dir)
	for path, b := range map[string]any{
		"/releases/ship": map[string]string{"version": "v1.0.0", "target": "prod"}, "/prefs": map[string]bool{"autoland": true},
		"/invite": nil, "/trust/allow": map[string]any{"what": []string{"secret x:1"}},
	} {
		if c, _ := post(d, d.ui(), "", "/api/repos/"+r.ID+path, b); c == 200 {
			t.Fatal(path, "went through without a person")
		}
	}
	if _, err := os.Stat(live); err == nil {
		t.Fatal("deployed")
	}
	if c, _ := post(d, d.ipc(), "", "/approve", approvalBody{ID: id}); c != 200 {
		t.Fatal("saying no must always work")
	}
	if x := <-done; !x.IsError {
		t.Fatal(x.Text)
	}
}

func TestPasskey(t *testing.T) {
	CloudHost = "revlock.app"
	d, dir, _ := setup(t)
	r, _ := d.e.Open(context.Background(), dir)
	h := d.ui()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	client := func(kind, ch, origin string) []byte {
		b, _ := json.Marshal(map[string]string{"type": kind, "challenge": ch, "origin": origin})
		return b
	}
	c, x := post(d, h, "w1", "/api/passkeys/new", map[string]string{"name": "Phone"})
	if c != 200 {
		t.Fatal(x)
	}
	add := map[string]any{"challenge": x["challenge"], "id": "k1", "client": client("webauthn.create", x["challenge"].(string), "https://revlock.app"), "key": pub}
	if c, x := post(d, h, "w2", "/api/passkeys/add", add); c == 200 {
		t.Fatal("another browser used the question", x)
	}
	_, x = post(d, h, "w1", "/api/passkeys/new", map[string]string{"name": "Phone"})
	add["challenge"], add["client"] = x["challenge"], client("webauthn.create", x["challenge"].(string), "https://revlock.app")
	if c, x := post(d, h, "w1", "/api/passkeys/add", add); c != 200 {
		t.Fatal(x)
	}
	t.Setenv("REVLOCK_TEST_PERSON", "no") // from here on only the passkey can say yes
	n := uint32(0)
	sign := func(ch, origin string, flags byte) map[string]any {
		n++
		id := sha256.Sum256([]byte("revlock.app"))
		auth := binary.BigEndian.AppendUint32(append(id[:], flags), n)
		cl := client("webauthn.get", ch, origin)
		hc := sha256.Sum256(cl)
		sum := sha256.Sum256(append(append([]byte{}, auth...), hc[:]...))
		sig, _ := ecdsa.SignASN1(rand.Reader, key, sum[:])
		return map[string]any{"challenge": ch, "id": "k1", "client": cl, "auth": auth, "sig": sig}
	}
	path := "/api/repos/" + r.ID + "/prefs"
	ask := func() string {
		t.Helper()
		c, x := post(d, h, "w1", path, engine.Prefs{Autoland: true})
		if c == 200 {
			t.Fatal("went through without the passkey")
		}
		return x["confirm"].(map[string]any)["challenge"].(string)
	}
	if c, _ := post(d, h, "w1", "/api/confirm", sign(ask(), "https://evil.example", 5)); c == 200 {
		t.Fatal("signature for another site counted")
	}
	if c, _ := post(d, h, "w1", "/api/confirm", sign(ask(), "https://revlock.app", 1)); c == 200 {
		t.Fatal("counted without a fingerprint")
	}
	s := sign(ask(), "https://revlock.app", 5)
	if c, x := post(d, h, "w1", "/api/confirm", s); c != 200 {
		t.Fatal(x)
	}
	if c, _ := post(d, h, "w1", "/api/confirm", s); c == 200 {
		t.Fatal("the same answer counted twice")
	}
	if c, x := post(d, h, "w1", "/api/repos/"+r.ID+"/invite", nil); c == 200 {
		t.Fatal("an answer to one question opened another", x)
	}
	if c, x := post(d, h, "w1", path, engine.Prefs{Autoland: true}); c != 200 {
		t.Fatal(x)
	}
	post(d, h, "w1", path, engine.Prefs{})
	ask() // used once
	if c, _ := post(d, h, "", path, engine.Prefs{Autoland: true}); c == 200 {
		t.Fatal("the page on this computer needs Touch ID")
	}
}

func TestRulesAndLog(t *testing.T) {
	d, dir, _ := setup(t)
	ctx := context.Background()
	call := func(client string) ToolResult {
		return d.call(ctx, ToolCall{Dir: dir, Client: client, Tool: "issue_create", Args: json.RawMessage(`{"title":"x"}`)})
	}
	if x := call("claude-code 2.1"); x.IsError {
		t.Fatal(x.Text)
	}
	h := d.ui()
	set := func(agent, rule string) int {
		c, _ := post(d, h, "", "/api/rules", map[string]string{"agent": agent, "kind": "notes", "rule": rule})
		return c
	}
	if set("claude-code", "deny") != 200 || !call("claude-code 2.1").IsError || call("codex").IsError {
		t.Fatal("the rule for one agent is wrong")
	}
	t.Setenv("REVLOCK_TEST_PERSON", "no")
	if set("claude-code", "allow") == 200 {
		t.Fatal("loosened without a person")
	}
	if set("*", "deny") != 200 || !call("codex").IsError {
		t.Fatal("the rule for everyone is ignored")
	}
	if c, err := d.e.CheckAudit(ctx); err != nil || !c.OK || c.Rows < 4 {
		t.Fatal(c, err)
	}
	for _, q := range []string{
		`UPDATE audit SET what='{}' WHERE seq=2`, `DELETE FROM audit WHERE seq=2`, `DELETE FROM audit WHERE seq=(SELECT MAX(seq) FROM audit)`, `DELETE FROM audit`,
	} {
		d.e.DB.Exec(`CREATE TABLE keep AS SELECT * FROM audit`)
		if _, err := d.e.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
		if c, _ := d.e.CheckAudit(ctx); c.OK {
			t.Error("not noticed:", q)
		}
		d.e.DB.Exec(`DELETE FROM audit`)
		d.e.DB.Exec(`INSERT INTO audit SELECT * FROM keep`)
		d.e.DB.Exec(`DROP TABLE keep`)
	}
	// A file that some other program wrote is refused, and nothing is allowed because of it.
	p := filepath.Join(d.e.Home, "trust.json")
	os.WriteFile(p, []byte(`{"rules":{}}`), 0o600)
	if x := call("codex"); !x.IsError || strings.Contains(x.Text, "REV-") {
		t.Fatal("a forged file counted:", x.Text)
	}
}
