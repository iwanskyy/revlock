package flaws

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// The languages here are read line by line and not like a program that runs them. A value of a stranger is followed from
// where it comes in, through variables and functions of the project, to the place where it does harm.

type sink struct {
	word string // has to be in the line, so that most lines cost nothing
	kind string
	re   *regexp.Regexp // ends where the arguments begin; nil means that the word is enough
	flat bool           // it is wrong whatever goes in
	low  bool
}

type tongue struct {
	hash   bool           // comments start with #
	inside string         // how an expression stands in a string: #{ ${ \(
	def    *regexp.Regexp // name, parameters
	set    *regexp.Regexp // name, value
	from   *regexp.Regexp // what a stranger sends
	weak   *regexp.Regexp // comes from whoever starts the program
	clean  *regexp.Regexp
	fill   *regexp.Regexp // writes its later arguments into the first
	take   *regexp.Regexp // writes what a stranger sends into the first
	sinks  []sink
}

func rx(s string) *regexp.Regexp { return regexp.MustCompile(s) }

var checkedRe = rx(`(?i)(?:include\?|contains|matches|match\?|allow(?:ed|list)|whitelist|start_?s_?with|startsWith|hasPrefix|in_array|isValid|valid\?)`)

var tongues = map[string]*tongue{
	".rb": {
		hash: true, inside: "#{",
		def:   rx(`^\s*def\s+(?:self\.)?(\w+[?!]?)\s*(?:\(?([^)#]*)\)?)`),
		set:   rx(`^\s*(@{0,2}\w+)\s*(?:\|\|)?\+?=\s*([^=~>].*)`),
		from:  rx(`\bparams\b(?:\[|\.(?:fetch|dig|require|values|to_unsafe_h|permit!))|\brequest\.(?:headers|env|body|raw_post|query_string|referer|user_agent|fullpath|GET|POST)|\bcookies\[`),
		clean: rx(`\.to_i\b|\.to_f\b|\bInteger\(|\bFloat\(|sanitize_sql|\bquote\(|Shellwords|shellescape|File\.basename|\.permit\(|ERB::Util|\bh\(|sanitize\(|escape|\.hexdigest|\.include\?`),
		sinks: []sink{
			{word: "(", kind: "sql", re: rx(`\.(?:where|having|order|group|pluck|joins|select|from|find_by_sql|exists\?|delete_all|destroy_all|update_all|count_by_sql|reorder|calculate)\s*\(\s*(?:\[\s*)?`)},
			{word: ".where ", kind: "sql", re: rx(`\.where\s+`)}, {word: ".order ", kind: "sql", re: rx(`\.order\s+`)}, {word: "find_by_sql", kind: "sql", re: rx(`find_by_sql\s+`)},
			{word: "exec", kind: "sql", re: rx(`(?:connection|conn|db|client|DB)\.(?:execute|exec|exec_query|exec_params|query)\s*\(?`)},
			{word: ".query", kind: "sql", re: rx(`\b(?:connection|conn|db|client|mysql|DB)\.query\s*\(?`)}, {word: "select_", kind: "sql", re: rx(`\.select_(?:all|one|value|values|rows)\s*\(?`)},
			{word: "system", kind: "cmd", re: rx(`(?:^|[^\w.:@])(?:Kernel\.)?system\s*\(?\s*`)}, {word: "exec", kind: "cmd", re: rx(`(?:^|[^\w.:@])(?:Kernel\.)?exec\s*\(?\s*`)}, {word: "spawn", kind: "cmd", re: rx(`(?:^|[^\w.])spawn\s*\(?\s*`)},
			{word: "`", kind: "cmd", re: rx("(?:^|[\\s=(])`")}, {word: "%x", kind: "cmd", re: rx(`%x[\[({]`)}, {word: "popen", kind: "cmd", re: rx(`IO\.popen\s*\(?`)}, {word: "Open3", kind: "cmd", re: rx(`Open3\.\w+\s*\(?`)},
			{word: "eval", kind: "code", re: rx(`\b(?:eval|instance_eval|class_eval|module_eval)\s*\(?\s*`)}, {word: "constantize", kind: "code", re: rx(`^`)}, {word: "send", kind: "code", re: rx(`\.(?:public_)?send\s*\(?\s*`)},
			{word: "Marshal", kind: "object", re: rx(`Marshal\.(?:load|restore)\s*\(?`)}, {word: "YAML", kind: "object", re: rx(`YAML\.(?:load|unsafe_load|load_stream)\s*\(?`)}, {word: "Oj.", kind: "object", re: rx(`Oj\.(?:load|object_load)\s*\(?`)},
			{word: "File.", kind: "path", re: rx(`File\.(?:read|open|new|delete|write|binread|readlines|unlink)\s*\(?`)}, {word: "send_file", kind: "path", re: rx(`send_file\s*\(?`)}, {word: "IO.", kind: "path", re: rx(`IO\.(?:read|readlines|write)\s*\(?`)}, {word: "render", kind: "path", re: rx(`render\s*\(?\s*(?:file|template):\s*`)},
			{word: "redirect_to", kind: "redirect", re: rx(`redirect_to\s*\(?\s*`)},
			{word: "Net::HTTP", kind: "ssrf", re: rx(`Net::HTTP\.(?:get|get_response|post|start)\s*\(?`)}, {word: "open", kind: "ssrf", re: rx(`(?:URI\.|OpenURI\.|(?:^|[^\w.]))open(?:_uri)?\s*\(?\s*`)}, {word: "HTTP", kind: "ssrf", re: rx(`\b(?:HTTParty|HTTP|Typhoeus)\.(?:get|post|put|head)\s*\(?`)}, {word: "RestClient", kind: "ssrf", re: rx(`RestClient\.\w+\s*\(?`)}, {word: "Faraday", kind: "ssrf", re: rx(`Faraday\.(?:get|post|new)\s*\(?`)},
			{word: "html_safe", kind: "xss", re: rx(`^`)}, {word: "raw", kind: "xss", re: rx(`\braw(?:\s+|\()`)}, {word: "render", kind: "xss", re: rx(`render\s*\(?\s*html:\s*`)}, {word: "inline:", kind: "ssti", re: rx(`render\s*\(?\s*inline:\s*`)}, {word: "ERB.new", kind: "ssti", re: rx(`ERB\.new\s*\(?`)},
			{word: "permit!", kind: "mass", flat: true, re: rx(`params(?:\[[^\]]*\]|\.\w+\([^)]*\))*\.permit!`)}, {word: "verify_authenticity_token", kind: "csrf", flat: true, low: true, re: rx(`skip_before_action\s+:verify_authenticity_token`)}, {word: "VERIFY_NONE", kind: "tls", flat: true, re: rx(`(?:verify_mode|ssl).*VERIFY_NONE`)}, {word: "verify:", kind: "tls", flat: true, re: rx(`\bverify:\s*false`)},
			{word: "JWT.decode", kind: "jwt", flat: true, re: rx(`JWT\.decode\s*\(?[^,]+,\s*[^,]+,\s*false`)}, {word: "MD5", kind: "hash", flat: true, low: true, re: rx(`Digest::MD5\.\w+\s*\(?.*(?i:passw|pwd|secret|token)`)}, {word: "SHA1", kind: "hash", flat: true, low: true, re: rx(`Digest::SHA1\.\w+\s*\(?.*(?i:passw|pwd)`)},
			{word: "rand", kind: "random", flat: true, low: true, re: rx(`(?i:token|secret|passw|otp|reset_code)\w*\s*=.*\b(?:rand|Random\.(?:rand|new))\b`)},
		},
	},
	".kt": {
		inside: "$",
		def:    rx(`\bfun\s+(?:<[^>]*>\s*)?(?:[\w.]+\.)?(\w+)\s*\(((?:[^()]|\([^()]*\))*)\)`),
		set:    rx(`^\s*(?:va[lr]\s+)?(\w+)(?:\s*:\s*[\w<>?., ]+)?\s*\+?=\s*([^=].*)`),
		from:   rx(`@(?:RequestParam|PathVariable|RequestBody|RequestHeader|CookieValue|ModelAttribute)\b|call\.(?:parameters|request\.(?:queryParameters|headers|cookies|queryString)|receive\w*)|\brequest\.get(?:Parameter|Header|QueryString|InputStream|Cookies)|\bintent\??\.(?:get\w+Extra|data\b|dataString)|getQueryParameter`),
		weak:   rx(`\.text\.toString\(\)|\.text\b\.trim\(\)|\.editableText|\$\{[\w!?.]*\.text\b`),
		clean:  rx(`\.to(?:Int|Long|Double|Float|Boolean)(?:OrNull)?\(|toUUID|UUID\.fromString|\.escape|escapeHtml|URLEncoder|\.canonicalPath|File\(\w+\)\.name|\.hashCode\(`),
		sinks: append([]sink{
			{word: "rawQuery", kind: "sql", re: rx(`\.rawQuery\s*\(`)}, {word: "execSQL", kind: "sql", re: rx(`\.execSQL\s*\(`)}, {word: "execute", kind: "sql", re: rx(`\.(?:executeQuery|executeUpdate|execute)\s*\(`)}, {word: "create", kind: "sql", re: rx(`\.create(?:Native|SQL)?Query\s*\(`)}, {word: "prepareStatement", kind: "sql", re: rx(`\.prepareStatement\s*\(`)}, {word: "jdbc", kind: "sql", re: rx(`(?i:jdbc\w*)\.(?:query\w*|update|execute)\s*\(`)},
			{word: ".exec(", kind: "cmd", re: rx(`getRuntime\(\)\.exec\(`)}, {word: "ProcessBuilder", kind: "cmd", re: rx(`ProcessBuilder\(`)},
			{word: "File", kind: "path", re: rx(`\b(?:File|FileInputStream|FileReader|FileOutputStream|Paths\.get|Path\.of)\(`)},
			{word: "espondRedirect", kind: "redirect", re: rx(`respondRedirect\(`)}, {word: "redirect:", kind: "redirect", re: rx(`return\s+`)}, {word: "sendRedirect", kind: "redirect", re: rx(`sendRedirect\(`)},
			{word: "URL(", kind: "ssrf", re: rx(`\bURL\(`)}, {word: "respondText", kind: "xss", re: rx(`respondText\(.*ContentType\.Text\.Html|respondText\(\s*contentType\s*=\s*ContentType\.Text\.Html`)},
			{word: "loadUrl", kind: "xss", re: rx(`\.loadUrl\(`)}, {word: "loadData", kind: "xss", re: rx(`\.loadData(?:WithBaseURL)?\(`)}, {word: "evaluateJavascript", kind: "xss", re: rx(`evaluateJavascript\(`)},
			{word: "addJavascriptInterface", kind: "xss", flat: true, low: true}, {word: "allowUniversalAccessFromFileURLs", kind: "xss", flat: true, low: true, re: rx(`llowUniversalAccessFromFileURLs\s*(?:=\s*|\(\s*)true`)}, {word: "putString", kind: "plainkey", flat: true, low: true, re: rx(`(?i)\.putString\(\s*"\w*(?:passw|pin\b|secret|token)`)},
			{word: "onReceivedSslError", kind: "tls", flat: true, re: rx(`onReceivedSslError.*\.proceed\(\)`)},
			{word: "readObject", kind: "object", re: rx(`ObjectInputStream\(`)}, {word: "HostnameVerifier", kind: "tls", flat: true, re: rx(`HostnameVerifier\s*[({]\s*\{?\s*_\s*,\s*_\s*->\s*true`)}, {word: "checkServerTrusted", kind: "tls", flat: true, re: rx(`checkServerTrusted\([^)]*\)\s*(?::\s*Unit\s*)?(?:\{\s*\}|=\s*Unit)`)},
			{word: "MODE_WORLD", kind: "exposedfile", flat: true, re: rx(`MODE_WORLD_(?:READ|WRITE)ABLE`)},
		}, jvm...),
	},
	".scala": {
		inside: "$",
		def:    rx(`\bdef\s+(\w+)\s*(?:\[[^\]]*\])?\s*\(((?:[^()]|\([^()]*\))*)\)`),
		set:    rx(`^\s*(?:va[lr]\s+)?(\w+)(?:\s*:\s*[\w\[\]., ]+)?\s*=\s*([^=>].*)`),
		from:   rx(`request\.(?:getQueryString|queryString|headers|cookies|body|getParameter)|\bparams\(|\bparameters?\(`),
		clean:  rx(`\.to(?:Int|Long|Double|Boolean)\b|UUID\.fromString|escape|URLEncoder`),
		sinks: append([]sink{
			{word: "SQL(", kind: "sql", re: rx(`\bSQL\(`)}, {word: "#$", kind: "sql", re: rx(`\bsqlu?"+`)}, {word: "execute", kind: "sql", re: rx(`\.execute(?:Query|Update)?\(`)},
			{word: "Process", kind: "cmd", re: rx(`\bProcess\(`)}, {word: ".exec(", kind: "cmd", re: rx(`getRuntime\.exec\(`)}, {word: "File", kind: "path", re: rx(`\bnew File\(|Source\.fromFile\(|Paths\.get\(`)},
			{word: "Redirect", kind: "redirect", re: rx(`\bRedirect\(`)}, {word: "Html(", kind: "xss", re: rx(`\bHtml\(`)}, {word: "fromURL", kind: "ssrf", re: rx(`Source\.fromURL\(`)}, {word: ".url(", kind: "ssrf", re: rx(`\bws\.url\(`)},
		}, jvm...),
	},
	".rs": {
		inside: "{",
		def:    rx(`\bfn\s+(\w+)\s*(?:<[^>]*>)?\s*\(((?:[^()]|\([^()]*\))*)\)`),
		set:    rx(`^\s*(?:let\s+(?:mut\s+)?)?(\w+)(?:\s*:\s*[\w<>&', :]+)?\s*\+?=\s*([^=].*)`),
		from:   rx(`\b(?:web::)?(?:Query|Path|Json|Form|TypedHeader|RawQuery|Multipart)\s*(?:<|\()|\b(?:HeaderMap|HttpRequest)\b|\breq(?:uest)?\.(?:param|query|headers|uri|body|match_info|cookie)`),
		weak:   rx(`\benv::args|args\.next|std::env::var`),
		clean:  rx(`parse::<|\.parse\(\)|Uuid|\.file_name\(|escape|encode_text|canonicalize`),
		sinks: []sink{
			{word: "query", kind: "sql", re: rx(`\b(?:sqlx::|diesel::)?(?:sql_)?query(?:_as|_scalar|_one|_opt|_row|_map)?(?:::<[^(]*>)?\s*\(`)}, {word: "execute", kind: "sql", re: rx(`\.(?:execute|batch_execute|simple_query|prepare|execute_batch)\s*\(`)},
			{word: ".arg", kind: "cmd", re: rx(`(?:"(?:sh|bash|cmd|/bin/sh|/bin/bash)"\).*\.args?|"-c"\)?\s*\.arg)\(`)}, {word: "Command::new", kind: "cmd", re: rx(`Command::new\(`)},
			{word: "File::", kind: "path", re: rx(`File::(?:open|create)\(`)}, {word: "fs::", kind: "path", re: rx(`fs::(?:read|read_to_string|write|remove_file|remove_dir_all|copy)\(`)}, {word: "NamedFile", kind: "path", re: rx(`NamedFile::open(?:_async)?\(`)},
			{word: "Redirect", kind: "redirect", re: rx(`Redirect::(?:to|temporary|permanent|see_other)\(`)}, {word: "reqwest", kind: "ssrf", re: rx(`reqwest::(?:blocking::)?get\(`)}, {word: "client.", kind: "ssrf", re: rx(`\bclient\.(?:get|post|put)\(`)},
			{word: "Html(", kind: "xss", re: rx(`\bHtml\(`)}, {word: "invalid_", kind: "tls", flat: true, re: rx(`danger_accept_invalid_(?:certs|hostnames)\(\s*true`)}, {word: "SslVerifyMode::NONE", kind: "tls", flat: true},
			{word: "insecure_", kind: "jwt", flat: true, re: rx(`insecure_disable_signature_validation|dangerous_insecure_decode`)},
		},
	},
	".swift": {
		inside: `\(`,
		def:    rx(`\bfunc\s+(\w+)\s*(?:<[^>]*>)?\s*\(((?:[^()]|\([^()]*\))*)\)`),
		set:    rx(`^\s*(?:(?:guard|if)\s+)?(?:let|var)?\s*(\w+)(?:\s*:\s*[\w<>?\[\], ]+)?\s*\+?=\s*([^=].*)`),
		from:   rx(`\breq(?:uest)?\.(?:query|parameters|content|headers|body|url)|\bqueryItems\b|\burl\.(?:query|host|path|absoluteString|lastPathComponent)\b|userActivity\.webpageURL`),
		clean:  rx(`\bInt\(|\bUUID\(|addingPercentEncoding|\bDouble\(`),
		sinks: []sink{
			{word: "sqlite3_", kind: "sql", re: rx(`sqlite3_(?:exec|prepare\w*)\([^,]*,`)}, {word: ".raw(", kind: "sql", re: rx(`\.raw\(`)}, {word: "execute", kind: "sql", re: rx(`\.(?:execute|executeQuery|executeUpdate)\(`)}, {word: "NSPredicate", kind: "nosql", re: rx(`NSPredicate\(format:`)},
			{word: "evaluateJavaScript", kind: "xss", re: rx(`evaluateJavaScript\(`)}, {word: "loadHTMLString", kind: "xss", re: rx(`loadHTMLString\(`)}, {word: "redirect", kind: "redirect", re: rx(`\.redirect\(to:`)},
			{word: "contentsOf", kind: "path", re: rx(`contentsOf(?:File|URL)?:`)}, {word: "atPath", kind: "path", re: rx(`atPath:`)}, {word: "arguments", kind: "cmd", re: rx(`\.arguments\s*=\s*\[\s*"-c"\s*,`)},
			{word: "URLCredential", kind: "tls", flat: true, low: true, re: rx(`\.useCredential\s*,\s*URLCredential\(trust:`)}, {word: "UserDefaults", kind: "plainkey", flat: true, low: true, re: rx(`(?i)UserDefaults\.standard\.set\(\s*\w*(?:password|token|secret|apikey)`)}, {word: "kSecAttrAccessibleAlways", kind: "plainkey", flat: true, low: true},
			{word: "Insecure.MD5", kind: "hash", flat: true, low: true}, {word: "CC_MD5", kind: "hash", flat: true, low: true},
		},
	},
	".c": {
		def:   rx(`^[A-Za-z_][\w\s\*&:<>,~]*?[\s\*&]((?:\w+::)?\w+)\s*\(([^;{}]*)\)\s*(?:const\s*)?\{?\s*$`),
		set:   rx(`^\s*(?:(?:const|unsigned|static|struct|std::)?\s*[\w:<>]+[\s\*&]+)?(\w+)\s*\+?=\s*([^=].*)`),
		from:  rx(`\bgetenv\("(?:QUERY_STRING|HTTP_\w+|REQUEST_\w+|PATH_INFO)"\)`),
		weak:  rx(`\bargv\s*\[|\bgetenv\(`),
		clean: rx(`\batoi\(|\bstrto(?:l|ul|ll|d)\(|\bstrlen\(|\bsizeof\(|\bbasename\(|\brealpath\(|escape|std::stoi`),
		fill:  rx(`\b(?:sprintf|vsprintf|snprintf|strcpy|strcat|strncpy|strncat|memcpy|memmove|stpcpy)\s*\(\s*&?(\w+)[^,]*,(.*)`),
		take:  rx(`\b(?:recv|recvfrom|SSL_read)\s*\(\s*\w+(?:->\w+|\.\w+)?\s*,\s*&?(\w+)|\bread\s*\(\s*(?:\w*(?:sock|conn|client|peer)\w*)\s*,\s*&?(\w+)`),
		sinks: []sink{
			{word: "gets", kind: "overflow", flat: true, re: rx(`(?:^|[^\w])gets\s*\(\s*\w`)}, {word: "strcpy", kind: "overflow", re: rx(`\bstrcpy\s*\([^,]+,`)}, {word: "strcat", kind: "overflow", re: rx(`\bstrcat\s*\([^,]+,`)}, {word: "sprintf", kind: "overflow", re: rx(`(?:^|[^\wn])sprintf\s*\([^,]+,\s*"[^"]*%s[^"]*"\s*,`)},
			{word: "scanf", kind: "overflow", flat: true, low: true, re: rx(`\b[fs]?scanf\s*\((?:[^",]+,)?\s*"[^"]*%s`)},
			{word: "system", kind: "cmd", re: rx(`(?:^|[^\w.>])(?:std::)?system\s*\(`)}, {word: "popen", kind: "cmd", re: rx(`\bpopen\s*\(`)}, {word: "exec", kind: "cmd", re: rx(`\bexec[lv]p?e?\s*\(\s*"(?:/bin/)?(?:ba)?sh"\s*,(?:[^,]*,)?\s*"-c"\s*,`)},
			{word: "printf", kind: "format", re: rx(`(?:^|[^\w])(?:printf|vprintf|wprintf)\s*\(\s*`)}, {word: "fprintf", kind: "format", re: rx(`\bfprintf\s*\(\s*\w+\s*,\s*`)}, {word: "syslog", kind: "format", re: rx(`\bsyslog\s*\(\s*\w+\s*,\s*`)},
			{word: "open", kind: "path", re: rx(`(?:^|[^\w])f?open\s*\(`)}, {word: "stream", kind: "path", re: rx(`\b[io]?fstream\s+\w+\s*\(`)}, {word: "unlink", kind: "path", re: rx(`\bunlink\s*\(`)},
			{word: "exec", kind: "sql", re: rx(`\b(?:sqlite3_exec|mysql_query|mysql_real_query|PQexec)\s*\([^,]*,`)}, {word: "mktemp", kind: "tempfile", flat: true, low: true, re: rx(`(?:^|[^\w])mktemp\s*\(`)}, {word: "tmpnam", kind: "tempfile", flat: true, low: true, re: rx(`\btmpnam\s*\(`)},
			{word: "VERIFY", kind: "tls", flat: true, re: rx(`CURLOPT_SSL_VERIFY(?:PEER|HOST)\s*,\s*0|SSL_VERIFY_NONE`)}, {word: "rand", kind: "random", flat: true, low: true, re: rx(`(?i:token|secret|session_?id|nonce|passw)\w*(?:\[[^\]]*\])?\s*=.*\brand\s*\(`)},
		},
	},
}

