import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("cloudflare:workers", () => ({ DurableObject: class {} }));
import { DSN_KEY, fixture, MB } from "./helpers";

// The worker caches DSNs by project id. Distinct ids keep tests independent
// without reaching into private production state.
let sequence = 0;
describe("Sentry-compatible crash ingest HTTP boundary", () => {
  let f: ReturnType<typeof fixture>, id: string;
  beforeEach(async () => { f = fixture(); id = String(800000000000000 + ++sequence); await f.project(id); });
  afterEach(() => f.close());
  const event = { event_id: "fixture-event", level: "error", message: "fixture failure", release: "v1" };
  const send = (body: string, suffix = `/store/?sentry_key=${DSN_KEY}`, headers: Record<string, string> = {}) =>
    f.request(`/api/${id}${suffix}`, { method: "POST", body, headers }, null);

  it("handles CORS preflight without touching the database", async () => {
    const prepare = vi.spyOn(f.db, "prepare");
    const response = await f.request(`/api/${id}/envelope/`, { method: "OPTIONS" }, null);
    expect(response.status).toBe(204);
    expect(response.headers.get("Access-Control-Allow-Origin")).toBe("*");
    expect(prepare).not.toHaveBeenCalled();
  });

  it("rejects methods other than POST", async () => {
    expect((await f.request(`/api/${id}/store/`, {}, null)).status).toBe(405);
  });

  it.each(["", "?sentry_key=wrong"])("requires the project's DSN key: %s", async (query) => {
    const response = await send(JSON.stringify(event), `/store/${query}`);
    expect(response.status).toBe(403);
    expect(response.headers.get("Access-Control-Allow-Origin")).toBe("*");
    expect(f.stub.ingest).not.toHaveBeenCalled();
  });

  it("accepts legacy store events and passes normalized crashes to the project", async () => {
    const response = await send(JSON.stringify(event));
    expect(response.status).toBe(200);
    expect(await response.json()).toEqual({ id: event.event_id });
    expect(f.stub.ingest).toHaveBeenCalledWith(id, [expect.objectContaining({
      release: "v1", title: event.message, fingerprint: expect.stringMatching(/^[0-9a-f]{64}$/),
    })]);
    expect(f.env.PROJECT.idFromName).toHaveBeenCalledWith(id);
  });

  it("accepts the Sentry authentication header", async () => {
    expect((await send(JSON.stringify(event), "/store/", { "X-Sentry-Auth": `Sentry sentry_version=7, sentry_key=${DSN_KEY}` })).status).toBe(200);
  });

  it("accepts gzip-compressed legacy crash events", async () => {
    const compressed = new Blob([JSON.stringify(event)]).stream().pipeThrough(new CompressionStream("gzip"));
    const body = await new Response(compressed).arrayBuffer();
    const response = await f.request(`/api/${id}/store/?sentry_key=${DSN_KEY}`, {
      method: "POST", headers: { "Content-Encoding": "gzip" }, body,
    }, null);
    expect(response.status).toBe(200);
    expect(f.stub.ingest).toHaveBeenCalledOnce();
  });

  it("extracts only crash events from an envelope and skips malformed event items", async () => {
    const body = [
      "{}", '{"type":"event"}', "{broken",
      '{"type":"event"}', JSON.stringify({ level: "info", message: "not a crash" }),
      '{"type":"event"}', JSON.stringify(event),
    ].join("\n") + "\n";
    expect((await send(body, `/envelope/?sentry_key=${DSN_KEY}`)).status).toBe(200);
    expect(f.stub.ingest).toHaveBeenCalledTimes(1);
    expect(f.stub.ingest.mock.calls[0][1]).toHaveLength(1);
  });

  it("does not ingest ordinary messages as crashes", async () => {
    expect((await send(JSON.stringify({ level: "info", message: "hello" }))).status).toBe(200);
    expect(f.stub.ingest).not.toHaveBeenCalled();
  });

  it.each(["{broken", ""])("rejects unreadable legacy events", async (body) => {
    expect((await send(body)).status).toBe(400);
    expect(f.stub.ingest).not.toHaveBeenCalled();
  });

  it("enforces the legacy body limit", async () => {
    expect((await send("x".repeat(2 * MB + 1))).status).toBe(413);
    expect(f.stub.ingest).not.toHaveBeenCalled();
  });

  it("enforces the envelope body limit", async () => {
    expect((await send("x".repeat(5 * MB + 1), `/envelope/?sentry_key=${DSN_KEY}`)).status).toBe(413);
  });

  it("rejects unsupported body encodings", async () => {
    expect((await send(JSON.stringify(event), undefined, { "Content-Encoding": "br" })).status).toBe(400);
  });

  it("rate limits uncached DSN lookups before accessing D1", async () => {
    f.env.API_LIMIT.limit.mockResolvedValueOnce({ success: false });
    const prepare = vi.spyOn(f.db, "prepare");
    const response = await send(JSON.stringify(event));
    expect(response.status).toBe(429);
    expect(response.headers.get("Retry-After")).toBe("60");
    expect(prepare).not.toHaveBeenCalled();
  });

  it("rate limits authenticated ingestion before dispatching a crash", async () => {
    f.env.INGEST_LIMIT.limit.mockResolvedValueOnce({ success: false });
    const response = await send(JSON.stringify(event));
    expect(response.status).toBe(429);
    expect(response.headers.get("Retry-After")).toBe("60");
    expect(f.stub.ingest).not.toHaveBeenCalled();
  });

  it("propagates project backpressure and CORS headers", async () => {
    f.stub.ingest.mockResolvedValueOnce({ retryAfter: 17 });
    const response = await send(JSON.stringify(event));
    expect(response.status).toBe(429);
    expect(response.headers.get("Retry-After")).toBe("17");
    expect(response.headers.get("Access-Control-Allow-Origin")).toBe("*");
  });

  it("routes envelope performance data to live ingestion, not crash ingestion", async () => {
    const transaction = { type: "transaction", transaction: "GET /fixture", start_timestamp: 1, timestamp: 1.2 };
    const body = `{}\n{"type":"transaction"}\n${JSON.stringify(transaction)}\n`;
    expect((await send(body, `/envelope/?sentry_key=${DSN_KEY}`)).status).toBe(200);
    expect(f.stub.ingest).not.toHaveBeenCalled();
    expect(f.stub.live).toHaveBeenCalledWith(id, expect.objectContaining({
      took: [expect.objectContaining({ name: "GET /fixture" })],
    }));
  });
});
