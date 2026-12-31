package netgate

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// Packages are the registries that package managers read from. Code hosts are left out on purpose: they take uploads,
// and stolen code or keys have been sent there.
var Packages = []string{
	"proxy.golang.org", "sum.golang.org",
	"registry.npmjs.org", "registry.yarnpkg.com", "repo.yarnpkg.com",
	"pypi.org", "files.pythonhosted.org",
	"index.crates.io", "static.crates.io", "crates.io",
	"rubygems.org", "index.rubygems.org",
	"repo.maven.apache.org", "repo1.maven.org", "plugins.gradle.org", "services.gradle.org",
	"repo.packagist.org", "api.nuget.org", "hex.pm", "repo.hex.pm", "builds.hex.pm",
	"dl-cdn.alpinelinux.org", "cdn.alpinelinux.org", "deb.debian.org", "security.debian.org", "archive.ubuntu.com", "security.ubuntu.com", "ports.ubuntu.com",
}

// GoProxy is what Go is told to load modules from. Go's own service keeps large modules in a storage service where anyone can
// have a bucket, so that service is not on the list. Instead, this side fetches them, from Go's bucket and nothing else.
const GoProxy = "http://go.revlock.invalid,direct"

const goStore = "https://storage.googleapis.com/proxy-golang-org-prod/"

func (p *Proxy) module(w http.ResponseWriter, r *http.Request, c *http.Client) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || r.URL.RawQuery != "" {
		http.Error(w, "modules can only be read", http.StatusForbidden)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, "https://proxy.golang.org"+r.URL.EscapedPath(), nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	resp, err := c.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, k := range []string{"Content-Type", "Content-Length", "Etag", "Last-Modified"} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

func goRedirect(r *http.Request, via []*http.Request) error {
	if u := r.URL.String(); len(via) > 5 || strings.Contains(r.URL.Path, "..") || !strings.HasPrefix(u, goStore) && !strings.HasPrefix(u, "https://proxy.golang.org/") {
		return ErrNotAllowed
	}
	return nil
}

// Match reports whether host is on the list. "*.example.com" covers every name under example.com.
func Match(list []string, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, a := range list {
		a = strings.ToLower(a)
		if a == host || strings.HasPrefix(a, "*.") && strings.HasSuffix(host, a[1:]) {
			return true
		}
	}
	return false
}

// Proxy lets HTTP and HTTPS through to allowed hosts on ports 80 and 443.
type Proxy struct {
	Allow   []string
	Blocked func(host string) // told once per host
	mu      sync.Mutex
	seen    []string
	// Local lets tests reach servers on this machine.
	Local bool
}

func (p *Proxy) refuse(host string) {
	p.mu.Lock()
	known := slices.Contains(p.seen, host) || len(p.seen) > 200
	if !known {
		p.seen = append(p.seen, host)
	}
	p.mu.Unlock()
	if !known && p.Blocked != nil {
		p.Blocked(host)
	}
}

func public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !a.IsLoopback() && !netip.MustParsePrefix("100.64.0.0/10").Contains(a)
}

// dial resolves the name itself, so an allowed name cannot be pointed at this machine or its network.
func (p *Proxy) dial(ctx context.Context, network, hostport string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, err
	}
	if !Match(p.Allow, host) || port != "443" && port != "80" && !p.Local {
		p.refuse(host)
		return nil, ErrNotAllowed
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	err = fmt.Errorf("%s has no public address", host)
	for _, ip := range ips {
		if !public(ip) && !p.Local {
			continue
		}
		var c net.Conn
		if c, err = (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
			return c, nil
		}
	}
	return nil, err
}

func (p *Proxy) Serve(l net.Listener) error {
	t := &http.Transport{DialContext: p.dial, DisableCompression: true}
	defer t.CloseIdleConnections()
	// Its own way out: only module may use it, and only where goRedirect lets it.
	gt := &http.Transport{DialContext: (&Proxy{Allow: []string{"proxy.golang.org", "storage.googleapis.com"}}).dial, ForceAttemptHTTP2: true}
	defer gt.CloseIdleConnections()
	mods := &http.Client{Transport: gt, CheckRedirect: goRedirect}
	no := func(w http.ResponseWriter, host string, err error) {
		c := http.StatusBadGateway
		if strings.Contains(err.Error(), ErrNotAllowed.Error()) {
			c, err = http.StatusForbidden, fmt.Errorf("Revlock blocked %s: %w", host, ErrNotAllowed)
		}
		http.Error(w, err.Error(), c)
	}
	return (&http.Server{ReadHeaderTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			if r.URL.Scheme != "http" && r.URL.Scheme != "https" || r.URL.Host == "" {
				http.Error(w, "this is a proxy", http.StatusBadRequest)
				return
			}
			if r.URL.Host == "go.revlock.invalid" && Match(p.Allow, "proxy.golang.org") {
				p.module(w, r, mods)
				return
			}
			out := r.Clone(r.Context())
			out.RequestURI = ""
			for _, h := range []string{"Proxy-Connection", "Proxy-Authorization", "Connection", "Upgrade"} {
				out.Header.Del(h)
			}
			resp, err := t.RoundTrip(out)
			if err != nil {
				no(w, r.URL.Hostname(), err)
				return
			}
			defer resp.Body.Close()
			for k, v := range resp.Header {
				w.Header()[k] = v
			}
			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
			return
		}
		if _, _, err := net.SplitHostPort(r.Host); err != nil {
			r.Host = net.JoinHostPort(strings.Trim(r.Host, "[]"), "443")
		}
		up, err := p.dial(r.Context(), "tcp", r.Host)
		if err != nil {
			h, _, _ := net.SplitHostPort(r.Host)
			no(w, h, err)
			return
		}
		c, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			up.Close()
			return
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\n\r\n")
		if n := rw.Reader.Buffered(); n > 0 {
			b, _ := rw.Reader.Peek(n)
			up.Write(b)
		}
		Pipe(c, up)
	})}).Serve(l)
}
