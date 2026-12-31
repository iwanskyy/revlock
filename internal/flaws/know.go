package flaws

import (
	"regexp"
	"strings"
)

// Kinds of holes, each with the number the whole trade uses for it.
type about struct {
	cwe  int
	name string // what can happen, in plain words
	fix  string
}

var kinds = map[string]about{
	"sql":      {89, "A stranger can change a database query", "Give the value to the query as a parameter instead of writing it into the text."},
	"nosql":    {943, "A stranger can change a database query", "Turn the value into plain text or a number before it goes into the query."},
	"cmd":      {78, "A stranger can run commands on the server", "Start the program with a fixed name and a list of arguments, without a shell."},
	"code":     {94, "A stranger can run code on the server", "Do not run text as code. Choose from a fixed list of actions instead."},
	"path":     {22, "A stranger can reach other files", "Take only the name of the file, or check that the full path is still inside the folder."},
	"upload":   {434, "A stranger can upload any kind of file", "Allow a fixed list of endings and choose the name yourself."},
	"xss":      {79, "A stranger can put a script into the page", "Let the template escape the value, or escape it before it goes into the page."},
	"ssti":     {1336, "A stranger can write into the template", "Keep the template fixed and hand the value over as data."},
	"ldap":     {90, "A stranger can change a directory search", "Escape the value for LDAP before it goes into the filter."},
	"xpath":    {643, "A stranger can change an XML search", "Hand the value over as a variable of the search."},
	"redirect": {601, "A stranger can send visitors to another site", "Allow only addresses of your own site."},
	"ssrf":     {918, "A stranger can make the server call any address", "Allow only a fixed list of hosts."},
	"object":   {502, "A stranger can have objects built from their data", "Read the data as JSON, which can only hold data."},
	"xxe":      {611, "An XML file can read files of the server", "Switch off outside entities in the XML reader."},
	"proto":    {1321, "A stranger can change every object of the program", "Copy only the fields you know."},
	"mass":     {915, "A stranger can set fields they should not", "Copy only the fields a person may change."},
	"header":   {113, "A stranger can add headers to an answer", "Take line breaks out of the value."},
	"log":      {117, "A stranger can forge lines in the log", "Take line breaks out of the value."},
	"trust":    {501, "What a stranger sends is kept as if it were checked", "Check the value before it goes into the session."},
	"redos":    {1333, "One long text can stall the server", "Write the pattern without a repeat inside a repeat, and limit the length of the text."},
	"regex":    {1333, "A stranger can stall the server with a pattern", "Do not build patterns from what a stranger sends."},
	"random":   {330, "A secret value can be guessed", "Use the random source that is made for secrets."},
	"hash":     {328, "An old hash that can be broken", "Use SHA-256, and for passwords bcrypt, scrypt or Argon2."},
	"crypto":   {327, "Old encryption that can be broken", "Use AES with GCM."},
	"cookie":   {614, "A cookie can be read on the way", "Set Secure and HttpOnly on the cookie."},
	"tls":      {295, "The check of the other side's certificate is off", "Leave the check on. Add your own certificate to the trusted ones if you need to."},
	"jwt":      {347, "A sign-in token is accepted without a check of its signature", "Check the signature with a fixed algorithm."},
	"cors":     {942, "Any website can read answers meant for signed-in people", "Name the sites that may."},
	"csrf":     {352, "Another website can act in a visitor's name", "Leave the protection against it on."},
	"debug":    {489, "The mode for developers is on", "Switch it off for the version people use."},
}

var kindBit = map[string]uint32{}

const all = ^uint32(0)

func init() {
	i := 0
	for _, k := range strings.Fields("sql nosql cmd code path upload xss ssti ldap xpath redirect ssrf object xxe proto mass header log trust regex redos") {
		kindBit[k] = 1 << i
		i++
	}
}

// A rule says what a function or a field does. on lists words of what stands before the dot: "-" is nothing, "" is anything.
type rule struct {
	kind string
	args string // which arguments: 0 1, *, this, kw=name
	need string // what else must hold
	on   []string
	low  bool // worth a look only
}

type book map[lang]map[string][]rule

