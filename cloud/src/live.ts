// What a running product sends besides its errors: how long things take, log lines and recordings of visits.
import { normalize, scrub, str, type Item } from "./sentry";

export const TOTAL_QUOTA = 9_000 * (1 << 20); // stays inside the free 10 GB of R2
const HOUR = 3600, DAY = 86400;
export const KEEP_SPEED = 30 * DAY, KEEP_LOGS = 7 * DAY, KEEP_VISITS = 7 * DAY;
const MAX_NAMES = 400, MAX_CHUNKS = 400, LINES = 100, MAX_VISITS = 200, MAX_SEGMENTS = 60;
const STEP = Math.log(1.25);

export interface Took { name: string; op: string; env: string; ms: number; bad: boolean; n?: number }
export interface Slow { name: string; ms: number; at: number; data: string }
export interface Line { at: number; level: number; env: string; release: string; body: string; attrs: string }
export interface Visit { id: string; seg: number; at: number; start: number; url: string; errors: number; env: string }
export interface Load { took: Took[]; slow: Slow[]; again: { name: string; query: string; n: number }[]; lines: Line[]; visits: { v: Visit; body: Uint8Array }[] }

const LEVELS: Record<string, number> = { trace: 0, debug: 1, info: 2, warn: 3, warning: 3, error: 4, fatal: 5 };
const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : typeof v === "string" && !Number.isNaN(Date.parse(v)) ? Date.parse(v) / 1000 : 0);
const td = new TextDecoder();

/** Sorts the parts of one message. Everything in it comes from strangers, so each value is cut and cleaned. */
export function toLoad(items: Item[]): Load {
  const out: Load = { took: [], slow: [], again: [], lines: [], visits: [] }, now = Math.floor(Date.now() / 1000);
  let visit: Visit | undefined;
  for (const it of items) {
    try {
      if (it.type === "transaction") transaction(JSON.parse(td.decode(it.body)), out, now);
      else if (it.type === "span") streamed(JSON.parse(td.decode(it.body)).items, out, now);
      else if (it.type === "session") {
        const e = JSON.parse(td.decode(it.body)), bad = /crashed|abnormal|unhandled/.test(String(e.status));
        if (e.init || bad) out.took.push({ name: str(e.attrs?.release, 100, "unknown"), op: "session", env: str(e.attrs?.environment, 64, "prod"), ms: 0, bad, n: e.init ? 1 : 0 });
      } else if (it.type === "log") {
        for (const l of (JSON.parse(td.decode(it.body)).items ?? []).slice(0, LINES)) {
          const a: Record<string, unknown> = {};
          for (const [k, v] of Object.entries<any>(l.attributes ?? {}).slice(0, 40)) a[k.slice(0, 80)] = v?.value;
          const env = str(a["sentry.environment"], 64, "prod"), release = str(a["sentry.release"], 100);
          for (const k of Object.keys(a)) if (/^sentry\.|^user\.|^server\.address/.test(k)) delete a[k];
          out.lines.push({ at: Math.round((num(l.timestamp) || now) * 1000), level: LEVELS[String(l.level).toLowerCase()] ?? 2, env, release, body: scrub(str(l.body, 2000)), attrs: Object.keys(a).length ? JSON.stringify(scrub(a)).slice(0, 2000) : "" });
        }
      } else if (it.type === "replay_event") {
        const e = JSON.parse(td.decode(it.body)), id = String(e.replay_id ?? "").replaceAll("-", "").toLowerCase();
        visit = /^[0-9a-f]{32}$/.test(id) ? { id, seg: Math.max(0, Math.floor(Number(e.segment_id) || 0)), at: Math.floor(num(e.timestamp) || now), start: Math.floor(num(e.replay_start_timestamp) || num(e.timestamp) || now), url: str(e.urls?.[0], 300).split("?")[0], errors: Array.isArray(e.error_ids) ? e.error_ids.length : 0, env: str(e.environment, 64, "prod") } : undefined;
      } else if (it.type === "replay_recording" && visit) {
        out.visits.push({ v: visit, body: it.body.slice() });
        visit = undefined;
      }
    } catch {
      // one broken part must not lose the rest
    }
  }
  return out;
}

