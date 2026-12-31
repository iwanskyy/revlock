// Revlock shield. Watches what a request does inside this program, and stops it when text from outside
// becomes part of a database question, a shell command, a file path or an inner address.
//
//   node -r ./revlock-shield.cjs server.js
//
// It starts by watching only. REVLOCK_SHIELD=block stops attacks, REVLOCK_SHIELD=off does nothing.
// With REVLOCK_DSN set, an attack is reported there: which kind and which route, never what was sent.
"use strict";
const mode = process.env.REVLOCK_SHIELD || "watch";
if (mode !== "off" && !globalThis.__revlockShield) start();

function start() {
  const { AsyncLocalStorage } = require("async_hooks"), http = require("http"), https = require("https"), cp = require("child_process"), fs = require("fs"), path = require("path"), net = require("net"), Module = require("module");
  const now = new AsyncLocalStorage(), MAX = 256 * 1024;
  const sendHttps = https.request, sendHttp = http.request, told = new Map();
  globalThis.__revlockShield = { mode, seen: 0, stopped: 0 };

  // --- what came in ---
  const flat = (v, out, d) => {
    if (typeof v === "string") { if (v.length > 1 && out.size < 2000) out.add(v); }
    else if (v && typeof v === "object" && d < 8) for (const k of Object.keys(v)) { if (k.length > 1) out.add(k); flat(v[k], out, d + 1); }
  };
  const decode = (s) => { try { return decodeURIComponent(s.replace(/\+/g, " ")); } catch { return s; } };
  const form = (s, out) => { for (const p of s.split("&")) { const i = p.indexOf("="); if (i >= 0) flat(decode(p.slice(i + 1)), out, 0); } };
  function inputs(r) {
    if (r.done && !r.fresh) return r.set;
    const out = new Set(), q = r.req.url.indexOf("?");
    const p = q < 0 ? r.req.url : r.req.url.slice(0, q);
    if (q >= 0) form(r.req.url.slice(q + 1), out);
    for (const s of p.split("/")) flat(decode(s), out, 0);
    const whole = decode(p); if (/\.\./.test(whole)) flat(whole, out, 0);
    for (const [k, v] of Object.entries(r.req.headers)) if (k === "cookie") for (const c of String(v).split(";")) flat(decode(c.slice(c.indexOf("=") + 1).trim()), out, 0); else if (!/^(host|connection|accept|content-|authorization|if-|sec-|upgrade)/.test(k)) flat(v, out, 0);
    if (r.size) {
      const b = Buffer.concat(r.body).toString("utf8"), t = String(r.req.headers["content-type"] || "");
      if (/json/.test(t)) { try { flat(JSON.parse(b), out, 0); } catch {} }
      else if (/urlencoded/.test(t)) form(b, out);
      else if (/multipart/.test(t)) for (const m of b.matchAll(/\r\n\r\n([\s\S]*?)\r\n--/g)) flat(m[1], out, 0);
      else flat(b, out, 0);
    }
    r.set = out; r.done = true; r.fresh = false;
    return out;
  }
  const emit = http.Server.prototype.emit;
  const wrapEmit = (was) => function (ev, req, res) {
    if (ev !== "request" || !req || !req.url) return was.apply(this, arguments);
    const r = { req, body: [], size: 0 }, push = req.push;
    req.push = function (c, e) {
      if (c && r.size < MAX) { const b = Buffer.isBuffer(c) ? c : Buffer.from(c, e); r.body.push(b); r.size += b.length; r.fresh = true; }
      return push.call(this, c, e);
    };
    for (const o of [req, res]) { const say = o.emit; o.emit = function () { return now.run(r, () => say.apply(this, arguments)); }; } // what comes later still belongs to this request
    return now.run(r, () => was.apply(this, arguments));
  };
  http.Server.prototype.emit = wrapEmit(emit);
  if (Object.prototype.hasOwnProperty.call(https.Server.prototype, "emit") || https.Server.prototype.emit !== http.Server.prototype.emit) https.Server.prototype.emit = wrapEmit(https.Server.prototype.emit);

  // --- what is an attack ---
  const WORD = /'(?:[^'\\]|\\.|'')*'?|"(?:[^"\\]|\\.|"")*"?|`[^`]*`?|--[^\n]*|\/\*[\s\S]*?(?:\*\/|$)|[A-Za-z_][\w$]*|\d[\w.]*|\s+|[^]/g;
  const ORDER = /^\s*[\w.]+(\s+(asc|desc))?(\s*,\s*[\w.]+(\s+(asc|desc))?)*\s*$/i;
  function inSQL(sql, v) { // the value has to stay inside one piece of the question
    if (v.length < 3 || /^[\w.@-]+$/.test(v) && !v.includes("--") || ORDER.test(v) || v.trim() === sql.trim()) return false;
    for (let at = sql.indexOf(v), n = 0; at >= 0 && n < 20; at = sql.indexOf(v, at + 1), n++) {
      const end = at + v.length;
      let i = 0, held = false;
      for (const m of sql.matchAll(WORD)) {
        const j = i + m[0].length;
        if (at >= i && end <= j) { held = /^['"`\d]/.test(m[0]) && (at > i || /^\d/.test(m[0])); break; }
        if (i > end) break;
        i = j;
      }
      if (!held) return true;
    }
    return false;
  }
  function inShell(cmd, v) {
    if (!/[;&|`$<>\n(){}*?~#]/.test(v) && !/\s-/.test(v) && !/["']/.test(v)) return false;
    if (v.trim() === cmd.trim()) return /\S\s*[;&|`$<>\n(]/.test(v);
    for (let at = cmd.indexOf(v), n = 0; at >= 0 && n < 20; at = cmd.indexOf(v, at + 1), n++) {
      let q = "";
      for (let i = 0; i < at; i++) { const c = cmd[i]; if (c === "\\" && q !== "'") i++; else if (q) { if (c === q) q = ""; } else if (c === "'" || c === '"') q = c; }
      if (q === "'" ? !v.includes("'") : q === '"' ? !/["`$\\]/.test(v) : false) continue;
      return true;
    }
    return false;
  }
  const UP = /(^|[\\/])\.\.([\\/]|$)/, DEEP = /^(\/(etc|proc|root|home|Users|var|usr|bin|sys|dev|opt|private)\/|[A-Za-z]:[\\/]|file:)/;
  const inPath = (p, v) => p.includes(v) && UP.test(v) || DEEP.test(v) && p.startsWith(v) || v.includes("\0") && p.includes(v);
  const INNER = /^(localhost|.*\.(internal|local|localhost)|0\.|10\.|127\.|169\.254\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.|::1$|::$|::ffff:|f[cd][0-9a-f]{2}:|fe80:)/i;
  function inHost(host, v) {
    host = String(host || "").replace(/^\[|\]$/g, "").toLowerCase();
    if (!INNER.test(host)) return false;
    v = v.toLowerCase();
    if (v === host) return true;
    try { return new URL(v).hostname.replace(/^\[|\]$/g, "") === host; } catch { return false; }
  }

  // --- what happens then ---
  const NAMES = { sql: "database question", cmd: "shell command", path: "file path", ssrf: "inner address", nosql: "database filter" };
  function check(kind, text, test) {
    const r = now.getStore();
    if (!r || typeof text !== "string" || text.length > 1e6) return;
    for (const v of inputs(r)) if (test(text, v)) return hit(kind, r);
  }
  function hit(kind, r) {
    const st = globalThis.__revlockShield; st.seen++;
    const route = r.req.method + " " + String(r.req.url).split("?")[0].split("/").map((s) => /^[a-z_-]{1,30}$/i.test(s) || !s ? s : "*").join("/"), stop = mode === "block";
    const title = `${stop ? "Attack stopped" : "Attack seen"}: ${NAMES[kind]}, ${route}`, err = new Error(title);
    err.code = "REVLOCK_STOPPED"; err.status = err.statusCode = 403;
    const last = told.get(title) || 0, t = Date.now();
    if (t - last > 60000) { if (told.size > 500) told.clear(); told.set(title, t); console.warn("[revlock] " + title); report(title, kind, route, err); }
    if (stop) { st.stopped++; throw err; }
  }
  function report(title, kind, route, err) {
    try {
      const d = new URL(process.env.REVLOCK_DSN || ""), local = d.protocol === "http:" && /^(localhost|127\.0\.0\.1)$/.test(d.hostname);
      if (d.protocol !== "https:" && !local) return;
      const frames = String(err.stack).split("\n").slice(1).map((l) => l.match(/\(?((?:\/|[A-Z]:|file:)[^()]*?):(\d+):\d+\)?$/)).filter((m) => m && m[1] !== __filename && !m[1].startsWith("node:")).map((m) => ({ filename: path.relative(process.cwd(), m[1]), lineno: +m[2], in_app: !m[1].includes("node_modules") })).reverse();
      const b = JSON.stringify({ level: "error", platform: "node", release: process.env.REVLOCK_RELEASE, environment: process.env.NODE_ENV || "production", fingerprint: ["revlock-shield", kind, route], tags: { shield: kind }, exception: { values: [{ type: "Shield", value: title, stacktrace: { frames } }] } });
      const q = (local ? sendHttp : sendHttps)({ hostname: d.hostname, port: d.port, method: "POST", path: `/api${d.pathname}/store/?sentry_key=${encodeURIComponent(d.username)}`, headers: { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(b) }, timeout: 5000 });
      q.on("error", () => {}); q.on("response", (x) => x.resume()); q.end(b);
    } catch { /* no address, no report */ }
  }

  // --- the places ---
  const wrap = (o, name, before) => {
    const was = o && o[name];
    if (typeof was !== "function" || was.__revlock) return;
    const f = function (...a) { if (now.getStore()) before(a, this); return Reflect.apply(was, this, a); };
    for (const k of Reflect.ownKeys(was)) if (!["length", "name", "prototype", "arguments", "caller"].includes(k)) try { Object.defineProperty(f, k, Object.getOwnPropertyDescriptor(was, k)); } catch {}
    Object.defineProperty(f, "__revlock", { value: true }); Object.defineProperty(f, "name", { value: name }); Object.defineProperty(f, "length", { value: was.length });
    o[name] = f;
  };
  for (const n of ["exec", "execSync"]) wrap(cp, n, (a) => check("cmd", a[0], inShell));
  for (const n of ["spawn", "spawnSync", "execFile", "execFileSync"]) wrap(cp, n, (a) => {
    const args = Array.isArray(a[1]) ? a[1] : [], o = (Array.isArray(a[1]) ? a[2] : a[1]) || {};
    if (o.shell) check("cmd", [a[0], ...args].join(" "), inShell);
    else if (/(^|\/)(ba|z|da|k)?sh$/.test(String(a[0])) && /^-\w*c$/.test(args[0])) check("cmd", String(args[1]), inShell);
  });
  const files = ["readFile", "readFileSync", "writeFile", "writeFileSync", "appendFile", "appendFileSync", "createReadStream", "createWriteStream", "open", "openSync", "unlink", "unlinkSync", "rm", "rmSync", "readdir", "readdirSync", "rename", "renameSync", "copyFile", "copyFileSync"];
  const lookPath = (a) => { for (const p of a.slice(0, 2)) if (typeof p === "string") check("path", p, inPath); };
  for (const n of files) { wrap(fs, n, lookPath); wrap(fs.promises, n, lookPath); }
  for (const n of ["join", "resolve", "normalize"]) wrap(path, n, (a) => { for (const p of a) if (typeof p === "string" && UP.test(p)) check("path", p, inPath); });
  const lookHost = (a) => { let o = a[0]; if (typeof o === "string") { try { o = new URL(o); } catch { return; } } if (o) check("ssrf", String(o.hostname || o.host || "").split(":")[0] || "", inHost); };
  for (const m of [http, https]) for (const n of ["request", "get"]) wrap(m, n, lookHost);
  if (globalThis.fetch) wrap(globalThis, "fetch", (a) => lookHost([typeof a[0] === "string" ? a[0] : a[0] && (a[0].url || a[0].href)]));

  const text = (q) => typeof q === "string" ? q : q && (q.text || q.sql);
  const bad = (o, d = 0) => o && typeof o === "object" && d < 5 && Object.keys(o).some((k) => /^\$(where|ne|gt|gte|lt|lte|regex|in|nin|exists|expr|function|or)$/.test(k) || bad(o[k], d + 1));
  const lookFilter = (a) => {
    const r = now.getStore();
    if (!bad(a[0]) || !/json|urlencoded/.test(String(r.req.headers["content-type"] || "")) && !/[[%]/.test(r.req.url)) return;
    let b; try { b = JSON.parse(Buffer.concat(r.body).toString("utf8")); } catch {}
    const has = (x, y) => y && typeof y === "object" && (JSON.stringify(y) === x || Object.values(y).some((z) => has(x, z)));
    const parts = (o) => o && typeof o === "object" ? [o, ...Object.values(o).flatMap(parts)] : [];
    if (parts(a[0]).some((p) => bad(p) && Object.keys(p).some((k) => k[0] === "$") && has(JSON.stringify(p), b)) || /[?&][^=]*(\[|%5B)\$/i.test(r.req.url) && bad(a[0])) hit("nosql", r);
  };
  const drivers = {
    pg: (m) => wrap(m.Client && m.Client.prototype, "query", (a) => check("sql", text(a[0]), inSQL)),
    mysql: (m) => { try { wrap(Object.getPrototypeOf(m.createConnection({})), "query", (a) => check("sql", text(a[0]), inSQL)); } catch {} },
    mysql2: (m) => { for (const n of ["query", "execute"]) wrap(m.Connection && m.Connection.prototype, n, (a) => check("sql", text(a[0]), inSQL)); },
    "better-sqlite3": (m) => { for (const n of ["prepare", "exec"]) wrap(m.prototype, n, (a) => check("sql", a[0], inSQL)); },
    sqlite3: (m) => { for (const n of ["run", "get", "all", "each", "exec", "prepare"]) wrap(m.Database && m.Database.prototype, n, (a) => check("sql", a[0], inSQL)); },
    "node:sqlite": (m) => { for (const n of ["prepare", "exec"]) wrap(m.DatabaseSync && m.DatabaseSync.prototype, n, (a) => check("sql", a[0], inSQL)); },
    mongodb: (m) => { for (const n of ["find", "findOne", "updateOne", "updateMany", "deleteOne", "deleteMany", "countDocuments", "findOneAndUpdate", "findOneAndDelete"]) wrap(m.Collection && m.Collection.prototype, n, lookFilter); },
  };
  const done = new Set(), arm = (name, m) => { if (drivers[name] && m && !done.has(name)) { done.add(name); try { drivers[name](m); } catch {} } return m; };
  const load = Module._load;
  Module._load = function (name) { return arm(name, load.apply(this, arguments)); };
  const here = Module.createRequire(path.join(process.cwd(), "x.js"));
  for (const n of Object.keys(drivers)) if (n !== "node:sqlite" || process.versions.node.split(".")[0] >= 24) { try { arm(n, here(n)); } catch { /* not used here */ } }
  Module.syncBuiltinESMExports();
}
