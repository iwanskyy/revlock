import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("cloudflare:workers", () => ({ DurableObject: class {} }));
import { fixture, ID, TOKEN, projectPath } from "./helpers";
import { sha256 } from "../src/sentry";

describe("project access and viewer keys", () => {
  let f: ReturnType<typeof fixture>;
  beforeEach(async () => { f = fixture(); await f.project(); });
  afterEach(() => f.close());

  it.each([null, "", "rlt_wrong", "rlv_unknown"])("rejects an unrecognized token: %s", async (token) => {
    expect((await f.request(projectPath(), {}, token)).status).toBe(401);
    expect(f.env.PROJECT.get).not.toHaveBeenCalled();
  });

  it("does not reveal whether a project exists", async () => {
    const missing = await f.request("/api/v1/p/999999999999999");
    const wrong = await f.request(projectPath(), {}, "rlt_wrong");
    expect(missing.status).toBe(401);
    expect(await missing.json()).toEqual(await wrong.json());
  });

  it("returns project usage only to the owner", async () => {
    const response = await f.request(projectPath());
    expect(response.status).toBe(200);
    expect(await response.json()).toEqual({ id: ID, bytes: 0, quota: 250 * (1 << 20) });
    expect(response.headers.get("Cache-Control")).toBe("no-store");
  });

  it("limits unauthorized guesses before a database lookup", async () => {
    f.env.API_LIMIT.limit.mockResolvedValueOnce({ success: false });
    const prepare = vi.spyOn(f.db, "prepare");
    expect((await f.request(projectPath())).status).toBe(429);
    expect(prepare).not.toHaveBeenCalled();
  });

  it("applies the shared project limiter after authenticating", async () => {
    f.env.API_LIMIT.limit.mockResolvedValueOnce({ success: true }).mockResolvedValueOnce({ success: false });
    expect((await f.request(projectPath())).status).toBe(429);
    expect(f.env.API_LIMIT.limit).toHaveBeenNthCalledWith(2, { key: ID });
  });

  async function viewer() {
    const response = await f.request(projectPath("/viewer"), { method: "POST" });
    expect(response.status).toBe(200);
    return (await response.json() as any).token as string;
  }

  it("issues a stable viewer key, stores only its hash, and allows reads", async () => {
    const key = await viewer();
    expect(key).toMatch(/^rlv_[0-9a-f]{64}$/);
    expect(await viewer()).toBe(key);
    expect(await f.db.prepare("SELECT token_hash FROM viewers WHERE project_id=?").bind(ID).first())
      .toEqual({ token_hash: await sha256(key) });
    expect((await f.request(projectPath(), {}, key)).status).toBe(200);
    expect((await f.request(projectPath("/store/manifest"), {}, key)).status).toBe(404);
  });

  it.each([
    ["POST", "/viewer"], ["POST", "/token"], ["DELETE", ""],
    ["PUT", "/store/manifest"], ["DELETE", "/store/bundles/" + "a".repeat(64)],
    ["POST", "/guard"], ["POST", "/rollback/test"],
    ["POST", "/crashes/test/resolve"], ["DELETE", "/live/visits/" + "a".repeat(32)],
  ])("blocks viewer mutation: %s %s", async (method, path) => {
    const key = await viewer();
    expect((await f.request(projectPath(path), { method, body: "{}" }, key)).status).toBe(403);
    expect(f.bucket.put).not.toHaveBeenCalled();
    expect(f.stub.destroy).not.toHaveBeenCalled();
  });

  it("does not accept a viewer key for another project", async () => {
    const key = await viewer();
    await f.project("999999999999999", "rlt_other");
    expect((await f.request("/api/v1/p/999999999999999", {}, key)).status).toBe(401);
  });

  it("rotates the owner token and revokes existing viewers", async () => {
    const key = await viewer();
    const next = "rlt_replacement";
    expect((await f.request(projectPath("/token"), {
      method: "POST", body: JSON.stringify({ hash: await sha256(next) }),
    })).status).toBe(200);
    expect((await f.request(projectPath(), {}, TOKEN)).status).toBe(401);
    expect((await f.request(projectPath(), {}, key)).status).toBe(401);
    expect((await f.request(projectPath(), {}, next)).status).toBe(200);
  });

  it.each(["", "not-a-hash", "A".repeat(64)])("rejects invalid replacement hash %s", async (hash) => {
    expect((await f.request(projectPath("/token"), { method: "POST", body: JSON.stringify({ hash }) })).status).toBe(400);
    expect((await f.request(projectPath())).status).toBe(200);
  });

  it("creates a project with hashed ownership and a usable DSN", async () => {
    const response = await f.request("/api/v1/projects", { method: "POST" }, null);
    expect(response.status).toBe(201);
    const created = await response.json() as any;
    expect(created.project_id).toMatch(/^\d{10,16}$/);
    expect(created.token).toMatch(/^rlt_[0-9a-f]{64}$/);
    const row = await f.db.prepare("SELECT token_hash,sentry_key FROM projects WHERE id=?").bind(created.project_id).first() as any;
    expect(row.token_hash).toBe(await sha256(created.token));
    expect(created.dsn).toBe(`https://${row.sentry_key}@revlock.test/${created.project_id}`);
    expect((await f.request(`/api/v1/p/${created.project_id}`, {}, created.token)).status).toBe(200);
  });

  it("rate limits creation before querying the database", async () => {
    f.env.CREATE_LIMIT.limit.mockResolvedValueOnce({ success: false });
    const prepare = vi.spyOn(f.db, "prepare");
    expect((await f.request("/api/v1/projects", { method: "POST" }, null)).status).toBe(429);
    expect(prepare).not.toHaveBeenCalled();
  });

  it("refuses new projects when the beta project count is full", async () => {
    f.db.sqlite.exec(`
      WITH RECURSIVE numbers(n) AS (
        SELECT 1 UNION ALL SELECT n+1 FROM numbers WHERE n<4999
      )
      INSERT INTO projects
        SELECT 'fixture-'||n,'hash','dsn','secret',0,262144000,1 FROM numbers
    `);
    expect((await f.request("/api/v1/projects", { method: "POST" }, null)).status).toBe(503);
    expect(await f.db.prepare("SELECT count(*) AS n FROM projects").first()).toEqual({ n: 5000 });
  });

  it("refuses new projects when total storage is full", async () => {
    await f.db.prepare("UPDATE projects SET bytes=? WHERE id=?").bind(9000 * (1 << 20), ID).run();
    expect((await f.request("/api/v1/projects", { method: "POST" }, null)).status).toBe(503);
  });

  it("deletes project ownership, viewers and only that project's stored objects", async () => {
    const key = await viewer();
    f.objects.set(`p/${ID}/store/manifest`, { data: new Uint8Array([1]), etag: "fixture" });
    f.objects.set("p/other/store/manifest", { data: new Uint8Array([2]), etag: "other" });
    expect((await f.request(projectPath(), { method: "DELETE" })).status).toBe(200);
    expect(f.stub.destroy).toHaveBeenCalledOnce();
    expect(f.objects.has(`p/${ID}/store/manifest`)).toBe(false);
    expect(f.objects.has("p/other/store/manifest")).toBe(true);
    expect((await f.request(projectPath())).status).toBe(401);
    expect((await f.request(projectPath(), {}, key)).status).toBe(401);
    expect(await f.db.prepare("SELECT count(*) AS n FROM viewers").first()).toEqual({ n: 0 });
  });
});
