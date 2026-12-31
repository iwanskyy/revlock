package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Advice is one known hole in a package, as the public list describes it.
type Advice struct {
	ID      string   `json:"id"`
	CVE     string   `json:"cve"`
	Text    string   `json:"text"`
	Weight  string   `json:"weight"` // critical, high, medium, low, or nothing when the list does not say
	Ranges  []Range  `json:"ranges"`
	Imports []string `json:"imports,omitempty"` // Go: the parts of the package that have the hole
	Funcs   []string `json:"funcs,omitempty"`   // the functions that have the hole
	Exact   bool     `json:"exact,omitempty"`   // the list names them, they are not only read from the description
}

type Range struct {
	Name  string `json:"name"`
	From  string `json:"from"`
	Fixed string `json:"fixed"`
	Eco   string `json:"eco,omitempty"` // the release of the system, for its own packages
}

const osvOne = "https://api.osv.dev/v1/vulns/"

// Advise fetches what is known about holes. Only their numbers are sent. have holds those that were fetched before.
func Advise(ctx context.Context, ids []string, have map[string]Advice) error {
	return advise(ctx, osvOne, ids, have)
}

func advise(ctx context.Context, at string, ids []string, have map[string]Advice) error {
	var ask []string
	for _, id := range ids {
		if _, ok := have[id]; !ok && !slices.Contains(ask, id) {
			ask = append(ask, id)
		}
	}
	var next atomic.Int64
	var mu sync.Mutex
	var wg sync.WaitGroup
	var bad error
	for range min(12, len(ask)) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(ask); i = int(next.Add(1)) - 1 {
				a, err := one(ctx, at+url.PathEscape(ask[i]))
				mu.Lock()
				if err != nil {
					bad = err
				} else {
					have[ask[i]] = a
				}
				mu.Unlock()
				if ctx.Err() != nil {
					return
				}
			}
		})
	}
	wg.Wait()
	return bad
}

func fetch(ctx context.Context, at string, most int64, into any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", at, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "revlock")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, most)).Decode(into)
}

func one(ctx context.Context, at string) (a Advice, err error) {
	var v struct {
		ID, Summary, Details string
		Aliases, Upstream    []string
		Severity             []struct{ Type, Score string }
		Specific             struct{ Severity string } `json:"database_specific"`
		Affected             []struct {
			Package struct{ Name, Ecosystem string }
			Ranges  []struct {
				Type   string
				Events []struct{ Introduced, Fixed string }
			}
			Specific struct {
				Imports []struct {
					Path    string
					Symbols []string
				}
			} `json:"ecosystem_specific"`
		}
	}
	if err = fetch(ctx, at, 8<<20, &v); err != nil {
		return
	}
	whole := false // the list names no functions, so all of the package counts
	a = Advice{ID: v.ID, Text: v.Summary}
	if a.Text == "" {
		a.Text, _, _ = strings.Cut(strings.TrimSpace(v.Details), "\n")
	}
	if r := []rune(a.Text); len(r) > 200 {
		a.Text = string(r[:199]) + "…"
	}
	for _, x := range slices.Concat([]string{v.ID}, v.Aliases, v.Upstream) {
		if strings.HasPrefix(x, "CVE-") {
			a.CVE = x
			break
		}
	}
	switch w := strings.ToLower(v.Specific.Severity); w {
	case "moderate":
		a.Weight = "medium"
	case "critical", "high", "medium", "low":
		a.Weight = w
	default:
		for _, s := range v.Severity {
			if s.Type == "CVSS_V3" {
				a.Weight = weigh(s.Score)
			}
		}
	}
	for _, x := range v.Affected {
		eco := ""
		if s := x.Package.Ecosystem; strings.Contains(s, ":") || s == "Wolfi" || s == "Chainguard" {
			eco = x.Package.Ecosystem
		}
		for _, r := range x.Ranges {
			if r.Type == "GIT" {
				continue
			}
			from := ""
			for _, e := range r.Events {
				if e.Introduced != "" {
					from = e.Introduced
				}
				if e.Fixed != "" {
					a.Ranges = append(a.Ranges, Range{x.Package.Name, from, e.Fixed, eco})
					from = ""
				}
			}
			if from != "" {
				a.Ranges = append(a.Ranges, Range{x.Package.Name, from, "", eco})
			}
		}
		for _, i := range x.Specific.Imports {
			a.Imports = append(a.Imports, i.Path)
			if len(i.Symbols) == 0 {
				whole = true
			}
			for _, s := range i.Symbols {
				s = s[strings.LastIndexByte(s, '.')+1:]
				if s != "" && s[0] >= 'A' && s[0] <= 'Z' && !slices.Contains(a.Funcs, s) {
					a.Funcs = append(a.Funcs, s)
				}
			}
		}
	}
	switch {
	case whole:
		a.Funcs = nil
	case len(a.Imports) > 0:
		a.Exact = len(a.Funcs) > 0
	default:
		a.Funcs = told(v.Summary + "\n" + v.Details)
	}
	return
}

