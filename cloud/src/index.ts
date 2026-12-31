import { Project, sampleKey, type Guard } from "./project";
import { chat, link, Relay, web } from "./chat";
import { hostedBytes } from "./recordings";
import { toLoad, TOTAL_QUOTA, type Load } from "./live";
import { decodeItems, events, isCrash, readBody, sha256, toCrash, TooLarge } from "./sentry";

export { Project, Relay };

const MB = 1 << 20;
const PROJECT_QUOTA = 250 * MB;
const MAX_OBJECT = 95 * MB;
const MAX_MANIFEST = 2 * MB;
const MAX_PROJECTS = 5_000;
const DAY = 86_400;

const json = (v: unknown, status = 200, headers: HeadersInit = {}) => Response.json(v, { status, headers: { "Cache-Control": "no-store", ...headers } });
const raw = (s: string) => new Response(s, { headers: { "Content-Type": "application/json", "Cache-Control": "no-store" } });
const fail = (status: number, error: string, headers: HeadersInit = {}) => json({ error }, status, headers);
const hex = (n: number) => [...crypto.getRandomValues(new Uint8Array(n))].map((b) => b.toString(16).padStart(2, "0")).join("");

const CORS = { "Access-Control-Allow-Origin": "*", "Access-Control-Allow-Headers": "*", "Access-Control-Allow-Methods": "POST, OPTIONS", "Access-Control-Max-Age": "86400", "Cross-Origin-Resource-Policy": "cross-origin" };

interface Row { id: string; token_hash: string; sentry_key: string; webhook_secret: string; bytes: number; quota: number }

export default {
  async fetch(req, env, ctx): Promise<Response> {
    const url = new URL(req.url);
    const live = !(env as { LOCAL?: string }).LOCAL; // set only by `wrangler dev --var LOCAL:1`
    // Nothing is served without encryption: on a shared network somebody could swap the installer.
    if (live && (url.protocol === "http:" || url.hostname.startsWith("www."))) {
      url.protocol = "https:";
      url.hostname = url.hostname.replace(/^www\./, "");
      return new Response(null, { status: 308, headers: { Location: url.href } });
    }
    const r = await route(req, env, ctx, url);
    if (r.status === 101) return r;
    const out = new Response(r.body, r);
    out.headers.set("X-Content-Type-Options", "nosniff");
    if (live) out.headers.set("Strict-Transport-Security", "max-age=31536000");
    return out;
  },
  /** Once a night: what is no longer needed goes, and an unusual number of new projects is written down where reports are read. */
  async scheduled(_c, env) {
    const now = Math.floor(Date.now() / 1000), q = (s: string, ...v: unknown[]) => env.DB.prepare(s).bind(...v);
    await env.DB.batch([
      q("DELETE FROM reports WHERE created_at<?", now - 365 * DAY),
      // Nobody can sign up any more. Addresses from before go on their old date at the latest.
      q("DELETE FROM waitlist WHERE created_at<?", now - 730 * DAY),
      q("DELETE FROM pair_codes WHERE expires_at<?", now),
      q("DELETE FROM webs WHERE expires_at>0 AND expires_at<?", now),
      q("DELETE FROM grants WHERE (refresh_hash='' AND code_expires<?) OR used_at<?", now, now - 180 * DAY),
    ]);
    for (const [table, most] of [["projects", 200], ["links", 500]] as const) {
      const n = (await q(`SELECT count(*) AS n FROM ${table} WHERE created_at>?`, now - DAY).first<{ n: number }>())!.n;
      if (n > most) await q("INSERT OR IGNORE INTO reports VALUES (?,?,?,?)", `spike-${table}-${Math.floor(now / DAY)}`, `Unusual: ${n} new rows in ${table} within a day. Somebody may be filling the service up.`, "", now).run();
    }
  },
} satisfies ExportedHandler<Env>;

