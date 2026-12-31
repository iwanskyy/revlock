package scan

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Spot is one thing on this computer that somebody could use against its owner.
type Spot struct {
	Kind  string `json:"kind"`  // harm, hole, browser, ai, key, setting
	Level string `json:"level"` // sure, look, note
	Name  string `json:"name"`
	Where string `json:"where,omitempty"` // a path or a program, never a value
	Fix   string `json:"fix"`
}

type Laptop struct {
	Spots    []Spot    `json:"spots"`
	Programs int       `json:"programs"` // packages for the whole computer
	Editors  int       `json:"editors"`  // extensions of editors
	Browsers int       `json:"browsers"` // extensions of browsers
	Servers  int       `json:"servers"`  // tools of AI programs
	Settings int       `json:"settings"` // of the system, that could be read
	Asked    bool      `json:"asked"`    // the packages were looked up
	At       time.Time `json:"at"`
}

// Runs starts a program of the system that only answers a question.
type Runs func(ctx context.Context, name string, args ...string) (string, error)

const maxSpots = 60

// LookAtLaptop reads what is installed for the whole computer and how it is set up. It changes nothing.
func LookAtLaptop(ctx context.Context, home, root string, run Runs, look func(context.Context, []Package) ([]Verdict, error)) *Laptop {
	out := &Laptop{Spots: []Spot{}, At: time.Now()}
	at := map[Package]string{}
	for _, d := range []string{root + "/opt/homebrew/lib/node_modules", root + "/usr/local/lib/node_modules", root + "/usr/lib/node_modules", home + "/.npm-global/lib/node_modules", home + "/.nvm/versions/node/*/lib/node_modules", home + "/.volta/tools/image/packages/*/lib/node_modules", home + "/.bun/install/global/node_modules", home + "/AppData/Roaming/npm/node_modules"} {
		for _, p := range slices.Concat(glob(d+"/*/package.json"), glob(d+"/@*/*/package.json")) {
			var x struct{ Name, Version string }
			if readJSON(p, &x) && x.Name != "" && x.Version != "" {
				at[Package{Eco: "npm", Name: x.Name, Version: x.Version}] = p
			}
		}
	}
	for _, d := range []string{root + "/opt/homebrew/lib/python3.*/site-packages", root + "/usr/local/lib/python3.*/*-packages", home + "/Library/Python/3.*/lib/python/site-packages", home + "/.local/lib/python3.*/site-packages", home + "/.local/pipx/venvs/*/lib/python3.*/site-packages", home + "/.local/share/uv/tools/*/lib/python3.*/site-packages"} {
		for _, p := range glob(d + "/*.dist-info") {
			n, v, ok := strings.Cut(strings.TrimSuffix(filepath.Base(p), ".dist-info"), "-")
			if ok {
				at[Package{Eco: "PyPI", Name: strings.ToLower(strings.ReplaceAll(n, "_", "-")), Version: v}] = p
			}
		}
	}
	out.Programs = len(at)
	for _, d := range []string{".vscode", ".vscode-insiders", ".cursor", ".windsurf", ".vscode-oss"} {
		for _, p := range glob(filepath.Join(home, d, "extensions", "*", "package.json")) {
			var x struct{ Name, Publisher, Version string }
			if readJSON(p, &x) && x.Name != "" && x.Publisher != "" {
				out.Editors++
				at[Package{Eco: "VSCode", Name: x.Publisher + "." + x.Name, Version: x.Version}] = filepath.Dir(p)
			}
		}
	}
	out.browsers(home)
	out.tools(home)
	out.keys(home)

	var wg sync.WaitGroup
	var said []Spot
	wg.Add(2)
	go func() { defer wg.Done(); said, out.Settings = settings(ctx, run) }()
	var found []Verdict
	go func() {
		defer wg.Done()
		if look == nil || len(at) == 0 {
			return
		}
		var l []Package
		for p := range at {
			l = append(l, p)
		}
		var err error
		found, err = look(ctx, l)
		out.Asked = err == nil
	}()
	wg.Wait()
	out.Spots = append(out.Spots, said...)
	for _, v := range found {
		p := v.Package
		p.From, p.License, p.Dev, p.Deep, p.Script = "", "", false, false, false
		if v.Bad {
			out.add("harm", "sure", v.Package.String()+" is known to do harm", at[p], "Remove it now. Then change every password and key that was on this computer.")
		} else {
			out.add("hole", "look", v.Package.String()+" has known holes", at[p], "Bring it up to date.")
		}
	}
	order := []string{"sure", "look", "note"}
	slices.SortStableFunc(out.Spots, func(a, b Spot) int { return slices.Index(order, a.Level) - slices.Index(order, b.Level) })
	short := strings.NewReplacer(home+string(filepath.Separator), "~/")
	for i := range out.Spots {
		out.Spots[i].Where = short.Replace(out.Spots[i].Where)
	}
	return out
}

