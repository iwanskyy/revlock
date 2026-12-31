package scan

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"debug/buildinfo"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Image is what a finished container image holds. It is read as it comes out of Docker, without starting it.
type Image struct {
	OS       string // alpine, debian, ubuntu and so on
	Release  string // 3.22, 13, 24.04
	Files    int
	Packages []ImagePackage
	Secrets  []ImageSecret
	Root     bool     // runs with all rights
	History  []string // folders of a git history that came along
	Unread   int      // layers in a form that cannot be read here
	Unlisted bool     // the packages of the system are kept in a form that cannot be read here
}

type ImagePackage struct {
	Package
	Path string
	Base bool // came with the system or a tool and not with the project
}

type ImageSecret struct {
	Finding
	Gone bool // deleted in a later step, which does not take it out of the image
}

type sheet struct {
	pk    map[string][]Package
	files map[string][]byte // the few that say what the image is
	keys  []Finding
	git   []string
	wrote map[string]bool // files the secrets and the packages were read from
	gone  []string        // files and folders that this layer deletes
	n     int
	odd   bool // holds a list of packages that cannot be read
}

const (
	imageText = 1 << 20   // no one writes longer settings
	imageBig  = 200 << 20 // programs and archives
)

// ReadImage reads what "docker image save" writes.
func ReadImage(r io.Reader) (*Image, error) {
	layers, blobs := map[string]*sheet{}, map[string][]byte{}
	im := &Image{}
	odd := map[string]bool{}
	t := tar.NewReader(r)
	for {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the image cannot be read: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		b := bufio.NewReaderSize(t, 64<<10)
		top, _ := b.Peek(512)
		var in io.Reader = b
		switch {
		case bytes.HasPrefix(top, []byte{0x1f, 0x8b}):
			z, err := gzip.NewReader(b)
			if err != nil {
				return nil, err
			}
			in = z
		case bytes.HasPrefix(top, []byte{0x28, 0xb5, 0x2f, 0xfd}):
			odd[h.Name] = true
			continue
		case len(top) >= 262 && string(top[257:262]) == "ustar":
		default:
			if h.Size <= 8<<20 {
				blobs[h.Name], _ = io.ReadAll(b)
			}
			continue
		}
		l, err := readLayer(in)
		if err != nil {
			return nil, fmt.Errorf("a layer of the image cannot be read: %w", err)
		}
		layers[h.Name] = l
	}
	var man []struct {
		Config string
		Layers []string
	}
	if json.Unmarshal(blobs["manifest.json"], &man) != nil || len(man) == 0 {
		return nil, fmt.Errorf("this is not an image")
	}
	im.settle(man[0].Layers, layers, odd)
	im.setup(blobs[man[0].Config])
	return im, nil
}

