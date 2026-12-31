// Sentry envelope parsing, fingerprinting and scrubbing.

export interface Crash {
  fingerprint: string;
  release: string;
  environment: string;
  title: string;
  culprit: string;
  payload: string; // scrubbed JSON
}

const td = new TextDecoder();

export class TooLarge extends Error {}

/** Reads a possibly compressed body, giving up early on oversized or bomb-like input. */
export async function readBody(req: Request, max: number): Promise<Uint8Array> {
  if (!req.body) return new Uint8Array();
  const enc = (req.headers.get("Content-Encoding") ?? "").toLowerCase();
  let s: ReadableStream<Uint8Array> = req.body;
  if (enc === "gzip" || enc === "deflate") s = s.pipeThrough(new DecompressionStream(enc) as any);
  else if (enc && enc !== "identity") throw new Error("unsupported content encoding");
  const parts: Uint8Array[] = [];
  let n = 0;
  const r = s.getReader();
  for (;;) {
    const { done, value } = await r.read();
    if (done) break;
    n += value.byteLength;
    if (n > max) {
      await r.cancel().catch(() => {});
      throw new TooLarge("payload too large");
    }
    parts.push(value);
  }
  const out = new Uint8Array(n);
  let o = 0;
  for (const p of parts) {
    out.set(p, o);
    o += p.byteLength;
  }
  return out;
}

export interface Item { type: string; body: Uint8Array }

/** Items may declare a byte length and contain newlines, so this walks bytes instead of splitting lines. */
export function decodeItems(b: Uint8Array): Item[] {
  const out: Item[] = [];
  let i = 0;
  const line = () => {
    let e = b.indexOf(10, i);
    if (e < 0) e = b.length;
    const s = b.subarray(i, e);
    i = e + 1;
    return s;
  };
  line(); // envelope header
  while (i < b.length && out.length < 20) {
    const h = td.decode(line()).trim();
    if (!h) continue;
    let head: any;
    try {
      head = JSON.parse(h);
    } catch {
      break;
    }
    let body: Uint8Array;
    if (Number.isInteger(head.length) && head.length >= 0) {
      body = b.subarray(i, i + head.length);
      i += head.length;
      if (b[i] === 10) i++;
    } else body = line();
    out.push({ type: String(head.type), body });
  }
  return out;
}

export function events(l: Item[]): any[] {
  const out: any[] = [];
  for (const x of l) {
    if (x.type !== "event") continue;
    try {
      out.push(JSON.parse(td.decode(x.body)));
    } catch {
      // one broken item must not lose the rest
    }
  }
  return out;
}

export function isCrash(ev: any): boolean {
  return !!ev && typeof ev === "object" && ev.type !== "transaction" &&
    (ev.exception?.values?.length > 0 || ev.level === "error" || ev.level === "fatal");
}

export function normalize(m: string): string {
  return m
    .replace(/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi, "<uuid>")
    .replace(/[\w.+-]+@[\w-]+\.[\w.-]+/g, "<email>")
    .replace(/\b\d{1,3}(\.\d{1,3}){3}\b/g, "<ip>")
    .replace(/0x[0-9a-f]+/gi, "<hex>")
    .replace(/\b[0-9a-f]{16,}\b/gi, "<hex>")
    .replace(/\d+/g, "<n>")
    .slice(0, 300);
}

export async function sha256(s: string): Promise<string> {
  const d = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(s));
  return [...new Uint8Array(d)].map((x) => x.toString(16).padStart(2, "0")).join("");
}

export const str = (v: unknown, max: number, def = "") => (typeof v === "string" && v ? v : def).slice(0, max);

const SECRET = /auth|cookie|token|secret|passw|api[-_]?key|session|credential|csrf/i;

// An address people are written to. Versions such as app@1.4.2 are not one.
const MAIL = /[\w.+-]{1,64}@[\w-]{1,63}(?:\.[\w-]{1,63}){0,4}\.[a-z]{2,24}\b/gi;
const PLACE = /^(filename|abs_path|module|package|release|function|context_line|pre_context|post_context)$/;