func (b book) find(l lang, name, on string) *rule {
	for i, r := range b[l][name] {
		if fits(on, r.on) {
			return &b[l][name][i]
		}
	}
	return nil
}

// fits says whether one of the words stands in the name of a thing. Short ones must be a word of their own.
func fits(on string, words []string) bool {
	if len(words) == 0 {
		return true
	}
	low := strings.ToLower(on)
	for _, w := range words {
		if w == "-" {
			if on == "" {
				return true
			}
			continue
		}
		for i := 0; ; {
			k := strings.Index(low[i:], w)
			if k < 0 {
				break
			}
			a, z := i+k, i+k+len(w)
			if w == "request" && z < len(low) && low[z] == 's' { // requests is what the program asks others
				i = z
				continue
			}
			if len(w) > 4 || (a == 0 || !letter(low[a-1]) || on[a] != low[a]) && (z == len(low) || !letter(low[z]) || on[z] != low[z]) {
				return true
			}
			i = z
		}
	}
	return false
}

var langs = map[string]lang{"java": java, "js": js, "py": py, "php": php, "go": golang}

// read makes rules out of a table: language, kind, arguments, names < words.
func read(table string) book {
	b := book{java: {}, js: {}, py: {}, php: {}, golang: {}}
	for _, line := range strings.Split(table, "\n") {
		left, on, _ := strings.Cut(line, "<")
		f := strings.Fields(left)
		if len(f) < 4 {
			continue
		}
		r := rule{kind: f[1], on: strings.Fields(strings.ToLower(on))}
		r.args, r.need, _ = strings.Cut(f[2], ":")
		if strings.HasSuffix(r.kind, "?") {
			r.kind, r.low = strings.TrimSuffix(r.kind, "?"), true
		}
		for _, l := range strings.Split(f[0], ",") {
			for _, n := range f[3:] {
				b[langs[l]][n] = append(b[langs[l]][n], r)
			}
		}
	}
	return b
}

// What a stranger can send. call and field say how it is read.
var sources = read(`
java call * getParameter getParameterValues getParameterMap getParameterNames getHeader getHeaders getHeaderNames getQueryString getCookies getInputStream getReader getPart getParts getPathInfo getRequestURI getRequestURL getServletPath getRemoteUser < request req httpservletrequest servletrequest
java call * getQueryParams getPathParameters getPathVariable queryParam pathVariable bodyToMono formData queryParams pathParam formParam body headers < request req ctx context exchange serverrequest uriinfo
java field * Query Form Params QueryString Cookies Headers Body RouteValues Files < request httprequest
js field * query params body headers cookies rawBody rawHeaders files file originalUrl url hostname queryStringParameters pathParameters multiValueQueryStringParameters signedCookies < req request ctx context event
js call * param query header parseBody json text formData blob arrayBuffer < c.req ctx.req req request
js call * get getAll < searchparams formdata req.headers request.headers req.cookies request.cookies cookies()
js call * header < req request
js field * search hash href < location
js field * searchParams < url requrl nexturl
js field * query params hash fullPath < route $route useroute()
js field * queryParams queryParamMap paramMap fragment < snapshot route activatedroute
js call * getQuery getValidatedQuery readBody readValidatedBody readRawBody readFormData readMultipartFormData getRouterParam getRouterParams getValidatedRouterParams getRequestHeader getRequestHeaders getRequestURL parseCookies < h3 nitro #imports
js field * name < window
js call * useParams useLocalSearchParams useGlobalSearchParams
js field * referrer cookie < document
py field * args form values json cookies headers data files query_string full_path url path referrer user_agent stream GET POST REQUEST COOKIES FILES META body query_params path_params query_params match_info rel_url query match_dict text < request req
py call * get_json get_data getlist json form body post read text multipart get_argument get_arguments get_body_argument get_query_argument get_cookie get_form get_full_path getvalue < request self req fieldstorage
php call * input get post query cookie header file all json getContent getParam getQueryParams getParsedBody getPost getVar getGet server route only except validated getUri < request req
php call * getallheaders apache_request_headers < -
go call * FormValue PostFormValue Cookie UserAgent Referer PathValue Cookies ReadForm < r req request
go field * Body Form PostForm Header Host RequestURI URL MultipartForm TrailingForm < r req request
go call * Param Query QueryParam PostForm FormValue DefaultQuery DefaultPostForm GetHeader GetRawData Params Cookies Body QueryParams Get FormFile ParamsInt BodyRaw Locals < c ctx
go call * Vars < mux
go call * URLParam < chi
`)