// weigh works out how bad a hole is from its CVSS 3 letters, by the public formula.
func weigh(v string) string {
	m := map[string]string{}
	for _, p := range strings.Split(v, "/") {
		k, x, _ := strings.Cut(p, ":")
		m[k] = x
	}
	wide := m["S"] == "C"
	in := map[string]float64{"H": .56, "L": .22}
	iss := 1 - (1-in[m["C"]])*(1-in[m["I"]])*(1-in[m["A"]])
	hit := 6.42 * iss
	if wide {
		x := 1.0
		for range 15 {
			x *= iss - .02
		}
		hit = 7.52*(iss-.029) - 3.25*x
	}
	pr := map[string]float64{"N": .85, "L": .62, "H": .27}
	if wide {
		pr["L"], pr["H"] = .68, .5
	}
	ease := 8.22 * map[string]float64{"N": .85, "A": .62, "L": .55, "P": .2}[m["AV"]] * map[string]float64{"L": .77, "H": .44}[m["AC"]] * pr[m["PR"]] * map[string]float64{"N": .85, "R": .62}[m["UI"]]
	s := hit + ease
	if wide {
		s *= 1.08
	}
	switch {
	case hit <= 0 || ease == 0:
		return ""
	case s >= 8.95:
		return "critical"
	case s >= 6.95:
		return "high"
	case s >= 3.95:
		return "medium"
	}
	return "low"
}

// Fix names the first version of a package without the hole. Empty when there is none yet.
func (a Advice) Fix(p Package) string {
	best := ""
	if strings.Contains(p.Eco, ":") || p.Eco == "Wolfi" || p.Eco == "Chainguard" { // a package of the system
		for _, r := range a.Ranges {
			if r.Name == p.Name && r.Fixed != "" && (r.Eco == p.Eco || strings.HasPrefix(r.Eco, p.Eco+":")) && before(p.Version, r.Fixed) && (best == "" || before(r.Fixed, best)) {
				best = r.Fixed
			}
		}
		return best
	}
	for _, r := range a.Ranges {
		if !strings.EqualFold(r.Name, p.Name) || r.Fixed == "" || Older(p.Version, r.From) || !Older(p.Version, r.Fixed) {
			continue
		}
		if best == "" || Older(r.Fixed, best) {
			best = r.Fixed
		}
	}
	return best
}

var partRe = regexp.MustCompile(`\d+|[a-zA-Z]+`)

// Older compares two versions the way most ecosystems do: number by number, and 1.0.0-beta before 1.0.0.
func Older(a, b string) bool {
	cut := func(s string) (string, string) {
		s = strings.TrimLeft(s, "vV=")
		s, _, _ = strings.Cut(s, "+")
		if i := strings.IndexFunc(s, func(r rune) bool { return r == '-' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }); i >= 0 {
			return s[:i], s[i:]
		}
		return s, ""
	}
	am, ap := cut(a)
	bm, bp := cut(b)
	if c := versus(am, bm); c != 0 {
		return c < 0
	}
	final := func(s string) bool { // 1.0-jre, 1.0.Final and 1.0.post1 come after 1.0, not before
		l := strings.ToLower(strings.TrimLeft(s, "-."))
		return l == "" || strings.HasPrefix(l, "jre") || strings.HasPrefix(l, "android") || strings.HasPrefix(l, "final") || strings.HasPrefix(l, "release") || strings.HasPrefix(l, "post") || strings.HasPrefix(l, "ga")
	}
	if fa, fb := final(ap), final(bp); fa != fb {
		return fb
	}
	return versus(ap, bp) < 0
}

