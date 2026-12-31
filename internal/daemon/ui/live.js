// Live: what the finished product says about itself while people use it. Errors, how long things take, log lines, recordings.
import { h, S, rp, act, sure, since, attempt, verbatim, demo, go, jump } from "./app.js";
import { panes, pick } from "./panes.js";
import { plural } from "./choose.js";
import { lang } from "./lang.js";
import { player } from "./visit.js";

let hours = 24;
export const loadLive = () => (demo ? { on: false } : rp("/live?hours=" + hours));
const L = {}; // log lines and opened things, by project
const num = (n) => n.toLocaleString(lang, { maximumFractionDigits: 1 });
const ms = (n) => (n >= 10000 ? num(n / 1000) + " s" : n >= 1000 ? (n / 1000).toLocaleString(lang, { maximumFractionDigits: 2 }) + " s" : num(n) + " ms");
const pct = (a, b) => (b ? (100 * a) / b : 0);
const ago = (t) => since(new Date(t * 1000).toISOString());
const panel = (t, what, ...k) => h("section.panel.goal.res", h("header", h("h2", t)), h("p.what", what), k);
const raw = (s) => verbatim(() => h("span", s));

export function liveNow(d) {
  if (!d.on) return "Not switched on for this project.";
  const e = d.errors?.groups.filter((g) => !["resolved", "ignored"].includes(g.status)).length ?? 0, n = d.speed?.pages.reduce((a, p) => a + p.n, 0) ?? 0;
  return `${e ? plural(e, "open error") : "No open errors"}, ${plural(n, "request")} in this time.`;
}

const snippet = (dsn) => `import * as Sentry from "@sentry/browser"; // or @sentry/node, @sentry/react …

Sentry.init({
  dsn: "${dsn}",
  release: "1.0.0",
  tracesSampleRate: 0.2,       // times: one of five visits
  enableLogs: true,            // log lines
  replaysSessionSampleRate: 0, // recordings: only when something breaks
  replaysOnErrorSampleRate: 1,
  integrations: [Sentry.browserTracingIntegration(), Sentry.replayIntegration()],
});`;

const setup = (d) => panel("Put it into your product", "Use the free Sentry library for your language. It sends to your own project on Revlock instead of Sentry.",
  h("h3", "Add this where your product starts"), h("pre.mono", { style: "white-space:pre-wrap;overflow-wrap:anywhere" }, raw(snippet(d.dsn ?? ""))),
  h("div.acts", act("Copy", () => navigator.clipboard.writeText(snippet(d.dsn ?? "")), ".pri")),
  h("details", h("summary", "What is kept, and for how long"), h("p.dim", "Errors stay for 90 days, times for 30, log lines and recordings for 7. Passwords, keys and e-mail addresses are taken out of errors, times and log lines before anything is saved. In recordings the library hides all text and pictures unless you allow them. Say in your privacy policy that you use this.")));

const change = (p) => (p.was ? (p.p95 > 1.5 * p.was ? h("span.bad", `was ${ms(p.was)}`) : p.p95 < p.was / 1.5 ? h("span.ok", `was ${ms(p.was)}`) : null) : null);

function open(p) {
  const el = h("div.note", h("p.dim", { role: "status" }, "Looking for the slowest one…"));
  attempt(async () => {
    const { slow } = await rp("/live/slow?name=" + encodeURIComponent(p.name));
    if (!slow) return el.replaceChildren(h("p.dim", "No single one was kept."));
    const all = Math.max(slow.ms, 1), l = slow.data;
    el.replaceChildren(h("div.t", `The slowest took ${ms(slow.ms)}, ${ago(slow.at)}`), l.length ? h("div.wf", l.map((s) => { const b = h("i"); b.style.left = Math.min(99, pct(s.at, all)) + "%"; b.style.width = Math.max(0.5, Math.min(100 - Math.min(99, pct(s.at, all)), pct(s.ms, all))) + "%"; return h("div.wr", h("span.ell.mono", raw(s.text || s.op)), h("div.wb", b), h("span.faint", ms(s.ms))); })) : h("p.dim", "It has no steps inside."));
  });
  return el;
}