// Where it does harm.
var sinks = read(`
java sql 0 prepareStatement prepareCall nativeSQL addBatch executeLargeUpdate createNativeQuery createSQLQuery queryForObject queryForList queryForMap queryForRowSet queryForInt queryForLong queryForStream batchUpdate
java sql 0:sql executeQuery executeUpdate execute query update createQuery find rawQuery execSQL ExecuteSqlRaw FromSqlRaw ExecuteSqlCommand FromSql Query Execute QueryAsync ExecuteAsync QueryFirst QueryFirstOrDefault
java sql 0 new.SqlCommand new.MySqlCommand new.NpgsqlCommand new.SqliteCommand new.OleDbCommand new.PreparedStatementCreatorFactory
java cmd * exec < runtime getruntime r
java code 0 translateVariables findValue
java code 0 getValue setValue parseExpression < ognl
java cmd * new.ProcessBuilder command
java cmd * Start < process
java cmd 0 addCommand new.CommandLine new.ProcessStartInfo
java code 0 eval < engine scriptengine groovyshell shell interpreter script
java code 0 parseExpression parseRaw evaluateExpression evaluate < parser spel ognl groovy shell velocity
java code 0 createValueExpression createMethodExpression
java ldap * search < ctx context dircontext ldap ads idc template
java xpath 0 evaluate compile selectNodes selectSingleNode SelectNodes SelectSingleNode selectObject < xp xpath doc node document
java path 0 new.FileInputStream new.FileOutputStream new.FileReader new.FileWriter new.RandomAccessFile new.PrintWriter new.ZipFile new.FileSystemResource new.StreamReader new.StreamWriter new.FileStream
java path this exists delete createNewFile mkdir mkdirs listFiles list renameTo deleteOnExit isDirectory isFile length canRead < java.io.file file dir folder path
java path * newInputStream newOutputStream newBufferedReader newBufferedWriter readAllBytes readAllLines readString lines write writeString copy move delete deleteIfExists exists createFile createDirectories newByteChannel isDirectory walk list size < files
java path 0 ReadAllText ReadAllBytes ReadAllLines WriteAllText WriteAllBytes OpenRead OpenWrite Open Delete Exists AppendAllText Copy Move < file directory
java path 0 PhysicalFile
java xss * println print write printf format append < getwriter() writer out response printwriter getoutputstream() jspwriter servletoutputstream
java xss 0 Raw < html
java redirect 0 sendRedirect Redirect RedirectPermanent new.RedirectView
java ssrf 0 openConnection openStream getContent < url java.net.url
java ssrf 0 getForObject getForEntity postForObject postForEntity exchange < rest resttemplate template client
java ssrf * uri GetAsync PostAsync GetStringAsync GetStreamAsync DownloadString < client httprequest builder webclient httpclient
java ssrf 0 new.HttpGet new.HttpPost new.HttpPut
java object this readObject readUnshared < objectinputstream ois in xmldecoder
java object 0 new.ObjectInputStream new.XMLDecoder fromXML deserialize Deserialize UnsafeDeserialize < - xstream serializationutils binaryformatter losformatter
java trust? * setAttribute putValue < session getsession()
java log? * info warn debug error trace < log logger
java header? 1 setHeader addHeader < response resp
java ssti 0 process evaluate mergeTemplate compileInline < velocity freemarker template engine
js sql 0:sql query execute raw unsafe all get run exec prepare each $queryRawUnsafe $executeRawUnsafe queryRaw executeRaw whereRaw orderByRaw havingRaw joinRaw selectRaw literal simpleQuery executeQuery
js sql 0 $queryRawUnsafe $executeRawUnsafe whereRaw orderByRaw havingRaw joinRaw selectRaw
js nosql 0:object find findOne findOneAndUpdate updateOne updateMany deleteOne deleteMany findOneAndDelete countDocuments aggregate count where
js cmd 0 exec execSync < child_process cp childprocess shell shelljs - promisify util
js cmd 0:shell spawn spawnSync execFile execFileSync < child_process cp childprocess - execa
js cmd 1:sh spawn spawnSync execFile execFileSync < child_process cp childprocess - execa
js cmd 0 spawn spawnSync execFile execFileSync fork < child_process cp childprocess -
js cmd 0 $ command execaCommand
js code 0 eval < - window globalthis
js code * new.Function Function < - window
js code 0 runInNewContext runInThisContext runInContext compileFunction new.Script < vm
js code 0:text setTimeout setInterval
js code? 0 require import < -
js path 0 readFile readFileSync writeFile writeFileSync createReadStream createWriteStream unlink unlinkSync readdir readdirSync appendFile appendFileSync rm rmSync open openSync stat statSync access existsSync copyFile rename mkdir mkdirSync rmdir readJson outputFile < fs fsp promises fse fs-extra -
js path 0:noroot sendFile download sendfile < res response reply
js path 0 file < bun
js xss 0 send write end < res response reply
js xss 0 html < c ctx reply res
js xss 0:html new.Response new.NextResponse
js xss 0 write writeln < document
js xss 0 html append prepend after before replaceWith < $ $() jquery el elem element
js xss 1 insertAdjacentHTML
js xss 0 createContextualFragment bypassSecurityTrustHtml bypassSecurityTrustScript
js redirect * redirect < res response reply ctx c nextresponse - next/navigation
js redirect 0 assign replace open < location window
js ssrf 0 fetch < - globalthis window node-fetch undici
js ssrf 0 get post put patch request head delete axios got needle superagent goto fetch < axios got http https request superagent needle undici page httpservice
js ssrf 0 axios got request needle superagent < -
js ssti 0 render compile renderString template renderAsync < ejs pug jade handlebars nunjucks _ lodash mustache dot hogan env
js object 0 unserialize deserialize < serialize node-serialize funcster - yaml
js object? 0 load loadAll < yaml js-yaml
js xxe? 0:noent parseXml parseXmlString < libxmljs libxml
js proto * merge defaultsDeep mergeWith set setWith extend deepmerge deepMerge mergeDeep < _ lodash $ jquery -
js mass? 0 create update insertMany findByIdAndUpdate build
js mass? 1 findByIdAndUpdate findOneAndUpdate updateOne
js regex? 0 new.RegExp RegExp
js header? 1 setHeader set header append < res response
js log? * log info warn error debug < console logger log
js xpath 0 select evaluate select1 parse < xpath
js ldap * search < ldap client ldapclient
py sql 0:sql execute executemany executescript raw read_sql read_sql_query mogrify fetch fetchrow fetchval fetchall text
py sql 0 extra RawSQL raw < objects -
py cmd 0 system popen popen2 getoutput getstatusoutput < os commands subprocess -
py cmd 0:shell run call check_call check_output Popen create_subprocess_shell < subprocess sp - asyncio
py cmd 0 create_subprocess_shell execvp execv execl spawnl spawnv
py cmd 0 run sudo local < invoke fabric c ctx
py code 0 eval exec compile execfile < - builtins
py code? 0 __import__ import_module
py path 0 open < - io codecs aiofiles gzip zipfile os
py path 0 remove unlink listdir scandir rmdir mkdir makedirs stat rename walk rmtree copy copyfile move < os shutil
py path 0 send_file FileResponse StaticFiles static_file
py path this open read_text read_bytes write_text write_bytes unlink iterdir mkdir exists is_file is_dir touch glob rmdir < pathlib path
py path 0 exists isfile isdir getsize < os.path path
py path? 0 save < file upload f image
py path 0 extractall
py xss 0 HttpResponse Markup mark_safe SafeString HTMLResponse make_response
py xss 0 write < self response handler
py ssti 0 render_template_string from_string new.Template Template < - flask env environment engine engines jinja jinja2 mako tornado
py redirect 0 redirect HttpResponseRedirect RedirectResponse HttpResponsePermanentRedirect
py ssrf 0 get post put patch head delete request urlopen urlretrieve stream < requests httpx urllib aiohttp session client -
py ssrf 0 urlopen new.Request urlretrieve
py object 0 loads load Unpickler < pickle cpickle dill marshal shelve jsonpickle _pickle joblib cloudpickle torch
py object 0 decode < jsonpickle
py object 0:yaml load load_all unsafe_load full_load < yaml ruamel -
py xxe 0:xml parse fromstring XML iterparse parseString XMLParser parsestring < etree lxml minidom sax pulldom expatbuilder xml
py ldap * search search_s search_ext search_st < ldap conn connection con l
py xpath 0 xpath find findall findtext iterfind < root tree doc etree node nodes elem lxml xml
py xpath 0 new.XPath XPath
py xpath 1 select < elementpath
py nosql? 0:object find find_one update_one update_many delete_one delete_many aggregate
py log? * info warning error debug critical exception < log logger logging
py mass? kw create update < objects
py regex? 0 compile match search sub findall fullmatch < re
php sql 0:sql query exec prepare mysqli_query mysql_query pg_query sqlite_query unbuffered_query multi_query real_query raw select statement whereRaw selectRaw orderByRaw havingRaw executeQuery get_results get_row get_var
php sql 1:sql mysqli_query pg_query mysqli_multi_query mysqli_prepare
php sql 0 whereRaw selectRaw orderByRaw havingRaw unprepared
php cmd 0 system exec shell_exec passthru popen proc_open pcntl_exec backtick < -
php cmd 0 new.Process fromShellCommandline
php code 0 eval assert create_function preg_replace_e call_user_func call_user_func_array < -
php path 0 include < -
php path 0 file_get_contents fopen readfile file unlink file_put_contents copy rename opendir scandir mkdir rmdir show_source highlight_file parse_ini_file simplexml_load_file touch glob move_uploaded_file dir new.SplFileObject new.ZipArchive < -
php path? 0 is_file file_exists is_dir filesize filemtime < -
php path 0 download file < response storage
php path 1 move_uploaded_file copy rename < -
php xss * echo printf print_r vprintf die exit < -
php ssti 0 render createTemplate renderString fetch display < twig smarty blade template tpl
php redirect 0:location header < -
php redirect 0 redirect away to < - redirect response redirector
php header? 0 header < -
php ssrf 0:url file_get_contents fopen curl_init get_headers getimagesize copy readfile < -
php ssrf 2:curl curl_setopt
php ssrf 0 get post request < http client guzzle
php object 0:allowed unserialize
php object 0 yaml_parse < -
php xxe 0:php loadXML simplexml_load_string load
php xpath 0 xpath query evaluate < xpath xml domxpath
php ldap 2 ldap_search ldap_list ldap_read
php mass? 0 create update fill forceFill insert
php log? 0 error_log
go sql 0:sql Query QueryRow Exec Raw Prepare Where Order Select Get QueryRowx Queryx MustExec Having Group Joins Table
go sql 1:sql QueryContext QueryRowContext ExecContext PrepareContext Query QueryRow Exec Select Get
go sql 1:sql QueryxContext QueryRowxContext PreparexContext MustExecContext NamedExecContext NamedQueryContext Get Select
go sql 0:sql NamedQuery NamedExec Preparex
go sql 2:sql GetContext SelectContext
go sql 0 Where Order Raw Having Joins < db gorm tx
go cmd * Command CommandContext StartProcess < exec os
go path 0 Open OpenFile ReadFile WriteFile Create Remove RemoveAll ReadDir Mkdir MkdirAll Stat Lstat Rename < os ioutil
go path 2 ServeFile < http
go path 0 File SendFile Attachment FileAttachment < c ctx
go xss 1 Fprintf Fprint Fprintln WriteString < fmt io
go xss 0 Write WriteString < w rw writer resp
go xss 0 HTML JS HTMLAttr URL < template
go xss 1 HTML < c ctx
go redirect 2 Redirect < http
go redirect 1 Redirect < c ctx
go redirect 0 Redirect < c ctx
go ssrf 0 Get Post Head PostForm < http client
go ssrf 1 NewRequest < http
go ssrf 2 NewRequestWithContext < http
go ssti 0 Parse < template
go xxe? 0 ParseString ReadFromString < etree libxml
go log? * Printf Println Print Info Infof Error Errorf Warn Debug < log logger slog
go code 0 Eval Run RunString < vm goja otto interp
`)