function transaction(e: any, out: Load, now: number, rest = false) {
  const ms = (num(e.timestamp) - num(e.start_timestamp)) * 1000, t = e.contexts?.trace ?? {};
  if (!(ms >= 0 && ms < 3_600_000)) return;
  const name = normalize(str(e.transaction, 200, "unnamed").split("?")[0]), env = str(e.environment, 64, "prod"), bad = /error|unavailable|deadline|exhausted|unknown/.test(String(t.status ?? ""));
  if (!rest) out.took.push({ name, op: str(t.op, 40, "task"), env, ms, bad });
  for (const [k, v] of Object.entries<any>(e.measurements ?? {}).slice(0, 12)) if (/^(lcp|inp|cls|fcp|ttfb)$/.test(k) && v?.value >= 0) out.took.push({ name: k + " " + name, op: "vital", env, ms: k === "cls" ? v.value * 1000 : v.value, bad: false });
  const spans: any[] = Array.isArray(e.spans) ? e.spans.slice(0, 500) : [], same = new Map<string, number>(), from = num(e.start_timestamp);
  for (const s of spans) {
    const op = str(s?.op, 40), took = (num(s?.timestamp) - num(s?.start_timestamp)) * 1000;
    if (!/^(db|http\.client|cache|queue)/.test(op) || !(took >= 0)) continue;
    const q = query(str(s.description, 1000));
    if (!q) continue;
    out.took.push({ name: q, op: op.startsWith("db") ? "db" : op.split(".")[0], env, ms: took, bad: /error/.test(String(s.status ?? "")) });
    if (op.startsWith("db")) same.set(q, (same.get(q) ?? 0) + 1);
  }
  for (const [q, n] of same) if (n >= 8) out.again.push({ name, query: q, n });
  if (rest) return;
  const long = spans.map((s) => ({ op: str(s?.op, 40), text: query(str(s?.description, 300)), at: Math.round((num(s?.start_timestamp) - from) * 1000), ms: Math.round((num(s?.timestamp) - num(s?.start_timestamp)) * 1000) })).sort((a, b) => b.ms - a.ms).slice(0, 40).sort((a, b) => a.at - b.at);
  out.slow.push({ name, ms: Math.round(ms), at: now, data: JSON.stringify(long) });
}

/** Newer libraries send each step by itself. They are put together again as far as they came along together. */
function streamed(items: any[], out: Load, now: number) {
  const by = new Map<string, any[]>();
  for (const s of (items ?? []).slice(0, 1000)) {
    const a = (k: string) => s?.attributes?.[k]?.value, id = str(a("sentry.segment.id"), 40, str(s?.span_id, 40)), x = { root: !!s?.is_segment, op: str(a("sentry.op"), 40), description: str(a("db.query.text"), 1000, str(s?.name, 1000)), start_timestamp: s?.start_timestamp, timestamp: s?.end_timestamp, status: s?.status, env: str(a("sentry.environment"), 64, "prod"), page: str(a("sentry.segment.name"), 200), attributes: s?.attributes ?? {} };
    by.set(id, [...(by.get(id) ?? []), x]);
  }
  for (const l of by.values()) {
    const root = l.find((s) => s.root), spans = l.filter((s) => s !== root), m: Record<string, { value: number }> = {};
    for (const s of l) for (const [k, v] of Object.entries<any>(s.attributes)) {
      const w = k.match(/^browser\.web_vital\.(lcp|inp|cls|fcp|ttfb)\.value$/);
      if (w && typeof v?.value === "number") m[w[1]] = { value: v.value };
    }
    const e = root ?? l[0];
    transaction({ transaction: (root && root.description) || e.page, environment: e.env, start_timestamp: e.start_timestamp, timestamp: e.timestamp, contexts: { trace: { op: e.op, status: e.status === "error" ? "error" : "ok" } }, measurements: m, spans }, out, now, !root);
  }
}

