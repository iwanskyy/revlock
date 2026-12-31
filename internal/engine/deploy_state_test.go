package engine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type deployPublisher func(string, any)

func (p deployPublisher) Publish(event string, value any) { p(event, value) }

// The helper is a separate CLI process sharing the same REVLOCK_HOME, not
// another goroutine or an Engine with a different database.
func TestDeployProcessHelper(t *testing.T) {
	mode := os.Getenv("REVLOCK_DEPLOY_HELPER")
	if mode == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	e := must[*Engine](t)(New(nil))
	defer e.DB.Close()
	r := must[*Repo](t)(e.Open(ctx, os.Getenv("REVLOCK_DEPLOY_REPO")))
	e.Pub = deployPublisher(func(event string, value any) {
		if event != "release.status" || value.(map[string]any)["status"] != "healthy" {
			return
		}
		switch mode {
		case "crash":
			// No deferred cleanup: simulate death immediately after healthy is
			// recorded, before Ship/Rollback can do any post-deploy work.
			os.Exit(42)
		case "pause":
			ready := os.Getenv("REVLOCK_DEPLOY_READY")
			if err := os.WriteFile(ready, nil, 0o600); err != nil {
				panic(err)
			}
			for {
				if _, err := os.Stat(ready + ".continue"); err == nil {
					break
				}
				select {
				case <-ctx.Done():
					panic(ctx.Err())
				case <-time.After(10 * time.Millisecond):
				}
			}
		}
	})
	if started := os.Getenv("REVLOCK_DEPLOY_STARTED"); started != "" {
		if err := os.WriteFile(started, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var res *ReleaseResult
	var err error
	if os.Getenv("REVLOCK_DEPLOY_ACTION") == "rollback" {
		res, err = e.Rollback(ctx, r, "prod", "", "")
	} else {
		res, err = e.Ship(ctx, r, os.Getenv("REVLOCK_DEPLOY_VERSION"), "prod", "")
	}
	if err != nil || res.Status != "healthy" {
		t.Fatalf("deploy: %+v, %v", res, err)
	}
}

type deployProcess struct {
	cmd    *exec.Cmd
	output bytes.Buffer
	done   chan struct{}
	err    error
}

func startDeployProcess(t *testing.T, r *Repo, version, mode, ready, action string) *deployProcess {
	t.Helper()
	p := &deployProcess{done: make(chan struct{})}
	p.cmd = exec.Command(os.Args[0], "-test.run=^TestDeployProcessHelper$", "-test.v")
	p.cmd.Env = append(os.Environ(), "REVLOCK_DEPLOY_HELPER="+mode,
		"REVLOCK_DEPLOY_REPO="+r.Path, "REVLOCK_DEPLOY_VERSION="+version,
		"REVLOCK_DEPLOY_READY="+ready, "REVLOCK_DEPLOY_STARTED="+ready+".started",
		"REVLOCK_DEPLOY_ACTION="+action)
	p.cmd.Stdout, p.cmd.Stderr = &p.output, &p.output
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		p.cmd.Process.Kill()
		<-p.done
	})
	return p
}

func waitDeployProcess(t *testing.T, p *deployProcess, code int) {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(25 * time.Second):
		t.Fatal("deploy process did not finish")
	}
	got := 0
	if p.err != nil {
		if exit, ok := p.err.(*exec.ExitError); ok {
			got = exit.ExitCode()
		} else {
			t.Fatalf("deploy helper: %v", p.err)
		}
	}
	if got != code {
		t.Fatalf("deploy helper exit=%d, want=%d:\n%s", got, code, p.output.String())
	}
}

func waitDeployFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("deploy helper did not create %s", path)
}

func checkedDeployProject(t *testing.T) (*Engine, *Repo, string) {
	t.Helper()
	e := machine(t)
	dir, url := liveServer(t)
	r := project(t, e, "", fmt.Sprintf(deployCfg, dir, url))
	must[*RunResult](t)(e.Check(context.Background(), r, "cli", nil, nil))
	return e, r, dir
}

func TestAuditDeployCrashFinalization(t *testing.T) {
	ctx := context.Background()
	e, r, dir := checkedDeployProject(t)
	must[*ReleaseResult](t)(e.Ship(ctx, r, "v1.0.0", "prod", ""))
	commit(t, r, "good two\n")
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	p := startDeployProcess(t, r, "v1.1.0", "crash", filepath.Join(t.TempDir(), "ready"), "ship")
	waitDeployProcess(t, p, 42)
	e.DB.Close()
	fresh := must[*Engine](t)(New(nil))
	defer fresh.DB.Close()
	rr := must[*Repo](t)(fresh.Open(ctx, r.Path))
	env := fresh.Environment(ctx, rr, "prod")
	versions := must[map[string]Version](t)(fresh.versions(ctx, rr))
	live := must[[]byte](t)(os.ReadFile(filepath.Join(dir, "live")))
	t.Logf("restart: live=%q active=%s previous=%s versions=%d", live, env.Active, env.Previous, len(versions))
	if string(live) != "good two\n" || env.Active != "v1.1.0" || env.Previous != "v1.0.0" || versions["v1.1.0"].Commit == "" {
		t.Fatalf("healthy deploy lost its state: %+v, versions=%v", env, versions)
	}
	if target := must[string](t)(fresh.RollbackTarget(ctx, rr, "prod", "")); target != "v1.0.0" {
		t.Fatalf("rollback target=%s", target)
	}
	must[*ReleaseResult](t)(fresh.Rollback(ctx, rr, "prod", "", "after interrupted ship"))
	if live := must[[]byte](t)(os.ReadFile(filepath.Join(dir, "live"))); string(live) != "good one\n" {
		t.Fatalf("rollback deployed %q", live)
	}
}