var jvm = []sink{
	{word: "Cipher", kind: "crypto", flat: true, low: true, re: rx(`Cipher\.getInstance\(\s*"(?:DES|DESede|RC4|RC2|Blowfish|AES"|AES/ECB)`)},
	{word: "MessageDigest", kind: "hash", flat: true, low: true, re: rx(`MessageDigest\.getInstance\(\s*"(?:MD5|MD4|MD2)"`)},
	{word: "Random()", kind: "random", flat: true, low: true, re: rx(`(?i:token|secret|passw|otp|session)\w*\s*=.*\b(?:java\.util\.)?Random\(\)`)},
}

func init() {
	for _, e := range []string{".cc", ".cpp", ".cxx", ".h", ".hpp", ".m", ".mm"} {
		tongues[e] = tongues[".c"]
	}
	tongues[".kts"], tongues[".rake"] = tongues[".kt"], tongues[".rb"]
	kinds["overflow"] = about{120, "A long text can write over the memory of the program", "Use a function that knows how much fits, such as snprintf or strlcpy, and check the length."}
	kinds["format"] = about{134, "A stranger can read or change the memory of the program", "Write printf(\"%s\", text) instead of printf(text)."}
	kinds["tempfile"] = about{377, "Another program can take the place of a temporary file", "Use mkstemp, which makes and opens it in one step."}
	kinds["exposedfile"] = about{732, "Every app on the phone can read this file", "Use MODE_PRIVATE."}
	kinds["plainkey"] = about{312, "A password or key lies on the phone unprotected", "Keep it in the keychain, open only while the phone is unlocked."}
}