func versus(a, b string) int {
	x, y := partRe.FindAllString(a, -1), partRe.FindAllString(b, -1)
	for i := range max(len(x), len(y)) {
		p, q := "0", "0"
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		n, e1 := strconv.ParseUint(p, 10, 64)
		m, e2 := strconv.ParseUint(q, 10, 64)
		switch {
		case e1 == nil && e2 == nil && n != m:
			if n < m {
				return -1
			}
			return 1
		case (e1 == nil) != (e2 == nil): // a number comes before a word
			if e1 == nil {
				return -1
			}
			return 1
		case e1 != nil && p != q:
			return strings.Compare(p, q)
		}
	}
	return 0
}

// --- is it used at all? ---

var (
	jsUse    = regexp.MustCompile(`(?:\bfrom\s*|\brequire\s*\(\s*|\bimport\s*\(?\s*|\bresolve\s*\(\s*)["'` + "`" + `]((?:@[\w.-]+/)?[\w.-]+)(/[^"'` + "`" + `]*)?["'` + "`" + `]`)
	pyUse    = regexp.MustCompile(`(?m)^\s*(?:from\s+([\w.]+)\s+import|import\s+([\w., \t]+))`)
	goUse    = regexp.MustCompile(`(?m)^\s*(?:import\s+)?(?:[\w.]+\s+)?"([\w.-]+\.[\w.-]+/[^"\s]+)"\s*$`)
	rustUse  = regexp.MustCompile(`\b([a-z][a-z0-9_]*)::|\bextern\s+crate\s+(\w+)`)
	rubyUse  = regexp.MustCompile(`(?m)^\s*require\s*\(?["']([\w/.-]+)["']`)
	pyNames  = map[string]string{"pyyaml": "yaml", "pillow": "pil", "beautifulsoup4": "bs4", "scikit_learn": "sklearn", "python_dateutil": "dateutil", "opencv_python": "cv2", "protobuf": "google.protobuf", "pyjwt": "jwt", "python_jose": "jose", "msgpack_python": "msgpack", "pycryptodome": "crypto", "pyopenssl": "openssl", "mysqlclient": "mysqldb", "psycopg2_binary": "psycopg2", "attrs": "attr", "python_multipart": "multipart", "python_dotenv": "dotenv", "setuptools": "pkg_resources", "gitpython": "git", "djangorestframework": "rest_framework"}
	usedExts = " .js .mjs .cjs .jsx .ts .tsx .mts .cts .vue .svelte .astro .py .go .rs .rb "
)

// Reads says whether Uses can look for imports in a file.
func Reads(p string) bool {
	return strings.Contains(usedExts, " "+strings.ToLower(path.Ext(p))+" ") && path.Ext(p) != ""
}

// Uses notes which packages a source file brings in, as "npm lodash" or "Go golang.org/x/net/http2".
func Uses(p string, b []byte, note func(string)) {
	switch strings.ToLower(path.Ext(p)) {
	case ".py":
		for _, m := range pyUse.FindAllSubmatch(b, -1) {
			for _, n := range strings.Split(string(m[1])+string(m[2]), ",") {
				if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
					n, _, _ = strings.Cut(n, " ")
					note("PyPI " + n)
				}
			}
		}
	case ".go":
		for _, m := range goUse.FindAllSubmatch(b, -1) {
			note("Go " + string(m[1]))
		}
	case ".rs":
		for _, m := range rustUse.FindAllSubmatch(b, -1) {
			note("crates.io " + string(m[1]) + string(m[2]))
		}
	case ".rb":
		for _, m := range rubyUse.FindAllSubmatch(b, -1) {
			note("RubyGems " + string(m[1]))
		}
	default:
		for _, m := range jsUse.FindAllSubmatch(b, -1) {
			note("npm " + string(m[1]))
		}
	}
}

