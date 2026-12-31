package flaws

import (
	"path"
	"regexp"
	"strconv"
	"strings"
)

// The settings a project ships with: containers, clouds, databases and build machines.

func init() {
	for k, v := range map[string]about{
		"root":        {250, "The container runs with all rights", "Add a USER line with an account that is not root, after everything is installed."},
		"unpinned":    {1357, "What gets built can change without you", "Name an exact version, best with its fingerprint (@sha256:… or the full commit)."},
		"pipe":        {494, "A program from the internet runs unseen", "Download it, compare its checksum, and only then run it."},
		"baked":       {522, "A password gets baked into the image", "Hand it over when the container starts, or use a build secret (RUN --mount=type=secret)."},
		"privileged":  {250, "The container can take over the whole computer", "Take this right away. If one single right is needed, name only that one."},
		"escape":      {269, "The container can reach the computer around it", "Do not hand in the Docker socket or the whole disk, and do not share the network of the computer."},
		"exposed":     {668, "A database can be reached from the internet", "Open it only to the parts of the project that need it, for example 127.0.0.1:5432:5432."},
		"openport":    {284, "Everybody on the internet may knock here", "Let in only the addresses that need it."},
		"publicstore": {732, "Everybody can read this storage", "Make it private and hand out links that run out."},
		"publicdb":    {668, "The database has an address on the internet", "Set it to private and connect from inside the network."},
		"plaindisk":   {311, "Data lies on the disk unencrypted", "Turn encryption on. It costs nothing at the big providers."},
		"anyright":    {250, "This account may do everything", "List only the actions and things it needs."},
		"metadata":    {918, "A hole in the app can hand out the keys of the server", "Require tokens for the metadata service (http_tokens = \"required\")."},
		"oldtls":      {326, "Old encryption that can be broken", "Allow only TLS 1.2 and newer."},
		"norls":       {862, "Every visitor can read and change this table", "Turn on row level security for the table and write down who may see what."},
		"openpolicy":  {862, "The rule lets everybody change the data", "Compare with the signed-in person, for example auth.uid() = user_id."},
		"readpolicy":  {862, "The rule lets everybody read the data", "That is right for public things only. Otherwise compare with the signed-in person."},
		"definer":     {426, "A function that runs with the rights of its owner can be tricked", "Add: set search_path = ''"},
		"anyuser":     {862, "Whoever signs up can change the data of others", "Compare request.auth.uid with the owner of the document."},
		"listing":     {548, "Everybody can see the list of all files", "Turn autoindex off."},
		"alias":       {22, "Files outside the folder can be fetched", "End both the location and the alias with a slash, or neither."},
		"robotall":    {250, "The build machine gets more rights than it needs", "Write only the permissions this job needs."},
		"plainwire":   {319, "Data travels unencrypted", "Accept only HTTPS."},
		"nologin":     {306, "Anybody can call this without signing in", "Ask for a sign-in, or check in the code who is calling."},
		"ended":       {1104, "Gets no security updates any more", "Move to a version that is still looked after."},
	} {
		kinds[k] = v
	}
}

// IsSetting says whether Settings can read a file.
func IsSetting(p string) bool {
	b, e := strings.ToLower(path.Base(p)), strings.ToLower(path.Ext(p))
	switch {
	case strings.Contains(p, "node_modules/"), strings.Contains(p, "vendor/"):
		return false
	case strings.HasPrefix(b, "dockerfile"), strings.HasPrefix(b, "containerfile"), e == ".dockerfile", e == ".tf", e == ".yml", e == ".yaml", e == ".sql", e == ".rules", b == "database.rules.json", e == ".conf", e == ".bicep", e == ".json", e == ".template", b == ".nvmrc", b == ".python-version", b == ".node-version", b == "runtime.txt", b == "package.json":
		return true
	}
	return false
}

type line struct {
	n    int
	s    string
	in   int // how far it is moved in
	code string
}