// What makes a value harmless, and for what.
var cleaners = read(`
java xss * encodeForHTML encodeForHTMLAttribute encodeForJavaScript encodeForCSS escapeHtml escapeHtml3 escapeHtml4 htmlEscape forHtml forHtmlContent forHtmlAttribute forJavaScript HtmlEncode sanitize escapeXml escapeEcmaScript clean
java sql * encodeForSQL
java ldap * encodeForLDAP encodeForDN filterEncode
java xpath * encodeForXPath
java cmd * encodeForOS
java redirect,ssrf,xss,path * encodeForURL encode UrlEncode EscapeDataString < urlencoder uriutils encoder esapi - httputility webutility uri
java path * getName GetFileName < file f path filenameutils paths target
java all * parseInt parseLong parseDouble parseFloat parseBoolean valueOf fromString Parse TryParse ToInt32 < integer long double float boolean uuid short bigdecimal guid int convert enum
js xss * escape-html escape escapeHtml escapeHTML encode sanitize sanitizeHtml htmlEscape encodeHTML xss purify DOMPurify filterXSS escapeExpression
js redirect,ssrf,xss,path * encodeURIComponent
js path * basename
js sql * escape escapeId < mysql db pool connection conn client sqlstring
js all * parseInt parseFloat Number Boolean isNaN BigInt ObjectId uuid Date
js all * parseInt parseFloat isInteger < number
js nosql * String toString
js path * sanitizeFilename sanitize-filename
py xss * escape escape_for_html clean bleach conditional_escape strip_tags quoteattr
py redirect,ssrf,xss,path * quote quote_plus urlencode
py cmd * quote < shlex pipes
py cmd * escapeshellarg
py path * basename secure_filename
py ldap * escape_filter_chars escape_dn_chars escape_rdn
py all * int float bool UUID Decimal len ObjectId
py sql,xpath * escape_string
php xss * htmlspecialchars htmlentities strip_tags e esc_html esc_attr h esc_url esc_js esc_textarea esc_xml wp_kses wp_kses_post wp_kses_data sanitize_text_field sanitize_title sanitize_email esc_html__ number_format_i18n
php all * sanitize_key sanitize_html_class sanitize_file_name validate_file wp_verify_nonce filter_var wp_parse_id_list
php sql * mysqli_real_escape_string mysql_real_escape_string real_escape_string quote pg_escape_string esc_sql addslashes
php cmd * escapeshellarg
php path * basename
php redirect,ssrf,xss,path * urlencode rawurlencode
php all * intval floatval boolval count strlen md5 sha1 hash is_numeric absint
php ldap * ldap_escape
go xss * HTMLEscapeString EscapeString HTMLEscaper Sanitize
go redirect,ssrf,xss,path * QueryEscape PathEscape
go path * Base
go all * Atoi ParseInt ParseFloat ParseBool ParseUint Parse < strconv uuid
go sql * QuoteIdentifier QuoteLiteral
`)