func light(p string) *tongue { return tongues[strings.ToLower(path.Ext(p))] }

// mark says where a value comes from: a stranger, whoever starts the program, or a parameter of this function.
type trace struct {
	how  uint8 // 1 parameter, 2 weak, 3 stranger
	arg  int
	line int
}

type reach struct { // a parameter that reaches a place of harm
	name       string
	arg        int
	kind, path string
	line       int
	low        bool
}

type call struct {
	name string
	arg  int
	in   trace
	fn   string // the function the call stands in
	path string
	line int
}

type lightFile struct {
	flaws []Flaw
	ends  []reach
	calls []call
	defs  []string
}

var (
	lightWord = rx(`[@A-Za-z_][\w]*`)
	callRe    = rx(`(?:^|[^\w])(\w+[?!]?)\(`)
	notCalls  = " if for while switch return when catch sizeof print println puts "
)

// uncomment blanks out comments and leaves every line where it is.
func uncomment(s string, hash bool) string {
	b := []byte(s)
	var q byte
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case q != 0:
			if c == '\\' {
				i++
			} else if c == q || c == '\n' && q != '`' {
				q = 0
			}
		case c == '"' || c == '`' && hash:
			q = c
		case c == '\'' && (hash || i+2 < len(b) && (b[i+2] == '\'' || b[i+1] == '\\')):
			q = c
		case hash && c == '#' && (i == 0 || b[i-1] == ' ' || b[i-1] == '\n' || b[i-1] == '\t'), !hash && c == '/' && i+1 < len(b) && b[i+1] == '/':
			for ; i < len(b) && b[i] != '\n'; i++ {
				b[i] = ' '
			}
		case !hash && c == '/' && i+1 < len(b) && b[i+1] == '*':
			for ; i < len(b) && !(b[i] == '*' && i+1 < len(b) && b[i+1] == '/'); i++ {
				if b[i] != '\n' {
					b[i] = ' '
				}
			}
			if i+1 < len(b) {
				b[i], b[i+1] = ' ', ' '
			}
		}
	}
	return string(b)
}