async function route(req: Request, env: Env, ctx: ExecutionContext, url: URL): Promise<Response> {
  try {
    if (url.pathname.startsWith("/dl/")) return await download(req, env, url);
    if (url.pathname.startsWith("/api/")) return await api(req, env, ctx, url);
    // Every screen of the app is one page. The old demo with sample data is gone.
    if (url.pathname.startsWith("/app/")) {
      const r = await env.ASSETS.fetch(/\.\w+$/.test(url.pathname) ? req : new Request(new URL("/app/", url), req)), a = new Response(r.body, r);
      // The page may talk to this address only, so nothing it shows can be sent elsewhere, and no other site can frame or open it.
      a.headers.set("Content-Security-Policy", `default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; manifest-src 'self'; connect-src 'self' ${url.origin.replace(/^http/, "ws")}; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; require-trusted-types-for 'script'; trusted-types revlock-worker`);
      a.headers.set("X-Frame-Options", "DENY");
      a.headers.set("Referrer-Policy", "no-referrer");
      a.headers.set("Cross-Origin-Opener-Policy", "same-origin");
      a.headers.set("Cross-Origin-Resource-Policy", "same-origin");
      a.headers.set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()");
      return a;
    }
    if (/^\/demo(\/|$)/.test(url.pathname) && !(await env.ASSETS.fetch(new Request(new URL("/demo/", url)))).ok) return Response.redirect(new URL("/app/", url).href, 302);
    return (await chat(req, env, url)) ?? (await env.ASSETS.fetch(req));
  } catch (e) {
    console.error(req.method, url.pathname, e);
    return fail(500, "internal error");
  }
}

async function api(req: Request, env: Env, ctx: ExecutionContext, url: URL): Promise<Response> {
  const p = url.pathname.split("/").slice(2).map(decode);
  // Sentry SDKs: /api/<id>/envelope/ and the older /api/<id>/store/
  if (/^\d{10,16}$/.test(p[0]) && (p[1] === "envelope" || p[1] === "store")) return ingest(req, env, ctx, url, p[0], p[1]);
  if (p[0] !== "v1") return fail(404, "not found");
  const ip = req.headers.get("CF-Connecting-IP") ?? "local";
  if (p[1] === "health") return json({ ok: true });
  if (p[1] === "projects" && p.length === 2 && req.method === "POST") {
    if (!(await env.CREATE_LIMIT.limit({ key: "p" + ip })).success) return fail(429, "too many new projects, wait a minute");
    return create(env, url);
  }
  if (p[1] === "report" && p.length === 2 && req.method === "POST") {
    if (!(await env.CREATE_LIMIT.limit({ key: "r" + ip })).success) return fail(429, "too many reports, wait a minute");
    const b = await body(req), text = String(b.text ?? "").trim(), to = String(b.reply_to ?? "").trim().slice(0, 254);
    if (text.length < 20 || text.length > 20_000) return fail(400, "write between 20 and 20,000 characters");
    if ((await env.DB.prepare("SELECT count(*) AS n FROM reports").first<{ n: number }>())!.n >= 5000) return fail(503, "the inbox is full, try again later");
    // The number comes from the text, so pressing twice makes one report.
    const rid = (await sha256(text + "\n" + to)).slice(0, 16);
    await env.DB.prepare("INSERT OR IGNORE INTO reports VALUES (?,?,?,?)").bind(rid, text, to, Math.floor(Date.now() / 1000)).run();
    return json({ id: rid }, 201);
  }
  if (p[1] === "web" && p.length === 2) return web(req, env);
  if (p[1] === "link") return link(req, env, p.slice(2), url);
  if (p[1] !== "p" || !/^\d{10,16}$/.test(p[2] ?? "")) return fail(404, "not found");
  const id = p[2];
  // Counted before the database is asked, so guessing tokens is slow and costs nothing.
  if (!(await env.API_LIMIT.limit({ key: "a" + ip })).success) return fail(429, "too many requests, slow down");
  const row = await env.DB.prepare("SELECT * FROM projects WHERE id=?").bind(id).first<Row>();
  const token = (req.headers.get("Authorization") ?? "").replace(/^Bearer /, "");
  // Hashes are compared, so timing reveals nothing useful about the token.
  const hash = await sha256(token);
  let looks = false;
  if (row && hash !== row.token_hash && token.startsWith("rlv_")) looks = !!(await env.DB.prepare("SELECT 1 FROM viewers WHERE project_id=? AND token_hash=?").bind(id, hash).first());
  if (!row || (hash !== row.token_hash && !looks)) return fail(401, "this access token is not valid for the project");
  if (!(await env.API_LIMIT.limit({ key: id })).success) return fail(429, "too many requests, slow down");
  const stub = env.PROJECT.get(env.PROJECT.idFromName(id));
  const rest = p.slice(3);
  const at = `${req.method} ${rest[0] ?? ""}`;
  if (looks && !["GET ", "GET store", "HEAD store", "GET stream", "GET crashes", "GET live"].includes(at)) return fail(403, "you can look at this project, but not change it");
  switch (at) {
    case "GET ":
      return json({ id, bytes: row.bytes, quota: row.quota });
    case "POST viewer": {
      // The same key every time, made from the full one, so every member hands out the same and none can be made back into the full one.
      const k = await crypto.subtle.importKey("raw", new TextEncoder().encode(token), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
      const v = "rlv_" + [...new Uint8Array(await crypto.subtle.sign("HMAC", k, new TextEncoder().encode("revlock-viewer")))].map((b) => b.toString(16).padStart(2, "0")).join("");
      await env.DB.prepare("INSERT INTO viewers VALUES (?,?) ON CONFLICT(project_id) DO UPDATE SET token_hash=excluded.token_hash").bind(id, await sha256(v)).run();
      return json({ token: v });
    }
    case "POST token": {
      // Everybody else is out from now on. The caller made the new key and sends only its hash.
      const b = await body(req);
      if (!/^[0-9a-f]{64}$/.test(String(b.hash))) return fail(400, "invalid hash");
      await env.DB.batch([env.DB.prepare("UPDATE projects SET token_hash=? WHERE id=? AND token_hash=?").bind(b.hash, id, hash), env.DB.prepare("DELETE FROM viewers WHERE project_id=?").bind(id)]);
      return json({ ok: true });
    }
    case "DELETE ":
      return destroy(env, id, stub);
    case "GET store":
    case "HEAD store":
    case "PUT store":
    case "DELETE store":
      return store(req, env, row, rest.slice(1).join("/"));
    case "GET stream":
      if (req.headers.get("Upgrade") !== "websocket") return fail(426, "expected a websocket");
      return stub.fetch(req);
    case "POST guard":
      return guard(req, row, stub);
    case "POST rollback": {
      const b = await body(req);
      if (!["dispatched", "completed", "failed"].includes(b.status)) return fail(400, "invalid status");
      return json({ accepted: await stub.ack(rest[1] ?? "", b.status) });
    }
    case "GET crashes": {
      if (!rest[1]) return json(await stub.report(id));
      if (!/^[0-9a-f]{64}$/.test(rest[1])) return fail(400, "invalid fingerprint");
      const g = await stub.group(rest[1]);
      if (!g) return fail(404, "no such crash");
      const o = await env.BUCKET.get(sampleKey(id, rest[1]));
      return json({ group: g, sample: o ? await o.json() : null });
    }
    case "GET live": {
      const q = url.searchParams, n = (k: string, d: number) => Number(q.get(k)) || d;
      switch (rest[1]) {
        case "speed":
          return raw(q.get("name") ? await stub.slowest(q.get("name")!.slice(0, 300)) : await stub.speed(Math.min(720, Math.max(1, Math.floor(n("hours", 24))))));
        case "logs":
          return raw(await stub.logs((q.get("q") ?? "").slice(0, 200), n("level", 0), n("before", Number.MAX_SAFE_INTEGER)));
        case "visits":
          if (!rest[2]) return raw(await stub.visits());
          if (!/^[0-9a-f]{32}$/.test(rest[2])) return fail(400, "invalid number");
          return raw(await stub.visit(id, rest[2]));
      }
      return fail(404, "not found");
    }
    case "DELETE live":
      if (rest[1] !== "visits" || !/^[0-9a-f]{32}$/.test(rest[2] ?? "")) return fail(400, "invalid number");
      return json({ ok: await stub.forgetVisit(id, rest[2]) });
    case "POST crashes":
      if (rest[2] === "resolve") return json({ ok: await stub.resolve(rest[1]) });
  }
  return fail(404, "not found");
}

function decode(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return "";
  }
}