func readLayer(r io.Reader) (*sheet, error) {
	l := &sheet{pk: map[string][]Package{}, files: map[string][]byte{}, wrote: map[string]bool{}}
	t := tar.NewReader(r)
	for {
		h, err := t.Next()
		if err == io.EOF {
			return l, nil
		}
		if err != nil {
			return nil, err
		}
		p := strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		dir, base := path.Split(p)
		if x, ok := strings.CutPrefix(base, ".wh."); ok {
			if x == ".wh..opq" {
				l.gone = append(l.gone, dir)
			} else {
				l.gone = append(l.gone, dir+x)
			}
			continue
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		l.n++
		if base == "HEAD" && path.Base(dir) == ".git" {
			l.git, l.wrote[p] = append(l.git, path.Clean(dir)), true
		}
		read := func(most int64) []byte {
			if h.Size > most {
				return nil
			}
			b, _ := io.ReadAll(t)
			return b
		}
		switch {
		case p == "etc/os-release" || p == "usr/lib/os-release":
			l.files[p] = read(imageText)
		case p == "lib/apk/db/installed" || p == "usr/lib/apk/db/installed":
			l.pk[p] = apk(read(64 << 20))
		case p == "var/lib/dpkg/status" || strings.HasPrefix(p, "var/lib/dpkg/status.d/") && !strings.HasSuffix(p, ".md5sums"):
			l.pk[p] = dpkg(read(64 << 20))
		case strings.HasSuffix(p, "/rpm/rpmdb.sqlite"):
			var err error
			if l.pk[p], err = rpms(read(imageBig)); err != nil {
				l.odd = true
			}
		case (strings.HasSuffix(p, "/rpm/Packages") || strings.HasSuffix(p, "/rpm/Packages.db")) && h.Size > 0:
			l.odd = true
		case h.FileInfo().Mode()&0o111 != 0 && h.Size > 1<<20 && !strings.Contains(base, ".so"):
			l.pk[p] = goParts(read(imageBig))
		case strings.HasSuffix(base, ".jar") || strings.HasSuffix(base, ".war"):
			l.pk[p] = jar(read(imageBig), 0)
		default:
			if k := installed(p); k != nil {
				l.pk[p] = k(read(16 << 20))
			} else if h.Size > 0 && h.Size <= imageText && ours(p) && !Skip(p) {
				if b := read(imageText); !bytes.Contains(b, []byte{0}) {
					if f := Secrets(p, b); len(f) > 0 {
						l.keys, l.wrote[p] = append(l.keys, f...), true
					}
				}
			}
		}
	}
}

// ours says whether a path can hold the project's own files, and not those of the system.
func ours(p string) bool {
	top, rest, deep := strings.Cut(p, "/")
	switch top {
	case "bin", "sbin", "lib", "lib64", "dev", "proc", "sys", "run", "boot":
		return false
	case "usr":
		return deep && (strings.HasPrefix(rest, "src/") && !strings.HasPrefix(rest, "src/python") || strings.HasPrefix(rest, "share/nginx/html"))
	case "var":
		return strings.HasPrefix(rest, "www/") || strings.HasPrefix(rest, "task/")
	case "etc":
		for _, s := range []string{"ssl/", "ca-certificates", "apt/", "apk/", "pki/", "alternatives/", "pam.d/"} {
			if strings.HasPrefix(rest, s) {
				return false
			}
		}
		return true
	case "opt":
		if strings.HasPrefix(rest, "yarn") {
			return false
		}
	}
	return !strings.Contains(p, "/_cacache/") && !strings.Contains(p, "/site-packages/")
}

var gemspecRe = regexp.MustCompile(`specifications/(?:default/)?([\w.-]+)-(\d[\w.]*)\.gemspec$`)

// installed picks the reader for a file that a package leaves behind where it is installed.
func installed(p string) func([]byte) []Package {
	dir, base := path.Split(p)
	switch {
	case base == "package.json":
		_, n, ok := cutLast(strings.TrimSuffix(dir, "/"), "node_modules/")
		if !ok || strings.Count(n, "/") > strings.Count(n[:min(1, len(n))], "@") {
			return nil
		}
		return func(b []byte) []Package {
			var x struct {
				Name, Version string
				License       any
			}
			if json.Unmarshal(b, &x) != nil || x.Name == "" || x.Version == "" {
				return nil
			}
			l, _ := x.License.(string)
			return []Package{{Eco: "npm", Name: x.Name, Version: x.Version, License: l}}
		}
	case base == "METADATA" && strings.HasSuffix(dir, ".dist-info/"), base == "PKG-INFO" && strings.HasSuffix(dir, ".egg-info/"):
		return func(b []byte) []Package {
			head, _, _ := strings.Cut(strings.ReplaceAll(string(b), "\r", ""), "\n\n")
			f := fields(head)
			if f["Name"] == "" || f["Version"] == "" {
				return nil
			}
			return []Package{{Eco: "PyPI", Name: f["Name"], Version: f["Version"]}}
		}
	case base == "installed.json" && strings.HasSuffix(dir, "vendor/composer/"):
		return func(b []byte) (out []Package) {
			var x struct {
				Packages []struct{ Name, Version string }
			}
			json.Unmarshal(b, &x)
			for _, p := range x.Packages {
				out = append(out, Package{Eco: "Packagist", Name: p.Name, Version: strings.TrimPrefix(p.Version, "v")})
			}
			return
		}
	}
	if m := gemspecRe.FindStringSubmatch(p); m != nil {
		return func([]byte) []Package { return []Package{{Eco: "RubyGems", Name: m[1], Version: m[2]}} }
	}
	return nil
}

func fields(s string) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && m[k] == "" && !strings.HasPrefix(l, " ") {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}

// apk reads what Alpine has installed. The public list goes by the source of a package.
func apk(b []byte) (out []Package) {
	for _, x := range strings.Split(string(b), "\n\n") {
		f := fields(x)
		n := f["o"]
		if n == "" {
			n = f["P"]
		}
		if n != "" && f["V"] != "" {
			out = append(out, Package{Eco: "Alpine", Name: n, Version: f["V"], License: f["L"]})
		}
	}
	return
}

// dpkg does the same for Debian and Ubuntu.
func dpkg(b []byte) (out []Package) {
	for _, x := range strings.Split(string(b), "\n\n") {
		f := fields(x)
		n, v := f["Package"], f["Version"]
		if n == "" || v == "" || f["Status"] != "" && !strings.HasSuffix(f["Status"], " installed") {
			continue
		}
		if s := f["Source"]; s != "" {
			s, own, ok := strings.Cut(s, " (")
			if n = s; ok {
				v = strings.TrimSuffix(own, ")")
			}
		}
		out = append(out, Package{Eco: "Debian", Name: n, Version: v})
	}
	return
}

// goParts reads which packages a Go program was built from. They are written in the program itself.
func goParts(b []byte) (out []Package) {
	if len(b) == 0 {
		return
	}
	i, err := buildinfo.Read(bytes.NewReader(b))
	if err != nil {
		return
	}
	if v := strings.TrimPrefix(i.GoVersion, "go"); v != i.GoVersion {
		v, _, _ = strings.Cut(v, " ")
		out = append(out, Package{Eco: "Go", Name: "stdlib", Version: v})
	}
	for _, d := range i.Deps {
		if d.Replace != nil {
			d = d.Replace
		}
		if d.Version != "" && d.Version != "(devel)" {
			out = append(out, Package{Eco: "Go", Name: d.Path, Version: d.Version})
		}
	}
	return
}

func jar(b []byte, deep int) (out []Package) {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return
	}
	for _, f := range z.File {
		inner := strings.HasSuffix(f.Name, ".jar") && deep == 0 && f.UncompressedSize64 < 64<<20
		if !inner && !(strings.HasPrefix(f.Name, "META-INF/maven/") && strings.HasSuffix(f.Name, "/pom.properties")) {
			continue
		}
		r, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(r, 64<<20))
		r.Close()
		if inner {
			out = append(out, jar(b, 1)...)
			continue
		}
		x := map[string]string{}
		for _, l := range strings.Split(string(b), "\n") {
			k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
			x[k] = v
		}
		if x["groupId"] != "" && x["artifactId"] != "" && x["version"] != "" {
			out = append(out, Package{Eco: "Maven", Name: x["groupId"] + ":" + x["artifactId"], Version: x["version"]})
		}
	}
	return
}