func TestAuditConcurrentDeployFinalization(t *testing.T) {
	ctx := context.Background()
	e, r, dir := checkedDeployProject(t)
	ready := filepath.Join(t.TempDir(), "first")
	first := startDeployProcess(t, r, "v1.0.0", "pause", ready, "ship")
	waitDeployFile(t, ready)
	commit(t, r, "good two\n")
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	secondReady := filepath.Join(t.TempDir(), "second")
	second := startDeployProcess(t, r, "v1.1.0", "normal", secondReady, "ship")
	waitDeployFile(t, secondReady+".started")
	select {
	case <-second.done:
		// Main releases the only lock at healthy, so process two completes
		// before process one can (incorrectly) overwrite its environment.
		t.Errorf("second deploy finished while the first was still finalizing")
	case <-time.After(300 * time.Millisecond):
	}
	if err := os.WriteFile(ready+".continue", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitDeployProcess(t, first, 0)
	waitDeployProcess(t, second, 0)
	env := e.Environment(ctx, r, "prod")
	live := must[[]byte](t)(os.ReadFile(filepath.Join(dir, "live")))
	log := must[[]byte](t)(os.ReadFile(filepath.Join(dir, "log")))
	t.Logf("deployment order=%q live=%q active=%s previous=%s", log, live, env.Active, env.Previous)
	if string(log) != "ship v1.0.0\nship v1.1.0\n" || string(live) != "good two\n" || env.Active != "v1.1.0" || env.Previous != "v1.0.0" {
		t.Fatalf("deploy order and recorded state disagree: %+v", env)
	}
	if target := must[string](t)(e.RollbackTarget(ctx, r, "prod", "")); target != "v1.0.0" {
		t.Fatalf("rollback target=%s", target)
	}
}

func TestRollbackCrashFinalization(t *testing.T) {
	ctx := context.Background()
	e, r, dir := checkedDeployProject(t)
	must[*ReleaseResult](t)(e.Ship(ctx, r, "v1.0.0", "prod", ""))
	commit(t, r, "good two\n")
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	must[*ReleaseResult](t)(e.Ship(ctx, r, "v1.1.0", "prod", ""))
	p := startDeployProcess(t, r, "", "crash", filepath.Join(t.TempDir(), "ready"), "rollback")
	waitDeployProcess(t, p, 42)
	fresh := must[*Engine](t)(New(nil))
	defer fresh.DB.Close()
	env := fresh.Environment(ctx, r, "prod")
	live := must[[]byte](t)(os.ReadFile(filepath.Join(dir, "live")))
	if string(live) != "good one\n" || env.Active != "v1.0.0" || env.Previous != "" {
		t.Fatalf("rollback died with stale environment: live=%q environment=%+v", live, env)
	}
	var status string
	if err := fresh.DB.QueryRow(`SELECT status FROM releases WHERE repo_id=? AND version='v1.1.0' AND action='ship'`, r.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "rolled_back" {
		t.Fatalf("superseded release status=%s", status)
	}
}

func TestDeployFinalizationIsAtomic(t *testing.T) {
	ctx := context.Background()
	e, r, _ := checkedDeployProject(t)
	must[*ReleaseResult](t)(e.Ship(ctx, r, "v1.0.0", "prod", ""))
	commit(t, r, "good two\n")
	must[*RunResult](t)(e.Check(ctx, r, "cli", nil, nil))
	// A write failure after the deploy must not expose a healthy release
	// with missing or partial version/environment metadata.
	if _, err := e.DB.Exec(`CREATE TRIGGER fail_environment BEFORE INSERT ON environments
		BEGIN SELECT RAISE(ABORT, 'injected finalization failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Ship(ctx, r, "v1.1.0", "prod", ""); err == nil || !strings.Contains(err.Error(), "injected finalization failure") {
		t.Fatalf("expected finalization failure, got %v", err)
	}
	var status string
	if err := e.DB.QueryRow(`SELECT status FROM releases WHERE repo_id=? AND version='v1.1.0'`, r.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	versions := must[map[string]Version](t)(e.versions(ctx, r))
	if status != "deploying" || versions["v1.1.0"].Commit != "" || e.Environment(ctx, r, "prod").Active != "v1.0.0" {
		t.Fatalf("partial finalization: release=%s versions=%v environment=%+v", status, versions, e.Environment(ctx, r, "prod"))
	}
}

func TestDeployWaitRespectsCancellation(t *testing.T) {
	e, r, dir := checkedDeployProject(t)
	ready := filepath.Join(t.TempDir(), "first")
	first := startDeployProcess(t, r, "v1.0.0", "pause", ready, "ship")
	waitDeployFile(t, ready)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := e.Ship(ctx, r, "v1.1.0", "prod", ""); err != context.DeadlineExceeded {
		t.Errorf("waiting deploy must honor cancellation, got %v", err)
	}
	if err := os.WriteFile(ready+".continue", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitDeployProcess(t, first, 0)
	log := must[[]byte](t)(os.ReadFile(filepath.Join(dir, "log")))
	if string(log) != "ship v1.0.0\n" {
		t.Fatalf("canceled waiter ran a deployment: %q", log)
	}
}