// Functions whose result holds what went in, so that nothing is lost and nothing is guessed.
var keep = words(`toString String trim strip lstrip rstrip toLowerCase toUpperCase lower upper substring substr slice replace replaceAll replaceFirst
concat join split format sprintf valueOf getBytes decode encode encodeBase64 decodeBase64 encodeForBase64 b64decode b64encode urlsafe_b64decode standard_b64decode atob btoa from
copyOf copyOfRange clone nextElement next getValue get getOrDefault getKey getFileName getOriginalFilename filename name value map filter find first last pop shift peek
intern normalize resolve join path abspath realpath normpath parse stringify loads dumps json_decode json_encode base64_decode base64_encode urldecode rawurldecode
unquote unquote_plus decodeURIComponent decodeURI unescape str bytes repr list tuple dict set sorted reversed iter readLine readAll ReadAll read readlines Sprintf Sprint TrimSpace ToLower ToUpper Trim
TrimPrefix TrimSuffix Replace ReplaceAll Split Join Fields Clean stripslashes nl2br ucfirst ltrim rtrim str_replace preg_replace implode explode sprintf array_merge array_map array_values array_keys
new.String new.StringBuilder new.StringBuffer new.File new.URL new.URI toURI toURL toPath getPath getAbsolutePath getCanonicalPath create of ofNullable orElse orElseGet values keys items entries getItem elements
padStart padEnd concat charAt at body text json getInputStream getElement getContent getAttribute append insert reverse title capitalize swapcase expandtabs center ljust rjust zfill removeprefix removesuffix partition rpartition splitlines casefold translate
Path PurePath Paths URL asList List listOf toArray stream collect Optional getHost getQuery geturl getvalue url2pathname pathname2url urlparse urlsplit urljoin build fromUriString new.Scanner new.InputStreamReader new.BufferedReader new.ByteArrayInputStream new.Buffer new.URLSearchParams new.StringReader new.InputSource then all Bytes StringVar Query Get URLDecode b64 html unescape_html StringIO BytesIO`)

