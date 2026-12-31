import { DurableObject } from "cloudflare:workers";
import { Live, TOTAL_QUOTA, unpackVisit, type Load } from "./live";
import type { Crash } from "./sentry";
import { RECORDING_QUOTA, TOTAL_RECORDING_QUOTA, recordingSchema, recordingBytes, hostedBytes } from "./recordings";

const FLUSH_MS = 5_000;
const ACK_MS = 15_000;
const MAX_GROUPS = 1_000;
const SAMPLE_EVERY = 1_000;
const EVENTS_PER_MIN = 3_000;
const KEEP = 90 * 86_400; // a crash nobody ran into for this long is forgotten, with its sample

export interface Guard {
  environment: string;
  active_release: string;
  previous_release: string;
  watch_until: number;
  max_new_crashes: number;
  rolling_window_sec: number;
  on_breach: "auto_rollback" | "triage_only";
  webhook: string;
}

type Group = {
  fingerprint: string; title: string; culprit: string; environment: string; status: string;
  first_release: string; last_release: string; occurrences: number; first_seen_at: number; last_seen_at: number;
};

/** SDKs report "1.4.2", "v1.4.2" or "app@1.4.2" for the same release. */
export const normRelease = (s: string) => s.slice(s.lastIndexOf("@") + 1).replace(/^v(?=\d)/, "");

/**
 * One object per project. Its own SQLite is the source of truth for crash groups. Repeats are counted in
 * memory and written at most every few seconds, so a crash loop costs almost nothing to absorb.
 */
