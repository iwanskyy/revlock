package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"revlock/internal/daemon"
	"revlock/internal/sys"
)

func ipc(ctx context.Context, home, method, path string, in, out any) error {
	return ipcAt(ctx, daemon.Socket(home), method, path, in, out)
}

func ipcAt(ctx context.Context, sock, method, path string, in, out any) error {
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", sock)
	}}}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://daemon"+path, body)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		var x struct{ Error string }
		json.Unmarshal(b, &x)
		if x.Error == "" {
			x.Error = resp.Status
		}
		return errors.New(x.Error)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

var ensureMu sync.Mutex

// ensureDaemon starts the background process on first use and replaces one left over from an older version.
func ensureDaemon(ctx context.Context, home string) (*daemon.Info, error) {
	ensureMu.Lock()
	defer ensureMu.Unlock()
	var i daemon.Info
	if ipc(ctx, home, "GET", "/info", nil, &i) == nil {
		if i.Version == version {
			return &i, nil
		}
		var waiting []any
		ipc(ctx, home, "GET", "/pending", nil, &waiting)
		if len(waiting) > 0 {
			return &i, nil
		}
		ipc(ctx, home, "POST", "/stop", nil, nil)
		time.Sleep(300 * time.Millisecond)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	lp := filepath.Join(home, "daemon.log")
	lf, err := os.OpenFile(lp, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer lf.Close()
	cmd := exec.Command(exe, "daemon")
	cmd.Dir, cmd.Stdout, cmd.Stderr = home, lf, lf
	sys.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go cmd.Wait()
	for n := 0; n < 100; n++ {
		time.Sleep(50 * time.Millisecond)
		if ipc(ctx, home, "GET", "/info", nil, &i) == nil {
			return &i, nil
		}
	}
	return nil, fmt.Errorf("the daemon did not start, see %s", lp)
}

// forwarder prints progress in the terminal and passes events on to an open UI, if there is one.
type forwarder struct {
	home                    string
	ch                      chan map[string]any
	done                    chan struct{}
	verbose, steps, deploys bool
}

func newForwarder(home string) *forwarder {
	f := &forwarder{home: home, ch: make(chan map[string]any, 4096), done: make(chan struct{})}
	go func() {
		defer close(f.done)
		for x := range f.ch {
			batch := []map[string]any{x}
			time.Sleep(20 * time.Millisecond)
			for more := true; more && len(batch) < 500; {
				select {
				case y, ok := <-f.ch:
					if more = ok; ok {
						batch = append(batch, y)
					}
				default:
					more = false
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			ipc(ctx, home, "POST", "/publish", batch, nil)
			cancel()
		}
	}()
	return f
}

func (f *forwarder) close() { close(f.ch); <-f.done }

func (f *forwarder) Publish(ev string, data any) {
	switch d := data.(type) {
	case map[string]string:
		if ev == "ci.log" && f.verbose {
			fmt.Println(dim(d["step"]+" | ") + d["line"])
		}
	case map[string]any:
		if ev == "ci.step" && f.steps && d["status"] != "running" {
			fmt.Printf("%-8s %-16s %s\n", state(d["status"].(string)), d["step"], dim(fmt.Sprintf("%.1fs", float64(d["duration_ms"].(int64))/1000)))
		}
		if l, _ := d["line"].(string); ev == "release.status" && f.deploys && l != "" {
			fmt.Println(dim("| ") + l)
		}
	}
	select {
	case f.ch <- map[string]any{"event": ev, "data": data}:
	default:
	}
}
