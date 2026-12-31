package scan

import (
	"encoding/base64"
	"math"
	"path"
	"regexp"
	"regexp/syntax"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"revlock/internal/tokens"
)

// Most leaked passwords have no shape that belongs to a service. What gives them away is the name next to them and how
// they look. This part collects every value with such a name and describes it in numbers; judge.go then decides.

type guess struct {
	name  string // what the value is called, as written
	sep   string
	quote byte
	kind  int
}

const (
	kindNamed  = iota // password = "x"
	kindScheme        // Authorization: Basic x
	kindURL           // https://user:x@host
	kindFlag          // --password x
	kindBytes         // key := []byte{1, 2, 3}
	kindRule          // found by a rule alone
	kindAlone         // looks like a key, and nothing says what it is
	kinds
)

// The words that make a name worth a look. A star asks for a border on that side.
type anchor struct {
	word        string
	left, right bool // ask for a border there
	third       byte
}

var anchors = func() (t [1 << 16][]anchor) {
	for _, w := range strings.Fields("passw passphrase passcode pass* pwd psw *pw* secret token key auth cred *api salt nonce signature *seed* cookie session jwt *otp *pin* license licence webhook *dsn* connectionstring conn_str connstr *psk* hmac paser identified _sid* _sk* _ak* *sk* *ak*") {
		k := strings.Trim(w, "*")
		x := anchor{word: k, left: w[0] == '*', right: w[len(w)-1] == '*'}
		if len(k) > 2 {
			x.third = k[2]
		}
		t[int(k[0])<<8|int(k[1])] = append(t[int(k[0])<<8|int(k[1])], x)
	}
	return
}()

var anchorAny = func() (t [1 << 16]bool) {
	for i, l := range anchors {
		t[i] = len(l) > 0 || i>>8 == '"' || strings.IndexByte("kdpq", byte(i>>8)) >= 0 && byte(i) == ':'
	}
	return
}()

func letter(c byte) bool { return c >= 'a' && c <= 'z' }

// anchorAt says how long the word is that begins here, or 0. low is in lower case.
func anchorAt(low string, i int) int {
	if i+1 >= len(low) || !anchorAny[uint16(low[i])<<8|uint16(low[i+1])] {
		return 0
	}
	if low[i] == '"' { // a one-letter member of a JSON web key
		if i+4 < len(low) && low[i+2] == '"' && strings.IndexByte("kdpq", low[i+1]) >= 0 && (low[i+3] == ':' || low[i+3] == ' ' && low[i+4] == ':') {
			return 3
		}
		return 0
	}
	for _, w := range anchors[int(low[i])<<8|int(low[i+1])] {
		k := w.word
		if w.third != 0 && (i+2 >= len(low) || low[i+2] != w.third) || !strings.HasPrefix(low[i:], k) {
			continue
		}
		if w.left && i > 0 && (letter(low[i-1]) || low[i-1] >= '0' && low[i-1] <= '9') {
			continue
		}
		if e := i + len(k); w.right && e < len(low) && letter(low[e]) {
			continue
		}
		return len(k)
	}
	if strings.IndexByte("kdpq", low[i]) >= 0 && low[i+1] == ':' && i > 0 && !nameByte(low[i-1]) && i+3 < len(low) && (low[i+2] == '\'' || low[i+2] == '"' || low[i+3] == '\'' || low[i+3] == '"') {
		return 1
	}
	return 0
}

func anchored(low string) bool {
	for i := range len(low) {
		if anchorAt(low, i) > 0 {
			return true
		}
	}
	return false
}

