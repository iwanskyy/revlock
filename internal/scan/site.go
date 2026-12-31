package scan

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// SiteFlaw is something that anybody on the internet can see or use on a running page.
type SiteFlaw struct {
	Kind, Level, Name, Fix, At, Text string
	CWE                              int
}

// SiteLook is one round of harmless questions: it only reads pages, the way a visitor could, and changes nothing.
type SiteLook struct {
	Asked int
	Flaws []SiteFlaw
}

// Files that nobody but the owner should get, each with something that only the real file contains.
var openFiles = []struct{ path, sign, name string }{
	{"/.env", `(?m)^[A-Z][A-Z0-9_]{2,}\s*=`, "The file with your keys"},
	{"/.env.local", `(?m)^[A-Z][A-Z0-9_]{2,}\s*=`, "The file with your keys"},
	{"/.env.production", `(?m)^[A-Z][A-Z0-9_]{2,}\s*=`, "The file with your keys"},
	{"/.git/HEAD", `^(?:ref: refs/|[0-9a-f]{40}\s*$)`, "All your code with its history"},
	{"/.git/config", `(?m)^\[core\]`, "All your code with its history"},
	{"/.svn/entries", `^\d+\s`, "All your code with its history"},
	{"/.aws/credentials", `aws_access_key_id`, "The keys of your cloud"},
	{"/.npmrc", `_authToken=`, "The key to publish your packages"},
	{"/.htpasswd", `(?m)^[\w.-]+:(?:\$|\{SHA\})`, "A list of passwords"},
	{"/backup.sql", `(?i)(?:create table|insert into)`, "A copy of your database"},
	{"/dump.sql", `(?i)(?:create table|insert into)`, "A copy of your database"},
	{"/database.sql", `(?i)(?:create table|insert into)`, "A copy of your database"},
	{"/wp-config.php.bak", `DB_PASSWORD`, "The password of your database"},
	{"/config.json", `(?i)"(?:\w*(?:secret|password|private_?key))"\s*:\s*"[^"]{6,}"`, "Settings with a password"},
	{"/phpinfo.php", `<title>phpinfo\(\)`, "Everything about your server"},
	{"/server-status", `Apache Server Status`, "What your server does right now"},
	{"/actuator/env", `"propertySources"`, "All settings of your server"},
	{"/debug/pprof/", `Types of profiles available`, "The inside of your running program"},
	{"/.DS_Store", `^\x00\x00\x00\x01Bud1`, "A list of your files"},
	{"/docker-compose.yml", `(?m)^services:`, "How your servers are set up"},
}

var (
	scriptRe = regexp.MustCompile(`(?i)<script[^>]+src\s*=\s*["']?([^"'\s>]+)`)
	mapRe    = regexp.MustCompile(`//[#@]\s*sourceMappingURL=([^\s'"]+)\s*$`)
	formRe   = regexp.MustCompile(`(?is)<form[^>]+action\s*=\s*["']http://`)
	indexRe  = regexp.MustCompile(`(?i)<title>(?:Index of /|Directory listing for)`)
	serverRe = regexp.MustCompile(`/\d+\.\d+`)
)

func reachable(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsGlobalUnicast() && !a.IsPrivate() && !netip.MustParsePrefix("100.64.0.0/10").Contains(a)
}

// SiteAddress makes an address out of what a person typed.
func SiteAddress(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		if strings.HasPrefix(s, "localhost") || strings.HasPrefix(s, "127.") {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" && u.Scheme != "http" || !strings.Contains(u.Hostname(), ".") && u.Hostname() != "localhost" {
		return nil, errors.New("this is not the address of a page. For example: https://example.com")
	}
	u.Path, u.RawQuery, u.Fragment = strings.TrimRight(u.Path, "/")+"/", "", ""
	return u, nil
}

// Site looks at a running page the way a stranger would.
func Site(ctx context.Context, at *url.URL) (*SiteLook, error) {
	d := &net.Dialer{Timeout: 8 * time.Second}
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS10}, MaxConnsPerHost: 6, DialContext: func(ctx context.Context, network, hp string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(hp)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips { // not a way into the network at home
			if reachable(ip) {
				return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
		}
		return nil, fmt.Errorf("%s is inside a private network", host)
	}}
	defer tr.CloseIdleConnections()
	return look(ctx, tr, at)
}

type answer struct {
	*http.Response
	body []byte
}

