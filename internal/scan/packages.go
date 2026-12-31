package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

type Package struct {
	Eco, Name, Version string
	From               string // where the lock file fetches it, when it says so
	License            string // when the lock file says so
	Dev                bool   // only needed to build and test
	Deep               bool   // comes along with another package
	Script             bool   // runs a program of its own while it is installed
}

func (p Package) String() string { return p.Name + " " + p.Version }

var (
	pnpmRe = regexp.MustCompile(`(?m)^  ['"]?/?((?:@[^@/\s'"]+/)?[^@/\s'"(]+)[@/]([0-9][^:'"(\s]*)(?:\([^:]*\))?['"]?:`)
	yarnRe = regexp.MustCompile(`(?m)^"?((?:@[^@/\s"]+/)?[^@\s"]+)@[^\n]*:\n  version:? "?([^"\n]+)"?(?:\n  resolved "([^"\n]+)")?`)
	pipRe  = regexp.MustCompile(`(?m)^([A-Za-z0-9][\w.-]*)(?:\[[^\]]*\])?==([\w.!+-]+)`)
	gemRe  = regexp.MustCompile(`(?m)^    ([\w.-]+) \(([0-9][\w.-]*)\)$`)
)

// IsLock says whether a file lists exact versions of packages.
func IsLock(p string) bool {
	switch b := path.Base(p); b {
	case "package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "go.mod", "composer.lock", "pubspec.lock", "mix.lock", "gradle.lockfile", "packages.lock.json", "pom.xml", "Cargo.lock", "poetry.lock", "uv.lock", "Gemfile.lock":
		return !strings.Contains(p, "node_modules/")
	default:
		return strings.HasPrefix(b, "requirements") && strings.HasSuffix(b, ".txt")
	}
}

// Packages reads the packages a lock file names.
func Packages(p string, b []byte) (out []Package) {
	each := func(eco string, re *regexp.Regexp) {
		for _, m := range re.FindAllSubmatch(b, -1) {
			x := Package{Eco: eco, Name: string(m[1]), Version: string(m[2])}
			if len(m) > 3 {
				x.From = string(m[3])
			}
			out = append(out, x)
		}
	}
	switch b2 := path.Base(p); b2 {
	case "package-lock.json", "npm-shrinkwrap.json":
		type dep struct {
			Name, Version, Resolved string
			Link, Dev               bool
			Script                  bool            `json:"hasInstallScript"`
			License                 json.RawMessage `json:"license"`
			Dependencies            map[string]json.RawMessage
		}
		var l struct {
			Packages     map[string]dep
			Dependencies map[string]json.RawMessage
		}
		if json.Unmarshal(b, &l) != nil {
			return nil
		}
		var top struct {
			Packages map[string]struct{ Dependencies, DevDependencies, OptionalDependencies map[string]string }
		}
		json.Unmarshal(b, &top)
		direct := map[string]bool{}
		for k, d := range top.Packages {
			if !strings.Contains(k, "node_modules/") { // the project itself and its workspaces
				for _, m := range []map[string]string{d.Dependencies, d.DevDependencies, d.OptionalDependencies} {
					for n := range m {
						direct[n] = true
					}
				}
			}
		}
		for k, d := range l.Packages {
			_, n, ok := cutLast(k, "node_modules/")
			if d.Name != "" {
				n = d.Name
			}
			if ok && !d.Link && d.Version != "" {
				var lic string
				json.Unmarshal(d.License, &lic)
				out = append(out, Package{Eco: "npm", Name: n, Version: d.Version, From: d.Resolved, License: lic, Dev: d.Dev, Script: d.Script, Deep: !direct[n]})
			}
		}
		if len(l.Packages) == 0 {
			var walk func(m map[string]json.RawMessage)
			walk = func(m map[string]json.RawMessage) {
				for n, raw := range m {
					var d dep
					if json.Unmarshal(raw, &d) == nil && d.Version != "" {
						out = append(out, Package{Eco: "npm", Name: n, Version: d.Version, From: d.Resolved, Dev: d.Dev})
						walk(d.Dependencies)
					}
				}
			}
			walk(l.Dependencies)
		}
	case "pnpm-lock.yaml":
		each("npm", pnpmRe)
	case "yarn.lock":
		each("npm", yarnRe)
	case "go.mod", "composer.lock", "pubspec.lock", "mix.lock", "gradle.lockfile", "packages.lock.json", "pom.xml", "bun.lock":
		return more(p, b)
	case "Gemfile.lock":
		each("RubyGems", gemRe)
	case "Cargo.lock", "poetry.lock", "uv.lock":
		var l struct {
			Package []struct{ Name, Version string }
		}
		if toml.Unmarshal(b, &l) != nil {
			return nil
		}
		eco := "PyPI"
		if b2 == "Cargo.lock" {
			eco = "crates.io"
		}
		for _, d := range l.Package {
			if d.Version != "" {
				out = append(out, Package{Eco: eco, Name: d.Name, Version: d.Version})
			}
		}
	default:
		each("PyPI", pipRe)
	}
	return out
}