func (l *Laptop) add(kind, level, name, where, fix string) {
	if len(l.Spots) < maxSpots || level == "sure" {
		l.Spots = append(l.Spots, Spot{kind, level, name, where, fix})
	}
}

func glob(p string) []string { l, _ := filepath.Glob(p); return l }

func readSome(p string) []byte {
	if s, err := os.Stat(p); err != nil || !s.Mode().IsRegular() || s.Size() > 8<<20 {
		return nil
	}
	b, _ := os.ReadFile(p)
	return b
}

func readJSON(p string, v any) bool { b := readSome(p); return b != nil && json.Unmarshal(b, v) == nil }

// browsers looks at extensions that can read every page.
func (l *Laptop) browsers(home string) {
	base := []string{home + "/Library/Application Support", home + "/.config", home + "/AppData/Local"}
	seen := map[string]bool{}
	for _, b := range base {
		for _, d := range []string{"Google/Chrome", "Google/Chrome/User Data", "google-chrome", "BraveSoftware/Brave-Browser", "BraveSoftware/Brave-Browser/User Data", "Microsoft Edge", "Microsoft/Edge/User Data", "microsoft-edge", "Arc/User Data", "Vivaldi", "chromium", "Chromium"} {
			for _, p := range glob(filepath.Join(b, d, "*", "Extensions", "*", "*", "manifest.json")) {
				var x struct {
					Name, UpdateURL string
					Update          string   `json:"update_url"`
					Permissions     []any    `json:"permissions"`
					Hosts           []string `json:"host_permissions"`
					Locale          string   `json:"default_locale"`
				}
				id := filepath.Base(filepath.Dir(filepath.Dir(p)))
				if seen[id] || !readJSON(p, &x) {
					continue
				}
				seen[id] = true
				l.Browsers++
				has := map[string]bool{}
				for _, y := range x.Permissions {
					if s, ok := y.(string); ok {
						has[s] = true
					}
				}
				for _, y := range x.Hosts {
					has[y] = true
				}
				every := has["<all_urls>"] || has["*://*/*"] || has["https://*/*"] || has["http://*/*"]
				name := x.Name
				if m, ok := strings.CutPrefix(name, "__MSG_"); ok {
					var t map[string]struct{ Message string }
					readJSON(filepath.Join(filepath.Dir(p), "_locales", x.Locale, "messages.json"), &t)
					name = id
					for k, v := range t {
						if strings.EqualFold(k, strings.TrimSuffix(m, "__")) && v.Message != "" {
							name = v.Message
						}
					}
				}
				if len(name) > 80 {
					name = name[:80]
				}
				store := strings.Contains(x.Update, "google.com/") || strings.Contains(x.Update, "microsoft.com/")
				switch {
				case every && !store:
					l.add("browser", "look", name+" reads every page, and it did not come from the store", filepath.Dir(p), "Remove it from the browser if you did not put it there yourself.")
				case every && (has["cookies"] || has["debugger"] || has["nativeMessaging"]):
					l.add("browser", "note", name+" can read every page you open and take over your logins", filepath.Dir(p), "Keep it only if you use it. In the browser you can let it work on chosen pages only.")
				}
			}
		}
	}
}

var (
	pinned  = regexp.MustCompile(`.@v?\d|==\d|#[0-9a-f]{7,40}$`)
	keyName = regexp.MustCompile(`(?i)key|token|secret|passw`)
)

