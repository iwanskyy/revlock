package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestOutside(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	for _, h := range []string{"-oProxyCommand=touch x", "a b", "x;y"} {
		if err := e.LookAtServer(ctx, r, h); err == nil || !strings.Contains(err.Error(), "after ssh") {
			t.Error(h, err)
		}
	}
	if err := e.sawServer(ctx, r, "web", []byte("@@ os\nID=debian\nVERSION_ID=12\n@@ ports\nL 0 1 *:6379 *:*\n@@ ssh\nPermitRootLogin yes\n@@ end\n")); err != nil {
		t.Fatal(err)
	}
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch s := strings.Join(args, " "); {
		case strings.HasPrefix(s, "sts"):
			return []byte(`{"Account":"1"}`), nil
		case strings.HasPrefix(s, "iam get-account-summary"):
			return []byte(`{"SummaryMap":{"AccountMFAEnabled":0}}`), nil
		}
		return nil, errors.New("AccessDenied")
	}
	if err := e.lookAtCloud(ctx, r, "aws", run); err != nil {
		t.Fatal(err)
	}
	x := must[*Dangers](t)(e.Dangers(ctx, r))
	if x.Cloud == nil || x.Server == nil || len(x.Cloud.Refused) == 0 || len(x.List) != 3 {
		t.Fatalf("%+v", x)
	}
	s := must[*WaysIn](t)(e.WaysIn(ctx, r)).Text()
	for _, w := range []string{goalCloud, goalData, goalServer} {
		if !strings.Contains(s, w) {
			t.Error(w, "is missing in\n", s)
		}
	}
	if err := e.LookAtCloud(ctx, r, ""); err != nil || must[*Dangers](t)(e.Dangers(ctx, r)).Cloud != nil {
		t.Error("it is not forgotten", err)
	}
}
