import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("cloudflare:workers", () => ({ DurableObject: class {} }));
import { fixture } from "./helpers";
import { sha256 } from "../src/sentry";

describe("browser chat sign-in", () => {
  let f: ReturnType<typeof fixture>;
  const callback = "https://chatgpt.com/connector/callback";
  const verifier = "test-verifier-".repeat(4);
  let clientId: string, challenge: string;
  const now = () => Math.floor(Date.now() / 1000);
  beforeEach(async () => {
    f = fixture();
    challenge = Buffer.from(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier))).toString("base64url");
    const response = await f.request("/oauth/register", {
      method: "POST", body: JSON.stringify({ client_name: "Fixture Chat", redirect_uris: [callback] }),
    }, null);
    clientId = (await response.json() as any).client_id;
  });
  afterEach(() => f.close());

  const params = (extra: Record<string, string> = {}) => new URLSearchParams({
    client_id: clientId, redirect_uri: callback, response_type: "code",
    code_challenge: challenge, code_challenge_method: "S256", state: "state-fixture", ...extra,
  });
  const form = (path: string, values: URLSearchParams) => f.request(path, {
    method: "POST", headers: { "Content-Type": "application/x-www-form-urlencoded" }, body: values.toString(),
  }, null);
  async function pair(extra: Record<string, string> = {}) {
    await f.db.prepare("INSERT INTO pair_codes VALUES (?,?,?)").bind(await sha256("ABCD2345"), "link-fixture", now() + 60).run();
    return form("/oauth/authorize", params({ pair: "ABCD-2345", ...extra }));
  }
  const exchange = (code: string, extra: Record<string, string> = {}) => form("/oauth/token", new URLSearchParams({
    grant_type: "authorization_code", code, code_verifier: verifier, redirect_uri: callback, ...extra,
  }));
  async function signIn() {
    const redirect = await pair();
    expect(redirect.status).toBe(302);
    const location = new URL(redirect.headers.get("Location")!);
    expect(location.origin + location.pathname).toBe(callback);
    expect(location.searchParams.get("state")).toBe("state-fixture");
    expect(location.searchParams.get("iss")).toBe("https://revlock.test");
    return location.searchParams.get("code")!;
  }

  it.each([
    "http://example.test/callback", "https://example.test/callback#fragment",
    "https://user:password@example.test/callback", "javascript:alert(1)",
  ])("rejects unsafe registration callback %s", async (uri) => {
    const response = await f.request("/oauth/register", {
      method: "POST", body: JSON.stringify({ redirect_uris: [uri] }),
    }, null);
    expect(response.status).toBe(400);
    expect(await response.json()).toMatchObject({ error: "invalid_redirect_uri" });
  });

  it("accepts loopback callback registration for local clients", async () => {
    const response = await f.request("/oauth/register", {
      method: "POST", body: JSON.stringify({ redirect_uris: ["http://127.0.0.1:1234/callback"] }),
    }, null);
    expect(response.status).toBe(201);
  });

  it("does not redirect authorization to an unregistered destination", async () => {
    const response = await f.request("/oauth/authorize?" + params({ redirect_uri: "https://other.test/callback" }), {}, null);
    expect(response.status).toBe(400);
    expect(response.headers.has("Location")).toBe(false);
    expect(await f.db.prepare("SELECT count(*) AS n FROM grants").first()).toEqual({ n: 0 });
  });

  it.each([
    { code_challenge_method: "plain" }, { code_challenge: "short" },
  ] as Record<string, string>[])("requires S256 PKCE before showing the pairing form", async (extra) => {
    const response = await f.request("/oauth/authorize?" + params(extra), {}, null);
    expect(response.status).toBe(302);
    expect(new URL(response.headers.get("Location")!).searchParams.get("error")).toBe("invalid_request");
  });

  it("rejects authorization for an unrelated resource", async () => {
    const response = await f.request("/oauth/authorize?" + params({ resource: "https://other.test/mcp" }), {}, null);
    expect(new URL(response.headers.get("Location")!).searchParams.get("error")).toBe("invalid_target");
  });

  it("serves a non-cacheable, unframeable pairing form without CORS", async () => {
    const response = await f.request("/oauth/authorize?" + params(), {}, null);
    expect(response.status).toBe(200);
    expect(response.headers.get("Cache-Control")).toBe("no-store");
    expect(response.headers.get("X-Frame-Options")).toBe("DENY");
    expect(response.headers.get("Content-Security-Policy")).toContain("frame-ancestors 'none'");
    expect(response.headers.has("Access-Control-Allow-Origin")).toBe(false);
  });

  it("consumes the pairing code once and issues a short-lived authorization code", async () => {
    const code = await signIn();
    expect(code).toMatch(/^rlc_[0-9a-f]{64}$/);
    expect(await f.db.prepare("SELECT count(*) AS n FROM pair_codes").first()).toEqual({ n: 0 });
    const grant = await f.db.prepare("SELECT code_hash,code_expires,challenge,redirect_uri FROM grants").first() as any;
    expect(grant).toMatchObject({ code_hash: await sha256(code), challenge, redirect_uri: callback });
    expect(grant.code_expires).toBeGreaterThan(now());
    expect((await form("/oauth/authorize", params({ pair: "ABCD2345" }))).status).toBe(400);
  });

  it("rejects an expired pairing code without issuing a grant", async () => {
    await f.db.prepare("INSERT INTO pair_codes VALUES (?,?,?)").bind(await sha256("ABCD2345"), "link-fixture", now() - 1).run();
    expect((await form("/oauth/authorize", params({ pair: "ABCD2345" }))).status).toBe(400);
    expect(await f.db.prepare("SELECT count(*) AS n FROM grants").first()).toEqual({ n: 0 });
  });

  it("rate limits pairing attempts before consuming their code", async () => {
    f.env.CREATE_LIMIT.limit.mockResolvedValueOnce({ success: false });
    expect((await pair()).status).toBe(400);
    expect(await f.db.prepare("SELECT count(*) AS n FROM pair_codes").first()).toEqual({ n: 1 });
  });

  it("exchanges a valid authorization code once, stores only token hashes, and authenticates MCP", async () => {
    const code = await signIn();
    const response = await exchange(code);
    expect(response.status).toBe(200);
    const tokens = await response.json() as any;
    expect(tokens).toMatchObject({ token_type: "Bearer", expires_in: 3600, scope: "projects" });
    expect(tokens.access_token).toMatch(/^rla_[0-9a-f]{64}$/);
    expect(tokens.refresh_token).toMatch(/^rlr_[0-9a-f]{64}$/);
    expect(await f.db.prepare("SELECT code_hash,access_hash,refresh_hash FROM grants").first()).toEqual({
      code_hash: null, access_hash: await sha256(tokens.access_token), refresh_hash: await sha256(tokens.refresh_token),
    });
    expect((await exchange(code)).status).toBe(400);
    const ping = await f.request("/mcp", { method: "POST", body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "ping" }) }, tokens.access_token);
    expect(ping.status).toBe(200);
    expect(await ping.json()).toEqual({ jsonrpc: "2.0", id: 1, result: {} });
  });

  it.each([
    { code_verifier: "wrong" }, { redirect_uri: "https://other.test/callback" },
  ] as Record<string, string>[])("rejects an invalid code exchange and removes the grant", async (extra) => {
    const code = await signIn();
    expect((await exchange(code, extra)).status).toBe(400);
    expect(await f.db.prepare("SELECT count(*) AS n FROM grants").first()).toEqual({ n: 0 });
    expect((await exchange(code)).status).toBe(400);
  });

  it("rejects an expired authorization code", async () => {
    const code = await signIn();
    await f.db.prepare("UPDATE grants SET code_expires=?").bind(now() - 1).run();
    expect((await exchange(code)).status).toBe(400);
  });

  it("rotates refresh tokens and tolerates retry with the immediately preceding token", async () => {
    const tokens = await (await exchange(await signIn())).json() as any;
    const refresh = (token: string) => form("/oauth/token", new URLSearchParams({ grant_type: "refresh_token", refresh_token: token }));
    const rotated = await (await refresh(tokens.refresh_token)).json() as any;
    expect(rotated.refresh_token).toMatch(/^rlr_[0-9a-f]{64}$/);
    expect(rotated.refresh_token).not.toBe(tokens.refresh_token);
    expect((await refresh(tokens.refresh_token)).status).toBe(200);
    expect((await refresh("rlr_unknown")).status).toBe(400);
  });

  it("requires sign-in again after 180 days of inactivity", async () => {
    const tokens = await (await exchange(await signIn())).json() as any;
    await f.db.prepare("UPDATE grants SET used_at=?").bind(now() - 181 * 86400).run();
    expect((await form("/oauth/token", new URLSearchParams({
      grant_type: "refresh_token", refresh_token: tokens.refresh_token,
    }))).status).toBe(400);
  });

  it("rejects expired MCP access and advertises sign-in metadata", async () => {
    const tokens = await (await exchange(await signIn())).json() as any;
    await f.db.prepare("UPDATE grants SET access_expires=?").bind(now() - 1).run();
    const response = await f.request("/mcp", { method: "POST", body: "{}" }, tokens.access_token);
    expect(response.status).toBe(401);
    expect(response.headers.get("WWW-Authenticate")).toContain('resource_metadata="https://revlock.test/.well-known/oauth-protected-resource/mcp"');
    expect(f.stub.call).not.toHaveBeenCalled();
  });

  it("rate limits token requests", async () => {
    f.env.API_LIMIT.limit.mockResolvedValueOnce({ success: false });
    const response = await exchange("unknown");
    expect(response.status).toBe(429);
    expect(await response.json()).toEqual({ error: "slow_down" });
  });
});