// tools looks at the programs that AI tools start by themselves.
func (l *Laptop) tools(home string) {
	app := home + "/Library/Application Support"
	for _, f := range []string{home + "/.claude.json", app + "/Claude/claude_desktop_config.json", home + "/.config/Claude/claude_desktop_config.json", home + "/.cursor/mcp.json", home + "/.gemini/settings.json", app + "/Code/User/mcp.json", home + "/.config/Code/User/mcp.json", home + "/.codeium/windsurf/mcp_config.json"} {
		var x map[string]json.RawMessage
		if !readJSON(f, &x) {
			continue
		}
		var s map[string]struct {
			Command string
			Args    []string
			URL     string
			Env     map[string]string
		}
		raw := x["mcpServers"]
		if raw == nil {
			raw = x["servers"]
		}
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		var names []string
		for n := range s {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, n := range names {
			v := s[n]
			l.Servers++
			if c := strings.TrimSuffix(filepath.Base(v.Command), ".cmd"); slices.Contains([]string{"npx", "bunx", "uvx", "pnpx"}, c) {
				for _, a := range v.Args {
					if strings.HasPrefix(a, "-") {
						continue
					}
					if !pinned.MatchString(a) {
						l.add("ai", "look", "The AI tool "+n+" fetches whatever is newest each time it starts", f, "Write the version behind the name, such as "+strings.TrimSuffix(a, "@latest")+"@1.2.3. A stolen package then cannot come in by itself.")
					}
					break
				}
			}
			if strings.HasPrefix(v.URL, "http://") && !strings.HasPrefix(v.URL, "http://localhost") && !strings.HasPrefix(v.URL, "http://127.0.0.1") {
				l.add("ai", "sure", "The AI tool "+n+" talks over an open line", f, "Use an address that starts with https.")
			}
			for k, y := range v.Env {
				if keyName.MatchString(k) && len(y) > 12 && !strings.HasPrefix(y, "$") {
					l.add("key", "note", "A key for "+n+" lies open in the settings of an AI tool", f, "Any program that you start can read it. Give it as few rights as possible.")
					break
				}
			}
		}
	}
}

// keys looks for keys that any program could take along. It tells where they are and never what they are.
func (l *Laptop) keys(home string) {
	for _, p := range glob(home + "/.ssh/*") {
		b := readSome(p)
		if !strings.HasPrefix(string(b), "-----BEGIN ") || !strings.Contains(string(b[:min(len(b), 60)]), "PRIVATE KEY") {
			continue
		}
		if unlocked(b) {
			l.add("key", "look", "An SSH key has no password", p, "Give it one: ssh-keygen -p -f "+strings.Replace(p, home, "~", 1)+". Who copies the file then still cannot use it.")
		}
		if s, err := os.Stat(p); err == nil && runtime.GOOS != "windows" && s.Mode().Perm()&0o077 != 0 {
			l.add("key", "sure", "Others on this computer can read an SSH key", p, "Close it: chmod 600 "+strings.Replace(p, home, "~", 1))
		}
	}
	for _, x := range []struct{ path, sign, name, fix string }{
		{".aws/credentials", "aws_secret_access_key", "A lasting key to Amazon lies open", "Sign in with aws sso login instead, and delete the key in the account."},
		{".npmrc", "_authToken=", "The key to publish npm packages lies open", "Make one that ends soon and asks for a second factor. Attacks on packages start with this file."},
		{".pypirc", "password", "The key to publish Python packages lies open", "Publish from a build with trusted publishing, then delete it."},
		{".netrc", "password", "Passwords lie open in .netrc", "Keep them in the keychain."},
		{".git-credentials", "://", "Passwords for git lie open", "Use the keychain: git config --global credential.helper osxkeychain"},
		{".docker/config.json", `"auth":`, "The login to an image registry lies open", "Let Docker keep it in the keychain."},
		{".config/gcloud/application_default_credentials.json", "refresh_token", "A login to Google Cloud lies open", "Sign out when you do not need it: gcloud auth application-default revoke"},
	} {
		if b := string(readSome(filepath.Join(home, x.path))); strings.Contains(b, x.sign) && !strings.Contains(b, x.sign+"${") {
			l.add("key", "look", x.name, filepath.Join(home, x.path), x.fix)
		}
	}
}

// unlocked says whether a private key can be used without a password.
func unlocked(b []byte) bool {
	s := string(b)
	if strings.Contains(s, "ENCRYPTED") {
		return false
	}
	if !strings.Contains(s, "OPENSSH") {
		return true
	}
	_, s, _ = strings.Cut(s, "KEY-----")
	s, _, _ = strings.Cut(s, "-----END")
	k, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	const magic = "openssh-key-v1\x00"
	if err != nil || len(k) < len(magic)+8 || string(k[:len(magic)]) != magic {
		return false
	}
	n := int(binary.BigEndian.Uint32(k[len(magic):]))
	return n == 4 && string(k[len(magic)+4:len(magic)+8]) == "none"
}

// settings asks the system about its own protection. What cannot be asked without more rights is left out.
func settings(ctx context.Context, run Runs) (out []Spot, n int) {
	type q struct {
		cmd  []string
		bad  string
		ok   string
		spot Spot
	}
	l := map[string][]q{
		"darwin": {
			{[]string{"fdesetup", "status"}, "FileVault is Off", "FileVault is On", Spot{"setting", "sure", "The disk is not encrypted", "FileVault", "Turn on FileVault in System Settings, Privacy & Security. Without it, who takes the computer reads everything."}},
			{[]string{"/usr/libexec/ApplicationFirewall/socketfilterfw", "--getglobalstate"}, "disabled", "enabled", Spot{"setting", "look", "The firewall is off", "Firewall", "Turn it on in System Settings, Network, Firewall."}},
			{[]string{"spctl", "--status"}, "assessments disabled", "assessments enabled", Spot{"setting", "sure", "Programs start without a check", "Gatekeeper", "Turn it on: sudo spctl --master-enable"}},
			{[]string{"csrutil", "status"}, "status: disabled", "status: enabled", Spot{"setting", "sure", "The system itself can be changed by programs", "System Integrity Protection", "Turn it on from recovery: csrutil enable"}},
			{[]string{"defaults", "read", "/Library/Preferences/com.apple.SoftwareUpdate", "CriticalUpdateInstall"}, "0", "1", Spot{"setting", "look", "Security updates do not install by themselves", "Software Update", "Turn it on in System Settings, General, Software Update."}},
			{[]string{"sysadminctl", "-screenLock", "status"}, "screenLock is off", "screenLock", Spot{"setting", "look", "The screen does not lock", "Lock Screen", "Ask for the password right after the screen turns off, in System Settings, Lock Screen."}},
		},
		"linux": {
			{[]string{"lsblk", "-no", "TYPE"}, "\x00", "crypt", Spot{}},
			{[]string{"systemctl", "is-active", "ufw", "firewalld", "nftables"}, "\x00", "active", Spot{}},
		},
		"windows": {
			{[]string{"powershell", "-NoProfile", "-Command", "(Get-MpComputerStatus).RealTimeProtectionEnabled"}, "False", "True", Spot{"setting", "sure", "The protection against harmful programs is off", "Microsoft Defender", "Turn on real-time protection in Windows Security."}},
			{[]string{"netsh", "advfirewall", "show", "allprofiles", "state"}, "OFF", "ON", Spot{"setting", "look", "The firewall is off", "Firewall", "Turn it on in Windows Security."}},
		},
	}[runtime.GOOS]
	res := make([]*Spot, len(l))
	good := make([]bool, len(l))
	var wg sync.WaitGroup
	for i, x := range l {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, stop := context.WithTimeout(ctx, 6*time.Second)
			defer stop()
			s, err := run(c, x.cmd[0], x.cmd[1:]...)
			if s = strings.TrimSpace(s); s == "" || err != nil && !strings.Contains(s, x.bad) {
				return
			}
			if strings.Contains(s, x.bad) {
				res[i], good[i] = &x.spot, true
			} else {
				good[i] = strings.Contains(s, x.ok)
			}
		}()
	}
	wg.Wait()
	for i := range l {
		if good[i] {
			n++
		}
		if res[i] != nil {
			out = append(out, *res[i])
		}
	}
	return
}