var (
	afterName = regexp.MustCompile(`^(?:%5[Dd])?["'\x60\\\])]{0,4}(?:;s:\d+:|%3[Dd]|(?:&quot;|&#34;|&#39;)?\s*(?:=(?:&gt;|\\u003[eE]|\\u0026gt;)|[:=])\s*(?:&quot;|&#34;|&#39;)|\s*\+=\s*|\s+(?:with\s+\w+\s+)?by\s+(?:password\s+)?|\s+WITH\s+\w+\s+BY\s+|\s+BY\s+(?:PASSWORD\s+)?|\s*:\s*[\w<>\[\]|.?*]{1,30}\s*=\s*|\s+(?:string|str|text|char\s*\*?|\[\]byte)\s*=\s*|\s*(?::=|=>|===?|!==?|\|\|=|\?=|=|:)\s*|\s*,\s*|\s*\(\s*|\s*>\s*|\s*\[\s*|[ \t]+)`)
	wrapper   = regexp.MustCompile(`^(?:(?:new\s+)?[A-Za-z_][\w.]{0,40}\(\s*|\[\]byte\(\s*|\[\]string\{\s*|\[\s*|\{\s*|\(\s*|&\s*)`)
	bytesList = regexp.MustCompile(`^(?:\[\d*\](?:byte|uint8|u8)\s*\{|(?:new\s+)?(?:byte|Uint8Array|Buffer)[\w.]*\s*(?:\[\]\s*\{|\(\s*\[)|bytes(?:array)?\(\s*\[|\{|\[)\s*((?:0[xX][0-9a-fA-F]{1,2}|\d{1,3})(?:\s*,\s*(?:0[xX][0-9a-fA-F]{1,2}|\d{1,3})){7,})`)
	scheme    = regexp.MustCompile(`(?i)^(basic|bearer|ntlm|negotiate|digest|token|apikey|aws|ghtoken|key)[ \t]+["'\x60]?([A-Za-z0-9+/=._~%-]{6,})`)
	inURL     = regexp.MustCompile(`^[%\d.-]*([a-zA-Z][a-zA-Z0-9+.%-]{1,24})://([^\s:/@"'\x60<>]{0,100}):([^\s/@"'\x60<>]{1,200})@`)
	flag      = regexp.MustCompile(`(?i)^[\s"'\x60(\[]?--?([\w.-]*(?:pass|pwd|secret|token|key|auth|cred|user|salt)[\w.-]*)(?:[ \t]+|=|["'],\s*["'])["'\x60]?([^\s"'\x60]{3,300})`)
	userPass  = regexp.MustCompile(`^\s?(?:-u|--user|-U)[ =]?["']?([^\s:"']{1,60}):([^\s"']{2,200})`)
)

var schemes = map[string]bool{"basic": true, "bearer": true, "ntlm": true, "negotiate": true, "digest": true, "token": true, "apikey": true, "aws": true, "key": true}