async function body(req: Request): Promise<any> {
  try {
    const v = JSON.parse(new TextDecoder().decode(await readBody(req, 64 << 10)));
    return v && typeof v === "object" ? v : {};
  } catch {
    return {};
  }
}

async function create(env: Env, url: URL): Promise<Response> {
  const t = await env.DB.prepare("SELECT count(*) AS n, coalesce(sum(bytes),0) AS b FROM projects").first<{ n: number; b: number }>();
  if (t!.n >= MAX_PROJECTS || t!.b >= TOTAL_QUOTA) return fail(503, "The free beta is full right now. Use your own bucket: set [project] remote to r2:// or s3://");
  // Sentry SDKs only accept numeric project ids.
  const r = crypto.getRandomValues(new Uint32Array(2));
  const id = String(1e14 + ((r[0] * 2 ** 21 + (r[1] >>> 11)) % 9e14));
  const token = "rlt_" + hex(32), key = hex(16), secret = hex(32);
  await env.DB.prepare("INSERT INTO projects (id,token_hash,sentry_key,webhook_secret,quota,created_at) VALUES (?,?,?,?,?,?)")
    .bind(id, await sha256(token), key, secret, PROJECT_QUOTA, Math.floor(Date.now() / 1000)).run();
  return json({ project_id: id, token, dsn: `${url.protocol}//${key}@${url.host}/${id}`, webhook_secret: secret }, 201);
}