func look(ctx context.Context, tr http.RoundTripper, at *url.URL) (*SiteLook, error) {
	res := &SiteLook{}
	var mu sync.Mutex
	add := func(f SiteFlaw) { mu.Lock(); res.Flaws = append(res.Flaws, f); mu.Unlock() }
	home := func(h string) bool {
		return strings.EqualFold(h, at.Host) || strings.EqualFold("www."+at.Host, h) || strings.EqualFold(at.Host, "www."+h)
	}
	stay := &http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !home(r.URL.Host) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	still := &http.Client{Transport: tr, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(c *http.Client, u string, h ...string) (*answer, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Revlock site check)")
		for i := 0; i+1 < len(h); i += 2 {
			req.Header.Set(h[i], h[i+1])
		}
		mu.Lock()
		res.Asked++
		mu.Unlock()
		r, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		defer r.Body.Close()
		b, err := io.ReadAll(io.LimitReader(r.Body, 6<<20))
		return &answer{r, b}, err
	}
	first, err := get(stay, at.String())
	if err != nil {
		var bad *tls.CertificateVerificationError
		if errors.As(err, &bad) {
			add(SiteFlaw{"cert", "sure", "Browsers warn before they open this page", "Renew the certificate, or let your host do it for you.", at.String(), bad.Err.Error(), 295})
			return res, nil
		}
		return nil, fmt.Errorf("the page does not answer: %w", err)
	}
	page := first.Request.URL
	local := page.Hostname() == "localhost" || strings.HasPrefix(page.Hostname(), "127.")
	html := strings.Contains(first.Header.Get("Content-Type"), "html")
	head := func(k string) string { return strings.Join(first.Header.Values(k), ", ") }

	// Encryption.
	if page.Scheme == "http" && !local {
		add(SiteFlaw{"plain", "sure", "The page is not encrypted", "Send everybody to https. Most hosts do it with one switch.", page.String(), "http://", 319})
	}
	if t := first.TLS; t != nil {
		if len(t.PeerCertificates) > 0 {
			if left := time.Until(t.PeerCertificates[0].NotAfter); left < 14*24*time.Hour {
				add(SiteFlaw{"certsoon", "look", fmt.Sprintf("The certificate runs out in %d days", int(left.Hours()/24)), "Check that it renews by itself.", page.Host, t.PeerCertificates[0].NotAfter.Format("2006-01-02"), 298})
			}
		}
		if t.Version < tls.VersionTLS12 {
			add(SiteFlaw{"oldtls", "sure", "Old encryption that can be broken", "Allow only TLS 1.2 and newer.", page.Host, tls.VersionName(t.Version), 326})
		}
		if head("Strict-Transport-Security") == "" {
			add(SiteFlaw{"hsts", "look", "A browser may still open the page without encryption", "Send the header Strict-Transport-Security: max-age=31536000", page.String(), "Strict-Transport-Security", 319})
		}
		if !local && page.Port() == "" {
			if r, err := get(still, "http://"+page.Host+"/"); err == nil && r.StatusCode < 300 {
				add(SiteFlaw{"plain", "look", "The page also answers without encryption", "Send everybody to https. Most hosts do it with one switch.", "http://" + page.Host + "/", r.Status, 319})
			}
		}
	}

	// What the page tells the browser to refuse.
	csp := head("Content-Security-Policy")
	if html {
		if csp == "" {
			add(SiteFlaw{"csp", "look", "Nothing limits which scripts may run", "Send the header Content-Security-Policy. Start with: default-src 'self'", page.String(), "Content-Security-Policy", 1021})
		} else if m := regexp.MustCompile(`(?:script-src|default-src)([^;]*)`).FindStringSubmatch(csp); m != nil && strings.Contains(m[1], "'unsafe-inline'") && !strings.Contains(m[1], "'nonce-") && !strings.Contains(m[1], "'sha") {
			add(SiteFlaw{"csp", "note", "The rule for scripts lets any script in the page run", "Take out 'unsafe-inline' and use a nonce.", page.String(), strings.TrimSpace(m[0]), 1021})
		}
		if head("X-Frame-Options") == "" && !strings.Contains(csp, "frame-ancestors") {
			add(SiteFlaw{"frame", "look", "Another site can show yours inside itself and catch clicks", "Send the header X-Frame-Options: DENY", page.String(), "X-Frame-Options", 1021})
		}
		if formRe.Match(first.body) {
			add(SiteFlaw{"form", "sure", "A form sends what people type without encryption", "Use https in the address of the form.", page.String(), "<form action=\"http://…\">", 319})
		}
	}
	if !strings.EqualFold(head("X-Content-Type-Options"), "nosniff") {
		add(SiteFlaw{"sniff", "note", "Browsers may guess the kind of a file", "Send the header X-Content-Type-Options: nosniff", page.String(), "X-Content-Type-Options", 693})
	}
	for _, k := range []string{"Server", "X-Powered-By"} {
		if v := head(k); serverRe.MatchString(v) {
			add(SiteFlaw{"version", "note", "The page tells everybody which version runs it", "Switch the header " + k + " off.", page.String(), k + ": " + v, 200})
		}
	}
	for _, c := range first.Cookies() {
		n := strings.ToLower(c.Name)
		if !strings.Contains(n, "sess") && !strings.Contains(n, "auth") && !strings.Contains(n, "token") && !strings.Contains(n, "sid") || strings.Contains(n, "csrf") || strings.Contains(n, "xsrf") {
			continue
		}
		var miss []string
		if !c.HttpOnly {
			miss = append(miss, "HttpOnly")
		}
		if !c.Secure && page.Scheme == "https" {
			miss = append(miss, "Secure")
		}
		if len(miss) > 0 {
			add(SiteFlaw{"cookie", "look", "The sign-in cookie can be stolen more easily", "Set " + strings.Join(miss, " and ") + " on the cookie.", page.String(), c.Name, 614})
		}
	}
	if indexRe.Match(first.body) {
		add(SiteFlaw{"listing", "look", "Everybody can see the list of all files", "Turn autoindex off.", page.String(), "Index of /", 548})
	}

	var wg sync.WaitGroup
	gate := make(chan bool, 6)
	do := func(f func()) {
		wg.Go(func() {
			gate <- true
			defer func() { <-gate }()
			if ctx.Err() == nil {
				f()
			}
		})
	}
	root := page.Scheme + "://" + page.Host
	do(func() { // would the page show a signed-in person's answers to any other site?
		r, err := get(stay, page.String(), "Origin", "https://revlock-check.example")
		if err == nil && r.Header.Get("Access-Control-Allow-Origin") == "https://revlock-check.example" {
			level := "look"
			if r.Header.Get("Access-Control-Allow-Credentials") == "true" {
				level = "sure"
			}
			add(SiteFlaw{"cors", level, "Any website can read answers meant for signed-in people", "Name the sites that may.", page.String(), "Access-Control-Allow-Origin", 942})
		}
	})
	for _, f := range openFiles {
		do(func() {
			r, err := get(still, root+f.path)
			if err == nil && r.StatusCode == 200 && regexp.MustCompile(f.sign).Match(r.body) && !strings.Contains(strings.ToLower(string(r.body[:min(len(r.body), 300)])), "<!doctype html") || err == nil && r.StatusCode == 200 && strings.HasPrefix(f.sign, "<title>") && regexp.MustCompile(f.sign).Match(r.body) {
				add(SiteFlaw{"open", "sure", f.name + " can be downloaded by anybody", "Take the file off the server, and change every password and key in it.", root + f.path, f.path, 538})
			}
		})
	}
	// The scripts every visitor gets: keys in them are public.
	var scripts []string
	for _, m := range scriptRe.FindAllSubmatch(first.body, -1) {
		if u, err := page.Parse(string(m[1])); err == nil && home(u.Host) && !slices.Contains(scripts, u.String()) && len(scripts) < 25 {
			scripts = append(scripts, u.String())
		}
	}
	keys := func(at string, b []byte) {
		for _, x := range Secrets("page.js", b) {
			if x.Sure && x.known && !meantToBeSeen(x) {
				add(SiteFlaw{"key", "sure", "Every visitor of the page gets this secret", "Make a new key at the service it belongs to, and use it only on the server.", at, x.About + ": " + x.Shown, 798})
			}
		}
	}
	keys(page.String(), first.body)
	for _, u := range scripts {
		do(func() {
			r, err := get(stay, u)
			if err != nil || r.StatusCode != 200 {
				return
			}
			keys(u, r.body)
			tail := r.body[max(0, len(r.body)-400):]
			m := mapRe.FindSubmatch([]byte(strings.TrimSpace(string(tail))))
			if m == nil || strings.HasPrefix(string(m[1]), "data:") {
				return
			}
			if x, err := r.Request.URL.Parse(string(m[1])); err == nil && home(x.Host) {
				if s, err := get(stay, x.String()); err == nil && s.StatusCode == 200 && strings.Contains(string(s.body[:min(len(s.body), 4000)]), `"mappings"`) || err == nil && s.StatusCode == 200 && strings.Contains(string(s.body), `"sourcesContent"`) {
					add(SiteFlaw{"map", "look", "Everybody can read the original code of the page", "Do not upload the .map files, or keep them for your error reports only.", x.String(), "sourceMappingURL", 540})
				}
			}
		})
	}
	wg.Wait()
	return res, ctx.Err()
}

// meantToBeSeen: some keys are made for the page itself and are harmless there.
func meantToBeSeen(f Finding) bool {
	s := strings.ToLower(f.About + " " + f.Shown)
	return strings.Contains(s, "publishable") || strings.Contains(s, "pk_live") || strings.Contains(s, "pk_test") || strings.Contains(s, "sentry") || strings.Contains(s, "aiza") || strings.Contains(s, "google api") || strings.Contains(s, "gcp api") || strings.Contains(s, "mapbox public")
}
