import { DatabaseSync } from "node:sqlite";
import { readFileSync } from "node:fs";
import { URL as NodeURL } from "node:url";
import { vi } from "vitest";
import worker from "../src/index";
import { sha256 } from "../src/sentry";
import { recordingSchema } from "../src/recordings";

export const ID = "123456789012345";
export const TOKEN = "rlt_test-owner";
export const DSN_KEY = "test-dsn-key";
export const HASH = "a".repeat(64);
export const MB = 1 << 20;

// Real SQLite executes the production schema and queries; only the asynchronous
// D1 transport is adapted. This is not an emulator of D1 transactions/concurrency.
export class Database {
  sqlite = new DatabaseSync(":memory:");
  constructor() {
    this.sqlite.exec(readFileSync(new NodeURL("../schema.sql", import.meta.url), "utf8"));
  }
  prepare(sql: string) {
    const statement = this.sqlite.prepare(sql);
    // SQLite's ?1 parameters map to D1's positional bind values.
    statement.setAllowBareNamedParameters(true);
    const make = (values: any[] = []) => {
      const args = /\?\d/.test(sql)
        ? [Object.fromEntries(values.map((value, i) => [String(i + 1), value]))]
        : values;
      return {
        bind: (...next: any[]) => make(next),
        first: async () => statement.get(...args) ?? null,
        run: async () => ({ meta: { changes: Number(statement.run(...args).changes) } }),
      };
    };
    return make();
  }
  async batch(statements: any[]) {
    this.sqlite.exec("BEGIN");
    try {
      const result = await Promise.all(statements.map((statement) => statement.run()));
      this.sqlite.exec("COMMIT");
      return result;
    } catch (error) {
      this.sqlite.exec("ROLLBACK");
      throw error;
    }
  }
  close() { this.sqlite.close(); }
}

export function fixture() {
  const db = new Database();
  const objects = new Map<string, { data: Uint8Array; etag: string }>();
  let generation = 0;
  const object = (key: string) => {
    const stored = objects.get(key);
    return stored && {
      key, size: stored.data.byteLength, httpEtag: `"${stored.etag}"`,
      body: new Blob([stored.data.slice().buffer]).stream(),
      json: async () => JSON.parse(new TextDecoder().decode(stored.data)),
    };
  };
  const bucket = {
    get: vi.fn(async (key: string) => object(key) ?? null),
    head: vi.fn(async (key: string) => object(key) ?? null),
    put: vi.fn(async (key: string, body: any, options: any) => {
      const previous = objects.get(key);
      const condition = options?.onlyIf;
      if (condition?.etagDoesNotMatch === "*" && previous) return null;
      if (condition?.etagMatches && previous?.etag !== condition.etagMatches) return null;
      const data = new Uint8Array(await new Response(body).arrayBuffer());
      objects.set(key, { data, etag: String(++generation) });
      return object(key)!;
    }),
    delete: vi.fn(async (keys: string | string[]) => {
      for (const key of [keys].flat()) objects.delete(key);
    }),
    list: vi.fn(async ({ prefix }: { prefix: string }) => ({
      objects: [...objects.keys()].filter((key) => key.startsWith(prefix)).map((key) => ({ key })),
      truncated: false,
    })),
  };
  const stub = {
    prepareRecordings: vi.fn(async (_id: string) => { db.sqlite.exec(recordingSchema); }),
    ingest: vi.fn(async (_id: string, _crashes: unknown[]): Promise<{ retryAfter?: number }> => ({})),
    live: vi.fn(async (_id: string, _load: unknown) => 0),
    destroy: vi.fn(async () => {}),
    call: vi.fn(async () => ({ text: "ok" })),
  };
  const limiter = () => ({ limit: vi.fn(async () => ({ success: true })) });
  const env = {
    DB: db, BUCKET: bucket,
    PROJECT: { idFromName: vi.fn((id) => id), get: vi.fn(() => stub) },
    RELAY: { idFromName: vi.fn((id) => id), get: vi.fn(() => stub) },
    API_LIMIT: limiter(), CREATE_LIMIT: limiter(), INGEST_LIMIT: limiter(),
    ASSETS: { fetch: vi.fn(async () => new Response("not found", { status: 404 })) },
  };
  return {
    db, bucket, stub, env, objects,
    async project(id = ID, token = TOKEN) {
      await db.prepare("INSERT INTO projects VALUES (?,?,?,?,?,?,?)")
        .bind(id, await sha256(token), DSN_KEY, "webhook-test", 0, 250 * MB, 1).run();
    },
    async request(path: string, init: RequestInit = {}, token: string | null = TOKEN) {
      const headers = new Headers(init.headers);
      if (token !== null) headers.set("Authorization", `Bearer ${token}`);
      const request = new Request(`https://revlock.test${path}`, { ...init, headers });
      return worker.fetch(request as Parameters<typeof worker.fetch>[0], env as any, {} as any);
    },
    close: () => db.close(),
  };
}

export const projectPath = (path = "") => `/api/v1/p/${ID}${path}`;