func nameByte(c byte) bool {
	return c == '_' || c == '-' || c == '.' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

const maxGuesses = 20000 // in one file

// guesses collects what could be a secret because of the words around it.
func guesses(text, low string, ls lineIndex, where *spots) []hit {
	if len(where.name)+len(where.signIn) == 0 {
		return nil
	}
	out := make([]hit, 0, min(maxGuesses, 4+(len(where.name)+len(where.signIn))/2))
	var some []guess // made in pieces, because there are many
	add := func(g guess, from, to int) {
		for from < to && (text[from] == ' ' || text[from] == '\t') {
			from++
		}
		if to-from >= 2 && len(out) < maxGuesses && utf8.ValidString(text[from:to]) {
			if len(some) == cap(some) {
				some = make([]guess, 0, min(256, 4+len(out)))
			}
			some = append(some, g)
			out = append(out, hit{from: from, to: to, guess: &some[len(some)-1]})
		}
	}
	next := 0
	for _, x := range where.name {
		at := int(x)
		if at < next {
			continue
		}
		k := anchorAt(low, at)
		if k == 0 {
			continue
		}
		m := [2]int{at, at + k}
		// The whole name around the word.
		a, b := m[0], m[1]
		if text[a] == '"' { // a one-letter member of a JSON web key
			a++
			b = a + 1
		}
		for b > a+1 && !nameByte(text[b-1]) {
			b--
		}
		for a > 0 && nameByte(text[a-1]) && m[0]-a < 80 {
			a--
		}
		for b < len(text) && nameByte(text[b]) && b-m[1] < 80 {
			b++
		}
		next = max(at+1, b)
		if text[a] == '-' {
			from := max(0, a-1)
			if m := flag.FindStringSubmatchIndex(text[from:min(len(text), b+400)]); m != nil && m[0] <= 1 {
				add(guess{text[from+m[2] : from+m[3]], "-", 0, kindFlag}, from+m[4], from+m[5])
				continue
			}
		}
		name := strings.Trim(text[a:b], ".-$")
		rest := text[b:min(len(text), b+6000)]
		if rest == "" || strings.IndexByte("\"'`\\]):=!|?,(>[ \t\r\n\f%&;+", rest[0]) < 0 { // nothing below begins with it
			continue
		}
		sep := afterName.FindString(rest)
		if sep == "" {
			continue
		}
		p := b + len(sep)
		sepShort := strings.Trim(sep, " \t\r\n\"'`\\])")
		if strings.Contains(sep, "\n") && strings.Count(sep, "\n") > 1 {
			continue
		}
		rest = text[p:min(len(text), p+6000)]
		if x := bytesList.FindStringSubmatchIndex(rest); x != nil {
			add(guess{name, sepShort, 0, kindBytes}, p+x[2], p+x[3])
			continue
		}
		for range 3 {
			w := wrapper.FindString(rest)
			if w == "" {
				break
			}
			p += len(w)
			rest = rest[len(w):]
		}
		esc := 0
		for esc < len(rest) && rest[esc] == '\\' {
			esc++
		}
		if n := esc; n < len(rest) {
			if strings.IndexByte("bBfFrRuU@$L", rest[n]) >= 0 && n+1 < len(rest) && strings.IndexByte(`"'`, rest[n+1]) >= 0 {
				n++
			}
			if q := rest[n]; q == '"' || q == '\'' || q == '`' {
				from := n + 1
				for tries := 0; tries < 4 && from < len(rest); tries++ { // a few values of one list
					end := quoted(rest, from, q, esc)
					if end < 0 {
						break
					}
					add(guess{name, sepShort, q, kindNamed}, p+from, p+end)
					if tries == 0 && sepShort != "" && (sepShort[0] == ',' || sepShort == "(") {
						break
					}
					nx := strings.TrimLeft(rest[min(len(rest), end+esc+1):], " \t\r\n")
					if !strings.HasPrefix(nx, ",") || !strings.Contains(sep, "[") && !strings.Contains(text[b+len(sep):p], "[") {
						break
					}
					nx = strings.TrimLeft(nx[1:], " \t\r\n\\")
					if nx == "" || nx[0] != q {
						break
					}
					from = len(rest) - len(nx) + 1
				}
				continue
			}
		}
		// Without quotes: up to a space or a sign that ends a value.
		if strings.Contains(sep, "\n") && !strings.Contains(sep, ":") {
			continue
		}
		end := strings.IndexAny(rest, " \t\r\n\"'`,;<>&|")
		if end < 0 {
			end = len(rest)
		}
		for end > 0 && strings.IndexByte(")]}", rest[end-1]) >= 0 && !strings.ContainsAny(rest[:end], "([{") {
			end--
		}
		if sepShort != "" || strings.TrimSpace(sep) != "" || end >= 6 {
			add(guess{name, sepShort, 0, kindNamed}, p, p+end)
		}
	}
	for _, x := range where.signIn {
		i := int(x)
		if low[i+1] == ' ' && low[i] != '-' && low[i] != ':' {
			i++
		}
		if i+1 >= len(low) {
			break
		}
		switch c := low[i]; {
		case c == ':' && strings.HasPrefix(low[i:], "://"):
			from := i
			for from > 0 && i-from < 24 && (nameByte(text[from-1]) || text[from-1] == '+' || text[from-1] == '%') {
				from--
			}
			if m := inURL.FindStringSubmatchIndex(text[from:min(len(text), i+320)]); m != nil {
				add(guess{text[from+m[2] : from+m[3]], "://", 0, kindURL}, from+m[6], from+m[7])
			}
		case c == ' ' && i >= 3:
			from := i
			for from > 0 && i-from < 10 && letter(low[from-1]) {
				from--
			}
			if i-from >= 3 && schemes[low[from:i]] && (from == 0 || !nameByte(low[from-1])) {
				if m := scheme.FindStringSubmatchIndex(text[from:min(len(text), i+3000)]); m != nil {
					add(guess{text[from:i], " ", 0, kindScheme}, from+m[4], from+m[5])
				}
			}
		case c == '-' && low[i+1] != ' ' && (i == 0 || low[i-1] == ' ') && (low[i+1] == 'u' || strings.HasPrefix(low[i:], "--user")):
			if m := userPass.FindStringSubmatchIndex(text[max(0, i-1):min(len(text), i+300)]); m != nil {
				add(guess{"user", "-", 0, kindFlag}, max(0, i-1)+m[4], max(0, i-1)+m[5])
			}
		}
	}
	return out
}

// quoted finds where a text ends that began before from, inside esc backslashes when it is itself within a text.
func quoted(s string, from int, q byte, esc int) int {
	for i := from; i < len(s); i++ {
		switch s[i] {
		case '\n':
			if q != '`' {
				return -1
			}
		case '\\':
			n := i
			for n < len(s) && s[n] == '\\' {
				n++
			}
			if n < len(s) && s[n] == q && n-i <= esc {
				return i
			}
			i = n
		case q:
			return i
		}
	}
	return -1
}

func splitName(s string) (out []string) {
	from := 0
	for i := 0; i <= len(s); i++ {
		end := i == len(s) || strings.IndexByte("_-. $", s[i]) >= 0
		if end || i > from && s[i] >= 'A' && s[i] <= 'Z' && (s[i-1] >= 'a' && s[i-1] <= 'z' || i+1 < len(s) && s[i+1] >= 'a' && s[i+1] <= 'z') {
			if i > from {
				out = append(out, strings.ToLower(s[from:i]))
			}
			from = i
			if end {
				from++
			}
		}
	}
	return
}

// Words in a name that say what the value is, each a number of its own for the judge.
var nameKinds = []*regexp.Regexp{}

var nameGroups = []string{`pass|pwd|psw|^pw$`, `secret`, `token`, `key|psk`, `auth`, `cred`, `^api|apikey`, `access`, `priv`, `pub`, `client|consumer|app`, `^ids?$|uuid|guid|identifier`,
	`user|login|email|account|owner`, `^name|title|label|display|text$`, `salt`, `nonce|^iv$|^aad$`, `hash|sha\d*|md5|digest|checksum|crc|integrity|fingerprint`, `sign|^sig$`, `cert|x509|ca$|pem|chain|csr`,
	`ur[il]|host|endpoint|server|domain|addr|region|bucket|origin`, `path|file|dir|folder|store|location`, `type|kind|format|algo|method|mode|scheme|provider|strategy|class|style|schema`,
	`len|size|count|num|max|min|limit|index|offset|order|position|width|bits|total`, `ttl|expir|time|date|age|duration|interval|valid|updated|created|issued`, `enabl|allow|requir|need|has|^is$|should|disabl|use$|show|hide|visible|need|check`,
	`example|test|fake|dummy|mock|sample|expect|invalid|wrong|bad`, `default`, `basic`, `bearer`, `db|database|mysql|postgres|pg|redis|mongo|sql`, `admin|root|master|super`, `encr|aes|crypt|cipher|hmac|rsa|ecdsa|ed25519|secp|ssh|gpg|pgp`,
	`session|cookie|csrf|xsrf|sid`, `refresh|jwt|oauth|oidc|sso|saml|bot|webhook|deploy|personal`, `licen`, `version|ver$|rev|commit|tag`, `field|column|attr|param|prop|header|input|form|placeholder|prompt|msg|message|error|desc|help|hint|doc|comment|reason|usage`,
	`regex|pattern|prefix|suffix|template|glob|match|rule|policy`, `new|old|current|confirm|repeat|previous|next|last|first`, `primary|foreign|partition|sort|cache|map|object|lookup|group|resource|registry|binding|short|hot|keyboard|press|code$`, `^[kdpq]$`,
	`aws|azure|gcp|google|github|gitlab|slack|stripe|twilio|sendgrid|npm|docker|heroku|facebook|twitter|dropbox|firebase|cloudflare|datadog|sentry`, `parse|get|set|create|generate|make|read|write|load|validate|verify|encode|decode|find|delete|remove|update|with|from|to$`, `s$`}

func init() {
	for _, g := range nameGroups {
		nameKinds = append(nameKinds, regexp.MustCompile(g))
	}
}

var valueKinds = []*regexp.Regexp{}
var valueShapes = []string{
	`^[0-9a-f]+$|^[0-9A-F]+$`, `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`, `^[A-Za-z0-9+/]{8,}={0,2}$`, `^[A-Za-z0-9_-]{12,}$`, `^[A-Z][A-Z0-9_]+$`,
	`^[A-Z][a-z]+(?:[A-Z][a-z]+)*$`, `^[a-z]+(?:[A-Z][a-z0-9]*)+$`, `^[a-z0-9]+(?:_[a-z0-9]+)+$`, `^[a-z0-9]+(?:-[a-z0-9]+)+$`, `^[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)+$`, `^[A-Za-z_][\w.:>-]*[(\[]`,
	`^\$[A-Za-z_]\w*$`, `^[~./\\]|^[A-Za-z]:\\`, `^\d+\.\d+`, `^\$\d\w?\$|^\{\w+\}`, `^(?:sha\d+|md5)[-:]`, `^[A-Z]{3,5}[A-Z0-9]{12,}$`, `^[a-z]{2,6}[_-][A-Za-z0-9_-]{16,}`, `^-----BEGIN|^MII`, `^\w+$`,
	`^(?i:true|false|null|none|nil|undefined|string|str|text|int|integer|number|bool|boolean|bytes?|object|array|any|required|optional|yes|no|on|off)$`,
}

// letters says for each byte which of the shapes can hold it. Only shapes that describe a whole value forbid any.
var letters = func() (t [256]uint32) {
	for i, s := range valueShapes {
		if !strings.HasPrefix(s, "^") || !strings.HasSuffix(s, "$") || strings.Contains(s, "(?i") {
			for b := range t {
				t[b] |= 1 << i
			}
			continue
		}
		re, err := syntax.Parse(s, syntax.Perl)
		if err != nil {
			panic(err)
		}
		var walk func(*syntax.Regexp)
		walk = func(r *syntax.Regexp) {
			if r.Op == syntax.OpLiteral {
				for _, c := range r.Rune {
					t[c] |= 1 << i
				}
			}
			for k := 0; r.Op == syntax.OpCharClass && k < len(r.Rune); k += 2 {
				for c := r.Rune[k]; c <= r.Rune[k+1]; c++ {
					t[c] |= 1 << i
				}
			}
			for _, x := range r.Sub {
				walk(x)
			}
		}
		walk(re)
	}
	return
}()

// possible rules out the shapes that a value cannot have, with one look at each letter.
func possible(v string) uint32 {
	m := ^uint32(0)
	for i := range len(v) {
		m &= letters[v[i]]
	}
	if len(v) > 9 { // the last shape is a list of short words
		m &^= 1 << (len(valueShapes) - 1)
	}
	return m
}

// shaped is r.MatchString for a value whose letters all fit, without the expression where one look is enough. i is the
// place in valueShapes.
func shaped(i int, r *regexp.Regexp, v string) bool {
	if v == "" {
		return r.MatchString(v)
	}
	c := v[0]
	switch digit := c >= '0' && c <= '9'; i {
	case 0:
		up, lo := false, false
		for k := range len(v) {
			up, lo = up || v[k] >= 'A' && v[k] <= 'F', lo || v[k] >= 'a' && v[k] <= 'f'
		}
		return !up || !lo
	case 1:
		if len(v) != 36 {
			return false
		}
	case 2:
		e := strings.TrimRight(v, "=")
		return len(e) >= 8 && len(v)-len(e) <= 2 && strings.IndexByte(e, '=') < 0
	case 3:
		return len(v) >= 12
	case 4:
		return len(v) >= 2 && c >= 'A' && c <= 'Z'
	case 5:
		if c < 'A' || c > 'Z' {
			return false
		}
	case 6:
		if c < 'a' || c > 'z' {
			return false
		}
	case 7:
		if strings.IndexByte(v, '_') < 1 {
			return false
		}
	case 8:
		if strings.IndexByte(v, '-') < 1 {
			return false
		}
	case 9:
		if digit || strings.IndexByte(v, '.') < 1 {
			return false
		}
	case 10:
		if digit || strings.IndexAny(v, "([") < 1 {
			return false
		}
	case 11:
		if c != '$' {
			return false
		}
	case 12:
		return c == '~' || c == '.' || c == '/' || c == '\\' || len(v) > 2 && letter(c|32) && v[1:3] == ":\\"
	case 13:
		if !digit {
			return false
		}
	case 14:
		if c != '$' && c != '{' {
			return false
		}
	case 15:
		if c != 's' && c != 'm' {
			return false
		}
	case 16:
		if c < 'A' || c > 'Z' || len(v) < 15 {
			return false
		}
	case 17:
		if !letter(c) || strings.IndexAny(v[:min(len(v), 7)], "_-") < 2 {
			return false
		}
	case 18:
		return strings.HasPrefix(v, "-----BEGIN") || strings.HasPrefix(v, "MII")
	case 19:
		return true
	}
	return r.MatchString(v)
}

// lineStart describes the shape of a line.
func lineStart(f []float32, s string) []float32 {
	t := strings.TrimLeft(s, " \t")
	comment := t != "" && (strings.IndexByte("#*;%'", t[0]) >= 0 || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "--") || strings.HasPrefix(t, "<!--"))
	e := 0
	x := strings.TrimPrefix(t, "export ")
	for e < len(x) && (x[e] == '_' || x[e] >= 'A' && x[e] <= 'Z' || x[e] >= '0' && x[e] <= '9') {
		e++
	}
	r := strings.TrimSpace(t)
	return append(f, bit(comment), bit(e > 1 && strings.HasPrefix(strings.TrimLeft(x[e:], " "), "=")), float32(strings.Count(s, "\"")), float32(strings.Count(s, ",")), float32(strings.Count(s, ":")), float32(strings.Count(s, "=")),
		bit(r != "" && r[0] == '"' && (strings.HasSuffix(r, "\"") || strings.HasSuffix(r, "\","))), bit(strings.HasSuffix(r, ";")), bit(strings.HasSuffix(r, "{")), float32(len(s)-len(t)))
}

