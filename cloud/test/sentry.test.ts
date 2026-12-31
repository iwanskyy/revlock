import { describe, expect, it } from "vitest";
import { scrub, sha256, toCrash } from "../src/sentry";
import { toLoad } from "../src/live";

describe("secrets embedded in text", () => {
  it.each([
    ["GET https://api.example.test/?access_token=query-secret&limit=10", "GET https://api.example.test/?access_token=[removed]&limit=10"],
    ["Authorization: Bearer bearer-secret", "Authorization: Bearer [removed]"],
    ["authorization: Basic dXNlcjpwYXNz", "authorization: Basic [removed]"],
    ["failed with bearer standalone-secret", "failed with bearer [removed]"],
    ["postgres://admin:db-secret@db:5432/app failed", "postgres://[removed]@db:5432/app failed"],
    ["https://user:encoded%40secret@example.test/path", "https://[removed]@example.test/path"],
    ['config {"api_key": "quoted secret", "attempt": 2}', 'config {"api_key": "[removed]", "attempt": 2}'],
    ["password='two words' retry=2", "password='[removed]' retry=2"],
    ["refresh_token=refresh-secret; client_secret=client-secret", "refresh_token=[removed]; client_secret=[removed]"],
    ["Cookie: sid=cookie-secret; theme=dark", "Cookie: [removed]"],
    ["X-API-Key: header-secret", "X-API-Key: [removed]"],
  ])("redacts %s", (input, expected) => {
    expect(scrub(input)).toBe(expected);
  });

  it("keeps normal diagnostic text, source locations and release labels readable", () => {
    const text = "Timeout after 250 ms in checkout.ts:42 (HTTP 503); retrying";
    expect(scrub(text)).toBe(text);
    expect(scrub("mail person@example.com; build app@1.4.2")).toBe("mail <email>; build app@1.4.2");
    expect(scrub({ filename: "person@example.com/index.ts", release: "app@1.4.2" }))
      .toEqual({ filename: "person@example.com/index.ts", release: "app@1.4.2" });
  });

  it("retains structured-field redaction, including Sentry header pairs", () => {
    expect(scrub({
      password: "field-secret", token: null, authenticated: true,
      headers: [["Authorization", "Bearer header-secret"], ["Accept", "text/plain"]],
      nested: [{ message: "api_key=nested-secret" }],
    })).toEqual({
      password: "[removed]", token: null, authenticated: true,
      headers: [["Authorization", "[removed]"], ["Accept", "text/plain"]],
      nested: [{ message: "api_key=[removed]" }],
    });
  });

  it("does not let source-location exceptions bypass secret redaction", () => {
    expect(scrub({
      filename: "https://host/app.js?token=source-secret",
      context_line: "connect('postgres://admin:source-secret@db/app')",
      release: "app@1.4.2 api_key=release-secret",
    })).toEqual({
      filename: "https://host/app.js?token=[removed]",
      context_line: "connect('postgres://[removed]@db/app')",
      release: "app@1.4.2 api_key=[removed]",
    });
  });

  it("does not return uninspected deep objects with secrets intact", () => {
    let nested: unknown = { message: "password=deep-secret" };
    for (let i = 0; i < 15; i++) nested = { nested };
    expect(JSON.stringify(scrub(nested))).not.toContain("deep-secret");
  });

  it("cleans log bodies and attributes through the existing ingestion path", () => {
    const items = [{ type: "log", body: new TextEncoder().encode(JSON.stringify({ items: [{
      body: "Authorization: Bearer log-secret",
      attributes: { detail: { value: "postgres://admin:attr-secret@db/app" } },
    }] })) }];
    const line = toLoad(items).lines[0];
    expect(line.body).toBe("Authorization: Bearer [removed]");
    expect(line.attrs).toBe(JSON.stringify({ detail: "postgres://[removed]@db/app" }));
  });
});