async function guard(req: Request, row: Row, stub: DurableObjectStub<Project>): Promise<Response> {
  const b = await body(req);
  const int = (v: unknown, lo: number, hi: number) => Math.min(hi, Math.max(lo, Math.floor(Number(v)) || lo));
  const now = Math.floor(Date.now() / 1000);
  const g: Guard = {
    environment: String(b.environment ?? "").slice(0, 64),
    active_release: String(b.active_release ?? "").slice(0, 200),
    previous_release: String(b.previous_release ?? "").slice(0, 200),
    watch_until: int(b.watch_until, now, now + 86400),
    max_new_crashes: int(b.max_new_crashes, 1, 1000),
    rolling_window_sec: int(b.rolling_window_sec, 10, 3600),
    on_breach: b.on_breach === "triage_only" ? "triage_only" : "auto_rollback",
    webhook: String(b.webhook ?? "").slice(0, 1000),
  };
  if (!g.environment || !g.active_release) return fail(400, "environment and active_release are required");
  if (g.webhook && !g.webhook.startsWith("https://")) return fail(400, "the webhook must be https");
  await stub.setGuard(g, row.webhook_secret);
  return json({ ok: true });
}

// --- storage: a dumb encrypted object store with compare-and-swap on one key ---

const PATH = /^(manifest|(bundles|attestations|artifacts)\/[0-9a-f]{64})$/;

async function store(req: Request, env: Env, row: Row, path: string): Promise<Response> {
  if (!PATH.test(path)) return fail(400, "invalid path");
  const key = `p/${row.id}/store/${path}`;
  if (req.method === "GET" || req.method === "HEAD") {
    const o = await env.BUCKET.get(key);
    if (!o) return fail(404, "not found");
    // no-transform keeps the edge from compressing the body, which would weaken the ETag.
    return new Response(req.method === "HEAD" ? null : o.body, { headers: { ETag: o.httpEtag, "Content-Type": "application/octet-stream", "Content-Length": String(o.size), "Cache-Control": "no-store, no-transform" } });
  }
  if (req.method === "DELETE") {
    if (path === "manifest") return fail(400, "delete the project instead");
    const h = await env.BUCKET.head(key);
    if (h) {
      await env.BUCKET.delete(key);
      await env.DB.prepare("UPDATE projects SET bytes=max(0,bytes-?) WHERE id=?").bind(h.size, row.id).run();
    }
    return new Response(null, { status: 204 });
  }
  const size = Number(req.headers.get("Content-Length"));
  if (!req.headers.get("Content-Length") || !Number.isInteger(size) || size <= 0) return fail(411, "Content-Length is required");
  const ifMatch = req.headers.get("If-Match"), ifNone = req.headers.get("If-None-Match");
  if (path === "manifest") {
    if (size > MAX_MANIFEST) return fail(413, "the manifest is too large");
    if (!ifMatch && ifNone !== "*") return fail(428, "If-Match or If-None-Match is required");
    const onlyIf: R2Conditional = ifMatch ? { etagMatches: ifMatch.replace(/^(W\/)?"|"$/g, "") } : { etagDoesNotMatch: "*" };
    const o = await env.BUCKET.put(key, await req.arrayBuffer(), { onlyIf });
    return o ? new Response(null, { status: 200, headers: { ETag: o.httpEtag } }) : fail(412, "the manifest has changed");
  }
  if (size > MAX_OBJECT) return fail(413, "objects are limited to 95 MB here; use your own R2 or S3 bucket for larger ones");
  if (await env.BUCKET.head(key)) return fail(412, "already stored");
  // Migrate legacy recording charges automatically before checking the owner's allocation.
  await env.PROJECT.get(env.PROJECT.idFromName(row.id)).prepareRecordings(row.id);
  // Reserve space first, so parallel uploads cannot slip past the quota.
  const ok = await env.DB.prepare(`UPDATE projects SET bytes=bytes+?1 WHERE id=?2 AND bytes+?1<=quota AND ${hostedBytes}+?1<=?3`).bind(size, row.id, TOTAL_QUOTA).run();
  if (!ok.meta.changes) return fail(413, "storage is full; use your own bucket by setting [project] remote to r2:// or s3://");
  let o: R2Object | null = null;
  try {
    o = await env.BUCKET.put(key, req.body, { onlyIf: { etagDoesNotMatch: "*" } });
  } finally {
    if (!o) await env.DB.prepare("UPDATE projects SET bytes=max(0,bytes-?) WHERE id=?").bind(size, row.id).run();
  }
  return o ? new Response(null, { status: 201, headers: { ETag: o.httpEtag } }) : fail(412, "already stored");
}