function rows(l, more) {
  return h("ul.res1", l.map((p) => {
    const li = h("li", h("div", h("div.t.mono", { style: "overflow-wrap:anywhere" }, more ? h("button.btn.lnk", { onclick: () => { const n = li.nextSibling; n?.classList?.contains("note") ? n.remove() : li.after(open(p)); } }, raw(p.name)) : raw(p.name)), h("div.dim", plural(p.n, "time"), p.bad ? h("span.bad", `, ${num(pct(p.bad, p.n))}% failed`) : null)), h("div.num", h("b", ms(p.p95)), h("span.faint", `half under ${ms(p.p50)}`), change(p)));
    return li;
  }));
}

const span = (draw) => h("div.tabs.ptabs", [[1, "Last hour"], [24, "Last day"], [168, "Last week"], [720, "Last month"]].map(([n, t]) => h("button", { "aria-pressed": String(hours === n), onclick: () => attempt(async () => { hours = n; S.data.live = await loadLive(); draw(S.data.live); }) }, t)));

function chart(each) {
  const by = new Map(each.map((x) => [x.hour, x])), end = Math.floor(Date.now() / 3.6e6) * 3600, step = hours <= 24 ? 1 : hours === 168 ? 6 : 24, n = hours === 1 ? 1 : hours / step, l = [];
  for (let i = n - 1; i >= 0; i--) { const x = { n: 0, bad: 0, at: end - i * step * 3600 }; for (let j = 0; j < step; j++) { const y = by.get(x.at - j * 3600); if (y) x.n += y.n, x.bad += y.bad; } l.push(x); }
  if (n < 2) return null;
  const most = Math.max(1, ...l.map((x) => x.n)), note = h("p.cnote", { "aria-live": "polite" }, "\u00a0"), when = (t) => new Date(t * 1000).toLocaleString(lang, step < 24 ? { weekday: "short", hour: "2-digit", minute: "2-digit" } : { day: "numeric", month: "short" });
  return h("div.chart", h("div.clegend", h("span", h("i.fine"), "Worked"), h("span", h("i.fail"), "Failed")), h("div.cbars.live", { role: "img", "aria-label": "Requests over time", onpointerleave: () => (note.textContent = "\u00a0") }, l.map((x) => { const b = h("div.cb", { onpointerenter: () => { note.textContent = `${when(x.at)}: ${plural(x.n, "request")}, ${x.bad} failed`; } }, h("i.fail"), h("i.fine")); b.firstChild.style.height = pct(x.bad, most) + "%"; b.lastChild.style.height = pct(x.n - x.bad, most) + "%"; return b; })), h("div.cax", h("span", when(l[0].at)), h("span", "Now")), note);
}

const words = { lcp: ["The main picture or text is there", 2500, 4000], inp: ["The page answers a press", 200, 500], cls: ["Things jump around", 100, 250], fcp: ["Something shows up", 1800, 3000], ttfb: ["The server answers", 800, 1800] };
function feel(d) {
  const by = {};
  for (const v of d.speed.vitals) { const [k, ...r] = v.name.split(" "); (by[r.join(" ")] ??= []).push({ ...v, k }); }
  return panel("How the page feels", "Measured in the browsers of real visitors. Three of four visits were at least this good. Green is what Google calls good.",
    Object.keys(by).length ? Object.entries(by).map(([page, l]) => [h("h3", raw(page)), h("ul.res1", l.filter((v) => words[v.k]).map((v) => { const [t, good, bad] = words[v.k], c = v.p75 <= good ? "ok" : v.p75 <= bad ? "warn" : "bad"; return h("li", h("div", h("div.t", t), h("div.dim", raw(v.k.toUpperCase()), ", ", plural(v.n, "visit"))), h("div.num", h("b." + c, v.k === "cls" ? num(v.p75 / 1000) : ms(v.p75)))); }))]) : h("p.dim", "No visit was measured yet."));
}

