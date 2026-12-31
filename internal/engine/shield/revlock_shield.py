"""Revlock shield. Watches what a request does inside this program, and stops it when text from outside
becomes part of a database question, a shell command, a file path or an inner address.

    import revlock_shield
    app = revlock_shield.protect(app)          # any WSGI or ASGI program
    app.wsgi_app = revlock_shield.protect(app.wsgi_app)   # Flask

It starts by watching only. REVLOCK_SHIELD=block stops attacks, REVLOCK_SHIELD=off does nothing.
With REVLOCK_DSN set, an attack is reported there: which kind and which route, never what was sent.
"""
import contextvars, inspect, io, json, os, re, sys, threading, time, traceback, urllib.parse, urllib.request

MODE = os.environ.get("REVLOCK_SHIELD", "watch")
MAX = 256 * 1024
_now = contextvars.ContextVar("revlock", default=None)
_busy = threading.local()
_told = {}
_on = False
NAMES = {"sql": "database question", "cmd": "shell command", "path": "file path", "ssrf": "inner address"}


class Stopped(RuntimeError):
    pass


def _flat(v, out, d=0):
    if isinstance(v, str):
        if len(v) > 1 and len(out) < 2000:
            out.add(v)
    elif d < 8 and isinstance(v, dict):
        for k, x in v.items():
            _flat(k, out, d + 1)
            _flat(x, out, d + 1)
    elif d < 8 and isinstance(v, list):
        for x in v:
            _flat(x, out, d + 1)


class _Request:
    def __init__(self, method, path, query, headers):
        self.method, self.path, self.query, self.headers, self.body, self.set = method, path, query, headers, b"", None

    def add(self, b):
        if b and len(self.body) < MAX:
            self.body += b[: MAX - len(self.body)]
            self.set = None

    def inputs(self):
        if self.set is None:
            out = set()
            for _, v in urllib.parse.parse_qsl(self.query, keep_blank_values=True):
                _flat(v, out)
            for s in self.path.split("/"):
                _flat(s, out)
            if ".." in self.path:
                _flat(self.path, out)
            for k, v in self.headers.items():
                if k == "cookie":
                    for c in v.split(";"):
                        _flat(urllib.parse.unquote(c.partition("=")[2].strip()), out)
                elif not re.match(r"host|connection|accept|content-|authorization|if-|sec-|upgrade", k):
                    _flat(v, out)
            if self.body:
                t, b = self.headers.get("content-type", ""), self.body.decode("utf-8", "replace")
                if "json" in t:
                    try:
                        _flat(json.loads(b), out)
                    except ValueError:
                        pass
                elif "urlencoded" in t:
                    for _, v in urllib.parse.parse_qsl(b):
                        _flat(v, out)
                elif "multipart" in t:
                    for m in re.findall(r"\r\n\r\n(.*?)\r\n--", b, re.S):
                        _flat(m, out)
                else:
                    _flat(b, out)
            self.set = out
        return self.set


_WORD = re.compile(r"""'(?:[^'\\]|\\.|'')*'?|"(?:[^"\\]|\\.|"")*"?|`[^`]*`?|--[^\n]*|/\*.*?(?:\*/|$)|[A-Za-z_][\w$]*|\d[\w.]*|\s+|.""", re.S)
_ORDER = re.compile(r"\s*[\w.]+(\s+(asc|desc))?(\s*,\s*[\w.]+(\s+(asc|desc))?)*\s*", re.I)
_UP = re.compile(r"(^|[\\/])\.\.([\\/]|$)")
_DEEP = re.compile(r"/(etc|proc|root|home|Users|var|usr|bin|sys|dev|opt|private)/|[A-Za-z]:[\\/]")
_INNER = re.compile(r"localhost$|.*\.(internal|local|localhost)$|0\.|10\.|127\.|169\.254\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.|::1$|::ffff:|f[cd][0-9a-f]{2}:|fe80:", re.I)


def _all(text, v):
    at, n = text.find(v), 0
    while at >= 0 and n < 20:
        yield at
        at, n = text.find(v, at + 1), n + 1


def _sql(sql, v):
    if len(v) < 3 or re.fullmatch(r"[\w.@-]+", v) and "--" not in v or _ORDER.fullmatch(v) or v.strip() == sql.strip():
        return False
    for at in _all(sql, v):
        held = False
        for m in _WORD.finditer(sql):
            if at >= m.start() and at + len(v) <= m.end():
                held = m[0][0] in "'\"`" and at > m.start() or m[0][0].isdigit()
                break
            if m.start() > at + len(v):
                break
        if not held:
            return True
    return False


