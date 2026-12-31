import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.mock("cloudflare:workers", () => ({
  DurableObject: class { constructor(public ctx: any, public env: any) {} },
}));
import { fixture, HASH, ID, DSN_KEY, MB, projectPath } from "./helpers";
import { projectFixture } from "./project-fixture";
import { KEEP_VISITS, TOTAL_QUOTA, type Load } from "../src/live";

const RECORDING_QUOTA = 25 * MB;
const TOTAL_RECORDING_QUOTA = 500 * MB;
const empty = (): Load => ({ took: [], slow: [], again: [], lines: [], visits: [] });
const visit = (id: number, bytes = MB, seg = 0): Load => ({
  ...empty(),
  visits: [{
    v: { id: id.toString(16).padStart(32, "0"), seg, at: Date.now() / 1000, start: Date.now() / 1000, url: "", errors: 0, env: "prod" },
    body: new Uint8Array(bytes),
  }],
});

describe("recordings cannot consume the owner's code-upload quota", () => {
  let f: ReturnType<typeof fixture>;
  let p: ReturnType<typeof projectFixture>;
  beforeEach(async () => {
    vi.useFakeTimers();
    vi.setSystemTime(1_800_000_000_000);
    f = fixture();
    await f.project();
    p = projectFixture(f.db);
    f.stub.live.mockImplementation((id, load) => p.project.live(id, load as Load));
    (f.stub as any).prepareRecordings = vi.fn((id: string) => (p.project as any).prepareRecordings(id));
  });
  afterEach(() => { p.close(); f.close(); vi.useRealTimers(); vi.unstubAllGlobals(); });
  const ownerBytes = async () => (await f.db.prepare("SELECT bytes FROM projects WHERE id=?").bind(ID).first() as any).bytes;
  const recordingBytes = async () => (await f.db.prepare("SELECT bytes FROM recording_usage WHERE project_id=?").bind(ID).first() as any).bytes;
  const upload = (size = MB) => f.request(projectPath("/store/bundles/" + HASH), {
    method: "PUT", headers: { "Content-Length": String(size) }, body: new Uint8Array(size),
  });

  it("keeps owner uploads working after 60 large recordings sent with only the public key", async () => {
    const body = new Uint8Array(Math.floor(4.9 * MB));
    for (let i = 0; i < 60; i++) {
      const metadata = {
        replay_id: i.toString(16).padStart(32, "0"), segment_id: 0,
        timestamp: Date.now() / 1000, replay_start_timestamp: Date.now() / 1000,
      };
      const header = new TextEncoder().encode(`{}\n{"type":"replay_event"}\n${JSON.stringify(metadata)}\n{"type":"replay_recording","length":${body.byteLength}}\n`);
      const envelope = new Uint8Array(header.byteLength + body.byteLength + 1);
      envelope.set(header);
      envelope.set(body, header.byteLength);
      envelope[envelope.length - 1] = 10;
      const response = await f.request(`/api/${ID}/envelope/?sentry_key=${DSN_KEY}`, { method: "POST", body: envelope }, null);
      expect(response.status).toBe(200);
    }
    expect(p.env.BUCKET.put.mock.calls.length).toBeGreaterThan(0);
    expect((await upload(10 * MB)).status).toBe(201);
    expect(await ownerBytes()).toBe(10 * MB);
    expect(await recordingBytes()).toBeLessThanOrEqual(RECORDING_QUOTA);
    expect(p.env.BUCKET.put).toHaveBeenCalledTimes(5);
  });

  it("allows the entire owner quota independently of a full recording allocation", async () => {
    await p.project.live(ID, visit(1, RECORDING_QUOTA));
    await p.project.live(ID, visit(2, 1));
    expect(await recordingBytes()).toBe(RECORDING_QUOTA);
    await f.db.prepare("UPDATE projects SET bytes=quota-? WHERE id=?").bind(MB, ID).run();
    expect((await upload()).status).toBe(201);
    expect(await ownerBytes()).toBe(250 * MB);
  });

  it("moves legacy recording charges once, on owner upload, without an ALTER or losing recordings", async () => {
    const legacy = 240 * MB, code = 10 * MB;
    p.sqlite.prepare("INSERT INTO visits VALUES (?,?,?,?,?,?,?,?)").run("legacy", 1, Date.now() / 1000, "", "prod", 0, "[0]", legacy);
    await f.db.prepare("UPDATE projects SET bytes=? WHERE id=?").bind(legacy + code, ID).run();
    expect((await upload()).status).toBe(201);
    expect(await ownerBytes()).toBe(code + MB);
    expect(await recordingBytes()).toBe(legacy);
    p.project = p.restart();
    await (p.project as any).prepareRecordings(ID);
    expect(await ownerBytes()).toBe(code + MB);
    expect(p.project.visits()).toContain("legacy");
    expect(p.env.BUCKET.delete).not.toHaveBeenCalled();
  });

  it("does not charge duplicate segments or failed R2 writes", async () => {
    await p.project.live(ID, visit(1));
    await p.project.live(ID, visit(1));
    expect(await recordingBytes()).toBe(MB);
    p.env.BUCKET.put.mockRejectedValueOnce(new Error("R2 unavailable"));
    await expect(p.project.live(ID, visit(2))).rejects.toThrow("R2 unavailable");
    expect(await recordingBytes()).toBe(MB);
    expect(p.project.visits()).not.toContain('"00000000000000000000000000000002"');
    p.env.BUCKET.put.mockResolvedValueOnce(null as any);
    await p.project.live(ID, visit(3));
    expect(await recordingBytes()).toBe(MB);
    expect(await ownerBytes()).toBe(0);
  });

  it("reserves recording allocation before concurrent writes can exceed it", async () => {
    await Promise.all(Array.from({ length: 30 }, (_, i) => p.project.live(ID, visit(i))));
    expect(await recordingBytes()).toBe(RECORDING_QUOTA);
    expect(p.env.BUCKET.put).toHaveBeenCalledTimes(25);
    expect(await ownerBytes()).toBe(0);
  });

  it("releases only recording allocation when a visit is deleted or expires", async () => {
    await p.project.live(ID, visit(1));
    await p.project.live(ID, visit(2));
    await f.db.prepare("UPDATE projects SET bytes=? WHERE id=?").bind(7 * MB, ID).run();
    expect(await p.project.forgetVisit(ID, visit(1).visits[0].v.id)).toBe(true);
    expect(await recordingBytes()).toBe(MB);
    vi.advanceTimersByTime((KEEP_VISITS + 1) * 1000);
    await p.project.alarm();
    expect(await recordingBytes()).toBe(0);
    expect(await ownerBytes()).toBe(7 * MB);
  });

  it("caps the shared recording budget as well as total physical hosted bytes", async () => {
    await (p.project as any).prepareRecordings(ID);
    await f.project("999999999999999", "rlt_other");
    await f.db.prepare("INSERT INTO recording_usage (project_id,bytes) VALUES (?,?)").bind("999999999999999", TOTAL_RECORDING_QUOTA).run();
    await p.project.live(ID, visit(1));
    expect(p.env.BUCKET.put).not.toHaveBeenCalled();
    await f.db.prepare("DELETE FROM recording_usage WHERE project_id=?").bind("999999999999999").run();
    await f.db.prepare("UPDATE recording_usage SET bytes=? WHERE project_id=?").bind(MB, ID).run();
    await f.db.prepare("UPDATE projects SET bytes=? WHERE id=?").bind(TOTAL_QUOTA - MB, "999999999999999").run();
    expect((await upload()).status).toBe(413);
    await p.project.live(ID, visit(2));
    expect(p.env.BUCKET.put).not.toHaveBeenCalled();
    expect(await ownerBytes()).toBe(0);
  });

  it("retries a failed initialization and never subtracts legacy charges twice", async () => {
    p.sqlite.prepare("INSERT INTO visits VALUES (?,?,?,?,?,?,?,?)").run("legacy", 1, Date.now() / 1000, "", "prod", 0, "[0]", MB);
    await f.db.prepare("UPDATE projects SET bytes=? WHERE id=?").bind(2 * MB, ID).run();
    vi.spyOn(f.db, "batch").mockRejectedValueOnce(new Error("D1 unavailable"));
    await expect((p.project as any).prepareRecordings(ID)).rejects.toThrow("D1 unavailable");
    await (p.project as any).prepareRecordings(ID);
    await (p.project as any).prepareRecordings(ID);
    expect(await ownerBytes()).toBe(MB);
    expect(await recordingBytes()).toBe(MB);
  });

  it("removes recording accounting when the owner deletes the project", async () => {
    await p.project.live(ID, visit(1));
    await p.project.destroy();
    expect(await f.db.prepare("SELECT bytes FROM recording_usage WHERE project_id=?").bind(ID).first()).toBeNull();
  });

  it("does not initialize D1 recording accounting for a crash-only alarm", async () => {
    await p.project.ingest(ID, [{
      fingerprint: "crash", title: "crash", culprit: "", release: "1", environment: "prod", payload: "{}",
    }] as any);
    await p.project.alarm();
    expect(f.db.sqlite.prepare("SELECT name FROM sqlite_master WHERE name='recording_usage'").all()).toHaveLength(0);
  });
});
