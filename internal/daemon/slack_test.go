package daemon

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSlack(t *testing.T) {
	d, _, _ := setup(t)
	old, got := tellChannel, make(chan string, 9)
	tellChannel = func(_ context.Context, to string, b []byte) error { got <- to + " " + string(b); return nil }
	defer func() { tellChannel = old }()
	for _, bad := range []string{"http://hooks.slack.com/services/T0/B0/abcdefghijklmnopqrst", "https://hooks.slack.com.evil.io/services/T0/B0/abcdefghijklmnopqrst", "https://127.0.0.1/x", "https://hooks.slack.com/services/../../x?y=abcdefghijklmnopqrst"} {
		if d.slack(bad, "a", "b") == nil {
			t.Errorf("%s was taken", bad)
		}
	}
	d.notify("shop", "nobody asked", "issues")
	ok := "https://hooks.slack.com/services/" + "T00000000/B00000000/abcdefghijklmnopqrstuvwx" // made up, and in two parts so that GitHub does not take it for a real one
	if err := d.editPushing(func(p *pushing) error { p.Slack = ok; return nil }); err != nil {
		t.Fatal(err)
	}
	next := func() string {
		select {
		case s := <-got:
			return s
		case <-time.After(3 * time.Second):
			t.Fatal("no message")
			return ""
		}
	}
	d.notify("shop", "<!channel> broke & burned", "issues")
	if s := next(); !strings.HasPrefix(s, ok) || strings.Contains(s, "<!channel>") || strings.Contains(s, "nobody") || !strings.Contains(s, "burned") {
		t.Fatal(s)
	}
	d.news("shop", "done", "team")
	if s := next(); !strings.Contains(s, "done") {
		t.Fatal(s)
	}
	select {
	case s := <-got:
		t.Fatal("twice: " + s)
	case <-time.After(100 * time.Millisecond):
	}
}