// Scrub recognizable credentials, not arbitrary words: keep the surrounding
// diagnostic text, URL path/query keys and quoted-value delimiters useful.
// Anyone can send this text, so every pattern must stay linear in its length:
// match from the telling word, not from the start of the name around it, and
// let a quoted value run unclosed to the end.
function scrubText(s: string, mail = true): string {
  const clean = s
    .replace(/(:\/\/)[^\s/?#]*@/g, "$1[removed]@")
    .replace(/(\b(?:set-cookie|cookie)\s*:\s*)[^\r\n]+/gi, "$1[removed]")
    .replace(
      /((?:auth|cookie|token|secret|passw|api[-_]?key|session|credential|csrf)[\w.-]{0,64}["']?\s*[:=]\s*(?:(?:Bearer|Basic)\s+)?)("(?:\\.|[^"\\])*"?|'(?:\\.|[^'\\])*'?|[^\s"'&#,;<>\[\]{}]+)/gi,
      (_match, prefix: string, value: string) => {
        const quote = value[0] === '"' || value[0] === "'" ? value[0] : "";
        return `${prefix}${quote}[removed]${quote}`;
      },
    )
    .replace(/(\bBearer\s+)[a-z0-9._~+/=-]+/gi, "$1[removed]");
  return mail ? clean.replace(MAIL, "<email>") : clean;
}

// Redact before shortening: cutting URL userinfo before its @ would hide the
// credential boundary from the scrubber.
function cleanStr(v: unknown, max: number, def = "", mail = true): string {
  return scrubText(typeof v === "string" && v ? v : def, mail).slice(0, max);
}

export function scrub(o: any, depth = 0): any {
  if (typeof o === "string") return scrubText(o);
  if (o === null || typeof o !== "object") return o;
  // Never return a subtree we stopped inspecting verbatim.
  if (depth > 12) return "[removed]";
  if (Array.isArray(o)) {
    // Sentry also sends headers as [name, value] pairs.
    if (o.length === 2 && typeof o[0] === "string" && SECRET.test(o[0])) return [o[0], "[removed]"];
    return o.slice(0, 250).map((x) => scrub(x, depth + 1));
  }
  const r: any = {};
  for (const [k, v] of Object.entries(o)) r[k] = SECRET.test(k) && v !== null && typeof v !== "boolean" ? "[removed]" : PLACE.test(k) && typeof v === "string" ? scrubText(v, false) : scrub(v, depth + 1);
  return r;
}

export async function toCrash(ev: any): Promise<Crash> {
  const vals: any[] = Array.isArray(ev.exception?.values) ? ev.exception.values : [];
  const x = vals[vals.length - 1];
  const frames: any[] = Array.isArray(x?.stacktrace?.frames) ? x.stacktrace.frames : [];
  const app = frames.filter((f) => f && f.in_app !== false);
  const top = app[app.length - 1] ?? frames[frames.length - 1];
  const msg = str(ev.message, 500) || str(ev.logentry?.formatted, 500) || str(ev.logentry?.message, 500);
  const type = str(x?.type, 100, "Error");
  const fp = Array.isArray(ev.fingerprint) && ev.fingerprint.length && !ev.fingerprint.some((s: any) => /\{\{\s*default\s*\}\}/.test(String(s)))
    ? "custom|" + ev.fingerprint.map(String).join("|")
    : [type, normalize(str(x?.value, 1000, msg)), app.slice(-3).map((f) => `${str(f.filename, 300, "?").split("?")[0]}:${str(f.function, 200, "?")}`).join(";")].join("|");
  // Only what is needed to fix the bug is kept: no user, no request body, no environment dump.
  const keep: any = {};
  for (const k of ["event_id", "timestamp", "platform", "level", "release", "environment", "transaction", "message", "tags", "contexts", "sdk"]) if (ev[k] !== undefined) keep[k] = ev[k];
  if (ev.request) keep.request = { method: ev.request.method, url: cleanStr(ev.request.url, 500).split("?")[0] };
  const crumbs = Array.isArray(ev.breadcrumbs) ? ev.breadcrumbs : ev.breadcrumbs?.values;
  if (Array.isArray(crumbs)) keep.breadcrumbs = crumbs.slice(-20);
  keep.exception = { values: vals.slice(-3).map((v) => ({ type: v?.type, value: v?.value, stacktrace: { frames: (v?.stacktrace?.frames ?? []).slice(-50).map(({ vars, ...f }: any) => f) } })) };
  let payload = JSON.stringify(scrub(keep));
  if (payload.length > 200_000) {
    delete keep.breadcrumbs;
    delete keep.contexts;
    delete keep.tags;
    payload = JSON.stringify(scrub(keep));
    if (payload.length > 200_000) payload = JSON.stringify({ release: cleanStr(ev.release, 200, "", false), exception: { values: [{ type: cleanStr(x?.type, 100, "Error"), value: cleanStr(x?.value, 1000) }] } });
  }
  return {
    fingerprint: await sha256(fp),
    release: cleanStr(ev.release, 200, "unknown", false),
    environment: cleanStr(ev.environment, 64, "prod"),
    title: (x ? `${cleanStr(x.type, 100, "Error")}: ${cleanStr(x.value, 300)}` : cleanStr(ev.message, 500) || cleanStr(ev.logentry?.formatted, 500) || cleanStr(ev.logentry?.message, 500) || "Unhandled error").slice(0, 200),
    culprit: top ? `${cleanStr(top.filename, 300, "?", false)}:${Number(top.lineno) || 0}` : "",
    payload,
  };
}
