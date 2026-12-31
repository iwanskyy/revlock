// The sealed line between a browser and the person's computer, and where the key to it is kept. The app uses it, and
// so does the page that lets a chat in.
export const te = new TextEncoder(), td = new TextDecoder(), CHUNK = 256 << 10, WINDOW = 8;
export const un64 = (s) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
const join = (...l) => { const o = new Uint8Array(l.reduce((n, x) => n + x.length, 0)); let i = 0; for (const x of l) o.set(x, i), (i += x.length); return o; };
const nonce = (n) => { const b = new Uint8Array(12); new DataView(b.buffer).setBigUint64(4, BigInt(n)); return b; };

// --- where the key is kept: as an object that can be used but not read, not even by this page ---

const db = () => new Promise((ok, no) => { const r = indexedDB.open("revlock", 1); r.onupgradeneeded = () => r.result.createObjectStore("k"); r.onsuccess = () => ok(r.result); r.onerror = () => no(r.error); });
const kv = async (mode, f) => { const d = await db(); return new Promise((ok, no) => { const t = d.transaction("k", mode), r = f(t.objectStore("k")); t.oncomplete = () => (d.close(), ok(r.result)); t.onerror = () => no(t.error); }); };
export const saved = () => kv("readonly", (s) => s.get("computer")).catch(() => null);
export const save = (v) => kv("readwrite", (s) => s.put(v, "computer"));
// What waits for the computer while it is off, and the notes the person asked to keep here.
export const got = (k) => kv("readonly", (s) => s.get(k)).catch(() => null);
export const put = (k, v) => kv("readwrite", (s) => s.put(v, k));
export const forget = () => Promise.all(["computer", "thoughts", "notes"].map((k) => kv("readwrite", (s) => s.delete(k))));

export const secret = (raw) => crypto.subtle.importKey("raw", raw, "HKDF", false, ["deriveBits", "deriveKey"]);
const how = (salt, info) => ({ name: "HKDF", hash: "SHA-256", salt, info: te.encode(info) });
const token = async (k) => [...new Uint8Array(await crypto.subtle.deriveBits(how(new Uint8Array(), "revlock-web-token"), k, 256))].map((b) => b.toString(16).padStart(2, "0")).join("");
const aes = (k, salt, info, use) => crypto.subtle.deriveKey(how(salt, info), k, { name: "AES-GCM", length: 256 }, false, [use]);

/** One connection. It calls on.hi, on.event, on.pair, on.away and on.end. */
export async function open(key, on) {
  const ws = new WebSocket(location.origin.replace(/^http/, "ws") + "/api/v1/web", ["revlock", await token(key)]);
  ws.binaryType = "arraybuffer";
  let up, down, mine, sent = 0, got = 0, out = Promise.resolve(), into = Promise.resolve(), n = 0, over = false;
  const calls = new Map();
  const end = (code) => { if (over) return; over = true; clearInterval(beat); for (const c of calls.values()) c.no(Object.assign(new Error("The line to your computer broke. Look whether it was done before you try again."), { broke: true })); calls.clear(); ws.close(); on.end(code); };
  let heard = Date.now();
  const beat = setInterval(() => { if (Date.now() - heard > 50000) return end(0); if (ws.readyState === 1) ws.send("ping"); }, 20000);
  // Sealing takes a moment, so frames wait for each other: the other side opens them only in order.
  const send = (head, body = new Uint8Array()) => (out = out.then(async () => {
    const j = te.encode(JSON.stringify(head)), len = new Uint8Array(4);
    new DataView(len.buffer).setUint32(0, j.length);
    const c = await crypto.subtle.encrypt({ name: "AES-GCM", iv: nonce(sent++) }, up, join(len, j, body));
    if (ws.readyState === 1) ws.send(join(new Uint8Array([1]), new Uint8Array(c)));
  }));
  async function frame(d) {
    const b = new Uint8Array(d);
    if (b[0] === 0 && b.length === 33 && mine && !down) {
      const salt = join(mine, b.slice(1));
      [up, down] = await Promise.all([aes(key, salt, "revlock-web-v1 up", "encrypt"), aes(key, salt, "revlock-web-v1 down", "decrypt")]);
      return;
    }
    const p = new Uint8Array(await crypto.subtle.decrypt({ name: "AES-GCM", iv: nonce(got++) }, down, b.slice(1))), l = new DataView(p.buffer).getUint32(0);
    const h = JSON.parse(td.decode(p.subarray(4, 4 + l))), body = p.subarray(4 + l), c = calls.get(h.i);
    if (h.hi) on.hi(h.hi);
    else if (h.pair) on.pair(h.pair);
    else if (h.e) { const m = /^event: (\S+)\ndata: (.*)\n/.exec(h.e); if (m) on.event(m[1], JSON.parse(m[2])); }
    else if (h.ack) c?.ack();
    else if (h.s && c) {
      c.parts.push(body);
      if (h.more) return;
      calls.delete(h.i);
      const r = await new Response(new Blob(c.parts).stream().pipeThrough(new DecompressionStream("gzip"))).json().catch(() => ({ error: "The answer could not be read." }));
      h.s < 300 ? c.ok(r) : c.no(Object.assign(new Error(r?.error || "That did not work."), { confirm: r?.confirm, wants: r?.wants, anyway: r?.anyway, full: r?.full }));
    }
  }
  ws.onmessage = (e) => {
    heard = Date.now();
    if (e.data === "home") { if (mine) return end(0); mine = crypto.getRandomValues(new Uint8Array(32)); ws.send(join(new Uint8Array([0]), mine)); }
    else if (e.data === "away") mine ? end(0) : on.away();
    else if (typeof e.data !== "string") into = into.then(() => !over && frame(e.data)).catch(() => end(0)); // a frame that does not open ends the connection
  };
  ws.onclose = (e) => end(e.code);
  function call(m, p, t, body) {
    return new Promise((ok, no) => {
      if (over) return no(Object.assign(new Error("Your computer cannot be reached right now."), { broke: true }));
      const i = ++n; // numbers start at 1
      let free = WINDOW, wake;
      calls.set(i, { ok, no, parts: [], ack: () => { free++; wake?.(); } });
      (async () => {
        const size = body?.size ?? body?.length ?? 0;
        let at = 0;
        do {
          while (free < 1 && calls.has(i)) await new Promise((r) => (wake = r));
          if (!calls.has(i)) return;
          const piece = body?.size != null ? new Uint8Array(await body.slice(at, at + CHUNK).arrayBuffer()) : (body ?? new Uint8Array()).subarray(at, at + CHUNK);
          free--;
          await send({ i, ...(at ? {} : { m, p, t }), more: at + CHUNK < size }, piece);
          at += CHUNK;
        } while (at < size);
      })().catch(no);
    });
  }
  return { call, end, pair: (name) => send({ pair: { name } }) };
}