// Used says whether the project's own code brings a package in: "yes", "no", or "" when that cannot be told here.
func Used[T any](p Package, a Advice, uses map[string]T) string {
	switch p.Eco {
	case "npm", "PyPI", "crates.io", "Go":
		if len(Keys(p, a, uses)) > 0 {
			return "yes"
		}
		return "no"
	}
	return ""
}

// Keys are the notes of Uses that mean this package.
func Keys[T any](p Package, a Advice, uses map[string]T) (out []string) {
	has := func(k string) {
		if _, ok := uses[k]; ok {
			out = append(out, k)
		}
	}
	switch p.Eco {
	case "npm":
		has("npm " + p.Name)
	case "PyPI":
		n := strings.ToLower(strings.NewReplacer("-", "_", ".", "_").Replace(p.Name))
		if x := pyNames[n]; x != "" {
			n = x
		}
		for u := range uses {
			if u == "PyPI "+n || strings.HasPrefix(u, "PyPI "+n+".") {
				out = append(out, u)
			}
		}
	case "crates.io":
		has("crates.io " + strings.ReplaceAll(p.Name, "-", "_"))
	case "Go":
		for u := range uses {
			k := u
			u, ok := strings.CutPrefix(u, "Go ")
			if ok && len(a.Imports) > 0 && slices.Contains(a.Imports, u) || ok && len(a.Imports) == 0 && (u == p.Name || strings.HasPrefix(u, p.Name+"/")) {
				out = append(out, k)
			}
		}
	}
	return
}

// --- names that pretend to be others ---

// The names that get imitated most, written down by hand from the most used packages.
var famous = strings.Fields(`react react-dom lodash express axios chalk commander webpack typescript eslint prettier jquery angular moment dotenv mongoose sequelize next nuxt svelte vite rollup esbuild babel-core cross-env node-fetch request bluebird underscore async debug colors ethers web3 discord.js socket.io passport jsonwebtoken bcrypt nodemailer puppeteer playwright electron redux tailwindcss postcss autoprefixer styled-components framer-motion zod prisma fastify koa hapi mocha jest vitest cypress storybook uuid nanoid classnames
requests numpy pandas django flask fastapi pydantic sqlalchemy tensorflow torch scikit-learn matplotlib scipy pillow beautifulsoup4 selenium cryptography urllib3 certifi boto3 botocore setuptools pytest openai anthropic langchain transformers colorama paramiko psycopg2 aiohttp uvicorn gunicorn celery redis pymongo python-dateutil pyyaml jinja2 click`)

// Pretends names the well-known package that this one is only one letter away from.
func Pretends(p Package) string {
	n := p.Name
	if p.Eco != "npm" && p.Eco != "PyPI" || strings.HasPrefix(n, "@") || len(n) < 6 || slices.Contains(famous, n) {
		return ""
	}
	flat := func(s string) string {
		return strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(s))
	}
	for _, f := range famous {
		if len(f) >= 6 && f[0] == n[0] && near(flat(n), flat(f)) {
			return f
		}
	}
	return ""
}

// near: one letter more, less, other, or two swapped.
func near(a, b string) bool {
	if a == b {
		return false // the same but for a dash, which registries do not allow twice
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) != len(b) {
		return a[i:] == b[i+1:]
	}
	return a[i+1:] == b[i+1:] || i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && a[i+2:] == b[i+2:]
}

// Copyleft says whether a licence asks for the code of a product that uses the package.
func Copyleft(l string) bool {
	u := strings.ToUpper(l)
	if u == "" || strings.Contains(u, " OR ") || strings.Contains(u, "LGPL") || strings.Contains(u, "WITH CLASSPATH") {
		return false
	}
	return strings.Contains(u, "GPL") || strings.Contains(u, "SSPL") || strings.Contains(u, "BUSL") || strings.Contains(u, "CC-BY-NC")
}