// live leaves out what stands in quotes, but not the expressions in there.
func (t *tongue) live(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c != '"' && (c != '\'' || !t.hash) && c != '`' {
			out.WriteByte(c)
			i++
			continue
		}
		j := i + 1
		for j < len(s) && s[j] != c {
			if s[j] == '\\' && t.inside != `\(` {
				j++
			}
			if c != '\'' && t.inside != "" && strings.HasPrefix(s[j:], t.inside) {
				k := j + len(t.inside)
				if t.inside == "$" && k < len(s) && s[k] != '{' {
					m := lightWord.FindString(s[k:])
					out.WriteString(" " + m + " ")
					j = k + max(1, len(m))
					continue
				}
				depth := 1
				if t.inside == "$" {
					k++
				}
				z := k
				for ; z < len(s) && depth > 0; z++ {
					switch s[z] {
					case '{', '(':
						depth++
					case '}', ')':
						depth--
					}
				}
				out.WriteString(" " + s[k:max(k, z-1)] + " ")
				j = z
				continue
			}
			j++
		}
		out.WriteString(`""`)
		i = j + 1
	}
	return out.String()
}

// args cuts out what stands between the brackets, split at the commas.
func args(s string) (all string, l []string) {
	depth, from := 0, 0
	var q byte
	i := 0
	for ; i < len(s); i++ {
		c := s[i]
		if q != 0 {
			if c == '\\' {
				i++
			} else if c == q {
				q = 0
			}
			continue
		}
		switch c {
		case '"':
			q = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth < 0 {
				return s[:i], append(l, s[from:i])
			}
		case ',':
			if depth == 0 {
				l, from = append(l, s[from:i]), i+1
			}
		}
	}
	return s, append(l, s[min(from, len(s)):])
}

