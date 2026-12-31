import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("cloudflare:workers", () => ({
  DurableObject: class { constructor(public ctx: any, public env: any) {} },
}));
import { projectFixture } from "./project-fixture";
import type { Crash } from "../src/sentry";
import type { Guard } from "../src/project";

const crash = (fingerprint: string, release = "2", environment = "prod"): Crash =>
  ({ fingerprint, title: "new crash", culprit: "app", release, environment, payload: "{}" }) as Crash;
const guard = (): Guard => ({
  environment: "prod", active_release: "2", previous_release: "1", watch_until: Date.now() / 1000 + 3600,
  max_new_crashes: 5, rolling_window_sec: 300, on_breach: "auto_rollback", webhook: "https://rollback.test/hook",
});

describe("crash guard when the crash-group store is full", () => {
  let f: ReturnType<typeof projectFixture>;
  let fetch: ReturnType<typeof vi.fn>;
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(1_800_000_000_000);
    f = projectFixture();
    const insert = f.sqlite.prepare("INSERT INTO groups VALUES (?,?,?,?,?,?,?,?,?,?)");
    for (let i = 0; i < 1000; i++) insert.run(`old-${i}`, "old", "", "prod", "open", "1", "1", 1, Date.now() / 1000, Date.now() / 1000);
    f.project = f.restart();
    fetch = vi.fn(async () => new Response(null, { status: 204 }));
    vi.stubGlobal("fetch", fetch);
  });
  afterEach(() => { f.close(); vi.useRealTimers(); vi.unstubAllGlobals(); });

  it("counts new crashes and dispatches automatic rollback with 1,000 unresolved groups", async () => {
    f.project.setGuard(guard(), "test-secret");
    const result = await f.project.ingest("project", Array.from({ length: 5 }, (_, i) => crash(`new-${i}`)));
    const report = await f.project.report("project");
    expect(report.rollbacks).toHaveLength(1);
    expect(report.rollbacks[0]).toMatchObject({
      bad_release: "2", rollback_to: "1", status: "webhook_sent", reason: "5 new crashes within 300s", top_fingerprint: "new-4",
    });
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toMatchObject({ project_id: "project", bad_release: "2", rollback_to: "1" });
    expect(result.accepted).toBe(5);
    expect(report.errors_last_15_min).toBe(5);
    expect(f.sqlite.prepare("SELECT count(*) AS n FROM groups").get()).toMatchObject({ n: 1000 });
    expect(f.env.BUCKET.put).not.toHaveBeenCalled();
  });

  it("retains the threshold across batches and an object restart without sending early", async () => {
    f.project.setGuard(guard(), "test-secret");
    await f.project.ingest("project", [crash("overflow"), crash("overflow")]);
    expect(fetch).not.toHaveBeenCalled();
    f.project = f.restart();
    await f.project.ingest("project", [crash("overflow"), crash("overflow")]);
    expect((await f.project.report("project")).guards[0].count).toBe(4);
    await f.project.ingest("project", [crash("overflow")]);
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it("notifies the connected daemon first and falls back to the webhook after its deadline", async () => {
    const send = vi.fn();
    f.sockets.push({ send });
    f.project.setGuard(guard(), "test-secret");
    await f.project.ingest("project", Array.from({ length: 5 }, () => crash("overflow")));
    expect(send.mock.calls.map(([message]) => JSON.parse(message).event)).toContain("rollback_required");
    expect(fetch).not.toHaveBeenCalled();
    expect((await f.project.report("project")).rollbacks[0].status).toBe("pending");
    vi.advanceTimersByTime(15_001);
    await f.project.alarm();
    expect(fetch).toHaveBeenCalledTimes(1);
    expect((await f.project.report("project")).rollbacks[0].status).toBe("webhook_sent");
  });

  it("still respects release, environment, watch expiry and the rolling window", async () => {
    f.project.setGuard(guard(), "test-secret");
    await f.project.ingest("project", Array.from({ length: 5 }, () => crash("other-release", "1")));
    await f.project.ingest("project", Array.from({ length: 5 }, () => crash("other-env", "2", "staging")));
    expect((await f.project.report("project")).guards[0].count).toBe(0);
    await f.project.ingest("project", Array.from({ length: 4 }, () => crash("new")));
    vi.advanceTimersByTime(301_000);
    await f.project.ingest("project", [crash("new")]);
    expect((await f.project.report("project")).guards[0].count).toBe(1);
    vi.advanceTimersByTime(3_600_000);
    await f.project.ingest("project", Array.from({ length: 5 }, () => crash("expired")));
    expect(fetch).not.toHaveBeenCalled();
  });

  it("does not turn a repeat of an existing old-release group into a new crash", async () => {
    f.project.setGuard(guard(), "test-secret");
    await f.project.ingest("project", Array.from({ length: 5 }, () => crash("old-0")));
    expect(fetch).not.toHaveBeenCalled();
    expect((await f.project.report("project")).guards[0].count).toBe(0);
    expect(f.project.group("old-0")).toMatchObject({ occurrences: 6 });
  });

  it("still evicts a resolved group and saves the new sample if space can be made", async () => {
    f.project.resolve("old-0");
    await f.project.ingest("project", [crash("new")]);
    expect(f.project.group("old-0")).toBeNull();
    expect(f.project.group("new")).toMatchObject({ occurrences: 1 });
    expect(f.env.BUCKET.put).toHaveBeenCalledTimes(1);
    expect(f.sqlite.prepare("SELECT count(*) AS n FROM groups").get()).toMatchObject({ n: 1000 });
  });

  it("continues to enforce the per-minute ingest limit on unretained groups", async () => {
    const result = await f.project.ingest("project", Array.from({ length: 3001 }, () => crash("overflow")));
    expect(result).toMatchObject({ accepted: 3000, retryAfter: expect.any(Number) });
    expect((await f.project.report("project")).errors_last_15_min).toBe(3000);
  });
});