async function destroy(env: Env, id: string, stub: DurableObjectStub<Project>): Promise<Response> {
  // The token stops working first, so nothing new can arrive while objects are removed.
  await env.DB.batch([env.DB.prepare("DELETE FROM projects WHERE id=?").bind(id), env.DB.prepare("DELETE FROM viewers WHERE project_id=?").bind(id)]);
  await stub.destroy();
  for (;;) {
    const l = await env.BUCKET.list({ prefix: `p/${id}/` });
    if (l.objects.length) await env.BUCKET.delete(l.objects.map((o) => o.key));
    if (!l.truncated) break;
  }
  return json({ ok: true });
}

// --- crash ingest ---

const keys = new Map<string, { key: string; until: number }>();

async function ingest(req: Request, env: Env, ctx: ExecutionContext, url: URL, id: string, kind: string): Promise<Response> {
  if (req.method === "OPTIONS") return new Response(null, { status: 204, headers: CORS });
  if (req.method !== "POST") return fail(405, "POST only", CORS);
  const key = url.searchParams.get("sentry_key") ?? req.headers.get("X-Sentry-Auth")?.match(/sentry_key=([^,\s]+)/)?.[1];
  let known = keys.get(id);
  if (!known || known.until < Date.now()) {
    if (!(await env.API_LIMIT.limit({ key: "k" + (req.headers.get("CF-Connecting-IP") ?? "local") })).success) return fail(429, "rate limited", { ...CORS, "Retry-After": "60" });
    const r = await env.DB.prepare("SELECT sentry_key FROM projects WHERE id=?").bind(id).first<{ sentry_key: string }>();
    known = { key: r?.sentry_key ?? "", until: Date.now() + 60_000 };
    if (keys.size > 5_000) keys.clear();
    keys.set(id, known);
  }
  if (!known.key || known.key !== key) return fail(403, "invalid DSN", CORS);
  if (!(await env.INGEST_LIMIT.limit({ key: id })).success) return fail(429, "rate limited", { ...CORS, "Retry-After": "60" });
  let evs: any[], load: Load | undefined;
  try {
    const raw = await readBody(req, kind === "store" ? 2 * MB : 5 * MB);
    if (kind === "store") evs = [JSON.parse(new TextDecoder().decode(raw))];
    else {
      const l = decodeItems(raw);
      evs = events(l);
      if (l.some((x) => /^(transaction|span$|session$|log$|replay_)/.test(x.type))) load = toLoad(l);
    }
  } catch (e) {
    return fail(e instanceof TooLarge ? 413 : 400, "unreadable event", CORS);
  }
  const crashes = await Promise.all(evs.filter(isCrash).map(toCrash));
  if (crashes.length) {
    const r = await env.PROJECT.get(env.PROJECT.idFromName(id)).ingest(id, crashes);
    if (r.retryAfter) return fail(429, "rate limited", { ...CORS, "Retry-After": String(r.retryAfter) });
  }
  if (load && (load.took.length || load.lines.length || load.visits.length)) {
    const wait = await env.PROJECT.get(env.PROJECT.idFromName(id)).live(id, load);
    if (wait) return fail(429, "rate limited", { ...CORS, "Retry-After": String(wait) });
  }
  return json({ id: evs[0]?.event_id ?? "" }, 200, CORS);
}

// --- binaries ---

async function download(req: Request, env: Env, url: URL): Promise<Response> {
  const name = url.pathname.slice(4);
  if (!/^[\w.-]+$/.test(name)) return new Response("not found\n", { status: 404 });
  if (!(await env.INGEST_LIMIT.limit({ key: "d" + (req.headers.get("CF-Connecting-IP") ?? "local") })).success) return new Response("too many downloads, wait a minute\n", { status: 429, headers: { "Retry-After": "60" } });
  const o = await env.BUCKET.get("dl/" + name);
  if (!o) return new Response("not found\n", { status: 404 });
  const text = name.endsWith(".txt") || name === "VERSION";
  return new Response(req.method === "HEAD" ? null : o.body, {
    headers: { ETag: o.httpEtag, "Content-Length": String(o.size), "Cache-Control": "public, max-age=60", "Content-Type": text ? "text/plain; charset=utf-8" : name.endsWith(".dmg") ? "application/x-apple-diskimage" : name.endsWith(".zip") ? "application/zip" : "application/gzip" },
  });
}