def _cmd(cmd, v):
    if not re.search(r"[;&|`$<>\n(){}*?~#\"']|\s-", v):
        return False
    if v.strip() == cmd.strip():
        return bool(re.search(r"\S\s*[;&|`$<>\n(]", v))
    for at in _all(cmd, v):
        q, i = "", 0
        while i < at:
            c = cmd[i]
            if c == "\\" and q != "'":
                i += 1
            elif q:
                q = "" if c == q else q
            elif c in "'\"":
                q = c
            i += 1
        if q == "'" and "'" not in v or q == '"' and not re.search(r'["`$\\]', v):
            continue
        return True
    return False


def _path(p, v):
    return v in p and bool(_UP.search(v)) or bool(_DEEP.match(v)) and p.startswith(v)


def _host(host, v):
    host, v = host.strip("[]").lower(), v.lower()
    if not _INNER.match(host):
        return False
    try:
        return v == host or (urllib.parse.urlsplit(v).hostname or "") == host
    except ValueError:
        return False


def _check(kind, text, test):
    r = _now.get()
    if r is None or getattr(_busy, "on", False):
        return
    if isinstance(text, (bytes, bytearray)):
        text = bytes(text).decode("utf-8", "replace")
    if not isinstance(text, str) or len(text) > 1_000_000:
        return
    _busy.on = True
    try:
        found = any(test(text, v) for v in r.inputs())
        if found:
            title = _tell(kind, r)
    finally:
        _busy.on = False
    if found and MODE == "block":
        raise Stopped(title)


def _tell(kind, r):
    route = r.method + " " + "/".join(s if not s or re.fullmatch(r"[A-Za-z_-]{1,30}", s) else "*" for s in r.path.split("/"))
    title = "%s: %s, %s" % ("Attack stopped" if MODE == "block" else "Attack seen", NAMES[kind], route)
    t = time.time()
    if t - _told.get(title, 0) > 60:
        if len(_told) > 500:
            _told.clear()
        _told[title] = t
        print("[revlock] " + title, file=sys.stderr)
        frames = [{"filename": os.path.relpath(f.filename) if os.path.isabs(f.filename) else f.filename, "lineno": f.lineno, "function": f.name, "in_app": "site-packages" not in f.filename} for f in traceback.extract_stack() if f.filename != __file__ and not f.filename.startswith(sys.base_prefix)]
        threading.Thread(target=_report, args=(title, kind, route, frames), daemon=True).start()
    return title


def _report(title, kind, route, frames):
    try:
        d = urllib.parse.urlsplit(os.environ.get("REVLOCK_DSN", ""))
        if d.scheme != "https" and not (d.scheme == "http" and d.hostname in ("localhost", "127.0.0.1")):
            return
        b = json.dumps({"level": "error", "platform": "python", "release": os.environ.get("REVLOCK_RELEASE"), "environment": os.environ.get("REVLOCK_ENV", "production"), "fingerprint": ["revlock-shield", kind, route], "tags": {"shield": kind}, "exception": {"values": [{"type": "Shield", "value": title, "stacktrace": {"frames": frames}}]}}).encode()
        host = d.hostname + (":%d" % d.port if d.port else "")
        urllib.request.urlopen(urllib.request.Request("%s://%s/api%s/store/?sentry_key=%s" % (d.scheme, host, d.path, urllib.parse.quote(d.username or "")), b, {"Content-Type": "application/json"}), timeout=5).close()
    except Exception:
        pass  # no address, no report


def _hook(event, args):
    if _now.get() is None:
        return
    if event == "open" and isinstance(args[0], (str, bytes)) or event in ("os.remove", "os.rename", "os.listdir", "os.scandir", "shutil.rmtree"):
        if isinstance(args[0], (str, bytes)):
            _check("path", args[0], _path)
    elif event == "os.system":
        _check("cmd", args[0], _cmd)
    elif event == "subprocess.Popen":
        a = args[1]
        if isinstance(a, (str, bytes)):
            _check("cmd", a, _cmd)
        elif isinstance(a, (list, tuple)) and len(a) > 2 and re.search(r"(^|/)(ba|z|da|k)?sh$", str(a[0])) and re.fullmatch(r"-\w*c", str(a[1])):
            _check("cmd", a[2], _cmd)
    elif event == "socket.getaddrinfo":
        _check("ssrf", args[0], _host)