var pathShapes = []string{
	`(?i)(?:^|[/_.-])tests?(?:[/_.-]|$)|spec[/_.]|_test\.|\.test\.|testdata|/t/`, `(?i)fixture|mock|stub|fake|snapshot|cassette|golden`, `(?i)example|sample|demo|tutorial|template`, `(?i)(?:^|/)docs?/|readme|changelog|\.(?:md|mdx|rst|adoc|asciidoc|html?)$`, `(?i)\.(?:json|ndjson|har|jsonl|ipynb)$`, `(?i)\.(?:ya?ml)$`,
	`(?i)\.(?:toml|ini|cfg|conf|config|cnf|properties|env\w*|tfvars|tfstate|plist)$|(?:^|/)\.env`, `(?i)\.(?:go)$`, `(?i)\.(?:js|jsx|ts|tsx|mjs|cjs|vue|svelte|coffee)$`, `(?i)\.(?:py|rb|php|pl|pm|lua|ex|exs|r)$`, `(?i)\.(?:java|kt|kts|scala|groovy|gradle|cs|swift|dart)$`, `(?i)\.(?:c|h|cc|cpp|hpp|m|mm|rs)$`, `(?i)\.(?:sh|bash|zsh|ps1|bat|cmd|dockerfile)$|dockerfile|makefile`,
	`(?i)\.(?:sql|csv|tsv)$`, `(?i)\.(?:txt|log|out|dump)$|/[^./]+$`, `(?i)\.(?:xml|xaml|storyboard|resx|xib|csproj)$`, `(?i)\.(?:pem|key|crt|cer|p8|ppk|asc|gpg|pub)$`, `(?i)locale|i18n|lang|translation|messages`, `(?i)secret|cred|password|private|auth`, `(?i)vendor|third.?party|node_modules|dist/|\.min\.`, `(?i)config|settings|deploy|docker|k8s|helm|terraform|ansible|\.github`,
}
var pathKinds = []*regexp.Regexp{}