describe("crash persistence", () => {
  const event = () => ({
    release: "app@1.4.2",
    exception: { values: [{
      type: "Error",
      value: "postgres://admin:exception-secret@db/app failed",
      stacktrace: { frames: [{ filename: "checkout.ts", function: "pay", lineno: 42, in_app: true }] },
    }] },
    breadcrumbs: [
      { data: { url: "https://api.example.test/?access_token=crumb-secret&limit=10" } },
      { message: "Authorization: Bearer breadcrumb-secret" },
    ],
  });

  it("redacts breadcrumb URLs, messages, exception values and the separately stored title", async () => {
    const crash = await toCrash(event());
    for (const secret of ["exception-secret", "crumb-secret", "breadcrumb-secret"]) {
      expect(crash.payload).not.toContain(secret);
      expect(crash.title).not.toContain(secret);
    }
    const payload = JSON.parse(crash.payload);
    expect(payload.breadcrumbs[0].data.url).toContain("access_token=[removed]&limit=10");
    expect(payload.exception.values[0].value).toBe("postgres://[removed]@db/app failed");
    expect(crash.title).toBe("Error: postgres://[removed]@db/app failed");
  });

  it("cleans titles that come from a message or logentry", async () => {
    for (const ev of [
      { message: "password=message-secret" },
      { logentry: { formatted: "Authorization: Bearer formatted-secret" } },
      { logentry: { message: "api_key=logentry-secret" } },
    ]) {
      const crash = await toCrash(ev);
      expect(crash.title).not.toMatch(/(?:message|formatted|logentry)-secret/);
      expect(crash.title).toContain("[removed]");
    }
  });

  it("also scrubs the final oversized-payload fallback", async () => {
    const crash = await toCrash({
      release: "password=fallback-release",
      exception: { values: [{ type: "E".repeat(210_000), value: "password=fallback-secret" }] },
    });
    expect(crash.payload).not.toContain("fallback-secret");
    expect(crash.payload).not.toContain("fallback-release");
    expect(JSON.parse(crash.payload).exception.values[0].value).toBe("password=[removed]");
  });

  it("cleans separately persisted metadata as well as the payload", async () => {
    const ev = event();
    ev.release = "api_key=metadata-secret";
    ev.exception.values[0].stacktrace.frames[0].filename = "https://user:culprit-secret@host/app.js";
    const crash = await toCrash({ ...ev, environment: "token=environment-secret" });
    expect(JSON.stringify(crash)).not.toMatch(/(?:metadata|culprit|environment)-secret/);
  });

  it("redacts before truncating persisted URLs and other text", async () => {
    const url = `postgres://admin:long-secret-${"x".repeat(2000)}@db/app`;
    const crash = await toCrash({
      message: url,
      release: url,
      environment: url,
      request: { url },
      exception: { values: [{
        type: "Error", value: url,
        stacktrace: { frames: [{ filename: url }] },
      }] },
    });
    expect(JSON.stringify(crash)).not.toContain("long-secret");
    expect(crash.title).toBe("Error: postgres://[removed]@db/app");
    const messageOnly = await toCrash({ message: url });
    expect(messageOnly.title).toBe("postgres://[removed]@db/app");
  });

  it("preserves existing default and custom fingerprint grouping", async () => {
    const crash = await toCrash(event());
    expect(crash.fingerprint).toBe(await sha256("Error|postgres://admin:exception-secret@db/app failed|checkout.ts:pay"));
    expect((await toCrash({ ...event(), fingerprint: ["checkout", "pay"] })).fingerprint)
      .toBe(await sha256("custom|checkout|pay"));
    expect((await toCrash({ ...event(), fingerprint: ["{{ default }}"] })).fingerprint).toBe(crash.fingerprint);
  });
});

describe("hostile and cut-off text", () => {
  it.each(["a.", "auth.", "a-", "auth ", "://", 'auth="\\"', "token='", "Bearer ", "cookie "])("stays fast on %j repeated", (part) => {
    const text = part.repeat(Math.ceil(100_000 / part.length));
    const start = performance.now();
    scrub(text);
    expect(performance.now() - start).toBeLessThan(1000);
  });

  it("redacts a quoted secret whose closing quote was cut off", () => {
    expect(scrub('failed: password="cut-off-secret')).not.toContain("cut-off-secret");
  });

  it("redacts under a long prefixed name", () => {
    expect(scrub(`${"x".repeat(200)}_token=long-name-secret`)).not.toContain("long-name-secret");
  });
});