def _wrap(mod, cls, name, pos=1):
    try:
        c = getattr(__import__(mod, fromlist=["x"]), cls)
        was = getattr(c, name)
        if getattr(was, "_revlock", False):
            return

        def f(*a, **k):
            if len(a) > pos and _now.get() is not None:
                _check("sql", a[pos] if isinstance(a[pos], (str, bytes)) else str(a[pos]), _sql)
            return was(*a, **k)

        f._revlock = True
        setattr(c, name, f)
    except Exception:
        pass  # not used here


def _start():
    global _on
    if _on:
        return
    _on = True
    sys.addaudithook(_hook)
    for m, c, n, p in (("django.db.backends.utils", "CursorWrapper", "execute", 1), ("sqlalchemy.engine.default", "DefaultDialect", "do_execute", 2), ("sqlalchemy.engine.default", "DefaultDialect", "do_execute_no_params", 2),
                       ("pymysql.cursors", "Cursor", "execute", 1), ("psycopg", "Cursor", "execute", 1), ("psycopg", "AsyncCursor", "execute", 1), ("mysql.connector.cursor", "MySQLCursor", "execute", 1)):
        _wrap(m, c, n, p)
    try:  # the driver that comes with Python cannot be changed, only what connect() gives back
        import sqlite3

        class Cursor(sqlite3.Cursor):
            def execute(self, q, *a):
                _check("sql", q, _sql)
                return super().execute(q, *a)

            def executescript(self, q):
                _check("sql", q, _sql)
                return super().executescript(q)

        class Connection(sqlite3.Connection):
            def cursor(self, factory=Cursor):
                return super().cursor(factory)

            def execute(self, q, *a):
                return self.cursor().execute(q, *a)

            def executescript(self, q):
                return self.cursor().executescript(q)

        connect = sqlite3.connect

        def with_shield(*a, **k):
            if len(a) < 6:
                k.setdefault("factory", Connection)
            return connect(*a, **k)

        sqlite3.connect = with_shield
        if hasattr(sqlite3, "dbapi2"):
            sqlite3.dbapi2.connect = with_shield
    except Exception:
        pass


class _Body:
    def __init__(self, f, r):
        self._f, self._r = f, r

    def _give(self, b):
        self._r.add(b)
        return b

    def read(self, *a):
        return self._give(self._f.read(*a))

    def readline(self, *a):
        return self._give(self._f.readline(*a))

    def readinto(self, buf):
        b = self.read(len(buf))
        buf[: len(b)] = b
        return len(b)

    def __iter__(self):
        for l in self._f:
            yield self._give(l)

    def __getattr__(self, n):
        return getattr(self._f, n)


def _wsgi(app):
    def run(env, start):
        h = {k[5:].lower().replace("_", "-"): v for k, v in env.items() if k.startswith("HTTP_")}
        h["content-type"] = env.get("CONTENT_TYPE", "")
        r = _Request(env.get("REQUEST_METHOD", "GET"), env.get("SCRIPT_NAME", "") + env.get("PATH_INFO", "/"), env.get("QUERY_STRING", ""), h)
        env["wsgi.input"] = _Body(env.get("wsgi.input") or io.BytesIO(), r)
        t = _now.set(r)
        try:
            return app(env, start)
        finally:
            _now.reset(t)
    return run


def _asgi(app):
    async def run(scope, receive, send):
        if scope["type"] != "http":
            return await app(scope, receive, send)
        r = _Request(scope["method"], scope["path"], scope.get("query_string", b"").decode("latin-1"), {k.decode("latin-1").lower(): v.decode("latin-1") for k, v in scope["headers"]})

        async def get():
            m = await receive()
            if m["type"] == "http.request":
                r.add(m.get("body", b""))
            return m
        t = _now.set(r)
        try:
            await app(scope, get, send)
        finally:
            _now.reset(t)
    return run


def protect(app):
    if MODE == "off":
        return app
    _start()
    call = app if inspect.isfunction(app) or inspect.ismethod(app) else getattr(type(app), "__call__", app)
    return _asgi(app) if inspect.iscoroutinefunction(call) else _wsgi(app)