// --- how old is a version? ---

// Born asks the registry a package comes from when a version was published.
func Born(ctx context.Context, p Package) (time.Time, error) {
	n, v := p.Name, p.Version
	switch p.Eco {
	case "npm":
		var x struct{ Time map[string]time.Time }
		err := fetch(ctx, "https://registry.npmjs.org/"+strings.ReplaceAll(url.PathEscape(n), "%40", "@"), 64<<20, &x)
		return x.Time[v], err
	case "PyPI":
		var x struct {
			Urls []struct {
				At time.Time `json:"upload_time_iso_8601"`
			}
		}
		err := fetch(ctx, "https://pypi.org/pypi/"+url.PathEscape(n)+"/"+url.PathEscape(v)+"/json", 32<<20, &x)
		if len(x.Urls) == 0 {
			return time.Time{}, err
		}
		return x.Urls[0].At, err
	case "crates.io":
		var x struct {
			Version struct {
				At time.Time `json:"created_at"`
			}
		}
		err := fetch(ctx, "https://crates.io/api/v1/crates/"+url.PathEscape(n)+"/"+url.PathEscape(v), 8<<20, &x)
		return x.Version.At, err
	case "Go":
		var x struct{ Time time.Time }
		low := regexp.MustCompile(`[A-Z]`).ReplaceAllStringFunc(n, func(s string) string { return "!" + strings.ToLower(s) })
		err := fetch(ctx, "https://proxy.golang.org/"+low+"/@v/"+url.PathEscape(v)+".info", 1<<20, &x)
		return x.Time, err
	}
	return time.Time{}, nil
}

// --- the list of parts, for customers and offices that ask for it ---

var purls = map[string]string{"npm": "npm", "PyPI": "pypi", "Go": "golang", "crates.io": "cargo", "RubyGems": "gem", "Packagist": "composer", "Maven": "maven", "NuGet": "nuget", "Pub": "pub", "Hex": "hex"}

func (p Package) purl() string {
	n := p.Name
	if p.Eco == "Maven" {
		n = strings.Replace(n, ":", "/", 1)
	}
	l := strings.Split(n, "/")
	for i := range l {
		l[i] = strings.ReplaceAll(url.PathEscape(l[i]), "@", "%40")
	}
	return "pkg:" + purls[p.Eco] + "/" + strings.Join(l, "/") + "@" + url.PathEscape(p.Version)
}

// Parts writes the packages of a project down as CycloneDX 1.6, the format that Snyk, Wiz and the authorities read.
func Parts(name string, l []Package, at time.Time) []byte {
	type part struct {
		Type     string           `json:"type"`
		Ref      string           `json:"bom-ref"`
		Name     string           `json:"name"`
		Version  string           `json:"version"`
		Scope    string           `json:"scope,omitempty"`
		Licenses []map[string]any `json:"licenses,omitempty"`
		Purl     string           `json:"purl"`
	}
	parts, seen := []part{}, map[string]bool{}
	for _, p := range l {
		u := p.purl()
		if seen[u] {
			continue
		}
		seen[u] = true
		x := part{Type: "library", Ref: u, Name: p.Name, Version: p.Version, Purl: u}
		if p.Dev {
			x.Scope = "excluded"
		}
		if p.License != "" {
			x.Licenses = []map[string]any{{"expression": p.License}}
		}
		parts = append(parts, x)
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].Ref < parts[j].Ref })
	b, _ := json.MarshalIndent(map[string]any{
		"bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1,
		"metadata": map[string]any{
			"timestamp": at.UTC().Format(time.RFC3339),
			"tools":     map[string]any{"components": []map[string]string{{"type": "application", "name": "Revlock"}}},
			"component": map[string]string{"type": "application", "name": name},
		},
		"components": parts,
	}, "", " ")
	return b
}