func init() {
	for _, x := range []struct {
		from []string
		to   *[]*regexp.Regexp
	}{{valueShapes, &valueKinds}, {pathShapes, &pathKinds}} {
		for _, s := range x.from {
			*x.to = append(*x.to, regexp.MustCompile(s))
		}
	}
}

var nameSeen sync.Map // word -> its groups as bits
var nameSeenN atomic.Int32

func kindsOf(w string) (b uint64) {
	if v, ok := nameSeen.Load(w); ok {
		return v.(uint64)
	}
	for i, r := range nameKinds {
		if r.MatchString(w) {
			b |= 1 << i
		}
	}
	if nameSeenN.Add(1) < 50000 {
		nameSeen.Store(strings.Clone(w), b)
	}
	return
}

// about describes a file once for all its guesses.
// nameNumbers are kept, because a name often comes again.
type nameNumbers struct {
	f    []float32
	last string // its last word
}

type about struct {
	path   []float32
	values map[string]int // how often a value is there
	names  map[string]int
	n      int
	lines  int
	lineOf map[int][]float32
	nameOf map[string]nameNumbers
	room   []float32
	f      []float32
}

func (h *hit) nameOf() string {
	if h.guess != nil {
		return h.guess.name
	}
	return ""
}

func describe(p, text string, ls lineIndex, l []hit) *about {
	a := &about{values: map[string]int{}, names: map[string]int{}, n: len(l), lines: len(ls.l), lineOf: map[int][]float32{}, nameOf: map[string]nameNumbers{}}
	for _, r := range pathKinds {
		a.path = append(a.path, bit(r.MatchString(p)))
	}
	a.path = append(a.path, bit(path.Ext(p) == ""), lg(len(text)))
	for _, h := range l {
		a.values[text[h.from:h.to]]++
		a.names[h.nameOf()]++
	}
	return a
}