// Functions whose result says something about a value but does not hold it.
var clear = words(`length size indexOf lastIndexOf equals equalsIgnoreCase contains containsKey includes startsWith endsWith isEmpty isBlank matches hashCode compareTo count test exec_ has hasOwnProperty isArray
find_ startswith endswith isdigit isalpha isalnum isnumeric index rfind strpos stripos in_array is_string isset empty array_key_exists preg_match filter_var is_array strcmp strlen len HasPrefix HasSuffix Contains EqualFold Index Len
digest hexdigest update md5 sha1 sha256 hash compare compareSync verify checkpw check_password_hash generate_password_hash password_hash password_verify crypt bcrypt every some isdir isfile exists hasMoreElements hasNext
getClass getStatus getStatusCode save insert commit close setHeader status sendStatus isPresent flush reset lastInsertId rowCount max min abs round floor ceil sum randomUUID now getTime isAuthenticated authenticate login logout`)

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	sqlRe    = regexp.MustCompile(`(?i)^[\s(]*(select|insert|update|delete|replace|merge|with|create|drop|alter|exec|call|truncate|pragma|show|grant|union|from|where|order by|\{ ?call|\{ ?\?)\b|\b(select\s.+\sfrom|insert\s+into|delete\s+from|where\s|order\s+by|update\s.+\sset)\b`)
	secretRe = regexp.MustCompile(`(?i)(token|secret|passw|pwd|session|otp|nonce|salt|csrf|reset|api_?key|remember|verif|auth|cookie|captcha|invite|\bpin\b|code$|^iv$|_iv$|key$)`)
	routeRe  = regexp.MustCompile(`(^|\.)(route|get|post|put|patch|delete|websocket|api_view|action|expose|head|options|api_route)$`)
)

// strict says whether a pattern lets only harmless signs through.
func strict(re string, whole bool) bool {
	r := strings.Trim(re, "/")
	if !whole && !(strings.HasPrefix(r, "^") || strings.HasPrefix(r, `\A`)) || !whole && !strings.HasSuffix(strings.TrimRight(r, "/imsuxD"), "$") && !strings.HasSuffix(r, `\Z`) && !strings.HasSuffix(r, `\z`) {
		return false
	}
	r = strings.NewReplacer(`\.`, "", `\-`, "").Replace(r)
	in := false
	for i := 0; i < len(r); i++ {
		switch c := r[i]; {
		case c == '\\' && i+1 < len(r):
			i++
			if strings.IndexByte("SDWsb", r[i]) >= 0 {
				return false
			}
		case c == '[':
			if i+1 < len(r) && r[i+1] == '^' {
				return false
			}
			in = true
		case c == ']':
			in = false
		case c == '.' && !in, strings.IndexByte("'\"<>;|&`", c) >= 0:
			return false
		}
	}
	return true
}
