package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"revlock/internal/netgate"
	"revlock/internal/sys"
)

// Site is the project's own web page, running in a check container. The browser on this computer sees that page through a
// proxy that leads nowhere else, so the code in it reaches neither the internet nor other programs here.
type Site struct {
	mux   *netgate.Mux
	front net.Listener
	ends  []func()
}

const siteHost = "app.localhost"

var ErrNoBrowser = errors.New("there is no Chrome, Chromium, Edge or Brave on this computer")

func browser() string {
	for _, p := range []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	for _, n := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func Preview(ctx context.Context, sb Sandbox, command string, port int) (*Site, error) {
	c, ok := sb.(*container)
	if !ok {
		return nil, errors.New("pictures need the checks to run in a container")
	}
	if browser() == "" {
		return nil, ErrNoBrowser
	}
	if err := c.helper(ctx); err != nil {
		return nil, err
	}
	s := &Site{}
	rctx, stop := context.WithCancel(ctx)
	s.ends = append(s.ends, stop)
	var say lastWords
	gone := make(chan error, 1)
	go func() {
		code, err := c.Exec(rctx, command, &say)
		if err == nil {
			err = fmt.Errorf("the site ended with %d: %s", code, strings.TrimSpace(say.String()))
		}
		gone <- err
	}()
	cmd := exec.Command(c.bin, "exec", "-i", c.name, "/"+helper, "to", strconv.Itoa(port))
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		s.Close()
		return nil, err
	}
	s.ends = append(s.ends, func() { in.Close(); cmd.Process.Kill(); cmd.Wait() })
	s.mux = netgate.New(out, in)
	cl := &http.Client{Transport: s.transport(), Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for end := time.Now().Add(90 * time.Second); ; {
		resp, err := cl.Get("http://" + siteHost + "/")
		if err == nil {
			resp.Body.Close()
			break
		}
		select {
		case err := <-gone:
			s.Close()
			return nil, err
		case <-ctx.Done():
			s.Close()
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
		if time.Now().After(end) {
			s.Close()
			return nil, fmt.Errorf("the site did not answer on port %d within 90 seconds. %s", port, strings.TrimSpace(say.String()))
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.Close()
		return nil, err
	}
	s.front = l
	t := s.transport()
	go (&http.Server{ReadHeaderTimeout: 20 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect || r.URL.Hostname() != siteHost || r.URL.Port() != "" && r.URL.Port() != "80" {
			http.Error(w, "closed", http.StatusForbidden)
			return
		}
		q := r.Clone(r.Context())
		q.RequestURI = ""
		q.Header.Del("Proxy-Connection")
		resp, err := t.RoundTrip(q)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	})}).Serve(l)
	return s, nil
}

func (s *Site) transport() *http.Transport {
	return &http.Transport{DisableCompression: true, MaxConnsPerHost: 12, DialContext: func(context.Context, string, string) (net.Conn, error) { return s.mux.Open() }}
}

func (s *Site) Close() {
	if s.front != nil {
		s.front.Close()
	}
	for i := len(s.ends) - 1; i >= 0; i-- {
		s.ends[i]()
	}
}

// Has says whether the site answers for a page with something else than "not there".
func (s *Site) Has(page string) bool {
	c := &http.Client{Transport: s.transport(), Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get("http://" + siteHost + page)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusGone
}

// Shot takes a picture of one page with a browser that knows nothing of the person: no profile, no cookies.
func (s *Site) Shot(ctx context.Context, page, dir string) ([]byte, error) {
	if !strings.HasPrefix(page, "/") || strings.ContainsAny(page, " \n\t") {
		return nil, errors.New("the page must be a path that starts with /")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	png := filepath.Join(dir, "page.png")
	cmd := exec.CommandContext(ctx, browser(), "--headless=new", "--disable-gpu", "--hide-scrollbars", "--no-first-run", "--no-default-browser-check", "--disable-extensions",
		"--disable-background-networking", "--disable-sync", "--mute-audio", "--use-mock-keychain", "--password-store=basic", "--user-data-dir="+filepath.Join(dir, "profile"),
		"--proxy-server=http://"+s.front.Addr().String(), "--proxy-bypass-list=<-loopback>", "--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--window-size=1280,800", "--virtual-time-budget=6000", "--screenshot="+png, "http://"+siteHost+page)
	sys.Group(cmd)
	cmd.WaitDelay = 3 * time.Second
	var say lastWords
	cmd.Stderr = &say
	err := cmd.Run()
	b, rerr := os.ReadFile(png)
	if rerr != nil || !bytes.HasPrefix(b, []byte("\x89PNG")) {
		if err == nil {
			err = errors.New("the browser made none")
		}
		return nil, fmt.Errorf("%w. %s", err, strings.TrimSpace(say.String()))
	}
	if len(b) > 6<<20 {
		return nil, errors.New("the picture is too big")
	}
	return b, nil
}

type lastWords struct{ b []byte }

func (l *lastWords) Write(p []byte) (int, error) {
	l.b = append(l.b, p...)
	if n := len(l.b); n > 800 {
		l.b = append([]byte(nil), l.b[n-800:]...)
	}
	return len(p), nil
}
func (l *lastWords) String() string { return strings.ToValidUTF8(StripANSI(string(l.b)), "") }
