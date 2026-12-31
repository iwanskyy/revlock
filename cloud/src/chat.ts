import { DurableObject } from "cloudflare:workers";
import { readBody, sha256, TooLarge } from "./sentry";

// Chats in a browser cannot start a program, so they talk to this MCP server. It holds no projects: every call goes
// over an open connection to the person's own computer. While that is off, sent files wait here, sealed for its key.

const DAY = 86_400;
const CODE_TTL = 600, AUTH_TTL = 300, ACCESS_TTL = 3_600, IDLE_TTL = 180 * DAY;
const MAX_ARGS = 900_000;
const MAX_QUEUE = 20 << 20;
const QUEUE_TTL = 14 * DAY;
const MAX_LINKS = 20_000;
const MAX_WEBS = 30;
const CID = 16;
const MAX_TABS = 60;
const MAX_FRAMES = 6_000; // a minute from one browser, about 1.5 GB of upload
const ALPHABET = "ABCDEFGHJKMNPQRSTUVWXYZ23456789";

const now = () => Math.floor(Date.now() / 1000);
const hex = (n: number) => [...crypto.getRandomValues(new Uint8Array(n))].map((b) => b.toString(16).padStart(2, "0")).join("");
const json = (v: unknown, status = 200, headers: HeadersInit = {}) => Response.json(v, { status, headers: { "Cache-Control": "no-store", ...headers } });
const CORS = { "Access-Control-Allow-Origin": "*", "Access-Control-Allow-Headers": "*", "Access-Control-Allow-Methods": "GET, POST, OPTIONS", "Access-Control-Expose-Headers": "WWW-Authenticate" };
const b64 = (b: ArrayBuffer | Uint8Array) => { let s = ""; const u = new Uint8Array(b); for (let i = 0; i < u.length; i += 0x8000) s += String.fromCharCode(...u.subarray(i, i + 0x8000)); return btoa(s); };
const url64 = (s: string) => s.replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
const bytes = (s: string) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));

interface Link { id: string; token_hash: string; pubkey: string }
interface Grant { id: string; link_id: string; name: string; host: string; challenge: string; redirect_uri: string; code_expires: number; access_expires: number; refresh_hash: string; prev_hash: string; used_at: number }

const file = { type: "object", required: ["path"], properties: {
  path: { type: "string", description: "Path inside the project, for example src/app.js" },
  content: { type: "string", description: "The whole file" },
  encoding: { type: "string", enum: ["utf8", "base64"], description: "base64 for pictures and other binary files" },
  find: { type: "string", description: "Instead of content: text that occurs exactly once in the file" },
  replace: { type: "string", description: "What to put in place of find" },
  delete: { type: "boolean", description: "Remove the file" } } };
const text = (description: string) => ({ type: "string", description });
const tool = (name: string, title: string, description: string, read: boolean, properties: object, ...required: string[]) =>
  ({ name, title, description, inputSchema: { type: "object", properties, required, additionalProperties: false }, annotations: { title, readOnlyHint: read, destructiveHint: false, openWorldHint: false } });

export const TOOLS = [
  tool("project_list", "List projects", "Use this first. Lists the projects in the person's Revlock that chats may use, and what is being worked on.", true, {}),
  tool("project_send", "Send files to Revlock", "Use this when the person wants to save, keep or continue in Revlock what was built in this chat. Without project it makes a new project from the files. With project it proposes a change that is tested first and goes in once the person agrees. Send every file of the project, in several calls when there is a lot, and set done on the last one.", false, {
    project: text("Name of an existing project. Leave out to make a new one"), name: text("Name for a new project, for example todo-app. Use the same name in every call"),
    message: text("One line on what this is or what changed"), files: { type: "array", items: file, maxItems: 200, description: "At most 800 KB a call" },
    done: { type: "boolean", description: "True on the last call: everything is there, so test it" } }, "files"),
  tool("project_files", "List files", "Use this to see which files a project has before reading or changing them.", true, { project: text("Project name"), folder: text("Only inside this folder") }, "project"),
  tool("project_read", "Read files", "Use this to read files of a project, for example before changing them.", true, { project: text("Project name"), paths: { type: "array", items: { type: "string" }, maxItems: 20, description: "File paths" } }, "project", "paths"),
  tool("issue_create", "Create an issue", "Use this to note a task or a bug in a project.", false, { project: text("Project name"), title: text("What needs doing"), body: text("Details") }, "project", "title"),
];

const INSTRUCTIONS = `Revlock keeps the person's projects on their own computer: code with its history, tests, issues and releases.
To bring something built in this chat into Revlock, call project_send with all of its files and set done on the last call.
To continue an existing project, call project_list, read what you need with project_files and project_read, then send only the files that change.
Never send passwords or API keys. If the person's computer is off, files you send wait for it and reading does not work until it is on.`;