/** The values are taken out of a question to the database, so nothing private stays and equal ones count together. */
function query(s: string): string {
  return normalize(scrub(s.replace(/'(?:[^']|'')*'/g, "?").replace(/\bin\s*\((?:\s*[?$\w]+\s*,?)+\)/gi, "in (?)").replace(/\?[^\s?]*$/, (m) => (m.includes("=") ? "" : m))).replace(/\s+/g, " ").trim());
}

type Hist = { n: number; bad: number; sum: number; h: Record<string, number> };
const blank = (): Hist => ({ n: 0, bad: 0, sum: 0, h: {} });
const slot = (ms: number) => Math.max(0, Math.floor(Math.log(Math.max(1, ms)) / STEP));
function join(a: Hist, b: Hist) {
  a.n += b.n; a.bad += b.bad; a.sum += b.sum;
  for (const k in b.h) a.h[k] = (a.h[k] ?? 0) + b.h[k];
}
export function part(x: Hist, p: number): number {
  let left = x.n * p;
  for (const k of Object.keys(x.h).map(Number).sort((a, b) => a - b)) if ((left -= x.h[k]) <= 0) return Math.round(Math.exp((k + 0.5) * STEP));
  return 0;
}

export class Live {
  private speed = new Map<string, Hist>();
  private lines: Line[] = [];
  private names = new Set<string>();

  constructor(private sql: SqlStorage) {
    this.schema();
    for (const r of sql.exec<{ name: string }>("SELECT DISTINCT name FROM speed LIMIT ?", MAX_NAMES * 3)) this.names.add(r.name);
  }

  schema() {
    this.sql.exec(`
      CREATE TABLE IF NOT EXISTS speed (hour INTEGER NOT NULL, env TEXT NOT NULL, op TEXT NOT NULL, name TEXT NOT NULL, n INTEGER NOT NULL, bad INTEGER NOT NULL, sum REAL NOT NULL, h TEXT NOT NULL, PRIMARY KEY (hour, env, op, name)) WITHOUT ROWID;
      CREATE TABLE IF NOT EXISTS slow (name TEXT PRIMARY KEY, ms INTEGER NOT NULL, at INTEGER NOT NULL, data TEXT NOT NULL);
      CREATE TABLE IF NOT EXISTS again (name TEXT NOT NULL, query TEXT NOT NULL, n INTEGER NOT NULL, at INTEGER NOT NULL, PRIMARY KEY (name, query)) WITHOUT ROWID;
      CREATE TABLE IF NOT EXISTS logs (id INTEGER PRIMARY KEY, first INTEGER NOT NULL, last INTEGER NOT NULL, worst INTEGER NOT NULL, data TEXT NOT NULL);
      CREATE TABLE IF NOT EXISTS visits (id TEXT PRIMARY KEY, start INTEGER NOT NULL, last INTEGER NOT NULL, url TEXT NOT NULL, env TEXT NOT NULL, errors INTEGER NOT NULL, segs TEXT NOT NULL, bytes INTEGER NOT NULL);
      CREATE TABLE IF NOT EXISTS alerts (id TEXT PRIMARY KEY, at INTEGER NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL, now REAL NOT NULL, usual REAL NOT NULL);`);
  }

  clear() {
    this.speed.clear();
    this.names.clear();
    this.lines = [];
  }

  get waiting() { return this.speed.size > 0 || this.lines.length > 0; }

  add(l: Load, now: number) {
    const hour = Math.floor(now / HOUR) * HOUR;
    for (const t of l.took) {
      if (!this.names.has(t.name)) {
        if (this.names.size >= MAX_NAMES * 3) t.name = "(other)";
        else this.names.add(t.name);
      }
      const k = [hour, t.env, t.op, t.name].join("\n"), x = this.speed.get(k) ?? blank();
      x.n += t.n ?? 1; x.sum += t.ms; if (t.bad) x.bad++;
      const s = slot(t.ms);
      x.h[s] = (x.h[s] ?? 0) + 1;
      this.speed.set(k, x);
    }
    for (const s of l.slow) this.sql.exec("INSERT INTO slow VALUES (?,?,?,?) ON CONFLICT(name) DO UPDATE SET ms=excluded.ms, at=excluded.at, data=excluded.data WHERE excluded.ms>slow.ms*1.2 OR slow.at<?", s.name, s.ms, s.at, s.data, now - DAY);
    for (const a of l.again) this.sql.exec("INSERT INTO again VALUES (?,?,?,?) ON CONFLICT DO UPDATE SET n=excluded.n, at=excluded.at WHERE excluded.n>again.n OR again.at<?", a.name, a.query, a.n, now, now - DAY);
    this.lines.push(...l.lines);
    if (this.lines.length >= LINES * 5) this.flush(now);
  }

  flush(now: number) {
    for (const [k, x] of this.speed) {
      const [hour, env, op, name] = k.split("\n"), old = this.sql.exec<any>("SELECT n,bad,sum,h FROM speed WHERE hour=? AND env=? AND op=? AND name=?", Number(hour), env, op, name).toArray()[0];
      if (old) join(x, { n: old.n, bad: old.bad, sum: old.sum, h: JSON.parse(old.h) });
      this.sql.exec("INSERT OR REPLACE INTO speed VALUES (?,?,?,?,?,?,?,?)", Number(hour), env, op, name, x.n, x.bad, x.sum, JSON.stringify(x.h));
    }
    this.speed.clear();
    // Many lines share one row, because every row costs something.
    for (let i = 0; i < this.lines.length; i += LINES) {
      const l = this.lines.slice(i, i + LINES).sort((a, b) => a.at - b.at);
      this.sql.exec("INSERT INTO logs (first,last,worst,data) VALUES (?,?,?,?)", l[0].at, l[l.length - 1].at, Math.max(...l.map((x) => x.level)), JSON.stringify(l));
    }
    if (this.lines.length) this.sql.exec("DELETE FROM logs WHERE id<=(SELECT max(id) FROM logs)-? OR last<?", MAX_CHUNKS, (now - KEEP_LOGS) * 1000);
    this.lines = [];
  }

  tidy(now: number) {
    this.sql.exec("DELETE FROM speed WHERE hour<?", now - KEEP_SPEED);
    this.sql.exec("DELETE FROM slow WHERE at<?", now - KEEP_LOGS);
    this.sql.exec("DELETE FROM again WHERE at<?", now - KEEP_LOGS);
    this.sql.exec("DELETE FROM alerts WHERE at<?", now - KEEP_SPEED);
    this.sql.exec("DELETE FROM logs WHERE last<?", (now - KEEP_LOGS) * 1000);
  }

  private read(from: number, to: number): Map<string, Hist & { op: string; name: string }> {
    const out = new Map<string, Hist & { op: string; name: string }>();
    for (const r of this.sql.exec<any>("SELECT op,name,n,bad,sum,h FROM speed WHERE hour>=? AND hour<?", from, to)) {
      const k = r.op + "\n" + r.name, x = out.get(k) ?? { ...blank(), op: r.op, name: r.name };
      join(x, { n: r.n, bad: r.bad, sum: r.sum, h: JSON.parse(r.h) });
      out.set(k, x);
    }
    return out;
  }

  speedReport(hours: number, now: number) {
    this.flush(now);
    const end = Math.floor(now / HOUR) * HOUR + HOUR, from = end - hours * HOUR, a = this.read(from, end), b = this.read(from - hours * HOUR, from);
    const rows = [...a.values()].map((x) => {
      const was = b.get(x.op + "\n" + x.name);
      return { op: x.op, name: x.name, n: x.n, bad: x.bad, total: Math.round(x.sum), p50: part(x, 0.5), p75: part(x, 0.75), p95: part(x, 0.95), was: was && was.n >= 10 ? part(was, 0.95) : 0 };
    });
    const top = (f: (r: (typeof rows)[0]) => boolean, n: number) => rows.filter(f).sort((x, y) => y.total - x.total).slice(0, n);
    const inner = (op: string) => ["db", "http", "cache", "queue"].includes(op);
    const each = this.sql.exec<any>("SELECT hour, sum(n) AS n, sum(bad) AS bad, sum(sum) AS sum FROM speed WHERE hour>=? AND op NOT IN ('db','http','cache','queue','vital','session') GROUP BY hour ORDER BY hour", from).toArray();
    return { hours, pages: top((r) => !inner(r.op) && r.op !== "vital" && r.op !== "session", 60), inside: top((r) => inner(r.op), 60), health: rows.filter((r) => r.op === "session").sort((x, y) => y.n - x.n).slice(0, 10).map((r) => ({ release: r.name, n: r.n, bad: r.bad })), vitals: rows.filter((r) => r.op === "vital").sort((x, y) => y.n - x.n).slice(0, 60), again: this.sql.exec("SELECT * FROM again ORDER BY n DESC LIMIT 20").toArray(), each, alerts: this.sql.exec("SELECT * FROM alerts ORDER BY at DESC LIMIT 20").toArray() };
  }

  slowest(name: string) {
    const r = this.sql.exec<any>("SELECT * FROM slow WHERE name=?", name).toArray()[0];
    return r ? { ...r, data: JSON.parse(r.data) } : null;
  }

  logReport(q: string, level: number, before: number, now: number) {
    this.flush(now);
    q = q.toLowerCase();
    const out: Line[] = [];
    let id = Number.MAX_SAFE_INTEGER;
    for (let round = 0; round < 20 && out.length < 200; round++) {
      const l = this.sql.exec<{ id: number; data: string }>("SELECT id,data FROM logs WHERE id<? AND worst>=? AND first<? ORDER BY id DESC LIMIT 20", id, level, before).toArray();
      if (!l.length) break;
      for (const r of l) {
        id = r.id;
        for (const x of JSON.parse(r.data) as Line[]) if (x.level >= level && x.at < before && (!q || (x.body + " " + x.attrs).toLowerCase().includes(q))) out.push(x);
      }
    }
    return out.sort((a, b) => b.at - a.at).slice(0, 200);
  }

  /** Remembers a part of a visit. Says where to put it, or nothing when there is no more room. */
  visit(v: Visit, bytes: number): boolean {
    const r = this.sql.exec<any>("SELECT segs FROM visits WHERE id=?", v.id).toArray()[0];
    if (!r) {
      if (this.sql.exec<{ n: number }>("SELECT count(*) AS n FROM visits").one().n >= MAX_VISITS) return false;
      this.sql.exec("INSERT INTO visits VALUES (?,?,?,?,?,?,?,?)", v.id, v.start, v.at, v.url, v.env, v.errors, JSON.stringify([v.seg]), bytes);
      return true;
    }
    const segs = JSON.parse(r.segs) as number[];
    if (segs.includes(v.seg) || segs.length >= MAX_SEGMENTS) return false;
    this.sql.exec("UPDATE visits SET start=min(start,?), last=max(last,?), errors=errors+?, segs=?, bytes=bytes+?, url=CASE WHEN url='' THEN ? ELSE url END WHERE id=?", v.start, v.at, v.errors, JSON.stringify([...segs, v.seg].sort((a, b) => a - b)), bytes, v.url, v.id);
    return true;
  }

  visits() { return this.sql.exec<any>("SELECT id,start,last,url,env,errors,bytes FROM visits ORDER BY errors>0 DESC, start DESC LIMIT 100").toArray(); }

  holds(): boolean { return ["visits", "logs", "speed", "slow", "again", "alerts"].some((t) => this.sql.exec(`SELECT 1 FROM ${t} LIMIT 1`).toArray().length > 0); }

  segments(id: string): number[] {
    const r = this.sql.exec<{ segs: string }>("SELECT segs FROM visits WHERE id=?", id).toArray()[0];
    return r ? JSON.parse(r.segs) : [];
  }

  /** Visits that are too old, or the one that was asked for, with the parts to delete. */
  drop(now: number, id = ""): { id: string; segs: number[]; bytes: number }[] {
    const l = this.sql.exec<any>(id ? "SELECT id,segs,bytes FROM visits WHERE id=?" : "SELECT id,segs,bytes FROM visits WHERE last<?", id || now - KEEP_VISITS).toArray();
    for (const r of l) this.sql.exec("DELETE FROM visits WHERE id=?", r.id);
    return l.map((r) => ({ id: r.id, segs: JSON.parse(r.segs), bytes: r.bytes }));
  }

  /** Notes an alert once in a while and says whether it is new. */
  alert(kind: string, name: string, is: number, usual: number, now: number, quiet: number): boolean {
    const id = kind + "\n" + name, r = this.sql.exec<{ at: number }>("SELECT at FROM alerts WHERE id=?", id).toArray()[0];
    if (r && now - r.at < quiet) return false;
    this.sql.exec("INSERT OR REPLACE INTO alerts VALUES (?,?,?,?,?,?)", id, now, kind, name, is, usual);
    return true;
  }

  /** Pages that take twice as long as they did over the last day. */
  slower(now: number): { name: string; now: number; usual: number }[] {
    const hour = Math.floor(now / HOUR) * HOUR, a = this.read(hour, hour + HOUR), out = [];
    if (![...a.values()].some((x) => x.n >= 50)) return [];
    const b = this.read(hour - DAY, hour);
    for (const [k, x] of a) {
      const was = b.get(k);
      if (x.op === "vital" || x.op === "session" || x.n < 50 || !was || was.n < 100) continue;
      const p = part(x, 0.95), u = part(was, 0.95);
      if (p > 300 && p > 2 * u) out.push({ name: x.name, now: p, usual: u });
    }
    return out;
  }
}

/** Unpacks one part of a visit: a first line that says which part it is, then the events, packed or not. */
export async function unpackVisit(b: Uint8Array): Promise<string> {
  const i = b.indexOf(10), rest = b.subarray(i + 1);
  if (rest[0] !== 0x78) return td.decode(rest);
  const r = new Response(new Blob([rest]).stream().pipeThrough(new DecompressionStream("deflate"))).body!.getReader(), parts: Uint8Array[] = [];
  for (let n = 0; ; ) {
    const { done, value } = await r.read();
    if (done) break;
    if ((n += value.byteLength) > 12 << 20) { await r.cancel().catch(() => {}); throw new Error("too large"); }
    parts.push(value);
  }
  return await new Blob(parts).text();
}