func lines(s string) (l []line) {
	for i, x := range strings.Split(s, "\n") {
		t := strings.TrimSpace(x)
		if t == "" || t[0] == '#' || strings.HasPrefix(t, "//") {
			continue
		}
		l = append(l, line{i + 1, t, len(x) - len(strings.TrimLeft(x, " \t")), x})
	}
	return
}

var (
	pipeRe    = regexp.MustCompile(`(?:curl|wget)\s[^|;&]*https?://[^|;&]*\|\s*(?:sudo\s+)?(?:ba|z|da)?sh\b|(?:ba|z)?sh\s+-c\s+["']?\$\((?:curl|wget)\s`)
	bakedRe   = regexp.MustCompile(`(?i)^(?:ENV|ARG)\s+(\w*(?:password|passwd|secret|api_?key|access_?key|private_?key|token)\w*)(?:\s*=\s*|\s+)["']?([^\s"'$]{6,})`)
	fromRe    = regexp.MustCompile(`(?i)^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?`)
	dbPortRe  = regexp.MustCompile(`^-?\s*["']?(?:0\.0\.0\.0:)?(\d+):(5432|3306|6379|27017|9200|1433|5984|11211|9042|2375)(?:/tcp)?["']?$`)
	sockRe    = regexp.MustCompile(`(?:/var/run/docker\.sock|^-?\s*["']?/:/)`)
	tfHeadRe  = regexp.MustCompile(`^(resource|data|module)\s+"([^"]+)"(?:\s+"([^"]+)")?`)
	tableRe   = regexp.MustCompile(`(?i)create\s+table\s+(?:if\s+not\s+exists\s+)?(?:"?public"?\.)?"?(\w+)"?\s*\(`)
	rlsRe     = regexp.MustCompile(`(?i)alter\s+table\s+(?:if\s+exists\s+)?(?:only\s+)?(?:"?public"?\.)?"?(\w+)"?\s+(enable|disable|force)\s+row\s+level\s+security`)
	policyRe  = regexp.MustCompile(`(?is)create\s+policy\s+.*?;`)
	policyFor = regexp.MustCompile(`(?i)\bfor\s+(all|select|insert|update|delete)\b`)
	trueRe    = regexp.MustCompile(`(?i)(?:using|with\s+check)\s*\(\s*\(?\s*true\s*\)?\s*\)`)
	onlyRole  = regexp.MustCompile(`(?i)\bto\s+(?:service_role|postgres|supabase_admin)\b`)
	funcRe    = regexp.MustCompile(`(?is)create\s+(?:or\s+replace\s+)?function\s+.*?(?:\$\$|\$\w+\$).*?(?:\$\$|\$\w+\$)[^;]*;`)
	fireRe    = regexp.MustCompile(`allow\s+([\w\s,]+?)\s*(?::\s*if\s+([^;]+))?;`)
	usesRe    = regexp.MustCompile(`^-?\s*uses:\s*["']?([\w.-]+)/([\w./-]+)@([\w./-]+)`)
	shaRe     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	aliasRe   = regexp.MustCompile(`(?s)location\s+(/[\w/.-]*[^/\s{])\s*\{[^{}]*?\balias\s+(\S+/)\s*;`)
)