export class Project extends DurableObject<Env> {
  private sql = this.ctx.storage.sql;
  private known = new Map<string, Group>();
  private dirty = new Map<string, Group>();
  private buckets = new Map<string, number>();
  private minute = 0;
  private liveMinute = 0;
  private inLive = 0;
  private inMinute = 0;
  private pid = "";
  private livePart: Live;
  private recordingReady?: Promise<void>;

  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    this.schema();
    this.livePart = new Live(this.sql);
    for (const g of this.sql.exec<Group>("SELECT * FROM groups")) this.known.set(g.fingerprint, g);
    // Keepalives are answered without waking the object, so an idle daemon connection is free.
    ctx.setWebSocketAutoResponse(new WebSocketRequestResponsePair("ping", "pong"));
  }

  private schema() {
    this.sql.exec(`
      CREATE TABLE IF NOT EXISTS groups (fingerprint TEXT PRIMARY KEY, title TEXT NOT NULL, culprit TEXT NOT NULL, environment TEXT NOT NULL,
        status TEXT NOT NULL, first_release TEXT NOT NULL, last_release TEXT NOT NULL, occurrences INTEGER NOT NULL, first_seen_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL);
      CREATE TABLE IF NOT EXISTS buckets (environment TEXT NOT NULL, minute INTEGER NOT NULL, n INTEGER NOT NULL, PRIMARY KEY (environment, minute)) WITHOUT ROWID;
      CREATE TABLE IF NOT EXISTS guards (environment TEXT PRIMARY KEY, data TEXT NOT NULL);
      CREATE TABLE IF NOT EXISTS hits (environment TEXT NOT NULL, ts INTEGER NOT NULL);
      CREATE TABLE IF NOT EXISTS rollbacks (id TEXT PRIMARY KEY, environment TEXT NOT NULL, bad_release TEXT NOT NULL, rollback_to TEXT NOT NULL, reason TEXT NOT NULL,
        top_fingerprint TEXT NOT NULL, webhook TEXT NOT NULL, status TEXT NOT NULL, created_at INTEGER NOT NULL, deadline INTEGER NOT NULL, UNIQUE (environment, bad_release));
      CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);`);
  }

  async ingest(projectId: string, events: Crash[]): Promise<{ accepted: number; retryAfter?: number }> {
    const now = Math.floor(Date.now() / 1000);
    const min = Math.floor(now / 60) * 60;
    if (!this.pid) this.remember(projectId);
    if (min !== this.minute) [this.minute, this.inMinute] = [min, 0];
    let accepted = 0;
    for (const c of events) {
      if (this.inMinute >= EVENTS_PER_MIN) {
        await this.schedule(this.dirty.size > 0 || this.buckets.size > 0);
        return { accepted, retryAfter: min + 60 - now + 1 };
      }
      this.inMinute++;
      let g = this.known.get(c.fingerprint);
      const fresh = !g;
      accepted++;
      const bk = c.environment + "\n" + min;
      this.buckets.set(bk, (this.buckets.get(bk) ?? 0) + 1);
      if (this.inMinute >= 10 && this.inMinute % 10 === 0) this.spike(now, min);
      if (!g && this.known.size >= MAX_GROUPS && !this.evict()) {
        // The storage cap limits retained groups/samples, not release protection.
        await this.evaluate(projectId, c, now);
        continue;
      }
      const regressed = g?.status === "resolved";
      if (!g) {
        g = { fingerprint: c.fingerprint, title: c.title, culprit: c.culprit, environment: c.environment, status: "open", first_release: c.release, last_release: c.release, occurrences: 0, first_seen_at: now, last_seen_at: now };
        this.known.set(c.fingerprint, g);
      }
      g.occurrences++;
      g.last_release = c.release;
      g.last_seen_at = now;
      if (regressed) g.status = "regressed";
      this.dirty.set(g.fingerprint, g);
      if (fresh || regressed || g.occurrences % SAMPLE_EVERY === 0) {
        await this.env.BUCKET.put(sampleKey(projectId, g.fingerprint), c.payload, { httpMetadata: { contentType: "application/json" } });
      }
      if (fresh || regressed) {
        this.flush();
        this.broadcast("crash", { group: g, regressed });
      }
      if (regressed || normRelease(g.first_release) === normRelease(c.release)) await this.evaluate(projectId, c, now);
    }
    await this.schedule(this.dirty.size > 0 || this.buckets.size > 0);
    return { accepted };
  }

  /** Ten or more errors in a minute, and five times what is usual, are worth waking somebody. */
  private spike(now: number, min: number) {
    const r = this.sql.exec<{ n: number }>("SELECT coalesce(sum(n),0) AS n FROM buckets WHERE minute>=? AND minute<?", min - 3600, min).one().n / 60;
    if (this.inMinute > 5 * r && this.livePart.alert("errors", "", this.inMinute, Math.round(r * 10) / 10, now, 3600)) this.broadcast("alert", { kind: "errors", name: "", now: this.inMinute, usual: Math.round(r * 10) / 10 });
  }

  /** Times, log lines and visits. Returns how long to wait when there is too much. */
  async live(projectId: string, l: Load): Promise<number> {
    const now = Math.floor(Date.now() / 1000), min = Math.floor(now / 60) * 60;
    if (!this.pid) this.remember(projectId);
    if (min !== this.liveMinute) [this.liveMinute, this.inLive] = [min, 0];
    if ((this.inLive += 1 + l.lines.length / 10) > EVENTS_PER_MIN) return min + 60 - now + 1;
    this.livePart.add(l, now);
    if (l.visits.length) await this.prepareRecordings(projectId);
    for (const { v, body } of l.visits) {
      if (this.livePart.segments(v.id).includes(v.seg)) continue;
      const ok = await this.env.DB.prepare(`UPDATE recording_usage SET bytes=bytes+?1 WHERE project_id=?2
        AND bytes+?1<=?3 AND ${recordingBytes}+?1<=?4 AND ${hostedBytes}+?1<=?5
        AND EXISTS (SELECT 1 FROM projects WHERE id=?2)`)
        .bind(body.byteLength, projectId, RECORDING_QUOTA, TOTAL_RECORDING_QUOTA, TOTAL_QUOTA).run();
      if (!ok.meta.changes) continue;
      let saved = false;
      try {
        const object = await this.env.BUCKET.put(visitKey(projectId, v.id, v.seg), body, { onlyIf: { etagDoesNotMatch: "*" } });
        if (object) {
          // If cleanup fails, keep the reservation rather than undercount stored bytes.
          saved = true;
          if (!this.livePart.visit(v, body.byteLength)) {
            await this.env.BUCKET.delete(visitKey(projectId, v.id, v.seg));
            saved = false;
          }
        }
      } finally {
        if (!saved) await this.giveBack(projectId, body.byteLength);
      }
    }
    await this.schedule(this.livePart.waiting);
    // Recordings need expiry even if there are no crashes, timings or log lines.
    if (this.livePart.holds() && (await this.ctx.storage.getAlarm()) === null) await this.ctx.storage.setAlarm(Date.now() + 86_400_000);
    return 0;
  }

  /** Also called before owner uploads, so old recording charges cannot block the owner. */
  async prepareRecordings(projectId: string): Promise<void> {
    if (!this.pid) this.remember(projectId);
    if (!this.recordingReady) {
      this.recordingReady = (async () => {
        await this.env.DB.prepare(recordingSchema).run();
        const legacy = this.sql.exec<{ n: number }>("SELECT coalesce(sum(bytes),0) AS n FROM visits").one().n;
        // D1 batch is atomic: the row is both the counter and an exactly-once migration marker.
        await this.env.DB.batch([
          this.env.DB.prepare(`UPDATE projects SET bytes=max(0,bytes-?1) WHERE id=?2
            AND NOT EXISTS (SELECT 1 FROM recording_usage WHERE project_id=?2)`).bind(legacy, projectId),
          this.env.DB.prepare("INSERT OR IGNORE INTO recording_usage (project_id,bytes) VALUES (?,?)").bind(projectId, legacy),
        ]);
      })().catch((error) => { this.recordingReady = undefined; throw error; });
    }
    await this.recordingReady;
  }

  private giveBack(id: string, n: number) { return this.env.DB.prepare("UPDATE recording_usage SET bytes=max(0,bytes-?) WHERE project_id=?").bind(n, id).run(); }

  private async dropVisits(id: string, one = ""): Promise<number> {
    if (!this.sql.exec("SELECT 1 FROM visits LIMIT 1").toArray().length) return 0;
    await this.prepareRecordings(id);
    const l = this.livePart.drop(Math.floor(Date.now() / 1000), one);
    const keys = l.flatMap((v) => v.segs.map((s) => visitKey(id, v.id, s)));
    for (let i = 0; i < keys.length; i += 1000) await this.env.BUCKET.delete(keys.slice(i, i + 1000));
    if (l.length) await this.giveBack(id, l.reduce((a, v) => a + v.bytes, 0));
    return l.length;
  }

  speed(hours: number): string { return JSON.stringify(this.livePart.speedReport(hours, Math.floor(Date.now() / 1000))); }
  slowest(name: string): string { return JSON.stringify({ slow: this.livePart.slowest(name) }); }
  logs(q: string, level: number, before: number): string { return JSON.stringify({ lines: this.livePart.logReport(q, level, before, Math.floor(Date.now() / 1000)) }); }
  visits(): string { return JSON.stringify({ visits: this.livePart.visits() }); }
  async forgetVisit(id: string, visit: string) { return (await this.dropVisits(id, visit)) > 0; }
  /** All parts of a visit as one list of events. */
  async visit(id: string, visit: string): Promise<string> {
    const out: string[] = [];
    let n = 0;
    for (const s of this.livePart.segments(visit)) {
      const o = await this.env.BUCKET.get(visitKey(id, visit, s));
      if (!o) continue;
      try {
        const t = (await unpackVisit(new Uint8Array(await o.arrayBuffer()))).trim();
        if ((n += t.length) > 12_000_000) break;
        if (t.startsWith("[") && t.endsWith("]") && t.length > 2) out.push(t.slice(1, -1));
      } catch {
        // a broken part leaves a gap
      }
    }
    return "[" + out.join(",") + "]";
  }

  /** Forgets the oldest resolved group so new problems are still recorded in a full project. */
  private evict(): boolean {
    let old: Group | undefined;
    for (const g of this.known.values()) if (g.status === "resolved" && (!old || g.last_seen_at < old.last_seen_at)) old = g;
    if (!old) return false;
    this.known.delete(old.fingerprint);
    this.dirty.delete(old.fingerprint);
    this.sql.exec("DELETE FROM groups WHERE fingerprint=?", old.fingerprint);
    return true;
  }

  private remember(id: string) {
    this.pid = id;
    this.sql.exec("INSERT OR REPLACE INTO meta VALUES ('project_id',?)", id);
  }

  /** Crash reports can hold something about people, so they do not stay for ever. */
  private async forget() {
    const end = Math.floor(Date.now() / 1000) - KEEP, old = [...this.known.values()].filter((g) => g.last_seen_at < end).map((g) => g.fingerprint);
    const id = this.pid || (this.sql.exec<{ v: string }>("SELECT v FROM meta WHERE k='project_id'").toArray()[0]?.v ?? "");
    if (!old.length || !id) return;
    await this.env.BUCKET.delete(old.map((f) => sampleKey(id, f)));
    for (const f of old) {
      this.known.delete(f);
      this.dirty.delete(f);
      this.sql.exec("DELETE FROM groups WHERE fingerprint=?", f);
    }
  }

  private flush() {
    for (const g of this.dirty.values()) {
      this.sql.exec("INSERT OR REPLACE INTO groups VALUES (?,?,?,?,?,?,?,?,?,?)", g.fingerprint, g.title, g.culprit, g.environment, g.status, g.first_release, g.last_release, g.occurrences, g.first_seen_at, g.last_seen_at);
    }
    for (const [k, n] of this.buckets) {
      const [e, m] = k.split("\n");
      this.sql.exec("INSERT INTO buckets VALUES (?,?,?) ON CONFLICT DO UPDATE SET n=n+excluded.n", e, Number(m), n);
    }
    if (this.buckets.size) this.sql.exec("DELETE FROM buckets WHERE minute < ?", Math.floor(Date.now() / 1000) - 7 * 86400);
    this.dirty.clear();
    this.buckets.clear();
  }

  private guard(env: string): Guard | undefined {
    const r = this.sql.exec<{ data: string }>("SELECT data FROM guards WHERE environment=?", env).toArray()[0];
    return r && JSON.parse(r.data);
  }

  setGuard(g: Guard, secret: string) {
    this.sql.exec("INSERT OR REPLACE INTO guards VALUES (?,?)", g.environment, JSON.stringify(g));
    this.sql.exec("INSERT OR REPLACE INTO meta VALUES ('webhook_secret',?)", secret);
    this.sql.exec("DELETE FROM hits WHERE environment=?", g.environment);
    // Shipping the same version again is a deliberate act, so it may be guarded again.
    this.sql.exec("DELETE FROM rollbacks WHERE environment=? AND bad_release=?", g.environment, g.active_release);
  }

  private async evaluate(projectId: string, c: Crash, now: number) {
    const g = this.guard(c.environment);
    if (!g || normRelease(g.active_release) !== normRelease(c.release) || now > g.watch_until) return;
    this.sql.exec("DELETE FROM hits WHERE environment=? AND ts < ?", g.environment, now - g.rolling_window_sec);
    this.sql.exec("INSERT INTO hits VALUES (?,?)", g.environment, now);
    const n = this.sql.exec<{ n: number }>("SELECT count(*) AS n FROM hits WHERE environment=?", g.environment).one().n;
    if (n < g.max_new_crashes) return;
    const auto = g.on_breach === "auto_rollback" && !!g.previous_release;
    const rb = {
      id: "rb_" + crypto.randomUUID().replaceAll("-", "").slice(0, 16), environment: g.environment, bad_release: g.active_release, rollback_to: g.previous_release,
      reason: `${n} new crashes within ${g.rolling_window_sec}s`, top_fingerprint: c.fingerprint, status: auto ? "pending" : "triage", created_at: now,
    };
    const ins = this.sql.exec("INSERT OR IGNORE INTO rollbacks VALUES (?,?,?,?,?,?,?,?,?,?)", rb.id, rb.environment, rb.bad_release, rb.rollback_to, rb.reason, rb.top_fingerprint, g.webhook, rb.status, now, Date.now() + ACK_MS);
    if (ins.rowsWritten === 0) return; // already handled for this release
    this.sql.exec("DELETE FROM guards WHERE environment=?", g.environment);
    this.sql.exec("DELETE FROM hits WHERE environment=?", g.environment);
    this.flush();
    if (!auto) return void this.broadcast("guard_triage", rb);
    // A connected laptop gets 15 seconds to take over; otherwise the webhook acts on its own.
    if (this.broadcast("rollback_required", rb) === 0) await this.webhook(projectId, rb.id);
  }

  async ack(id: string, status: string): Promise<boolean> {
    if (status === "dispatched") {
      return this.sql.exec("UPDATE rollbacks SET status='dispatched' WHERE id=? AND status='pending'", id).rowsWritten > 0;
    }
    return this.sql.exec("UPDATE rollbacks SET status=? WHERE id=? AND status='dispatched'", status, id).rowsWritten > 0;
  }

  private async webhook(projectId: string, id: string) {
    const rb = this.sql.exec<any>("SELECT * FROM rollbacks WHERE id=? AND status='pending'", id).toArray()[0];
    if (!rb) return;
    let status = "failed";
    if (rb.webhook) {
      this.sql.exec("UPDATE rollbacks SET status='sending' WHERE id=?", id);
      const body = JSON.stringify({ event: "auto_rollback", rollback_id: id, project_id: projectId, environment: rb.environment, bad_release: rb.bad_release, rollback_to: rb.rollback_to, top_fingerprint: rb.top_fingerprint, reason: rb.reason, timestamp: Math.floor(Date.now() / 1000) });
      const secret = this.sql.exec<{ v: string }>("SELECT v FROM meta WHERE k='webhook_secret'").toArray()[0]?.v ?? "";
      try {
        const r = await fetch(rb.webhook, {
          method: "POST", body, redirect: "manual", signal: AbortSignal.timeout(20_000),
          headers: { "Content-Type": "application/json", "User-Agent": "Revlock-Guard/1", "X-Revlock-Event": "auto_rollback", "X-Revlock-Signature-256": "sha256=" + (await hmac(secret, body)) },
        });
        if (r.ok) status = "webhook_sent";
      } catch {
        // recorded as failed below
      }
    }
    this.sql.exec("UPDATE rollbacks SET status=? WHERE id=?", status, id);
    this.broadcast("rollback_status", { id, status });
  }

  private async schedule(soon: boolean) {
    const next = this.sql.exec<{ d: number | null }>("SELECT min(deadline) AS d FROM rollbacks WHERE status='pending'").one().d;
    let want = Math.min(soon ? Date.now() + FLUSH_MS : Infinity, next ?? Infinity);
    if (!soon) for (const g of this.known.values()) want = Math.min(want, Math.max(Date.now() + 60_000, (g.last_seen_at + KEEP + 1) * 1000));
    if (want === Infinity) return;
    const cur = await this.ctx.storage.getAlarm();
    if (cur === null || cur > want) await this.ctx.storage.setAlarm(want);
  }

  async alarm() {
    this.flush();
    const at = Math.floor(Date.now() / 1000);
    if (this.livePart.waiting) {
      this.livePart.flush(at);
      for (const s of this.livePart.slower(at)) if (this.livePart.alert("slow", s.name, s.now, s.usual, at, 6 * 3600)) this.broadcast("alert", { kind: "slow", ...s });
    }
    this.livePart.tidy(at);
    await this.forget();
    const pid = this.sql.exec<{ v: string }>("SELECT v FROM meta WHERE k='project_id'").toArray()[0]?.v ?? "";
    for (const r of this.sql.exec<{ id: string }>("SELECT id FROM rollbacks WHERE status='pending' AND deadline <= ?", Date.now()).toArray()) await this.webhook(pid, r.id);
    if (pid) await this.dropVisits(pid);
    await this.schedule(false);
    // What is kept only for some days has to go even when nothing new comes in.
    if (this.livePart.holds() && (await this.ctx.storage.getAlarm()) === null) await this.ctx.storage.setAlarm(Date.now() + 86_400_000);
  }

  async report(id: string) {
    this.flush();
    if (!this.pid) this.remember(id);
    await this.forget();
    await this.schedule(false);
    const now = Math.floor(Date.now() / 1000);
    return {
      groups: this.sql.exec("SELECT * FROM groups ORDER BY (status='resolved'), last_seen_at DESC LIMIT 200").toArray(),
      errors_last_15_min: this.sql.exec<{ n: number }>("SELECT coalesce(sum(n),0) AS n FROM buckets WHERE minute >= ?", now - 900).one().n,
      rollbacks: this.sql.exec("SELECT id,environment,bad_release,rollback_to,reason,top_fingerprint,status,created_at FROM rollbacks ORDER BY created_at DESC LIMIT 20").toArray(),
      guards: this.sql.exec<{ data: string }>("SELECT data FROM guards").toArray().map((r) => JSON.parse(r.data) as Guard).filter((g) => g.watch_until > now).map((g) => ({
        environment: g.environment, release: g.active_release, watch_until: g.watch_until, max_new_crashes: g.max_new_crashes,
        count: this.sql.exec<{ n: number }>("SELECT count(*) AS n FROM hits WHERE environment=? AND ts >= ?", g.environment, now - g.rolling_window_sec).one().n,
      })),
    };
  }

  group(fp: string) {
    this.flush();
    return this.sql.exec("SELECT * FROM groups WHERE fingerprint=?", fp).toArray()[0] ?? null;
  }

  resolve(fp: string): boolean {
    const g = this.known.get(fp);
    if (!g) return false;
    g.status = "resolved";
    this.dirty.set(fp, g);
    this.flush();
    return true;
  }

  async destroy() {
    const id = this.pid || this.sql.exec<{ v: string }>("SELECT v FROM meta WHERE k='project_id'").toArray()[0]?.v;
    if (id) {
      await this.prepareRecordings(id);
      await this.env.DB.prepare("DELETE FROM recording_usage WHERE project_id=?").bind(id).run();
    }
    this.recordingReady = undefined;
    for (const w of this.ctx.getWebSockets()) w.close(1000, "project deleted");
    this.pid = "";
    this.known.clear();
    this.dirty.clear();
    this.buckets.clear();
    await this.ctx.storage.deleteAlarm();
    await this.ctx.storage.deleteAll();
    this.schema();
    this.livePart.schema();
    this.livePart.clear();
  }

  async fetch(): Promise<Response> {
    if (this.ctx.getWebSockets().length >= 50) return new Response("too many connections", { status: 429 });
    const { 0: client, 1: server } = new WebSocketPair();
    this.ctx.acceptWebSocket(server);
    return new Response(null, { status: 101, webSocket: client });
  }

  async webSocketMessage() {}
  async webSocketClose(ws: WebSocket, code: number) {
    try {
      ws.close(code === 1005 || code === 1006 ? 1000 : code);
    } catch {
      // already closed
    }
  }

  private broadcast(event: string, data: unknown): number {
    const msg = JSON.stringify({ event, data });
    let n = 0;
    for (const w of this.ctx.getWebSockets()) {
      try {
        w.send(msg);
        n++;
      } catch {
        // gone
      }
    }
    return n;
  }
}

const visitKey = (project: string, visit: string, seg: number) => `p/${project}/visits/${visit}/${seg}`;
export const sampleKey = (project: string, fp: string) => `p/${project}/crashes/${fp}.json`;

async function hmac(secret: string, body: string): Promise<string> {
  const e = new TextEncoder();
  const k = await crypto.subtle.importKey("raw", e.encode(secret || "-"), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  return [...new Uint8Array(await crypto.subtle.sign("HMAC", k, e.encode(body)))].map((b) => b.toString(16).padStart(2, "0")).join("");
}