/** The address people and programs are told, always over https except on a developer's machine. */
const home = (u: URL) => (/^(localhost|127\.0\.0\.1)$/.test(u.hostname) ? u.origin : "https://" + u.host);

/** Handles everything under /mcp, /oauth and /.well-known. Returns null for other paths. */
export async function chat(req: Request, env: Env, url: URL): Promise<Response | null> {
  const p = url.pathname.replace(/\/$/, "");
  const known = p === "/mcp" || p.startsWith("/oauth/") || p.startsWith("/.well-known/oauth-");
  if (!known) return null;
  if (req.method === "OPTIONS") return new Response(null, { status: 204, headers: CORS });
  const res = await route(req, env, url, p);
  if (p !== "/oauth/authorize") for (const [k, v] of Object.entries(CORS)) res.headers.set(k, v);
  return res;
}

async function route(req: Request, env: Env, url: URL, p: string): Promise<Response> {
  const o = home(url);
  switch (p) {
    case "/.well-known/oauth-protected-resource":
    case "/.well-known/oauth-protected-resource/mcp":
      return json({ resource: o + "/mcp", resource_name: "Revlock", authorization_servers: [o], scopes_supported: ["projects"], bearer_methods_supported: ["header"] });
    case "/.well-known/oauth-authorization-server":
    case "/.well-known/oauth-authorization-server/mcp":
      return json({ issuer: o, authorization_endpoint: o + "/oauth/authorize", token_endpoint: o + "/oauth/token", registration_endpoint: o + "/oauth/register", scopes_supported: ["projects"],
        response_types_supported: ["code"], response_modes_supported: ["query"], grant_types_supported: ["authorization_code", "refresh_token"], code_challenge_methods_supported: ["S256"], token_endpoint_auth_methods_supported: ["none"] });
    case "/oauth/register":
      return register(req);
    case "/oauth/authorize":
      return authorize(req, env, url);
    case "/oauth/token":
      return token(req, env, url);
    case "/mcp":
      return mcp(req, env, url);
  }
  return json({ error: "not found" }, 404);
}

// --- signing in ---

const known: [RegExp, string][] = [[/^(.+\.)?(chatgpt|openai)\.com$/, "ChatGPT"], [/^(.+\.)?claude\.(ai|com)$/, "Claude"], [/^(.+\.)?(grok\.com|x\.ai)$/, "Grok"], [/^(gemini|aistudio)\.google\.com$/, "Gemini"], [/^(.+\.)?(perplexity\.ai)$/, "Perplexity"], [/^(chat|le-chat)\.mistral\.ai$/, "Mistral"]];
const local = (u: URL) => u.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(u.hostname);

function redirect(s: unknown): URL | null {
  try {
    const u = new URL(String(s));
    return !u.hash && !u.username && String(s).length <= 500 && (u.protocol === "https:" || local(u)) ? u : null;
  } catch {
    return null;
  }
}

/** A client is just a name and its addresses. They travel inside the id, so there is nothing to store and nothing to leak. */
async function register(req: Request): Promise<Response> {
  if (req.method !== "POST") return json({ error: "invalid_request" }, 405);
  let b: any;
  try { b = JSON.parse(new TextDecoder().decode(await readBody(req, 16 << 10))); } catch { b = null; }
  const uris = Array.isArray(b?.redirect_uris) ? b.redirect_uris.slice(0, 5).map(String) : [];
  if (!uris.length || !uris.every(redirect)) return json({ error: "invalid_redirect_uri", error_description: "redirect_uris must be https addresses" }, 400);
  const name = String(b.client_name ?? "").replace(/[\u0000-\u001f\u007f-\u009f\u200b-\u200f\u2028-\u202e\u2066-\u2069]/g, "").slice(0, 60);
  const id = "rc_" + url64(b64(new TextEncoder().encode(JSON.stringify([name, uris]))));
  return json({ client_id: id, client_id_issued_at: now(), client_name: name, redirect_uris: uris, grant_types: ["authorization_code", "refresh_token"], response_types: ["code"], token_endpoint_auth_method: "none" }, 201);
}

function client(id: string): { name: string; uris: string[] } | null {
  try {
    const [name, uris] = JSON.parse(new TextDecoder().decode(bytes(id.slice(3))));
    return id.startsWith("rc_") && typeof name === "string" && Array.isArray(uris) && uris.every(redirect) ? { name, uris } : null;
  } catch {
    return null;
  }
}

const esc = (s: string) => s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);