function logs() {
  const id = S.repo.id, st = (L[id] ??= { q: "", level: 0 }), out = h("div.logs", { role: "log" });
  const names = ["trace", "debug", "info", "warn", "error", "fatal"], line = (x) => { const a = x.attrs ? JSON.parse(x.attrs) : null; return h("details.ll", h("summary", h("span.faint.mono", new Date(x.at).toLocaleTimeString(lang, { hour12: false })), h("span.mono." + (x.level > 3 ? "bad" : x.level === 3 ? "warn" : "faint"), names[x.level]), h("span.ell", raw(x.body))), h("div.dim.mono", { style: "white-space:pre-wrap;overflow-wrap:anywhere" }, raw([x.body, x.release, x.env, ...Object.entries(a ?? {}).map(([k, v]) => `${k}: ${typeof v === "object" ? JSON.stringify(v) : v}`)].filter(Boolean).join("\n")))); };
  const load = async (before = 0) => {
    const { lines } = await rp(`/live/logs?q=${encodeURIComponent(st.q)}&level=${st.level}${before ? "&before=" + before : ""}`);
    if (!before) out.replaceChildren();
    out.querySelector(".more")?.remove();
    out.append(...lines.map(line));
    if (!out.children.length) out.append(h("p.dim", st.q || st.level ? "Nothing fits." : "No line came in yet."));
    if (lines.length === 200) out.append(h("div.acts.more", act("Show older ones", () => load(lines.at(-1).at))));
  };
  const i = h("input", { type: "search", value: st.q, placeholder: "Search the lines", "aria-label": "Search the lines" }), s = h("select", { "aria-label": "How serious", onchange: () => { st.level = +s.value; attempt(load); } }, [[0, "All"], [2, "Info and worse"], [3, "Warnings and worse"], [4, "Errors only"]].map(([v, t]) => h("option", { value: String(v), selected: v === st.level }, t)));
  attempt(load);
  return panel("Log lines", "What your product writes down while it runs. Press a line to see all of it.", h("form.lf", { onsubmit: (e) => { e.preventDefault(); st.q = i.value.trim(); attempt(load); } }, i, s, h("button.btn", "Search")), out);
}

function visits(d) {
  const id = S.repo.id, el = h("div"), l = d.visits?.visits ?? [];
  const list = () => el.replaceChildren(l.length ? h("ul.res1", l.map((v) => h("li", h("div", h("div.t.mono", { style: "overflow-wrap:anywhere" }, h("button.btn.lnk", { onclick: () => show(v) }, raw(v.url || "/"))), h("div.dim", ago(v.start), ", ", `${Math.max(1, v.last - v.start)} s`)), h("div.num", v.errors ? h("span.bad", plural(v.errors, "error")) : h("span.faint", "No error"))))) : h("p.dim", "No recording came in yet. The library keeps one when something breaks."));
  const show = (v) => {
    el.replaceChildren(h("p.dim", { role: "status" }, "Fetching the recording…"));
    attempt(async () => { try { const ev = await rp("/live/visit?id=" + v.id); if (S.repo.id === id) el.replaceChildren(h("div.acts", { style: "margin-top:0" }, h("button.btn.lnk", { onclick: list }, "All recordings"), sure("Delete it", async () => { await rp("/live/forget", { id: v.id }); l.splice(l.indexOf(v), 1); list(); }, ".lnk")), player(ev)); } catch (e) { list(); throw e; } });
  };
  list();
  return panel("Recordings", "See what somebody saw before it broke. A recording is not a film: it is the page itself, rebuilt here without scripts and without loading anything.", el);
}