func cutLast(s, sep string) (string, string, bool) {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[:i], s[i+len(sep):], true
	}
	return "", s, false
}

// Strange lists packages that a lock file fetches from somewhere other than a registry. Needs no network.
func Strange(l []Package) (out []Package) {
	for _, p := range l {
		u, err := url.Parse(p.From)
		if p.From == "" || err != nil || u.Host == "" {
			continue
		}
		if u.Scheme != "https" || !slices.Contains([]string{"registry.npmjs.org", "registry.yarnpkg.com", "npm.pkg.github.com", "registry.npmmirror.com"}, u.Host) {
			out = append(out, p)
		}
	}
	return out
}

type Verdict struct {
	Package Package
	Bad     bool // reported as malicious, not merely as having a known hole
	IDs     []string
}

const osv = "https://api.osv.dev/v1/querybatch"

// LookUp asks osv.dev, a free public database, about the packages. It sends their names and versions and nothing else.
func LookUp(ctx context.Context, l []Package) ([]Verdict, error) { return lookUp(ctx, osv, l) }

func lookUp(ctx context.Context, at string, l []Package) (out []Verdict, err error) {
	seen := map[Package]bool{}
	l = slices.DeleteFunc(slices.Clone(l), func(p Package) bool {
		p = Package{Eco: p.Eco, Name: p.Name, Version: p.Version}
		was := seen[p]
		seen[p] = true
		return was
	})
	type q struct {
		Package struct {
			Name      string `json:"name"`
			Ecosystem string `json:"ecosystem"`
		} `json:"package"`
		Version string `json:"version"`
	}
	for part := range slices.Chunk(l, 1000) {
		var in struct {
			Queries []q `json:"queries"`
		}
		for _, p := range part {
			var x q
			x.Package.Name, x.Package.Ecosystem, x.Version = p.Name, p.Eco, p.Version
			if p.Eco == "Go" {
				x.Version = strings.TrimPrefix(p.Version, "v")
			}
			in.Queries = append(in.Queries, x)
		}
		b, _ := json.Marshal(in)
		req, err := http.NewRequestWithContext(ctx, "POST", at, bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		b, err = io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("osv.dev answered %s", resp.Status)
		}
		var res struct {
			Results []struct{ Vulns []struct{ ID string } }
		}
		if err := json.Unmarshal(b, &res); err != nil {
			return nil, err
		}
		if len(res.Results) != len(part) {
			return nil, fmt.Errorf("osv.dev answered %d of %d questions", len(res.Results), len(part))
		}
		for i, r := range res.Results {
			v := Verdict{Package: part[i]}
			for _, x := range r.Vulns {
				v.IDs = append(v.IDs, x.ID)
				v.Bad = v.Bad || strings.HasPrefix(x.ID, "MAL-")
			}
			if len(v.IDs) > 0 {
				out = append(out, v)
			}
		}
	}
	return out, nil
}