/** `ws` is given for the one page with a script: it may talk to this server, to reach the person's computer. */
function page(title: string, body: string, status = 200, ws = ""): Response {
  return new Response(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="dark"><title>${esc(title)}</title><link rel="icon" href="/icon.svg">
<style>@font-face{font-family:Manrope;src:url(/f/manrope-400.woff2) format("woff2")}*{box-sizing:border-box}body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:radial-gradient(60% 300px at 50% 0,#acdeea17,transparent),#000;color:#a1a5ab;font:15px/1.5 Manrope,system-ui,sans-serif}
main{width:min(400px,100%)}img{height:24px;margin-bottom:28px}h1{font-size:24px;line-height:1.25;font-weight:400;letter-spacing:-.02em;color:#fff;margin:0 0 12px;overflow-wrap:anywhere}p{margin:0 0 16px;overflow-wrap:anywhere}b{font-weight:400;color:#fff}ul{margin:0 0 20px;padding-left:18px}
label{display:block;margin-bottom:6px}input{width:100%;font:22px/1.3 ui-monospace,Menlo,monospace;letter-spacing:.14em;text-transform:uppercase;padding:11px 14px;border-radius:8px;border:1px solid #6d7178;background:#08090a;color:#fff}
a{color:#d0d6e0}button{width:100%;margin-top:14px;font:inherit;padding:11px;border:0;border-radius:10px;background:#f4f5f6;color:#08090a;cursor:pointer}:focus-visible{outline:2px solid #acdeea;outline-offset:2px}.w{color:#f8a471}.f{color:#8a8f98;font-size:13px;margin-top:18px}
.go{animation:appear .3s ease-out}@keyframes appear{from{transform:translateY(6px)}}button:disabled{opacity:.6}fieldset{border:0;border-top:1px solid #ffffff2b;margin:4px 0 0;padding:12px 0 0;max-height:220px;overflow:auto}legend{color:#8a8f98;font-size:13px}.p{display:flex;gap:10px;align-items:center}.p input{width:auto}details{margin-top:18px}summary{color:#8a8f98;font-size:13px;cursor:pointer}details form{margin-top:12px}@media(prefers-reduced-motion:reduce){.go{animation:none}}</style>
<main><img src="/logo-paper.svg" alt="Revlock">${body}</main></html>`, { status, headers: { "Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store", "X-Frame-Options": "DENY", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer",
    "Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; font-src 'self'; base-uri 'none'; frame-ancestors 'none'" + (ws && `; script-src 'self'; connect-src 'self' ${ws}`) } });
}

async function authorize(req: Request, env: Env, url: URL): Promise<Response> {
  let q = url.searchParams, tried = "";
  if (req.method === "POST") {
    try { q = new URLSearchParams(new TextDecoder().decode(await readBody(req, 16 << 10))); } catch { q = new URLSearchParams(); }
    tried = (q.get("pair") ?? "").toUpperCase().replace(/[^A-Z0-9]/g, "");
  } else if (req.method !== "GET") return page("Revlock", "<h1>This page only opens in a browser.</h1>", 405);
  const c = client(q.get("client_id") ?? ""), want = redirect(q.get("redirect_uri") ?? c?.uris[0]);
  const same = (a: URL, b: URL) => a.href === b.href || (local(a) && local(b) && a.hostname === b.hostname && a.pathname === b.pathname); // a program on this machine picks a new port each time
  if (!c || !want || !c.uris.some((u) => same(new URL(u), want))) return page("Revlock", "<h1>This link is not complete.</h1><p>Start again from your chat: add the connector and sign in there.</p>", 400);
  const back = (k: Record<string, string>) => {
    const u = new URL(want);
    for (const [a, b] of Object.entries(k)) u.searchParams.set(a, b);
    if (q.get("state")) u.searchParams.set("state", q.get("state")!);
    u.searchParams.set("iss", home(url));
    return new Response(null, { status: 302, headers: { Location: u.href, "Cache-Control": "no-store", "Referrer-Policy": "no-referrer" } });
  };
  if (q.get("response_type") !== "code") return back({ error: "unsupported_response_type" });
  const ch = q.get("code_challenge") ?? "";
  if (q.get("code_challenge_method") !== "S256" || !/^[A-Za-z0-9_-]{43}$/.test(ch)) return back({ error: "invalid_request", error_description: "PKCE with S256 is required" });
  if (q.get("resource") && q.get("resource")!.replace(/\/$/, "") !== home(url) + "/mcp" && q.get("resource")!.replace(/\/$/, "") !== home(url)) return back({ error: "invalid_target" });
  const trusted = known.find(([re]) => want.protocol === "https:" && re.test(want.hostname))?.[1];
  const name = trusted ?? (local(want) ? c.name || "A program on this computer" : c.name || want.hostname);
  let wrong = "";
  if (req.method === "POST") {
    if (!(await env.CREATE_LIMIT.limit({ key: "o" + (req.headers.get("CF-Connecting-IP") ?? "local") })).success) wrong = "Too many tries. Wait a minute.";
    else {
      const row = tried.length === 8 ? await env.DB.prepare("DELETE FROM pair_codes WHERE hash=? RETURNING link_id, expires_at").bind(await sha256(tried)).first<{ link_id: string; expires_at: number }>() : null;
      if (row && row.expires_at > now()) {
        const code = "rlc_" + hex(32);
        await env.DB.prepare("INSERT INTO grants (id,link_id,name,host,code_hash,code_expires,challenge,redirect_uri,created_at,used_at) VALUES (?,?,?,?,?,?,?,?,?,?)")
          .bind(hex(8), row.link_id, name.slice(0, 60), want.host, await sha256(code), now() + AUTH_TTL, ch, want.href, now(), now()).run();
        return back({ code });
      }
      wrong = "This code is not right or no longer valid. Get a new one in Revlock.";
    }
  }
  const hidden = ["client_id", "redirect_uri", "response_type", "code_challenge", "code_challenge_method", "state", "resource", "scope"].filter((k) => q.get(k)).map((k) => `<input type="hidden" name="${k}" value="${esc(q.get(k)!)}">`).join("");
  return page("Connect to Revlock", `<h1>Connect ${esc(name)} to your Revlock</h1>
<p>It can send files to your projects, and read the projects you allow in Revlock. It cannot release anything, and changes to a project wait for you.</p>
${trusted || local(want) ? "" : `<p class="w">Revlock does not know <b>${esc(want.host)}</b>. Go on only if you started this there yourself.</p>`}
${trusted || local(want) ? `<div id="one" data-name="${esc(name)}" hidden></div>` : ""}
<form method="post" action="/oauth/authorize">${hidden}<label for="pair">Code from Revlock</label><input id="pair" name="pair" autocomplete="one-time-code" autocapitalize="characters" spellcheck="false" maxlength="9" placeholder="XXXX-XXXX" required autofocus>
${wrong ? `<p class="w" role="alert" style="margin:10px 0 0">${esc(wrong)}</p>` : ""}<button>Connect</button></form>
<p class="f" id="how">To get the code, <a href="/app/" target="_blank" rel="noopener">open Revlock</a>, choose Add project, Let an AI tool bring it in, then Show a code. Not installed yet? <a href="/docs#chats" target="_blank" rel="noopener">See how</a>.</p><p class="f">You go back to ${esc(want.host)} after this.</p>${trusted || local(want) ? `<script type="module" src="/app/connect.js"></script>` : ""}`, wrong ? 400 : 200,
    trusted || local(want) ? home(url).replace(/^http/, "ws") : "");
}

async function token(req: Request, env: Env, url: URL): Promise<Response> {
  if (req.method !== "POST") return json({ error: "invalid_request" }, 405);
  if (!(await env.API_LIMIT.limit({ key: "t" + (req.headers.get("CF-Connecting-IP") ?? "local") })).success) return json({ error: "slow_down" }, 429);
  let q: URLSearchParams;
  try { q = new URLSearchParams(new TextDecoder().decode(await readBody(req, 16 << 10))); } catch { return json({ error: "invalid_request" }, 400); }
  const bad = (d: string) => json({ error: "invalid_grant", error_description: d }, 400);
  const access = "rla_" + hex(32), refresh = "rlr_" + hex(32), t = now();
  const done = () => json({ access_token: access, token_type: "Bearer", expires_in: ACCESS_TTL, refresh_token: refresh, scope: "projects" });
  if (q.get("grant_type") === "authorization_code") {
    // Taking the code out and reading it is one step, so it works once even when two requests race.
    const g = await env.DB.prepare("UPDATE grants SET code_hash=NULL WHERE code_hash=? RETURNING *").bind(await sha256(q.get("code") ?? "")).first<Grant>();
    if (!g) return bad("the code is not valid");
    const sum = url64(b64(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(q.get("code_verifier") ?? ""))));
    if (g.code_expires < t || sum !== g.challenge || (q.get("redirect_uri") && redirect(q.get("redirect_uri"))?.href !== g.redirect_uri)) {
      await env.DB.prepare("DELETE FROM grants WHERE id=?").bind(g.id).run();
      return bad("the code is not valid");
    }
    await env.DB.prepare("UPDATE grants SET access_hash=?, access_expires=?, refresh_hash=? WHERE id=?").bind(await sha256(access), t + ACCESS_TTL, await sha256(refresh), g.id).run();
    return done();
  }
  if (q.get("grant_type") === "refresh_token") {
    // The one before the current token still works, because a lost answer must not log the person out.
    const h = await sha256(q.get("refresh_token") ?? "");
    const g = await env.DB.prepare("SELECT * FROM grants WHERE refresh_hash=?1 OR prev_hash=?1").bind(h).first<Grant>();
    if (!g || g.used_at < t - IDLE_TTL) return bad("sign in again");
    await env.DB.prepare("UPDATE grants SET access_hash=?, access_expires=?, refresh_hash=?, prev_hash=?, used_at=? WHERE id=?").bind(await sha256(access), t + ACCESS_TTL, await sha256(refresh), h, t, g.id).run();
    return done();
  }
  return json({ error: "unsupported_grant_type" }, 400);
}

// --- the MCP server ---

async function mcp(req: Request, env: Env, url: URL): Promise<Response> {
  const tok = (req.headers.get("Authorization") ?? "").replace(/^Bearer /i, "");
  const g = /^rla_[0-9a-f]{64}$/.test(tok) ? await env.DB.prepare("SELECT * FROM grants WHERE access_hash=?").bind(await sha256(tok)).first<Grant>() : null;
  if (!g || g.access_expires < now()) {
    if (tok && !(await env.API_LIMIT.limit({ key: "x" + (req.headers.get("CF-Connecting-IP") ?? "local") })).success) return json({ error: "too many requests" }, 429);
    return json({ error: "invalid_token" }, 401, { "WWW-Authenticate": `Bearer ${tok ? 'error="invalid_token", ' : ""}resource_metadata="${home(url)}/.well-known/oauth-protected-resource/mcp", scope="projects"` });
  }
  if (req.method !== "POST") return json({ error: "use POST" }, 405, { Allow: "POST" });
  if (!(await env.API_LIMIT.limit({ key: "g" + g.id })).success) return json({ error: "too many requests" }, 429);
  if (g.used_at < now() - 300) await env.DB.prepare("UPDATE grants SET used_at=? WHERE id=?").bind(now(), g.id).run();
  let m: any;
  try {
    m = JSON.parse(new TextDecoder().decode(await readBody(req, 2 << 20)));
  } catch (e) {
    if (e instanceof TooLarge) return json({ jsonrpc: "2.0", id: null, error: { code: -32600, message: "This is too much for one call. Send fewer files at a time." } }, 413);
    return json({ jsonrpc: "2.0", id: null, error: { code: -32700, message: "parse error" } }, 400);
  }
  if (!m || typeof m !== "object" || Array.isArray(m)) return json({ jsonrpc: "2.0", id: null, error: { code: -32600, message: "invalid request" } }, 400);
  if (m.id === undefined || m.id === null) return new Response(null, { status: 202 });
  const ok = (result: unknown) => json({ jsonrpc: "2.0", id: m.id, result });
  const say = (s: string, isError = false) => ok({ content: [{ type: "text", text: s }], isError });
  switch (m.method) {
    case "initialize": {
      const v = m.params?.protocolVersion;
      return ok({ protocolVersion: ["2025-03-26", "2025-06-18", "2025-11-25"].includes(v) ? v : "2025-11-25", capabilities: { tools: {} }, serverInfo: { name: "revlock", title: "Revlock", version: "1", websiteUrl: home(url) }, instructions: INSTRUCTIONS });
    }
    case "ping":
      return ok({});
    case "tools/list":
      return ok({ tools: TOOLS });
    case "tools/call": {
      const t = TOOLS.find((x) => x.name === m.params?.name);
      if (!t) return json({ jsonrpc: "2.0", id: m.id, error: { code: -32602, message: "unknown tool" } });
      const a = m.params.arguments && typeof m.params.arguments === "object" ? m.params.arguments : {};
      const miss = ((t.inputSchema as any).required as string[]).find((k) => a[k] === undefined || a[k] === "");
      if (miss) return say(`${miss} is required`, true);
      const args = JSON.stringify(a);
      if (new TextEncoder().encode(args).length > MAX_ARGS) return say("This is too much for one call. Send fewer files at a time.", true);
      const stub = env.RELAY.get(env.RELAY.idFromName(g.link_id));
      const r = await stub.call({ tool: t.name, args, client: g.name, grant: g.id });
      if (r.offline && t.name === "project_send") {
        const l = await env.DB.prepare("SELECT * FROM links WHERE id=?").bind(g.link_id).first<Link>();
        if (l && (await stub.keep(await seal(l.pubkey, JSON.stringify({ tool: t.name, args, client: g.name, grant: g.id }))))) {
          return say("The person's computer is off or Revlock is not running there. The files are kept, encrypted, and arrive when it is back, within 14 days. Go on sending with the same name.");
        }
        return say("The person's computer is off and too much is waiting already. Ask them to open Revlock, then send this again.", true);
      }
      if (r.offline) return say("The person's computer is off or Revlock is not running there. Ask them to open Revlock and try again. Sending files works meanwhile.", true);
      return say(r.text, r.error);
    }
  }
  return json({ jsonrpc: "2.0", id: m.id, error: { code: -32601, message: "method not found" } });
}

/** Seals text so that only the holder of the private key can open it: X25519, HKDF, AES-GCM. */
async function seal(pubkey: string, s: string): Promise<string> {
  const to = await crypto.subtle.importKey("raw", bytes(pubkey), { name: "X25519" }, false, []);
  const me = (await crypto.subtle.generateKey({ name: "X25519" }, true, ["deriveBits"])) as CryptoKeyPair;
  const pub = new Uint8Array((await crypto.subtle.exportKey("raw", me.publicKey)) as ArrayBuffer);
  const shared = await crypto.subtle.deriveBits({ name: "X25519", public: to } as any, me.privateKey, 256);
  const hk = await crypto.subtle.importKey("raw", shared, "HKDF", false, ["deriveKey"]);
  const key = await crypto.subtle.deriveKey({ name: "HKDF", hash: "SHA-256", salt: pub, info: new TextEncoder().encode("revlock-chat-v1") }, hk, { name: "AES-GCM", length: 256 }, false, ["encrypt"]);
  const iv = crypto.getRandomValues(new Uint8Array(12));
  const ct = new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv }, key, new TextEncoder().encode(s)));
  const out = new Uint8Array(44 + ct.length);
  out.set(pub); out.set(iv, 32); out.set(ct, 44);
  return b64(out);
}

// --- the person's side ---

/** /api/v1/link: what the program on the person's computer uses to set this up and to listen. */
export async function link(req: Request, env: Env, p: string[], url: URL): Promise<Response> {
  const fail = (s: number, error: string) => json({ error }, s);
  if (!p.length && req.method === "POST") {
    if (!(await env.CREATE_LIMIT.limit({ key: "l" + (req.headers.get("CF-Connecting-IP") ?? "local") })).success) return fail(429, "too many requests, wait a minute");
    let b: any;
    try { b = JSON.parse(new TextDecoder().decode(await readBody(req, 4 << 10))); } catch { b = {}; }
    if (typeof b?.pubkey !== "string" || !/^[A-Za-z0-9+/]{43}=$/.test(b.pubkey)) return fail(400, "invalid key");
    if ((await env.DB.prepare("SELECT count(*) AS n FROM links").first<{ n: number }>())!.n >= MAX_LINKS) return fail(503, "The free beta is full right now.");
    const id = hex(12), tok = "rll_" + hex(32);
    await env.DB.prepare("INSERT INTO links (id,token_hash,pubkey,created_at) VALUES (?,?,?,?)").bind(id, await sha256(tok), b.pubkey, now()).run();
    return json({ id, token: tok, url: home(url) + "/mcp" }, 201);
  }
  const tok = (req.headers.get("Authorization") ?? "").replace(/^Bearer /, "");
  const l = /^rll_[0-9a-f]{64}$/.test(tok) ? await env.DB.prepare("SELECT * FROM links WHERE token_hash=?").bind(await sha256(tok)).first<Link>() : null;
  if (!l && !(await env.API_LIMIT.limit({ key: "x" + (req.headers.get("CF-Connecting-IP") ?? "local") })).success) return fail(429, "too many requests, slow down");
  if (!l) return fail(401, "this computer is not linked any more");
  if (!(await env.API_LIMIT.limit({ key: "l" + l.id })).success) return fail(429, "too many requests, slow down");
  const stub = env.RELAY.get(env.RELAY.idFromName(l.id));
  switch (`${req.method} ${p[0] ?? ""}`) {
    case "GET stream":
      if (req.headers.get("Upgrade") !== "websocket") return fail(426, "expected a websocket");
      return stub.fetch(new Request("https://relay/home", req));
    case "POST web": {
      let b: any;
      try { b = JSON.parse(new TextDecoder().decode(await readBody(req, 4 << 10))); } catch { b = {}; }
      if (!/^[0-9a-f]{16}$/.test(b?.id) || !/^[0-9a-f]{64}$/.test(b?.token_hash)) return fail(400, "invalid browser key");
      await env.DB.prepare("DELETE FROM webs WHERE link_id=? AND (id=? OR (expires_at>0 AND expires_at<?))").bind(l.id, String(b.replaces ?? ""), now()).run();
      if ((await env.DB.prepare("SELECT count(*) AS n FROM webs WHERE link_id=?").bind(l.id).first<{ n: number }>())!.n >= MAX_WEBS) return fail(409, "too many browsers are connected, disconnect one first");
      await env.DB.prepare("INSERT INTO webs (id,link_id,token_hash,expires_at,created_at) VALUES (?,?,?,?,?)").bind(b.id, l.id, b.token_hash, b.fresh === true ? now() + CODE_TTL : 0, now()).run();
      return json({ ok: true }, 201);
    }
    case "DELETE web":
      await env.DB.prepare("DELETE FROM webs WHERE link_id=? AND id=?").bind(l.id, p[1] ?? "").run();
      await stub.drop(p[1] ?? "");
      return json({ ok: true });
    case "POST code": {
      let s = "";
      while (s.length < 8) for (const x of crypto.getRandomValues(new Uint8Array(16))) if (x < 248 && s.length < 8) s += ALPHABET[x % 31];
      await env.DB.batch([env.DB.prepare("DELETE FROM pair_codes WHERE link_id=? OR expires_at<?").bind(l.id, now()), env.DB.prepare("INSERT INTO pair_codes VALUES (?,?,?)").bind(await sha256(s), l.id, now() + CODE_TTL)]);
      return json({ code: s.slice(0, 4) + "-" + s.slice(4), expires_in: CODE_TTL });
    }
    case "GET grants": {
      await env.DB.prepare("DELETE FROM grants WHERE link_id=? AND ((refresh_hash='' AND code_expires<?) OR used_at<?)").bind(l.id, now(), now() - IDLE_TTL).run();
      return json((await env.DB.prepare("SELECT id,name,host,created_at,used_at FROM grants WHERE link_id=? AND refresh_hash<>'' ORDER BY created_at DESC").bind(l.id).all()).results);
    }
    case "DELETE grants":
      return json({ ok: (await env.DB.prepare("DELETE FROM grants WHERE link_id=? AND id=?").bind(l.id, p[1] ?? "").run()).meta.changes > 0 });
    case "DELETE ":
      await env.DB.batch(["grants", "pair_codes", "webs"].map((t) => env.DB.prepare(`DELETE FROM ${t} WHERE link_id=?`).bind(l.id)).concat(env.DB.prepare("DELETE FROM links WHERE id=?").bind(l.id)));
      await stub.wipe();
      return json({ ok: true });
  }
  return fail(404, "not found");
}

/** /api/v1/web: a browser that shows the app. It only gets a pipe to the person's computer; what goes through is sealed for that computer. */
export async function web(req: Request, env: Env): Promise<Response> {
  if (req.headers.get("Upgrade") !== "websocket") return json({ error: "expected a websocket" }, 426);
  if (!(await env.API_LIMIT.limit({ key: "b" + (req.headers.get("CF-Connecting-IP") ?? "local") })).success) return json({ error: "slow down" }, 429);
  const [proto, tok] = (req.headers.get("Sec-WebSocket-Protocol") ?? "").split(",").map((s) => s.trim());
  const w = proto === "revlock" && tok ? await env.DB.prepare("SELECT id, link_id FROM webs WHERE token_hash=? AND (expires_at=0 OR expires_at>?)").bind(await sha256(tok), now()).first<{ id: string; link_id: string }>() : null;
  if (!w) {
    // A page cannot read the status of a refused connection, so it is told over an open one.
    const [a, b] = Object.values(new WebSocketPair());
    b.accept();
    b.close(4401, "not connected any more");
    return new Response(null, { status: 101, webSocket: a, headers: { "Sec-WebSocket-Protocol": "revlock" } });
  }
  return env.RELAY.get(env.RELAY.idFromName(w.link_id)).fetch(new Request("https://relay/web/" + w.id, req));
}

type Call = { tool: string; args: string; client: string; grant: string };
type Answer = { text: string; error?: boolean; offline?: boolean };

/** One object per linked computer: holds its connection, passes calls through and keeps sealed files while it is away. */
export class Relay extends DurableObject<Env> {
  private sql = this.ctx.storage.sql;
  private waiting = new Map<string, (a: Answer) => void>();

  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    this.sql.exec("CREATE TABLE IF NOT EXISTS queue (n INTEGER PRIMARY KEY AUTOINCREMENT, body TEXT NOT NULL, at INTEGER NOT NULL)");
    ctx.setWebSocketAutoResponse(new WebSocketRequestResponsePair("ping", "pong"));
  }

  async fetch(req: Request): Promise<Response> {
    const wid = /^\/web\/(\w+)$/.exec(new URL(req.url).pathname)?.[1];
    const [a, b] = Object.values(new WebSocketPair());
    if (wid) {
      if (this.webs().length >= MAX_TABS) return new Response("too many open tabs", { status: 429 });
      const cid = hex(CID / 2);
      this.ctx.acceptWebSocket(b, ["web", "c" + cid, "w" + wid]);
      b.serializeAttachment({ cid, wid });
      const home = this.socket();
      if (home) this.introduce(home, b);
      else b.send("away");
      return new Response(null, { status: 101, webSocket: a, headers: { "Sec-WebSocket-Protocol": "revlock" } });
    }
    // The newest connection wins: after a sudden network change the old one may look alive for a while.
    for (const w of this.ctx.getWebSockets("home")) w.close(1000, "replaced");
    this.ctx.acceptWebSocket(b, ["home"]);
    this.next(b);
    for (const w of this.webs()) this.introduce(b, w);
    return new Response(null, { status: 101, webSocket: a });
  }

  private frames = new Map<string, { minute: number; count: number }>();

  private webs(tag = "web"): WebSocket[] {
    return this.ctx.getWebSockets(tag).filter((w) => w.readyState === WebSocket.OPEN);
  }

  /** Tells the computer about a browser, then the browser that it may begin. */
  private introduce(home: WebSocket, w: WebSocket) {
    home.send(JSON.stringify({ web: "open", ...w.deserializeAttachment() }));
    w.send("home");
  }

  /** Cuts off a browser that the person disconnected. */
  drop(wid: string) {
    for (const w of this.webs("w" + wid)) w.close(4401, "not connected any more");
  }

  private socket(): WebSocket | undefined {
    return this.ctx.getWebSockets("home").filter((w) => w.readyState === WebSocket.OPEN).pop();
  }

  private queued(): number {
    return this.sql.exec<{ n: number }>("SELECT count(*) AS n FROM queue").one().n;
  }

  async call(c: Call): Promise<Answer> {
    const w = this.socket();
    // Files that wait go first, or a project would be put together in the wrong order.
    if (!w || (c.tool === "project_send" && this.queued() > 0)) return { text: "", offline: true };
    const id = crypto.randomUUID();
    return new Promise<Answer>((done) => {
      const t = setTimeout(() => { this.waiting.delete(id); done({ text: "This takes longer than usual and goes on in the background. Call project_list in a moment to see how it went." }); }, 45_000);
      this.waiting.set(id, (a) => { clearTimeout(t); this.waiting.delete(id); done(a); });
      try {
        w.send(JSON.stringify({ id, ...c }));
      } catch {
        this.waiting.get(id)!({ text: "", offline: true });
      }
    });
  }

  async keep(body: string): Promise<boolean> {
    const size = this.sql.exec<{ s: number }>("SELECT coalesce(sum(length(body)),0) AS s FROM queue").one().s;
    if (size + body.length > MAX_QUEUE) return false;
    this.sql.exec("INSERT INTO queue (body,at) VALUES (?,?)", body, now());
    if ((await this.ctx.storage.getAlarm()) === null) await this.ctx.storage.setAlarm(Date.now() + DAY * 1000);
    const w = this.socket();
    if (w && this.queued() === 1) this.next(w);
    return true;
  }

  private next(w: WebSocket) {
    const [r] = this.sql.exec<{ n: number; body: string }>("SELECT n, body FROM queue ORDER BY n LIMIT 1").toArray();
    if (r) w.send(JSON.stringify({ queued: r.n, sealed: r.body }));
  }

  webSocketMessage(w: WebSocket, m: string | ArrayBuffer) {
    const from = w.deserializeAttachment() as { cid: string } | null;
    if (from) { // a browser: pass it on under its number
      const home = this.socket();
      const minute = Math.floor(Date.now() / 60_000), n = this.frames.get(from.cid);
      const count = n?.minute === minute ? n.count + 1 : 1;
      this.frames.set(from.cid, { minute, count });
      if (count > MAX_FRAMES) return w.close(4000, "slow down");
      if (typeof m === "string" || !home || m.byteLength > 2 << 20) return;
      const out = new Uint8Array(CID + m.byteLength);
      out.set(new TextEncoder().encode(from.cid));
      out.set(new Uint8Array(m), CID);
      home.send(out);
      return;
    }
    if (typeof m !== "string") return void this.webs("c" + new TextDecoder().decode(m.slice(0, CID)))[0]?.send(m.slice(CID));
    let v: any;
    try { v = JSON.parse(m); } catch { return; }
    if (v?.web === "close") return void this.webs("c" + v.cid)[0]?.close(4000, "start again");
    if (typeof v?.ack === "number") {
      this.sql.exec("DELETE FROM queue WHERE n=?", v.ack);
      this.next(w);
    } else if (typeof v?.id === "string") this.waiting.get(v.id)?.({ text: String(v.text ?? ""), error: v.error === true });
  }

  webSocketError(w: WebSocket) {
    this.webSocketClose(w);
  }

  webSocketClose(w: WebSocket) {
    const from = w.deserializeAttachment() as { cid: string } | null;
    if (from) this.frames.delete(from.cid);
    if (from) return void this.socket()?.send(JSON.stringify({ web: "close", cid: from.cid }));
    if (this.socket()) return;
    for (const b of this.webs()) b.send("away");
    for (const f of [...this.waiting.values()]) f({ text: "The connection to the person's computer was lost. Call project_list to see whether this arrived.", error: true });
  }

  async alarm() {
    this.sql.exec("DELETE FROM queue WHERE at<?", now() - QUEUE_TTL);
    if (this.queued()) await this.ctx.storage.setAlarm(Date.now() + DAY * 1000);
  }

  async wipe() {
    for (const w of this.ctx.getWebSockets()) w.close(1000, "unlinked");
    this.sql.exec("DELETE FROM queue");
    await this.ctx.storage.deleteAlarm();
  }
}