// settle puts the layers on top of each other, so that only what is really there at the end counts. Secrets are the
// exception: whoever has the image can open every layer.
func (im *Image) settle(order []string, layers map[string]*sheet, odd map[string]bool) {
	pk, files := map[string][]Package{}, map[string][]byte{}
	left := map[string]bool{} // files with secrets that are still there
	git := map[string]bool{}
	for _, n := range order {
		l := layers[n]
		if l == nil {
			if odd[n] {
				im.Unread++
			}
			continue
		}
		im.Files += l.n
		im.Unlisted = im.Unlisted || l.odd
		for _, g := range l.gone {
			drop := func(p string) bool { return p == g || strings.HasPrefix(p, strings.TrimSuffix(g, "/")+"/") }
			for p := range pk {
				if drop(p) {
					delete(pk, p)
				}
			}
			for p := range left {
				if drop(p) {
					delete(left, p)
				}
			}
		}
		for p, x := range l.pk {
			pk[p] = x
		}
		for p, x := range l.files {
			files[p] = x
		}
		for p := range l.wrote {
			left[p] = true
		}
		for _, g := range l.git {
			git[g] = true
		}
	}
	for g := range git {
		if left[g+"/HEAD"] {
			im.History = append(im.History, g)
		}
	}
	slices.Sort(im.History)
	seen := map[string]bool{}
	for _, n := range order {
		if l := layers[n]; l != nil {
			for _, f := range l.keys {
				if k := f.ID + f.Path; !seen[k] && (f.Sure || !strings.HasPrefix(f.Path, "etc/")) { // settings of the system look odd
					seen[k] = true
					im.Secrets = append(im.Secrets, ImageSecret{f, !left[f.Path]})
				}
			}
		}
	}
	rel := files["etc/os-release"]
	if len(rel) == 0 {
		rel = files["usr/lib/os-release"]
	}
	im.OS, im.Release = osRelease(rel)
	if x := strings.Split(im.Release, "."); im.OS == "alpine" && len(x) > 1 {
		im.Release = x[0] + "." + x[1]
	}
	var paths []string
	for p := range pk {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	have := map[string]int{}
	for _, p := range paths {
		var l []Package
		for _, x := range pk[p] {
			if x.Eco == "Alpine" || x.Eco == "Debian" || x.Eco == "rpm" {
				l = append(l, ofSystem(x, im.OS, im.Release)...)
			} else {
				l = append(l, x)
			}
		}
		for _, x := range l {
			system := strings.Contains(x.Eco, ":") || x.Eco == "Wolfi" || x.Eco == "Chainguard"
			base := system || strings.HasPrefix(p, "usr/local/go/") || strings.HasPrefix(p, "opt/yarn") || strings.HasPrefix(p, "usr/lib/") ||
				strings.HasPrefix(p, "usr/local/lib/node_modules/npm/") || strings.HasPrefix(p, "usr/local/lib/node_modules/corepack/")
			k := x.Eco + " " + x.String()
			if i, ok := have[k]; ok { // what the project brought counts more than what was there
				if im.Packages[i].Base && !base {
					im.Packages[i].Base, im.Packages[i].Path = false, p
				}
				continue
			}
			have[k] = len(im.Packages)
			im.Packages = append(im.Packages, ImagePackage{x, p, base})
		}
	}
}

// setup reads how the image is started and how it was built.
func (im *Image) setup(b []byte) {
	var c struct {
		Config struct {
			User string
			Env  []string
		} `json:"config"`
		History []struct {
			By string `json:"created_by"`
		} `json:"history"`
	}
	if json.Unmarshal(b, &c) != nil {
		return
	}
	u, _, _ := strings.Cut(c.Config.User, ":")
	im.Root = u == "" || u == "0" || u == "root"
	seen := map[string]bool{}
	add := func(where, text string) {
		for _, f := range Secrets(".env", []byte(text)) {
			if !seen[f.Shown] {
				seen[f.Shown], f.Path, f.Line = true, where, 0
				f.Lines = nil
				im.Secrets = append(im.Secrets, ImageSecret{f, false})
			}
		}
	}
	add("the settings of the image (ENV)", strings.Join(c.Config.Env, "\n"))
	for _, h := range c.History {
		// Values for one build step stand in front of it: |2 TOKEN=abc MODE=x /bin/sh -c …
		if s, ok := strings.CutPrefix(h.By, "|"); ok {
			s, _, _ = strings.Cut(s, " /bin/")
			add("the build steps of the image (ARG)", strings.Join(strings.Fields(s), "\n"))
		}
	}
}

// before compares versions of Debian, Ubuntu and Alpine by the rules of dpkg.
func before(a, b string) bool {
	epoch := func(s string) (string, string) {
		if e, r, ok := strings.Cut(s, ":"); ok {
			return e, r
		}
		return "0", s
	}
	ea, a := epoch(a)
	eb, b := epoch(b)
	if c := dpkgPart(ea, eb); c != 0 {
		return c < 0
	}
	rev := func(s string) (string, string) {
		if x, r, ok := cutLast(s, "-"); ok {
			return x, r
		}
		return s, "0"
	}
	ua, ra := rev(a)
	ub, rb := rev(b)
	if c := dpkgPart(ua, ub); c != 0 {
		return c < 0
	}
	return dpkgPart(ra, rb) < 0
}

func dpkgPart(a, b string) int {
	digit := func(s string, i int) bool { return i < len(s) && s[i] >= '0' && s[i] <= '9' }
	rank := func(s string, i int) int {
		switch {
		case i >= len(s) || digit(s, i):
			return 0
		case s[i] == '~':
			return -1
		case s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z':
			return int(s[i])
		}
		return int(s[i]) + 256
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for i < len(a) && !digit(a, i) || j < len(b) && !digit(b, j) {
			if x, y := rank(a, i), rank(b, j); x != y {
				return x - y
			}
			i, j = min(i+1, len(a)), min(j+1, len(b))
		}
		x, y := i, j
		for digit(a, i) {
			i++
		}
		for digit(b, j) {
			j++
		}
		p, q := strings.TrimLeft(a[x:i], "0"), strings.TrimLeft(b[y:j], "0")
		if len(p) != len(q) {
			return len(p) - len(q)
		}
		if c := strings.Compare(p, q); c != 0 {
			return c
		}
	}
	return 0
}