func (t *tongue) read(p, src string) (out lightFile) {
	if len(src) > most {
		return
	}
	lines := strings.Split(uncomment(src, t.hash), "\n")
	vars, fn := map[string]trace{}, ""
	params := 0
	taint := func(s string, line int) (trace, bool) {
		if t.clean.MatchString(s) {
			return trace{}, false
		}
		if t.from.MatchString(s) {
			return trace{how: 3, line: line}, true
		}
		if t.weak != nil && t.weak.MatchString(s) {
			return trace{how: 2, line: line}, true
		}
		if len(vars) == 0 {
			return trace{}, false
		}
		best := trace{}
		x := t.live(s)
		for _, m := range lightWord.FindAllStringIndex(x, 60) {
			if v, ok := vars[x[m[0]:m[1]]]; ok && v.how > best.how && !(m[0] > 0 && (x[m[0]-1] == '.' || t.hash && x[m[0]-1] == ':')) {
				best = v
			}
		}
		return best, best.how > 0
	}
	say := func(k string, line int, from trace, low bool) {
		f := Flaw{Kind: k, Path: p, Line: line, Level: "sure"}
		if from.how == 3 {
			f.From = &Place{Path: p, Line: from.line}
		}
		if low || from.how == 2 {
			f.Level = "look"
		}
		out.flaws = append(out.flaws, f)
	}
	for i := 0; i < len(lines); i++ {
		s, n := lines[i], i+1
		if strings.TrimSpace(s) == "" {
			continue
		}
		for j := 0; j < 10 && i+1 < len(lines) && (openEnd(s) || strings.HasPrefix(strings.TrimSpace(lines[i+1]), ".")); j++ { // one statement over several lines
			i++
			s += " " + strings.TrimSpace(lines[i])
		}
		if m := t.def.FindStringSubmatch(s); m != nil && !strings.Contains(notCalls, " "+m[1]+" ") {
			fn, vars, params = m[1][strings.LastIndexByte(m[1], ':')+1:], map[string]trace{}, 0
			out.defs = append(out.defs, fn)
			_, l := args(m[2])
			for _, a := range l {
				if strings.TrimSpace(a) == "" {
					continue
				}
				v := trace{how: 1, arg: params, line: n}
				if t.from.MatchString(a) {
					v = trace{how: 3, line: n}
				}
				decl, _, _ := strings.Cut(a, " = ")
				if before, _, ok := strings.Cut(decl, ":"); ok && t != tongues[".c"] {
					decl = before
				}
				w := lightWord.FindAllString(decl, -1)
				if t == tongues[".c"] && len(w) > 0 {
					w = w[len(w)-1:]
				}
				for _, x := range w {
					vars[x] = v
				}
				params++
			}
			if !strings.Contains(s, "{") && !strings.Contains(s, "=") || t.hash {
				continue
			}
		}
		if len(vars) > 0 && checkedRe.MatchString(s) && !t.from.MatchString(s) { // somebody looks at it first
			for v, x := range vars {
				if x.how == 3 && strings.Contains(s, v) && (strings.Contains(s, "if") || strings.Contains(s, "unless") || strings.Contains(s, "guard") || strings.Contains(s, "return")) {
					delete(vars, v)
				}
			}
		}
		for _, k := range t.sinks {
			if !strings.Contains(s, k.word) {
				continue
			}
			low := k.low || k.kind == "tls" && maybeRe.MatchString(s)
			if k.flat && strings.HasPrefix(strings.TrimSpace(s), "#define") {
				continue
			}
			if k.re == nil {
				say(k.kind, n, trace{}, low)
				continue
			}
			for _, at := range k.re.FindAllStringIndex(s, 6) {
				if k.flat {
					say(k.kind, n, trace{}, low)
					break
				}
				all, l := args(s[at[1]:])
				if k.word == "`" {
					all, _, _ = strings.Cut(s[at[1]:], "`")
					all, l = "`"+all+"`", nil
				}
				switch k.kind {
				case "sql", "nosql": // the values behind the first comma are handed over apart
					if len(l) > 0 {
						all = l[0]
					}
					if t.hash && (hashArg.MatchString(all) || !strings.Contains(all, "#{") && !strings.Contains(all, "+") && !loneRe.MatchString(strings.TrimSpace(all))) {
						continue
					}
				case "cmd":
					if t.hash && len(l) > 1 && k.word != "`" { // system("ls", dir) starts no shell
						all = l[0]
					}
				case "redirect", "path", "ssrf", "format", "code", "object", "ssti":
					if len(l) > 0 && k.kind != "path" {
						all = l[0]
					}
					if k.word == "redirect:" && !strings.Contains(all, "redirect:") {
						continue
					}
				}
				if v, ok := taint(all, n); ok {
					if v.how == 2 && (k.kind == "path" || k.kind == "ssrf") { // a program may open the file it is told to open
						continue
					}
					if k.kind == "sql" && !glued(all) && v.how != 3 {
						continue
					}
					if v.how == 1 {
						out.ends = append(out.ends, reach{fn, v.arg, k.kind, p, n, k.low})
					} else {
						say(k.kind, n, v, k.low)
					}
					break
				}
			}
		}
		if len(vars) > 0 || t.from.MatchString(s) {
			for _, m := range callRe.FindAllStringSubmatchIndex(s, 12) {
				name := s[m[2]:m[3]]
				if strings.Contains(notCalls, " "+name+" ") {
					continue
				}
				_, l := args(s[m[1]:])
				for j, a := range l {
					if v, ok := taint(a, n); ok {
						out.calls = append(out.calls, call{name, j, v, fn, p, n})
					}
				}
			}
		}
		if t.take != nil {
			if m := t.take.FindStringSubmatch(s); m != nil {
				vars[m[1]+m[2]] = trace{how: 3, line: n}
			}
		}
		if t.fill != nil {
			if m := t.fill.FindStringSubmatch(s); m != nil {
				if v, ok := taint(m[2], n); ok {
					vars[m[1]] = v
				}
			}
		}
		if m := t.set.FindStringSubmatch(s); m != nil {
			if v, ok := taint(m[2], n); ok {
				vars[m[1]] = v
			} else if !strings.Contains(s, "+=") {
				delete(vars, m[1])
			}
		}
	}
	return
}

