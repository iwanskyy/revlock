import { DatabaseSync } from "node:sqlite";
import { vi } from "vitest";
import { Project } from "../src/project";

/** Real local SQLite with only the Durable Object transport/lifecycle doubled. */
export function projectFixture(db?: unknown) {
  const sqlite = new DatabaseSync(":memory:");
  let alarm: number | null = null;
  const sockets: { send: ReturnType<typeof vi.fn> }[] = [];
  const sql = {
    exec(query: string, ...args: any[]) {
      if (!args.length && query.split(";").filter((s) => s.trim()).length > 1) {
        sqlite.exec(query);
        return cursor([], 0);
      }
      const statement = sqlite.prepare(query);
      if (statement.columns().length) return cursor(statement.all(...args), 0);
      return cursor([], Number(statement.run(...args).changes));
    },
  };
  const ctx = {
    storage: {
      sql,
      getAlarm: async () => alarm,
      setAlarm: async (at: number) => { alarm = at; },
      deleteAlarm: async () => { alarm = null; },
      deleteAll: async () => {},
    },
    setWebSocketAutoResponse() {},
    getWebSockets: () => sockets,
  };
  const env = {
    DB: db,
    BUCKET: { put: vi.fn(async () => ({})), get: vi.fn(), delete: vi.fn(async () => {}) },
  };
  vi.stubGlobal("WebSocketRequestResponsePair", class {});
  const restart = () => new Project(ctx as any, env as any);
  return { project: restart(), restart, sqlite, env, sockets, close: () => sqlite.close() };
}

function cursor(rows: any[], rowsWritten: number) {
  return { toArray: () => rows, one: () => rows[0], rowsWritten, [Symbol.iterator]: () => rows[Symbol.iterator]() };
}
