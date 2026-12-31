package scan

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"path"
	"regexp"
	"strings"
)

var (
	goModRe  = regexp.MustCompile(`(?m)^\s*(?:require\s+)?([\w.-]+\.[a-z]+/\S+|[\w-]+\.[\w.-]+)\s+(v\d\S*)([ \t]*//[ \t]*indirect)?`)
	pubRe    = regexp.MustCompile(`(?m)^  (\w+):\n(?:    .*\n)*?    version: "([^"]+)"`)
	mixRe    = regexp.MustCompile(`"([\w]+)": \{:hex, :[\w]+, "([^"]+)"`)
	gradleRe = regexp.MustCompile(`(?m)^([\w.-]+:[\w.-]+):([\w.-]+)=`)
	bunRe    = regexp.MustCompile(`(?m)^    "[^"]+": \["((?:@[^@"/]+/)?[^@"]+)@(\d[^"]*)", "([^"]*)"`)
	propRe   = regexp.MustCompile(`\$\{([^}]+)\}`)
)

// more reads the lock files of the languages that Packages does not know itself.
func more(p string, b []byte) (out []Package) {
	each := func(eco string, re *regexp.Regexp) {
		for _, m := range re.FindAllSubmatch(b, -1) {
			out = append(out, Package{Eco: eco, Name: string(m[1]), Version: string(m[2])})
		}
	}
	switch path.Base(p) {
	case "go.mod": // not go.sum, which also lists versions that are never built in
		skip := false
		for _, l := range strings.Split(string(b), "\n") {
			t := strings.TrimSpace(l)
			switch {
			case strings.HasPrefix(t, "replace") || strings.HasPrefix(t, "exclude") || strings.HasPrefix(t, "retract"):
				skip = strings.HasSuffix(t, "(")
				continue
			case t == ")":
				skip = false
				continue
			}
			if m := goModRe.FindStringSubmatch(l); m != nil && !skip {
				out = append(out, Package{Eco: "Go", Name: m[1], Version: m[2], Deep: m[3] != ""})
			}
		}
	case "composer.lock":
		type dep struct {
			Name, Version string
			License       []string
		}
		var l struct {
			Packages []dep
			Dev      []dep `json:"packages-dev"`
		}
		if json.Unmarshal(b, &l) != nil {
			return nil
		}
		for i, d := range append(l.Packages, l.Dev...) {
			out = append(out, Package{Eco: "Packagist", Name: d.Name, Version: strings.TrimPrefix(d.Version, "v"), License: strings.Join(d.License, " OR "), Dev: i >= len(l.Packages)})
		}
	case "pubspec.lock":
		each("Pub", pubRe)
	case "mix.lock":
		each("Hex", mixRe)
	case "gradle.lockfile":
		each("Maven", gradleRe)
	case "bun.lock":
		for _, m := range bunRe.FindAllSubmatch(b, -1) {
			out = append(out, Package{Eco: "npm", Name: string(m[1]), Version: string(m[2]), From: string(m[3])})
		}
	case "packages.lock.json":
		var l struct {
			Dependencies map[string]map[string]struct{ Resolved, Type string }
		}
		if json.Unmarshal(b, &l) != nil {
			return nil
		}
		seen := map[Package]bool{}
		for _, f := range l.Dependencies {
			for n, d := range f {
				if x := (Package{Eco: "NuGet", Name: n, Version: d.Resolved, Deep: d.Type == "Transitive"}); d.Resolved != "" && !seen[x] {
					seen[x] = true
					out = append(out, x)
				}
			}
		}
	case "pom.xml":
		type dep struct {
			Group    string `xml:"groupId"`
			Artifact string `xml:"artifactId"`
			Version  string `xml:"version"`
			Scope    string `xml:"scope"`
		}
		var l struct {
			Version string `xml:"version"`
			Parent  dep    `xml:"parent"`
			Props   struct {
				All []struct {
					XMLName xml.Name
					Text    string `xml:",chardata"`
				} `xml:",any"`
			} `xml:"properties"`
			Deps    []dep `xml:"dependencies>dependency"`
			Managed []dep `xml:"dependencyManagement>dependencies>dependency"`
		}
		d := xml.NewDecoder(bytes.NewReader(b))
		d.Strict = false
		if d.Decode(&l) != nil {
			return nil
		}
		prop := map[string]string{"project.version": l.Version, "project.parent.version": l.Parent.Version}
		for _, p := range l.Props.All {
			prop[p.XMLName.Local] = strings.TrimSpace(p.Text)
		}
		all := append(l.Deps, l.Managed...)
		if l.Parent.Artifact != "" {
			all = append(all, l.Parent)
		}
		for _, d := range all {
			v := propRe.ReplaceAllStringFunc(d.Version, func(s string) string { return prop[s[2:len(s)-1]] })
			if v != "" && !strings.ContainsAny(v, "$[(,") {
				out = append(out, Package{Eco: "Maven", Name: d.Group + ":" + d.Artifact, Version: v, Dev: d.Scope == "test"})
			}
		}
	}
	return out
}