// take gives room for n numbers out of a larger piece.
func (a *about) take(n int) []float32 {
	if len(a.room) < n {
		a.room = make([]float32, max(n, min(4096, n*(a.n+1))))
	}
	f := a.room[:0:n]
	a.room = a.room[n:]
	return f
}

func bit(b bool) float32 {
	if b {
		return 1
	}
	return 0
}
func lg(n int) float32 { return float32(math.Log2(float64(n + 1))) }

// features turns a guess into numbers. Only shapes go in, never the value itself, so nothing of the texts the judge
// learned from can be read out of it.
func (a *about) features(text string, ls lineIndex, h *hit) []float32 {
	g := h.guess
	if g == nil {
		g = &guess{kind: kindRule}
	}
	v := text[h.from:h.to]
	if a.f == nil {
		a.f = make([]float32, 0, 320)
	}
	f := a.f[:0] // good until the next guess
	for k := range kinds {
		f = append(f, bit(g.kind == k))
	}
	name := a.nameOf[g.name]
	if name.f == nil {
		ws := splitName(g.name)
		if len(ws) > 0 {
			name.last = ws[len(ws)-1]
		}
		var all, end uint64
		for _, w := range ws {
			end = kindsOf(w)
			all |= end
		}
		nf := a.take(len(nameKinds) + 4)
		for i := range nameKinds {
			nf = append(nf, float32(all>>i&1+end>>i&1))
		}
		name.f = append(nf, float32(len(ws)), lg(len(g.name)), bit(g.name == strings.ToUpper(g.name)), bit(strings.Contains(g.name, ".")))
		a.nameOf[g.name] = name
	}
	last := name.last
	f = append(f, name.f...)
	sep := float32(0)
	for i, s := range []string{"=", ":", ":=", "=>", "(", ",", ">", "==", "-", "://", " ", ""} {
		if g.sep == s {
			sep = float32(i + 1)
		}
	}
	f = append(f, sep, bit(g.quote == '"'), bit(g.quote == '\''), bit(g.quote == '`'), bit(g.quote == 0))

	// The value.
	var up, lo, di, sy, turns int
	run, best, prev := 0, 0, -1
	seen := [256]bool{}
	different := 0
	for i := range len(v) {
		c, k := v[i], 3
		switch {
		case c >= 'A' && c <= 'Z':
			up++
			k = 0
		case c >= 'a' && c <= 'z':
			lo++
			k = 1
		case c >= '0' && c <= '9':
			di++
			k = 2
		default:
			sy++
		}
		if k != prev && prev >= 0 {
			turns++
		}
		if i > 0 && v[i-1] == c {
			run++
		} else {
			run = 0
		}
		best = max(best, run)
		prev = k
		if !seen[c] {
			seen[c] = true
			different++
		}
	}
	n := float32(max(len(v), 1))
	short := v[:min(len(v), 400)]
	toks, long, inWords := 0, 0, 0
	tokens.Pieces(short, func(p string) {
		q := strings.TrimLeft(p, " _-./:+")
		if len(q) >= 3 && q[0] >= 'A' && wordy(q) {
			inWords += len(q)
		}
		long = max(long, len(q))
	})
	toks = tokens.Count(short)
	h1 := entropy(v)
	f = append(f, lg(len(v)), n, float32(up)/n, float32(lo)/n, float32(di)/n, float32(sy)/n, float32(turns)/n, float32(best), float32(different)/n, float32(h1), float32(h1)/float32(math.Log2(float64(max(different, 2)))),
		float32(len(short))/float32(max(toks, 1)), float32(long), float32(inWords)/float32(max(len(short), 1)))
	size := float32(0)
	for i, k := range []int{16, 20, 24, 28, 32, 36, 40, 43, 44, 48, 64, 88, 96, 128} {
		if len(v) == k {
			size = float32(i + 1)
		}
	}
	f = append(f, size, bit(len(v)%4 == 0))
	can := possible(v)
	for i, r := range valueKinds {
		f = append(f, bit(can&(1<<i) != 0 && shaped(i, r, v)))
	}
	lv, ln := lower(short), lower(g.name)
	f = valueMarks.put(f, valueMarks.find(lv))
	var signs [128]float32
	for i := range len(short) {
		if short[i] < 128 {
			signs[short[i]]++
		}
	}
	for _, c := range " $%@{}<>[]()/\\:;,|.=+-_!#^&*?~'\"" {
		f = append(f, min(signs[c], 4))
	}
	first := float32(3)
	if v != "" {
		switch c := v[0]; {
		case letter(c):
			first = 0
		case c >= 'A' && c <= 'Z':
			first = 1
		case c >= '0' && c <= '9':
			first = 2
		}
	}
	f = append(f, first, bit(strings.HasPrefix(v, "eyJ")))
	f = append(f, bit(lv == ln || strings.ReplaceAll(strings.ReplaceAll(lv, "_", ""), "-", "") == strings.ReplaceAll(strings.ReplaceAll(ln, "_", ""), "-", "")), bit(len(ln) > 2 && strings.Contains(lv, ln)), bit(len(last) > 2 && strings.Contains(lv, last)))
	d := decoded(v)
	f = append(f, bit(d != ""), bit(strings.Contains(d, ":")))

	// Where it stands.
	lf := a.lineOf[h.line]
	if lf == nil {
		s := ls.line(h.line)
		if len(s) > 1500 {
			c := h.from - ls.l[h.line]
			s = s[max(0, c-400):min(len(s), c+400)]
		}
		low := lower(s)
		lf = lineMarks.put(lineStart(a.take(12+2*lineMarks.groups), s), lineMarks.find(low))
		around := ls.line(h.line-1) + "\n" + ls.line(h.line+1)
		if len(around) > 1000 {
			around = around[:1000]
		}
		around = lower(around)
		lf = append(lineMarks.put(lf, lineMarks.find(around)), lg(len(ls.line(h.line))), bit(anchored(around)))
		a.lineOf[h.line] = lf
	}
	f = append(f, lf...)
	after := byte(0)
	if h.to < len(text) {
		after = text[h.to]
		if g.quote != 0 && h.to+1 < len(text) {
			after = text[h.to+1]
		}
	}
	next := float32(0)
	for i, s := range ")],;}.+([\n \"'&" {
		if rune(after) == s {
			next = float32(i + 1)
		}
	}
	f = append(f, next, lg(a.values[v]), lg(a.names[g.name]), lg(a.n), lg(a.lines), float32(h.from-ls.l[h.line]))
	r := float32(0)
	if h.rule != nil {
		r = map[string]float32{"low": 1, "medium": 2, "high": 3}[h.rule.Confidence]
	}
	f = append(f, r, bit(h.deep))
	return append(f, a.path...)
}