// Settings looks through the files that say how a project is run.
func Settings(l []File) (out []Flaw) {
	add := func(f File, kind string, n int, level string) {
		a := kinds[kind]
		if level != "note" && (asideRe.MatchString(f.Path) || testRe.MatchString(f.Path)) {
			level = "note"
		}
		s := &file{src: string(f.Text)}
		out = append(out, Flaw{Kind: kind, CWE: a.cwe, Name: a.name, Fix: a.fix, Path: f.Path, Line: n, Text: s.at(n), Level: level})
	}
	rls := map[string]bool{}
	type table struct {
		f File
		n int
	}
	tables, supa := map[string]table{}, false
	for _, f := range l {
		if len(f.Text) > most {
			continue
		}
		s := string(f.Text)
		b, e := strings.ToLower(path.Base(f.Path)), strings.ToLower(path.Ext(f.Path))
		at := func(i int) int { return 1 + strings.Count(s[:i], "\n") }
		switch {
		case strings.HasPrefix(b, "dockerfile"), strings.HasPrefix(b, "containerfile"), e == ".dockerfile":
			docker(f, s, add)
		case e == ".tf":
			terraform(f, s, add)
		case e == ".bicep", (e == ".json" || e == ".template") && (isCloudForm(s) || isARM(s)), (e == ".yml" || e == ".yaml") && isCloudForm(s):
			template(f, s, add)
		case e == ".yml" || e == ".yaml":
			switch {
			case strings.Contains(f.Path, ".github/workflows/") || b == "action.yml" || b == "action.yaml":
				actions(f, s, add)
			case strings.Contains(s, "apiVersion:") && strings.Contains(s, "kind:"):
				kube(f, s, add)
			case strings.Contains(s, "services:"):
				compose(f, s, add)
			}
		case e == ".sql":
			if strings.Contains(f.Path, "supabase/") || strings.Contains(s, "auth.uid()") || strings.Contains(s, "auth.users") {
				supa = true
			}
			for _, m := range tableRe.FindAllStringSubmatchIndex(s, -1) {
				if head := strings.ToLower(s[m[0]:m[2]]); !strings.Contains(head, ".") || strings.Contains(head, "public") {
					if k := strings.ToLower(s[m[2]:m[3]]); strings.HasPrefix(strings.TrimSpace(s[m[3]:]), ".") || tables[k].n > 0 {
						continue
					} else {
						tables[k] = table{f, at(m[0])}
					}
				}
			}
			for _, m := range rlsRe.FindAllStringSubmatchIndex(s, -1) {
				k := strings.ToLower(s[m[2]:m[3]])
				if strings.EqualFold(s[m[4]:m[5]], "disable") {
					add(f, "norls", at(m[0]), "sure")
				}
				rls[k] = true
			}
			for _, m := range policyRe.FindAllStringIndex(s, -1) {
				p := s[m[0]:m[1]]
				if !trueRe.MatchString(p) || onlyRole.MatchString(p) {
					continue
				}
				if x := policyFor.FindStringSubmatch(p); x != nil && strings.EqualFold(x[1], "select") {
					add(f, "readpolicy", at(m[0]), "note")
				} else {
					add(f, "openpolicy", at(m[0]), "sure")
				}
			}
			for _, m := range funcRe.FindAllStringIndex(s, -1) {
				if p := strings.ToLower(s[m[0]:m[1]]); strings.Contains(p, "security definer") && !strings.Contains(p, "search_path") {
					add(f, "definer", at(m[0]), "look")
				}
			}
		case e == ".rules":
			for _, m := range fireRe.FindAllStringSubmatchIndex(s, -1) {
				what, when := s[m[2]:m[3]], "true"
				if m[4] >= 0 {
					when = strings.TrimSpace(s[m[4]:m[5]])
				}
				write := contains2(what, "write", "create", "update", "delete")
				switch {
				case when == "true" && write:
					add(f, "openpolicy", at(m[0]), "sure")
				case when == "true":
					add(f, "readpolicy", at(m[0]), "note")
				case write && regexp.MustCompile(`^request\.auth(\.uid)?\s*!=\s*null$`).MatchString(when):
					add(f, "anyuser", at(m[0]), "look")
				}
			}
		case b == "database.rules.json":
			for _, x := range lines(s) {
				if regexp.MustCompile(`"\.write"\s*:\s*"?true`).MatchString(x.s) {
					add(f, "openpolicy", x.n, "sure")
				} else if regexp.MustCompile(`"\.read"\s*:\s*"?true`).MatchString(x.s) {
					add(f, "readpolicy", x.n, "look")
				}
			}
		case e == ".conf":
			if !strings.Contains(s, "server") {
				continue
			}
			for _, x := range lines(s) {
				if strings.HasPrefix(x.s, "autoindex on") {
					add(f, "listing", x.n, "look")
				}
				if strings.HasPrefix(x.s, "ssl_protocols") && regexp.MustCompile(`SSLv|TLSv1(\.1)?[\s;]`).MatchString(x.s) {
					add(f, "oldtls", x.n, "sure")
				}
			}
			for _, m := range aliasRe.FindAllStringIndex(s, -1) {
				add(f, "alias", at(m[0]), "sure")
			}
		}
		for _, x := range ended(f.Path, s) {
			if strings.Contains(f.Path, ".github/") { // often on purpose, to test with an old version
				x.level = "note"
			}
			add(f, "ended", x.n, x.level)
			out[len(out)-1].Name = x.what + " gets no security updates since " + x.since
			out[len(out)-1].Fix = "Move to " + x.next + "."
		}
	}
	if supa {
		for k, t := range tables {
			if !rls[k] && !regexp.MustCompile(`(?i)(?:foreach|for)\b[\s\S]*enable row level security`).Match(t.f.Text) {
				add(t.f, "norls", t.n, "sure")
			}
		}
	}
	return out
}

