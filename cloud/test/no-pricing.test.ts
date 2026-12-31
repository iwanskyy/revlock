import { readFileSync } from "node:fs";
import { DatabaseSync } from "node:sqlite";
import { runInNewContext } from "node:vm";
import { describe, expect, it, vi } from "vitest";

vi.mock("cloudflare:workers", () => ({ DurableObject: class {} }));
import worker from "../src/index";

describe("after the paid plans were dropped", () => {
  it("takes no more email addresses", async () => {
    const prepare = vi.fn();
    const env = { DB: { prepare }, CREATE_LIMIT: { limit: async () => ({ success: true }) }, API_LIMIT: { limit: async () => ({ success: true }) } };
    const r = await worker.fetch(new Request("https://example.test/api/v1/waitlist", { method: "POST", body: JSON.stringify({ email: "a@example.test" }) }) as never, env as never, {} as never);
    expect(r.status).toBeGreaterThanOrEqual(400);
    expect(r.status).toBeLessThan(500);
    expect(prepare.mock.calls.filter(([sql]) => /waitlist/.test(sql))).toEqual([]);
  });

  it("still clears addresses left before, on their old date", async () => {
    const db = new DatabaseSync(":memory:");
    db.exec(readFileSync(new URL("../schema.sql", import.meta.url), "utf8"));
    const now = Math.floor(Date.now() / 1000), add = db.prepare("INSERT INTO waitlist (email,plan,created_at) VALUES (?,'pro',?)");
    add.run("old@example.test", now - 731 * 86400);
    add.run("new@example.test", now - 10);
    const bound = (sql: string, args: unknown[] = []) => ({
      bind: (...v: unknown[]) => bound(sql, v), first: async () => db.prepare(sql).get(...(args as never[])), run: async () => db.prepare(sql).run(...(args as never[])),
    });
    const DB = { prepare: (sql: string) => bound(sql), batch: async (all: { run(): unknown }[]) => { for (const x of all) await x.run(); } };
    await worker.scheduled!({} as never, { DB } as never, {} as never);
    expect(db.prepare("SELECT email FROM waitlist").all().map((x) => x.email)).toEqual(["new@example.test"]);
  });

  it("keeps the copy buttons working on every page", async () => {
    const button = { textContent: "Copy", dataset: { copy: "hello" }, onclick: async () => {} }, writeText = vi.fn();
    runInNewContext(readFileSync(new URL("../site/site.js", import.meta.url), "utf8"), {
      document: { documentElement: { lang: "pl" }, querySelectorAll: () => [button] }, navigator: { clipboard: { writeText } }, setTimeout: () => 0,
    });
    await button.onclick();
    expect(writeText).toHaveBeenCalledWith("hello");
    expect(button.textContent).toBe("Skopiowane");
  });
});