export function drawLive(d) {
  const draw = drawLive;
  if (!d.on) return panes("live", [["", [{ key: "on", title: "Switch it on", body: () => panel("See your product while people use it", "Errors, slow pages, log lines and recordings, in one place. It works with the free Sentry libraries, and it costs nothing.",
    !d.server && !demo ? h("p", "This needs a server of your own that takes the reports. The code of one is on GitHub next to Revlock, in the folder cloud. Everything else in Revlock works without it.") : [h("p", "This makes a place for your product on your server and writes its address into revlock.toml. Nothing is sent until you put the library into your product."),
    demo ? null : h("div.acts", act("Switch it on", async () => { S.data.live = await rp("/live/on", {}); draw(S.data.live); pick("live", "setup"); draw(S.data.live); }, ".pri"))]) }]]]);
  if (d.old || !d.speed) d = { ...d, speed: { pages: [], inside: [], vitals: [], again: [], each: [], alerts: [], health: [] } };
  const g = d.errors?.groups ?? [], live = g.filter((x) => !["resolved", "ignored"].includes(x.status)), sp = d.speed, all = sp.pages.reduce((a, p) => a + p.n, 0), bad = sp.pages.reduce((a, p) => a + p.bad, 0), slow = sp.pages.filter((p) => p.n >= 10).sort((a, b) => b.p95 - a.p95)[0], vs = d.visits?.visits ?? [];
  const tile = (key, n, w, sub) => h("button.tile", { onclick: () => { pick("live", key); draw(d); } }, h("b", n), h("span", w), h("span.dim", sub));
  const alert = (a) => h("div.note", h("div.t", h("span.warn", a.kind === "errors" ? "Many errors at once" : "Slower than usual"), " ", a.name && raw(a.name)), h("div.dim", a.kind === "errors" ? `${a.now} in a minute. Usual are ${num(a.usual)}.` : `${ms(a.now)} instead of ${ms(a.usual)}.`, " ", ago(a.at)));
  const glance = () => panel("At a glance", d.error || (d.old ? "The service does not know times and logs yet. Errors work." : "What came in from your product."), span(draw),
    h("div.tiles", tile("errors", num(live.length), live.length === 1 ? "open error" : "open errors", `${d.errors?.errors_last_15_min ?? 0} in the last 15 minutes`), tile("speed", num(all), all === 1 ? "request" : "requests", all ? `${num(pct(bad, all))}% failed` : "Nothing yet"), tile("speed", slow ? ms(slow.p95) : "…", "slowest page", slow ? raw(slow.name) : "Too few to say"), tile("visits", num(vs.length), vs.length === 1 ? "recording" : "recordings", `${vs.filter((v) => v.errors).length} with an error`)),
    all ? chart(sp.each) : null, sp.alerts.length ? [h("h3", "What stood out"), sp.alerts.slice(0, 5).map(alert)] : null,
    sp.health.length ? [h("h3", "Visits without a crash"), h("ul.res1", sp.health.map((x) => h("li", h("div", h("div.t.mono", raw(x.release)), h("div.dim", plural(x.n, "visit"))), h("div.num", h("b" + (x.bad ? ".warn" : ".ok"), num(Math.max(0, 100 - pct(x.bad, x.n))) + "%")))))] : null);
  const errors = () => panel("Errors", "Each kind counts once, however often it happens. Every new one also becomes an issue.", g.length ? h("ul.res1", g.slice(0, 100).map((x) => h("li", h("div", h("div.t", { style: "overflow-wrap:anywhere" }, raw(x.title)), h("div.dim", raw(x.culprit), " ", ago(x.last_seen_at))), h("div.num", h("b", num(x.occurrences)), h("span." + (x.status === "resolved" ? "ok" : x.status === "regressed" ? "bad" : "faint"), { resolved: "Repaired", regressed: "Came back", ignored: "Left alone" }[x.status] ?? "Open"))))) : h("p.ok", "None came in."), g.length ? h("div.acts", h("button.btn", { onclick: () => go("issues") }, "Open the issues")) : null);
  const again = sp.again.length ? [h("h3", "The same question many times for one page"), sp.again.slice(0, 6).map((a) => h("div.note", h("div.t.mono", { style: "overflow-wrap:anywhere" }, raw(a.name)), h("div.dim", `${a.n} times: `, h("span.mono", raw(a.query))), h("p.dim", "Ask once for all of them instead.")))] : null;
  panes("live", [["", [{ key: "all", title: "At a glance", body: glance }, { key: "errors", title: "Errors", n: live.length || null, tone: live.length ? "bad" : "ok", body: errors }]],
    ["Speed", [{ key: "speed", title: "Pages and requests", n: sp.pages.length || null, body: () => panel("Pages and requests", "The large number: 95 of 100 were faster. What takes the most time in all stands first. Press a name to see where the time went.", span(draw), sp.pages.length ? rows(sp.pages, true) : h("p.dim", "Nothing was measured yet.")) },
      { key: "inside", title: "Database and other services", n: sp.again.length || null, tone: sp.again.length ? "warn" : null, body: () => panel("Database and other services", "What your product waits for. The values are left out.", span(draw), again, sp.inside.length ? rows(sp.inside) : h("p.dim", "Nothing was measured yet.")) },
      { key: "feel", title: "How the page feels", body: () => feel(d) }]],
    ["Look closer", [{ key: "logs", title: "Log lines", body: logs }, { key: "visits", title: "Recordings", n: vs.length || null, body: () => visits(d) }, { key: "setup", title: "Put it into your product", body: () => setup(d) }]]]);
}