func contains2(s string, l ...string) bool {
	for _, x := range l {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

type adder func(f File, kind string, n int, level string)

func docker(f File, s string, add adder) {
	stages := map[string]bool{}
	user, last := "", 0
	l := lines(strings.ReplaceAll(s, "\\\r\n", "\\\n"))
	for _, x := range l {
		if m := fromRe.FindStringSubmatch(x.s); m != nil {
			img := strings.ToLower(m[1])
			user, last = "", x.n
			if stages[img] || img == "scratch" || strings.Contains(img, "$") {
				if stages[img] {
					user = "?"
				}
			} else if strings.Contains(img, "nonroot") || strings.HasPrefix(img, "cgr.dev/chainguard/") {
				user = "nonroot"
			}
			if m[2] != "" {
				stages[strings.ToLower(m[2])] = true
			}
			if name := img[strings.LastIndexByte(img, '/')+1:]; !stages[img] && img != "scratch" && !strings.Contains(img, "$") && (!strings.Contains(name, ":") || strings.HasSuffix(name, ":latest")) && !strings.Contains(img, "@") {
				add(f, "unpinned", x.n, "note")
			}
			continue
		}
		up := strings.ToUpper(x.s)
		if strings.HasPrefix(up, "USER ") {
			user = strings.TrimSpace(x.s[5:])
		}
		if m := bakedRe.FindStringSubmatch(x.s); m != nil && !regexp.MustCompile(`(?i)^(?:change|your|example|dummy|xxx|<|test|build|placeholder)`).MatchString(m[2]) {
			add(f, "baked", x.n, "look")
		}
		if pipeRe.MatchString(x.s) {
			add(f, "pipe", x.n, "note")
		}
	}
	if u, _, _ := strings.Cut(user, ":"); last > 0 && (u == "" || u == "root" || u == "0") {
		add(f, "root", last, "look")
	}
}

func compose(f File, s string, add adder) {
	for _, x := range lines(s) {
		k := strings.TrimSpace(strings.TrimPrefix(x.s, "- "))
		switch {
		case k == "privileged: true":
			add(f, "privileged", x.n, "sure")
		case sockRe.MatchString(x.s):
			add(f, "escape", x.n, "look")
		case strings.HasPrefix(k, "network_mode:") && strings.Contains(k, "host"), k == "pid: host":
			add(f, "escape", x.n, "note")
		case k == "ALL" || k == "SYS_ADMIN":
			add(f, "privileged", x.n, "look")
		case dbPortRe.MatchString(x.s):
			add(f, "exposed", x.n, "look")
		}
	}
}

func kube(f File, s string, add adder) {
	admin := strings.Contains(s, "RoleBinding")
	for _, x := range lines(s) {
		k := strings.TrimSpace(strings.TrimPrefix(x.s, "- "))
		switch {
		case k == "privileged: true":
			add(f, "privileged", x.n, "sure")
		case k == "allowPrivilegeEscalation: true", k == "runAsUser: 0":
			add(f, "root", x.n, "look")
		case k == "hostNetwork: true", k == "hostPID: true", k == "hostIPC: true", strings.HasPrefix(k, "path:") && strings.Contains(k, "docker.sock"), k == "path: /":
			add(f, "escape", x.n, "look")
		case admin && k == "name: cluster-admin":
			add(f, "anyright", x.n, "look")
		case strings.HasPrefix(k, "verbs:") && strings.Contains(k, "*"):
			add(f, "anyright", x.n, "look")
		case regexp.MustCompile(`^image:\s*\S+:latest["']?$`).MatchString(k):
			add(f, "unpinned", x.n, "note")
		}
	}
}

func actions(f File, s string, add adder) {
	for _, x := range lines(s) {
		if m := usesRe.FindStringSubmatch(x.s); m != nil && !shaRe.MatchString(m[3]) && !contains(m[1], "actions github docker aws-actions azure google-github-actions") {
			level := "note"
			if contains(m[3], "main master latest develop") {
				level = "look"
			}
			add(f, "unpinned", x.n, level)
		}
		if x.s == "permissions: write-all" {
			add(f, "robotall", x.n, "look")
		}
		if pipeRe.MatchString(x.s) {
			add(f, "pipe", x.n, "note")
		}
	}
}

func terraform(f File, s string, add adder) {
	head, kind := "", ""
	type block struct {
		name     string
		from, to int
		n        int // of the open address
	}
	var st []block
	done := func(b block) {
		if b.n == 0 || contains(b.name, "egress") {
			return
		}
		if contains(kind, "aws_security_group_rule") && strings.Contains(strings.ReplaceAll(head, " ", ""), `type="egress"`) {
			return
		}
		hit, all := "", b.from == 0 && (b.to == 0 || b.to == 65535)
		for _, p := range []int{22, 3389, 5432, 3306, 6379, 27017, 9200, 1433, 23, 445} {
			if p >= b.from && p <= b.to {
				hit = "sure"
			}
		}
		if all {
			hit = "sure"
		} else if hit == "" && !(b.from == 80 || b.from == 443) {
			hit = "look"
		}
		if hit != "" {
			add(f, "openport", b.n, hit)
		}
	}
	action, any := false, 0
	for _, x := range lines(s) {
		if m := tfHeadRe.FindStringSubmatch(x.s); m != nil {
			kind, head, action, any = m[2], "", false, 0
		}
		head += x.s + "\n"
		k, v, set := strings.Cut(x.s, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !set {
			k = strings.TrimSpace(strings.TrimSuffix(x.s, "{"))
		}
		open := strings.Count(x.s, "{") - strings.Count(x.s, "}")
		if open > 0 {
			st = append(st, block{name: strings.Fields(k + " x")[0]})
		}
		if len(st) > 0 && set {
			b := &st[len(st)-1]
			n, err := strconv.Atoi(strings.Trim(v, `"`))
			switch {
			case k == "from_port" && err == nil:
				b.from = n
			case k == "to_port" && err == nil:
				b.to = n
			case contains(k, "cidr_blocks ipv6_cidr_blocks source_ranges source_address_prefix cidr_ipv4 cidr_ipv6 cidr") && (strings.Contains(v, "0.0.0.0/0") || strings.Contains(v, "::/0") || v == `"*"`) && !strings.Contains(kind, "route"):
				b.n = x.n
			case k == "ports" && contains2(v, `"22"`, `"3389"`):
				b.from, b.to = 22, 22
			case k == "destination_port_range":
				b.from, b.to = n, n
			}
		}
		switch {
		case k == "acl" && contains2(v, "public-read", "website"):
			add(f, "publicstore", x.n, "sure")
		case contains(k, "block_public_acls block_public_policy ignore_public_acls restrict_public_buckets") && v == "false":
			add(f, "publicstore", x.n, "look")
		case contains(k, "allow_blob_public_access allow_nested_items_to_be_public") && v == "true":
			add(f, "publicstore", x.n, "look")
		case strings.Contains(v, `"allUsers"`) || strings.Contains(v, `"allAuthenticatedUsers"`):
			add(f, "publicstore", x.n, "sure")
		case contains(k, "publicly_accessible public_network_access_enabled") && v == "true":
			add(f, "publicdb", x.n, "sure")
		case contains(k, "encrypted storage_encrypted at_rest_encryption_enabled transit_encryption_enabled encrypt_at_rest") && v == "false":
			add(f, "plaindisk", x.n, "look")
		case k == "http_tokens" && v == `"optional"`:
			add(f, "metadata", x.n, "look")
		case contains(k, "min_tls_version minimum_tls_version minimum_protocol_version ssl_policy") && contains2(v, "TLS1_0", "TLS1_1", "TLSv1_2016", "TLSv1\"", "SSLv3", "2016-08", "TLS-1-0", "TLS-1-1"):
			add(f, "oldtls", x.n, "look")
		case k == "privileged" && v == "true":
			add(f, "privileged", x.n, "sure")
		}
		low := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(x.s, " ", ""), `"`, ""))
		low = strings.ReplaceAll(low, ":", "=")
		if contains2(low, "action=*", "action=[*]", "actions=[*]") {
			action, any = true, x.n
		}
		if action && contains2(low, "resource=*", "resource=[*]", "resources=[*]") {
			add(f, "anyright", any, "sure")
			action = false
		}
		for ; open < 0 && len(st) > 0; open++ {
			done(st[len(st)-1])
			st = st[:len(st)-1]
		}
	}
}

// --- versions nobody looks after any more ---

type eol struct{ what, version, since, next string }

// The dates come from the projects themselves. next is a version that is looked after for a long time.
var ends = []eol{
	{"node", "12", "2022-04-30", "Node.js 24"}, {"node", "14", "2023-04-30", "Node.js 24"}, {"node", "16", "2023-09-11", "Node.js 24"}, {"node", "17", "2022-06-01", "Node.js 24"}, {"node", "18", "2025-04-30", "Node.js 24"}, {"node", "19", "2023-06-01", "Node.js 24"}, {"node", "20", "2026-04-30", "Node.js 24"}, {"node", "21", "2024-06-01", "Node.js 24"}, {"node", "23", "2025-06-01", "Node.js 24"}, {"node", "25", "2026-06-01", "Node.js 24"},
	{"python", "2", "2020-01-01", "Python 3.13"}, {"python", "3.6", "2021-12-23", "Python 3.13"}, {"python", "3.7", "2023-06-27", "Python 3.13"}, {"python", "3.8", "2024-10-07", "Python 3.13"}, {"python", "3.9", "2025-10-31", "Python 3.13"}, {"python", "3.10", "2026-10-01", "Python 3.13"},
	{"php", "5", "2018-12-31", "PHP 8.4"}, {"php", "7", "2022-11-28", "PHP 8.4"}, {"php", "8.0", "2023-11-26", "PHP 8.4"}, {"php", "8.1", "2025-12-31", "PHP 8.4"},
	{"ruby", "2", "2023-03-31", "Ruby 3.4"}, {"ruby", "3.0", "2024-04-23", "Ruby 3.4"}, {"ruby", "3.1", "2025-03-26", "Ruby 3.4"}, {"ruby", "3.2", "2026-04-01", "Ruby 3.4"},
	{"debian", "9", "2022-07-01", "Debian 13"}, {"debian", "10", "2024-06-30", "Debian 13"}, {"debian", "11", "2026-08-31", "Debian 13"}, {"debian", "stretch", "2022-07-01", "Debian 13"}, {"debian", "buster", "2024-06-30", "Debian 13"}, {"debian", "bullseye", "2026-08-31", "Debian 13"},
	{"ubuntu", "16.04", "2021-04-02", "Ubuntu 24.04"}, {"ubuntu", "18.04", "2023-05-31", "Ubuntu 24.04"}, {"ubuntu", "20.04", "2025-05-31", "Ubuntu 24.04"}, {"ubuntu", "23.10", "2024-07-12", "Ubuntu 24.04"}, {"ubuntu", "24.10", "2025-07-10", "Ubuntu 24.04"}, {"ubuntu", "25.04", "2026-01-15", "Ubuntu 24.04"}, {"ubuntu", "25.10", "2026-07-09", "Ubuntu 24.04"},
	{"alpine", "3.16", "2024-05-23", "Alpine 3.22"}, {"alpine", "3.17", "2024-11-22", "Alpine 3.22"}, {"alpine", "3.18", "2025-05-09", "Alpine 3.22"}, {"alpine", "3.19", "2025-11-01", "Alpine 3.22"}, {"alpine", "3.20", "2026-04-01", "Alpine 3.22"}, {"alpine", "3.21", "2026-11-01", "Alpine 3.22"},
	{"postgres", "11", "2023-11-09", "PostgreSQL 17"}, {"postgres", "12", "2024-11-21", "PostgreSQL 17"}, {"postgres", "13", "2025-11-13", "PostgreSQL 17"}, {"postgres", "14", "2026-11-12", "PostgreSQL 17"},
	{"mysql", "5", "2023-10-31", "MySQL 8.4"}, {"mysql", "8.0", "2026-04-30", "MySQL 8.4"}, {"centos", "7", "2024-06-30", "Rocky Linux 9"}, {"centos", "8", "2021-12-31", "Rocky Linux 9"},
}

var (
	imageRe = regexp.MustCompile(`(?im)^\s*(?:FROM\s+(?:--platform=\S+\s+)?|image:\s*["']?)(?:docker\.io/)?(?:library/)?(node|python|php|ruby|debian|ubuntu|alpine|postgres|mysql|centos):(\d+(?:\.\d+)?|[a-z]+)([\w.-]*)`)
	names   = map[string]string{"node": "Node.js", "python": "Python", "php": "PHP", "ruby": "Ruby", "debian": "Debian", "ubuntu": "Ubuntu", "alpine": "Alpine", "postgres": "PostgreSQL", "mysql": "MySQL", "centos": "CentOS"}
	plainRe = regexp.MustCompile(`^\s*v?(?:python-)?(\d+(?:\.\d+)?)`)
)

type gone struct {
	what, since, next, level string
	n                        int
}

func ended(p, s string) (out []gone) {
	look := func(what, v string, n int) {
		major, _, _ := strings.Cut(v, ".")
		for _, e := range ends {
			if e.what == what && (e.version == v || e.version == major) {
				out = append(out, gone{names[what] + " " + v, e.since, e.next, "look", n})
				return
			}
		}
	}
	switch b := path.Base(p); {
	case b == ".nvmrc" || b == ".node-version":
		if m := plainRe.FindStringSubmatch(s); m != nil {
			look("node", m[1], 1)
		}
	case b == ".python-version" || b == "runtime.txt":
		if m := plainRe.FindStringSubmatch(s); m != nil {
			look("python", m[1], 1)
		}
	default:
		for _, m := range imageRe.FindAllStringSubmatchIndex(s, -1) {
			n := 1 + strings.Count(s[:m[2]], "\n")
			look(strings.ToLower(s[m[2]:m[3]]), s[m[4]:m[5]], n)
			if rest := s[m[6]:m[7]]; len(out) == 0 || out[len(out)-1].n != n {
				for _, x := range []string{"stretch", "buster", "bullseye"} {
					if strings.Contains(rest, x) {
						look("debian", x, n)
					}
				}
			}
		}
	}
	return
}

// Ended says since when a version of a system gets no more repairs, and what to take instead. Empty while it does.
func Ended(what, version string) (since, next string) {
	major, _, _ := strings.Cut(version, ".")
	for _, e := range ends {
		if e.what == what && (e.version == version || e.version == major) {
			return e.since, e.next
		}
	}
	return
}
