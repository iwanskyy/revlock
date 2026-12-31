import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("cloudflare:workers", () => ({ DurableObject: class {} }));
import { fixture, HASH, ID, MB, projectPath } from "./helpers";
import { TOTAL_QUOTA } from "../src/live";

describe("encrypted storage limits and compare-and-swap", () => {
  let f: ReturnType<typeof fixture>;
  const path = "/store/bundles/" + HASH;
  const key = `p/${ID}/store/bundles/${HASH}`;
  const manifest = `p/${ID}/store/manifest`;
  beforeEach(async () => { f = fixture(); await f.project(); });
  afterEach(() => f.close());
  const put = (suffix: string, headers: Record<string, string> = {}, body = "data") =>
    f.request(projectPath(suffix), { method: "PUT", headers: { "Content-Length": String(body.length), ...headers }, body });
  const usage = async () => (await f.db.prepare("SELECT bytes FROM projects WHERE id=?").bind(ID).first() as any).bytes;

  it.each(["", "/unknown", "/bundles/short", "/bundles/" + "A".repeat(64), "/artifacts/" + HASH + "/extra", "/%2e%2e%2fsecret"])(
    "rejects an invalid storage path: %s", async (suffix) => {
      expect((await put("/store" + suffix)).status).toBe(400);
      expect(f.bucket.put).not.toHaveBeenCalled();
    },
  );

  it.each(["bundles", "attestations", "artifacts"])("stores immutable %s and accounts for bytes", async (kind) => {
    const response = await put(`/store/${kind}/${HASH}`);
    expect(response.status).toBe(201);
    expect(response.headers.get("ETag")).toBe('"1"');
    expect(await usage()).toBe(4);
    const get = await f.request(projectPath(`/store/${kind}/${HASH}`));
    expect(await get.text()).toBe("data");
    expect(get.headers.get("Content-Type")).toBe("application/octet-stream");
    expect(get.headers.get("Cache-Control")).toBe("no-store, no-transform");
  });

  it("serves metadata without a body for HEAD", async () => {
    await put(path);
    const response = await f.request(projectPath(path), { method: "HEAD" });
    expect(response.status).toBe(200);
    expect(response.headers.get("Content-Length")).toBe("4");
    expect(response.headers.get("ETag")).toBe('"1"');
    expect(await response.text()).toBe("");
  });

  it("returns 404 for a missing object", async () => {
    expect((await f.request(projectPath(path))).status).toBe(404);
  });

  it.each([null, "0", "-1", "1.5", "NaN"])("requires a positive integer Content-Length: %s", async (length) => {
    const headers: Record<string, string> = {};
    if (length !== null) headers["Content-Length"] = length;
    expect((await f.request(projectPath(path), { method: "PUT", headers, body: "data" })).status).toBe(411);
    expect(f.bucket.put).not.toHaveBeenCalled();
    expect(await usage()).toBe(0);
  });

  it("rejects oversized objects before reading their bodies", async () => {
    expect((await put(path, { "Content-Length": String(95 * MB + 1) })).status).toBe(413);
    expect(f.bucket.put).not.toHaveBeenCalled();
    expect(await usage()).toBe(0);
  });

  it("does not overwrite an existing immutable object or count it twice", async () => {
    await put(path);
    expect((await put(path, {}, "changed")).status).toBe(412);
    expect(await usage()).toBe(4);
    expect(await (await f.request(projectPath(path))).text()).toBe("data");
  });

  it("rejects an upload above the project quota without reserving bytes", async () => {
    await f.db.prepare("UPDATE projects SET bytes=quota-3 WHERE id=?").bind(ID).run();
    expect((await put(path)).status).toBe(413);
    expect(await usage()).toBe(250 * MB - 3);
    expect(f.bucket.put).not.toHaveBeenCalled();
  });

  it("accepts an upload exactly at the project quota", async () => {
    await f.db.prepare("UPDATE projects SET bytes=quota-4 WHERE id=?").bind(ID).run();
    expect((await put(path)).status).toBe(201);
    expect(await usage()).toBe(250 * MB);
  });

  it("enforces total hosted storage across projects", async () => {
    await f.project("999999999999999", "rlt_other");
    await f.db.prepare("UPDATE projects SET bytes=? WHERE id=?").bind(TOTAL_QUOTA - 3, "999999999999999").run();
    expect((await put(path)).status).toBe(413);
    expect(await usage()).toBe(0);
    expect(f.bucket.put).not.toHaveBeenCalled();
  });

  it("accepts an upload exactly at the global quota", async () => {
    await f.project("999999999999999", "rlt_other");
    await f.db.prepare("UPDATE projects SET bytes=? WHERE id=?").bind(TOTAL_QUOTA - 4, "999999999999999").run();
    expect((await put(path)).status).toBe(201);
    expect(await usage()).toBe(4);
  });

  it("releases the reservation when R2 rejects a competing upload", async () => {
    f.bucket.put.mockResolvedValueOnce(null as any);
    expect((await put(path)).status).toBe(412);
    expect(await usage()).toBe(0);
    expect(f.bucket.put).toHaveBeenCalledWith(key, expect.anything(), { onlyIf: { etagDoesNotMatch: "*" } });
  });

  it("releases the reservation even when R2 throws", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      f.bucket.put.mockRejectedValueOnce(new Error("simulated R2 failure"));
      expect((await put(path)).status).toBe(500);
      expect(await usage()).toBe(0);
    } finally { error.mockRestore(); }
  });

  it("deletes idempotently and does not make usage negative", async () => {
    await put(path);
    expect((await f.request(projectPath(path), { method: "DELETE" })).status).toBe(204);
    expect(f.objects.has(key)).toBe(false);
    expect(await usage()).toBe(0);
    expect((await f.request(projectPath(path), { method: "DELETE" })).status).toBe(204);
    expect(await usage()).toBe(0);
  });

  it("requires a manifest precondition and enforces the 2 MB limit", async () => {
    expect((await put("/store/manifest")).status).toBe(428);
    expect((await put("/store/manifest", { "Content-Length": String(2 * MB + 1), "If-None-Match": "*" })).status).toBe(413);
    expect(f.bucket.put).not.toHaveBeenCalled();
  });

  it("creates a manifest only if absent, then updates only the matching ETag", async () => {
    const first = await put("/store/manifest", { "If-None-Match": "*" });
    expect(first.status).toBe(200);
    expect((await put("/store/manifest", { "If-None-Match": "*" }, "stale")).status).toBe(412);
    const updated = await put("/store/manifest", { "If-Match": first.headers.get("ETag")! }, "next");
    expect(updated.status).toBe(200);
    expect(updated.headers.get("ETag")).not.toBe(first.headers.get("ETag"));
    expect((await put("/store/manifest", { "If-Match": first.headers.get("ETag")! }, "stale")).status).toBe(412);
    expect(new TextDecoder().decode(f.objects.get(manifest)!.data)).toBe("next");
  });

  it("does not permit manifest deletion", async () => {
    await put("/store/manifest", { "If-None-Match": "*" });
    expect((await f.request(projectPath("/store/manifest"), { method: "DELETE" })).status).toBe(400);
    expect(f.objects.has(manifest)).toBe(true);
  });
});