// wordy says whether letters read like a word: vowels and consonants take turns.
func wordy(s string) bool {
	run, vowels := 0, 0
	for _, c := range strings.ToLower(s) {
		if c < 'a' || c > 'z' {
			return false
		}
		if strings.ContainsRune("aeiouy", c) {
			vowels++
			run = 0
		} else if run++; run > 4 {
			return false
		}
	}
	return vowels > 0 && (s == strings.ToLower(s) || s == strings.ToUpper(s) || s[1:] == strings.ToLower(s[1:]))
}

// decoded reads base64 that hides a plain text.
func decoded(v string) string {
	if len(v) < 8 || len(v) > 200000 {
		return ""
	}
	s := strings.TrimRight(v, "=")
	if len(s) > 24 { // most long rows of letters are no text, and their beginning shows it
		if h, err := base64.RawStdEncoding.DecodeString(s[:16]); err == nil && !readable(h) {
			return ""
		}
	}
	b, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil {
		if b, err = base64.RawURLEncoding.DecodeString(s); err != nil {
			return ""
		}
	}
	if !readable(b) {
		return ""
	}
	return string(b)
}

func readable(b []byte) bool {
	for _, c := range b {
		if c < 9 || c > 13 && c < 32 || c > 126 {
			return false
		}
	}
	return true
}