// User.where(name: x) and where({name: x}) are safe in Ruby.
var hashArg = rx(`^\s*\{?\s*(?:\w+:\s|:\w+\s*=>|"\w+"\s*=>)`)

var (
	loneRe  = rx(`^(?:@?[a-z_]\w*|params\[:\w+\])$`)
	maybeRe = rx(`\?| if |SSL_VERIFY_NONE`)
	triesRe = rx(`Tests?/`)
)

func glued(s string) bool {
	return strings.Contains(s, "+") || strings.Contains(s, "#{") || strings.Contains(s, "$") || strings.Contains(s, `\(`) || strings.Contains(s, "format") || !strings.Contains(s, `"`)
}

func openEnd(s string) bool {
	d := 0
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if q != 0 {
			if c == '\\' {
				i++
			} else if c == q {
				q = 0
			}
			continue
		}
		switch c {
		case '"':
			q = c
		case '(', '[':
			d++
		case ')', ']':
			d--
		}
	}
	return d > 0
}

// lightly looks through the files of these languages, and follows values from one function into the next.
func lightly(l []File) (out []Flaw) {
	var fs []File
	for _, f := range l {
		if light(f.Path) != nil && len(f.Text) < most && !testRe.MatchString(f.Path) && !triesRe.MatchString(f.Path) && !made(f.Path, f.Text) {
			fs = append(fs, f)
		}
	}
	res := make([]lightFile, len(fs))
	each(len(fs), func(_, i int) { res[i] = light(fs[i].Path).read(fs[i].Path, string(fs[i].Text)) })
	defs, ends := map[string]int{}, map[string][]reach{}
	for _, r := range res {
		out = append(out, r.flaws...)
		for _, d := range r.defs {
			defs[d]++
		}
		for _, x := range r.ends {
			ends[x.name] = append(ends[x.name], x)
		}
	}
	for range 3 { // a parameter that is handed on to the next function
		grown := false
		for _, r := range res {
			for _, c := range r.calls {
				if c.in.how != 1 || defs[c.name] != 1 {
					continue
				}
				for _, x := range ends[c.name] {
					y := reach{c.fn, c.in.arg, x.kind, x.path, x.line, x.low}
					if x.arg == c.arg && !slices.Contains(ends[c.fn], y) && len(ends[c.fn]) < 20 {
						ends[c.fn], grown = append(ends[c.fn], y), true
					}
				}
			}
		}
		if !grown {
			break
		}
	}
	for _, r := range res {
		for _, c := range r.calls {
			if c.in.how < 2 || defs[c.name] != 1 { // two functions with one name: nobody can say which
				continue
			}
			for _, x := range ends[c.name] {
				if x.arg == c.arg {
					f := Flaw{Kind: x.kind, Path: x.path, Line: x.line, Level: "sure", From: &Place{Path: c.path, Line: c.in.line}}
					if c.in.how == 2 && (x.kind == "path" || x.kind == "ssrf") {
						continue
					}
					if x.low || c.in.how == 2 {
						f.Level = "look"
					}
					out = append(out, f)
				}
			}
		}
	}
	src := map[string]*file{}
	for _, f := range fs {
		src[f.Path] = &file{src: string(f.Text)}
	}
	seen := map[string]bool{}
	kept := out[:0]
	for _, f := range out {
		k := f.Kind + f.Path + itoa(f.Line)
		if seen[k] || asideRe.MatchString(f.Path) {
			continue
		}
		seen[k] = true
		a := kinds[f.Kind]
		f.CWE, f.Name, f.Fix, f.Text = a.cwe, a.name, a.fix, src[f.Path].at(f.Line)
		if f.From != nil {
			f.From.Text = src[f.From.Path].at(f.From.Line)
		}
		kept = append(kept, f)
	}
	return kept
}
