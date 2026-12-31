package scan

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Inside is what the code of a published package can do. It is read in memory, never unpacked and never run.
type Inside struct {
	Eco     string   `json:"eco"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Files   int      `json:"files"`
	Script  string   `json:"script,omitempty"` // what runs while it is installed
	Can     []Trait  `json:"can"`
	Level   string   `json:"level"` // sure, look or nothing
	Why     []string `json:"why,omitempty"`
}

// Trait is one thing the code does, and where.
type Trait struct {
	Kind    string `json:"kind"`
	At      string `json:"at"`
	Text    string `json:"text"`
	Install bool   `json:"install,omitempty"` // happens while it is installed
}

// Traits in the words of a person.
var Traits = map[string]string{
	"unread": "has a file that is too long to be read here",
	"net":    "talks to the internet", "run": "starts other programs", "keys": "reads files with passwords and keys", "env": "reads all environment variables at once",
	"drop": "sends to an address that thieves like to use", "bare": "talks to a computer that has a number and no name", "hidden": "runs code that is hidden from readers", "scrambled": "contains code made unreadable on purpose", "binary": "brings a finished program that nobody can read",
	"wallet": "looks for crypto wallets",
}

var (
	reNet    = regexp.MustCompile(`\bhttps?\.(?:request|get)\s*\(|\bfetch\s*\(|\baxios\b|XMLHttpRequest|\bnet\.(?:connect|createConnection)\s*\(|\bdns\.(?:lookup|resolve)|requests\.(?:get|post|put)\s*\(|urllib(?:\.request|2)?\.(?:urlopen|Request|urlretrieve)|http\.client|socket\.socket\s*\(|\bhttpx\.|\bcurl\s+-|\bwget\s|Invoke-WebRequest|\bureq::|reqwest::|TcpStream::connect`)
	reRun    = regexp.MustCompile(`child_process|\bexecSync\s*\(|\bspawnSync?\s*\(|subprocess\.(?:run|Popen|call|check_output|check_call)|os\.(?:system|popen|startfile)\s*\(|Command::new|powershell(?:\.exe)?\s|\bcmd(?:\.exe)? /c`)
	reKeys   = regexp.MustCompile(`\.ssh/(?:id_|\*|known)|['"/\\]\.ssh['"]|\bid_rsa\b|\bid_ed25519\b|\.aws/credentials|['"]\.aws['"]|\.npmrc|\.pypirc|\.netrc|\.git-credentials|\.docker/config\.json|\.kube/config|gcloud/(?:credentials|application_default)|Login Data|Local State|cookies\.sqlite|logins\.json|leveldb|169\.254\.169\.254|\.claude\.json|\.config/gh/hosts`)
	reWallet = regexp.MustCompile(`(?i)\bmetamask\b|nkbihfbeogaeaoehlefnkodbefgpgknn|Exodus/exodus|\.electrum|Ledger Live|wallet\.dat|\bphantom\b.{0,40}\bwallet\b|\.config/solana/id\.json`)
	reEnv    = regexp.MustCompile(`JSON\.stringify\s*\(\s*process\.env\s*[,)]|(?:Object\.(?:entries|assign)\s*\((?:\{\},\s*)?process\.env\s*\))|\.\.\.process\.env[^\n]{0,80}(?:body|data|send|post)|(?:dict|str|json\.dumps)\s*\(\s*(?:dict\()?\s*os\.environ|os\.environ\.(?:copy|items)\s*\(`)
	reDrop   = regexp.MustCompile(`discord(?:app)?\.com/api/webhooks|api\.telegram\.org/bot|hooks\.slack\.com/services/T|webhook\.site|\bngrok(?:-free)?\.(?:io|app|dev)|pipedream\.net|requestbin|oastify\.com|\boast\.(?:pro|live|site|fun|me|online)|interact\.sh|burpcollaborator|pastebin\.com/raw|transfer\.sh|\bfile\.io/`)
	reIP     = regexp.MustCompile(`https?://(?:\d{1,3}\.){3}\d{1,3}[:/"'` + "`" + `]`)
	reLocal  = regexp.MustCompile(`https?://(?:127\.|0\.0\.0\.0|10\.|192\.168\.|172\.(?:1[6-9]|2\d|3[01])\.|1\.1\.1\.1|8\.8\.|1\.2\.3\.4|169\.254\.)`)
	reHidden = regexp.MustCompile(`\beval\s*\(\s*(?:atob|Buffer\.from|unescape|String\.fromCharCode|decodeURIComponent)|new Function\s*\(\s*(?:atob|Buffer\.from)|\b(?:exec|eval)\s*\(\s*(?:compile\s*\(\s*)?(?:__import__\(['"](?:base64|zlib|marshal|codecs)|base64\.|zlib\.|marshal\.|codecs\.|bytes\.fromhex|bytes\(\[)|_compile\s*\(\s*(?:Buffer\.from|atob)|exec\s*\(\s*\w+\.decrypt\s*\(`)
	reNames  = regexp.MustCompile(`\b_0x[0-9a-f]{4,6}\b`)
	reCode   = map[string]bool{".js": true, ".cjs": true, ".mjs": true, ".py": true, ".sh": true, ".ps1": true, ".rs": true, ".bat": true}
	rePlaces = regexp.MustCompile(`(?:^|/)(?:tests?|__tests__|specs?|docs?|examples?|benchmarks?|fixtures|samples?)/|\.(?:test|spec|min)\.[cm]?js$|\.d\.ts$|(?:^|/)test_[^/]+\.py$`)
	reCalled = regexp.MustCompile(`[\w./-]+\.(?:[cm]?js|py|sh|ps1|bat)\b`)
	reNeeds  = regexp.MustCompile(`(?:require\s*\(\s*|from\s*|import\s*\(?\s*)["'](\.{1,2}/[^"']+)["']`)
)

// CanUnpack says whether the code of a package from there can be read here.
func CanUnpack(p Package) bool {
	return (p.Eco == "npm" || p.Eco == "PyPI" || p.Eco == "crates.io") && p.Version != "" && (p.From == "" || strings.HasPrefix(p.From, "https://registry.npmjs.org/") || strings.HasPrefix(p.From, "https://registry.yarnpkg.com/"))
}

const unpackMost = 48 << 20

// Unpack fetches a package from its registry, which learns the name and the version, and reads what is in it.
func Unpack(ctx context.Context, p Package) (*Inside, error) {
	f, err := open(ctx, p)
	if err != nil {
		return nil, err
	}
	return Look(p, f), nil
}

// Read fetches a package like Unpack, and also tells every name in its code.
func Read(ctx context.Context, p Package) (*Inside, *Words, error) {
	f, err := open(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	return Look(p, f), wordsOf(f), nil
}

func open(ctx context.Context, p Package) ([]packed, error) {
	var at string
	n, v := p.Name, strings.TrimPrefix(p.Version, "v")
	switch p.Eco {
	case "npm":
		at = "https://registry.npmjs.org/" + strings.ReplaceAll(url.PathEscape(n), "%2F", "/") + "/-/" + url.PathEscape(path.Base(n)) + "-" + url.PathEscape(v) + ".tgz"
		if p.From != "" { // what the lock file names is what gets installed, whatever it is called
			_, rest, _ := strings.Cut(strings.TrimPrefix(p.From, "https://"), "/")
			rest, _, _ = strings.Cut(rest, "#")
			at = "https://registry.npmjs.org/" + rest
		}
	case "crates.io":
		at = "https://static.crates.io/crates/" + url.PathEscape(n) + "/" + url.PathEscape(n) + "-" + url.PathEscape(v) + ".crate"
	case "PyPI":
		var x struct {
			Urls []struct {
				Type string `json:"packagetype"`
				URL  string
				Size int64
			}
		}
		if err := fetch(ctx, "https://pypi.org/pypi/"+url.PathEscape(n)+"/"+url.PathEscape(v)+"/json", 32<<20, &x); err != nil {
			return nil, err
		}
		for _, want := range []string{"sdist", "bdist_wheel"} { // the first runs setup.py, so it is the one to look at
			for _, u := range x.Urls {
				if at == "" && u.Type == want && u.Size <= unpackMost && strings.HasPrefix(u.URL, "https://files.pythonhosted.org/") {
					at = u.URL
				}
			}
		}
	}
	if at == "" {
		return nil, fmt.Errorf("there is nothing to read for %s", p)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", at, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "revlock")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, unpackMost+1))
	if err != nil {
		return nil, err
	}
	if len(b) > unpackMost {
		return nil, fmt.Errorf("%s is too big to read", p)
	}
	return entries(b)
}

type packed struct {
	path string
	mode int64
	text []byte
	cut  bool // too long to be read, only its beginning is here
}

// entries lists the files of a .tgz, .crate, .whl or .zip without writing any of them.
func entries(b []byte) (out []packed, err error) {
	total := 0
	keep := func(name string, mode int64, size int64, r io.Reader) {
		_, p, ok := strings.Cut(strings.TrimPrefix(path.Clean("/"+name), "/"), "/")
		if !ok {
			p = name
		}
		p = strings.Map(func(r rune) rune { // the name is a stranger's text and ends up on screens and with an AI
			if r < 32 || r == 127 || r == utf8.RuneError {
				return -1
			}
			return r
		}, p)
		f := packed{path: p[:min(len(p), 200)], mode: mode}
		code := reCode[strings.ToLower(path.Ext(p))]
		if (code || size <= 256<<10) && size <= 4<<20 && total < 96<<20 && len(out) < 20000 {
			f.text, _ = io.ReadAll(io.LimitReader(r, 4<<20))
			total += len(f.text)
		} else {
			f.text, f.cut = make([]byte, 16), code
			io.ReadFull(r, f.text)
		}
		out = append(out, f)
	}
	if bytes.HasPrefix(b, []byte("PK")) {
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File {
			if r, err := f.Open(); err == nil && !f.FileInfo().IsDir() {
				keep("package/"+f.Name, int64(f.Mode()), int64(f.UncompressedSize64), r)
				r.Close()
			}
		}
		return out, nil
	}
	g, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	t := tar.NewReader(io.LimitReader(g, 600<<20))
	for {
		h, err := t.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg {
			keep(h.Name, h.Mode, h.Size, t)
		}
	}
}

// Look says what the files of a package can do and how bad that is.
func Look(p Package, files []packed) *Inside {
	in := &Inside{Eco: p.Eco, Name: p.Name, Version: p.Version, Files: len(files), Can: []Trait{}}
	by := map[string][]byte{}
	for _, f := range files {
		by[f.path] = f.text
	}
	// What runs while it is installed, and the files that leads to.
	at := map[string]bool{}
	var line string
	switch p.Eco {
	case "npm":
		var x struct{ Scripts map[string]string }
		json.Unmarshal(by["package.json"], &x)
		for _, k := range []string{"preinstall", "install", "postinstall"} {
			if s := x.Scripts[k]; s != "" {
				line += s + "\n"
			}
		}
		if line == "" && by["binding.gyp"] != nil {
			line = "node-gyp rebuild\n"
		}
	case "PyPI":
		if s := by["setup.py"]; s != nil {
			at["setup.py"] = true
			line = "python setup.py"
		}
	case "crates.io":
		if by["build.rs"] != nil {
			at["build.rs"] = true
			line = "build.rs"
		}
	}
	in.Script = strings.TrimSpace(line)
	for _, m := range reCalled.FindAllString(line, -1) {
		at[path.Clean(strings.TrimPrefix(m, "./"))] = true
	}
	if p.Eco == "npm" {
		for _, m := range regexp.MustCompile(`\bnode\s+([\w./-]+)`).FindAllStringSubmatch(line, -1) {
			for _, x := range []string{"", ".js", ".cjs", "/index.js"} {
				if q := path.Clean(m[1] + x); by[q] != nil {
					at[q] = true
				}
			}
		}
		for more := true; more && len(at) < 60; {
			more = false
			for f := range at {
				for _, m := range reNeeds.FindAllSubmatch(by[f], -1) {
					for _, x := range []string{"", ".js", ".cjs", ".mjs", "/index.js"} {
						if q := path.Join(path.Dir(f), string(m[1])) + x; by[q] != nil && !at[q] {
							at[q], more = true, true
						}
					}
				}
			}
		}
	}
	seen := map[string]int{}
	add := func(kind, at string, from int, text []byte, install bool) {
		if i, ok := seen[kind]; ok { // one place is enough, and one that runs at once is the better one
			if install && !in.Can[i].Install {
				in.Can[i].At, in.Can[i].Text, in.Can[i].Install = at, clip(text, from), true
			}
			return
		}
		seen[kind] = len(in.Can)
		in.Can = append(in.Can, Trait{kind, at, clip(text, from), install})
	}
	if line != "" {
		read([]byte(line), "package.json", true, add)
	}
	together := ""
	for _, f := range files {
		if len(f.text) >= 4 && (bytes.HasPrefix(f.text, []byte("\x7fELF")) || bytes.HasPrefix(f.text, []byte("MZ")) || bytes.HasPrefix(f.text, []byte{0xcf, 0xfa, 0xed, 0xfe}) || bytes.HasPrefix(f.text, []byte{0xca, 0xfe, 0xba, 0xbe}) && !strings.HasSuffix(f.path, ".class")) {
			add("binary", f.path, -1, nil, false)
			continue
		}
		if !at[f.path] && (!reCode[strings.ToLower(path.Ext(f.path))] || rePlaces.MatchString(f.path)) { // what runs is read, whatever it is called
			continue
		}
		if f.cut {
			add("unread", f.path, -1, nil, at[f.path])
			continue
		}
		got := read(f.text, f.path, at[f.path], add)
		if (got["keys"] || got["env"] || got["wallet"]) && (got["drop"] || (got["net"] || got["bare"]) && at[f.path]) {
			together = f.path
		}
	}
	sure := func(s string) { in.Level, in.Why = "sure", append(in.Why, s) }
	look := func(s string) {
		if in.Level == "" {
			in.Level = "look"
		}
		in.Why = append(in.Why, s)
	}
	has := func(k string) *Trait {
		if i, ok := seen[k]; ok {
			return &in.Can[i]
		}
		return nil
	}
	atOnce := func(k string) bool { t := has(k); return t != nil && t.Install }
	if together != "" {
		sure("It reads passwords or keys and sends something away, in " + together + ".")
	}
	if atOnce("hidden") {
		sure("It runs hidden code while it is installed.")
	}
	if (atOnce("drop") || atOnce("bare")) && together == "" {
		sure("While it is installed, it contacts an address that thieves like to use.")
	}
	if atOnce("scrambled") && !atOnce("hidden") {
		sure("What runs while it is installed was made unreadable on purpose.")
	}
	if atOnce("unread") {
		look("What runs while it is installed is too long to be read.")
	}
	if in.Level == "" {
		if atOnce("keys") || atOnce("wallet") {
			look("While it is installed, it reads files with passwords and keys.")
		}
		if has("hidden") != nil {
			look("It runs code that is hidden from readers.")
		}
		if has("scrambled") != nil {
			look("Part of its code was made unreadable on purpose.")
		}
		if has("drop") != nil && has("keys") != nil {
			look("It knows where passwords lie, and an address that thieves like to use.")
		}
	}
	return in
}

// signs are the words by which a trait is found at once. The exact expression then looks only around them.
var signs = []struct {
	kind  string
	exact *regexp.Regexp
	words []string
}{
	{"net", reNet, []string{"http", "fetch", "axios", "net.", "dns.", "urllib", "socket", "curl ", "wget", "Invoke-Web", "ureq::", "reqwest::", "TcpStream"}},
	{"run", reRun, []string{"child_process", "execSync", "spawn", "subprocess", "os.", "Command::new", "powershell", "cmd"}},
	{"keys", reKeys, []string{".ssh", "id_rsa", "id_ed25519", ".aws", ".npmrc", ".pypirc", ".netrc", ".git-credentials", ".docker/", ".kube/", "gcloud/", "Login Data", "Local State", "cookies.sqlite", "logins.json", "leveldb", "169.254.169.254", ".claude.json", "gh/hosts"}},
	{"wallet", reWallet, []string{"etamask", "nkbihfbe", "Exodus", ".electrum", "Ledger", "wallet", "solana"}},
	{"env", reEnv, []string{"process.env", "os.environ"}},
	{"hidden", reHidden, []string{"eval", "new Function", "exec", "_compile"}},
	{"drop", reDrop, []string{"api/webhooks", "api.telegram", "hooks.slack", "webhook.site", "ngrok", "pipedream", "requestbin", "oastify", "oast.", "interact.sh", "burpcollab", "pastebin", "transfer.sh", "file.io"}},
	{"bare", reIP, []string{"http://", "https://"}},
}

// read notes what one file does.
func read(b []byte, at string, install bool, add func(kind, at string, from int, text []byte, install bool)) map[string]bool {
	got := map[string]bool{}
	for _, x := range signs {
		if m := around(b, x.exact, x.words, x.kind == "bare"); m >= 0 {
			got[x.kind] = true
			add(x.kind, fmt.Sprintf("%s:%d", at, 1+bytes.Count(b[:m], []byte{'\n'})), m, b, install)
		}
	}
	if i := scrambled(b); i >= 0 {
		got["scrambled"] = true
		add("scrambled", fmt.Sprintf("%s:%d", at, 1+bytes.Count(b[:i], []byte{'\n'})), i, b, install)
	}
	return got
}

// around is where the expression fits for the first time close to one of the words, outside a comment. -1 is nowhere.
func around(b []byte, exact *regexp.Regexp, words []string, away bool) int {
	best := -1
	for _, w := range words {
		for i, n := 0, 0; n < 400; n++ {
			j := bytes.Index(b[i:], []byte(w))
			if j < 0 || best >= 0 && i+j > best+120 {
				break
			}
			i += j
			from, to := max(0, i-120), min(len(b), i+len(w)+200)
			if m := exact.FindIndex(b[from:to]); m != nil {
				if k := from + m[0]; !remark(b, k) && !(away && reLocal.Match(b[k:min(len(b), k+60)])) {
					if best < 0 || k < best {
						best = k
					}
					break
				}
			}
			i += len(w)
		}
	}
	return best
}

// remark says whether that place is in a comment.
func remark(b []byte, at int) bool {
	from := bytes.LastIndexByte(b[:at], '\n') + 1
	l := bytes.TrimLeft(b[from:at], " \t")
	switch {
	case bytes.HasPrefix(l, []byte("//")), bytes.HasPrefix(l, []byte("# ")), bytes.HasPrefix(l, []byte("#!")):
		return true
	case bytes.HasPrefix(l, []byte("/*")):
		return !bytes.Contains(l, []byte("*/")) // code that follows a comment in the same line is code
	case bytes.HasPrefix(l, []byte("* ")):
		up := bytes.LastIndex(b[:from], []byte("/*")) // only inside of a comment that is still open
		return up >= 0 && !bytes.Contains(b[up:at], []byte("*/")) && len(bytes.TrimSpace(b[bytes.LastIndexByte(b[:up], '\n')+1:up])) == 0
	}
	return false
}

// scrambled tells code that was made unreadable from code that was only made small, and says where it starts.
func scrambled(b []byte) int {
	if bytes.Count(b, []byte("_0x")) >= 40 {
		if m := reNames.FindAllIndex(b, 40); len(m) >= 40 {
			return m[0][0]
		}
	}
	for _, w := range []string{"eval(", "exec(", "new Function("} { // one very long text that means nothing, right next to what runs it
		for i, n := 0, 0; n < 50; n++ {
			j := bytes.Index(b[i:], []byte(w))
			if j < 0 {
				break
			}
			i += j + len(w)
			q := b[i:min(len(b), i+8000)]
			if m := bytes.IndexAny(q[:min(len(q), 200)], "\"'`"); m >= 0 {
				k := m + 1
				for k < len(q) && (q[k] >= '0' && q[k] <= '9' || q[k]|32 >= 'a' && q[k]|32 <= 'z' || q[k] == '+' || q[k] == '/' || q[k] == '=') {
					k++
				}
				if k-m > 2000 && muddle(q[m+1:k]) > 5.4 {
					return i
				}
			}
		}
	}
	return -1
}

func muddle(b []byte) (e float64) {
	var n [256]float64
	for _, c := range b {
		n[c]++
	}
	for _, x := range n {
		if x > 0 {
			p := x / float64(len(b))
			e -= p * math.Log2(p)
		}
	}
	return
}

func clip(b []byte, at int) string {
	if at < 0 || len(b) == 0 {
		return ""
	}
	from := max(bytes.LastIndexByte(b[:at], '\n')+1, at-60)
	to := len(b)
	if i := bytes.IndexByte(b[at:], '\n'); i >= 0 {
		to = at + i
	}
	return strings.ToValidUTF8(strings.TrimSpace(string(b[from:min(to, from+180)])), "")
}

// News is what a version can do that the one before could not.
func (in *Inside) News(old *Inside) (out []string) {
	for _, t := range in.Can {
		if t.Kind == "net" || t.Kind == "bare" || t.Kind == "unread" || t.Kind == "binary" && in.Script == "" {
			continue // too many good packages learn that
		}
		i := slices.IndexFunc(old.Can, func(o Trait) bool { return o.Kind == t.Kind && (o.Install || !t.Install) })
		if i < 0 {
			s := Traits[t.Kind]
			if t.Install {
				s += " while it is installed"
			}
			out = append(out, s)
		}
	}
	if in.Script != "" && old.Script == "" {
		out = append(out, "runs a program of its own while it is installed")
	}
	return
}

// Latest is the version that somebody gets who installs a package now.
func Latest(ctx context.Context, eco, name string) (string, error) {
	switch eco {
	case "npm":
		var x struct{ Version string }
		err := fetch(ctx, "https://registry.npmjs.org/"+strings.ReplaceAll(url.PathEscape(name), "%40", "@")+"/latest", 8<<20, &x)
		return x.Version, err
	case "PyPI":
		var x struct{ Info struct{ Version string } }
		err := fetch(ctx, "https://pypi.org/pypi/"+url.PathEscape(name)+"/json", 32<<20, &x)
		return x.Info.Version, err
	case "crates.io":
		var x struct {
			Crate struct {
				Version string `json:"max_stable_version"`
			}
		}
		err := fetch(ctx, "https://crates.io/api/v1/crates/"+url.PathEscape(name), 8<<20, &x)
		return x.Crate.Version, err
	}
	return "", fmt.Errorf("packages from %s cannot be read yet", eco)
}
