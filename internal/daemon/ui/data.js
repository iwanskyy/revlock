// Database: what the project stores, in plain words, what is about to change in it, and the way back.
import { h, S, rp, act, toast, load, go, since, right } from "./app.js";
import { sheet } from "./safety.js";
import { agentName } from "./relay.js";
import { plural, size } from "./choose.js";
import { panes, pick } from "./panes.js";

export const loadData = () => rp("/database");
const list = (l) => (l.length < 2 ? l.join("") : l.slice(0, -1).join(", ") + " and " + l.at(-1));
const active = (w) => !["landed", "dropped"].includes(w.state);
export function dataNow(d) {
  const n = d.databases.reduce((n, x) => n + x.tables.length, 0), w = d.work.filter(active).length;
  return d.databases.length ? `${plural(n, "table")}. ${w ? `${plural(w, "change")} on the way.` : "Nothing is about to change in it."}` : "No database was found.";
}

// --- what is about to change ---

function change(c) {
  const how = c.fails ? h("p", h("span.s.bad", "It did not work on a copy"), h("span.dim", ". Your database was not touched.")) :
    c.tried ? h("p", h("span.s.ok", "Tried on a copy, it works"), h("span.dim", c.whole ? ". The file says how it all looks at the end, not how an existing database gets there." : ".")) :
    h("p", h("span.s.dim", "Read, not tried"), h("span.dim", `. Revlock has no ${c.kind} to try it on, so your own checks have to.`));
  const back = c.fails || c.whole ? null : c.back === "steps" ? "There is a way back, and it was tried: the database looks the same as before." : c.back === "copy" ? "What it takes away only comes back from a copy. Keep one before you go on." : c.back_sql ? "The project has its own way back. It was not tried." : "Nobody wrote down a way back.";
  return h("div.dbchange", h("ul.plain", c.changes.map((x) => h("li" + (x.loses ? ".bad" : ""), x.text, x.care && h("div.dim", x.care)))),
    !c.changes.length && !c.edited && h("p.dim", "The tables and fields stay as they are."),
    c.edited && h("p.warn", `It changes a step that was there before: ${list(c.edited)}. A database that took this step already will not notice.`),
    how, c.fails && h("pre.snip.bad", c.fails), back && h("p.dim", back), c.back_sql && h("details", h("summary", "Show the way back"), h("pre.snip", c.back_sql)), h("p.faint.mono", c.files.join(", ")));
}
const work = (w) => h("article.effect", h("p.from", h("span" + (w.state === "ready" ? ".warn" : ""), { ready: "Waits for you", landed: "In the main code", working: "Being worked on" }[w.state] ?? "Being checked"), h("span.faint", since(w.at)), h("span.faint", agentName(w.who.replace(/@.*$/, "")))),
  h("h1", w.title), w.changes.map(change), h("div.acts", h("button.btn", { onclick: () => { S.sel.team = "lane:" + w.id; go("team"); } }, "See the work")));

// --- the real file ---

const why = { before: "before a change", putback: "before an older copy came back", asked: "you asked for it" };
function real(x) {
  const say = (path, body, done) => async () => { await rp("/database/" + path, body); toast(done); await load(true); };
  const last = x.open.length;
  return h("section.panel", h("header", h("h2.mono", x.file)), h("p.what", `The database on this computer. ${plural(x.rows, "row")}, ${size(x.size)}.`),
    x.note && h("p.warn", x.note),
    last && !x.keeper ? [h("p", `${plural(last, "step")} of the main code ${last === 1 ? "is" : "are"} not in it yet:`), h("ul.plain.mono", x.open.map((s) => h("li", s)))] : last ? h("p", `${plural(last, "step")} not in it yet. ${x.keeper} keeps its own list of them, so let ${x.keeper} take them. Keep a copy first.`) : !x.note && h("p.dim", "It has everything the main code asks for."),
    h("div.acts", last && !x.keeper ? act("Update this database", async () => {
      if (await sheet("Update this database?", [h("p", "Revlock tries it on a copy first. If that works, it keeps a copy of today's state and then changes the real one. If anything fails, nothing is changed."), h("ul.plain.mono", x.open.map((s) => h("li", s)))], "Update it", () => rp("/database/apply", { file: x.file }), ".ask")) toast("Updated. The copy from before is kept."), await load(true);
    }, ".ask") : null, act("Keep a copy now", say("keep", { file: x.file }, "A copy is kept on this computer."))),
    x.copies.length ? h("details", h("summary", `${plural(x.copies.length, "kept copy", "kept copies")}, on this computer only`), h("ul.copies", x.copies.map((c) => h("li", h("span", since(c.at), h("span.dim", `, ${why[c.why] ?? c.why}, ${size(c.size)}`)), h("button.btn.lnk", { onclick: async () => {
      if (await sheet("Put this copy back?", h("p", "The database becomes what it was then. Whatever was written since is gone from it, but Revlock keeps a copy of today's state first, so you can come back."), "Put it back", () => rp("/database/putback", { file: x.file, copy: c.id }), ".ask")) toast("It is back."), await load(true);
    } }, "Put it back"))))) : null);
}

// --- tables ---

const users = (d, t) => d.tables.filter((x) => x !== t && x.columns.some((c) => c.to?.table === t.name)).map((x) => x.name);
const owners = (d, t) => [...new Set(t.columns.filter((c) => c.to && c.to.table !== t.name).map((c) => c.to.table))];

/** The tables as a map: what others lean on stands on the left. */
function chart(d, pick) {
  const at = new Map(), by = new Map(d.tables.map((t) => [t.name, t])), depth = (n, seen = new Set()) => {
    if (at.has(n)) return at.get(n);
    if (seen.has(n)) return 0;
    seen.add(n);
    const up = owners(d, by.get(n)).filter((x) => by.has(x)).map((x) => depth(x, seen) + 1);
    const v = Math.min(5, Math.max(0, ...up));
    return at.set(n, v), v;
  };
  const tied = d.tables.filter((t) => owners(d, t).some((x) => by.has(x)) || users(d, t).length), cols = [];
  if (tied.length < 2 || tied.length > 40) return null;
  for (const t of tied) (cols[depth(t.name)] ??= []).push(t.name);
  const W = 176, H = 34, GX = 64, GY = 12, rows = cols.filter(Boolean), pos = new Map(), high = Math.max(...rows.map((c) => c.length)) * (H + GY) - GY;
  rows.forEach((c, x) => {
    if (x) c.sort((a, b) => mid(a) - mid(b));
    const top = (high - c.length * (H + GY) + GY) / 2;
    c.forEach((n, y) => pos.set(n, [x * (W + GX), top + y * (H + GY)]));
  });
  function mid(n) { const l = owners(d, by.get(n)).map((x) => pos.get(x)?.[1]).filter((y) => y !== undefined); return l.length ? l.reduce((a, b) => a + b) / l.length : 1e9; }
  const w = rows.length * (W + GX) - GX, ns = "http://www.w3.org/2000/svg", svg = document.createElementNS(ns, "svg"), lines = [];
  svg.setAttribute("viewBox", `0 0 ${w} ${high}`); svg.setAttribute("aria-hidden", "true");
  for (const t of tied) for (const c of t.columns) {
    const a = c.to && pos.get(c.to.table), b = pos.get(t.name);
    if (!a || c.to.table === t.name) continue;
    const p = document.createElementNS(ns, "path"), y1 = a[1] + H / 2, y2 = b[1] + H / 2, x1 = a[0] + W, x2 = b[0], k = Math.max(24, Math.abs(x2 - x1) / 2);
    p.setAttribute("d", x2 > a[0] ? `M${x1} ${y1}C${x1 + k} ${y1} ${x2 - k} ${y2} ${x2} ${y2}` : `M${a[0]} ${y1}C${a[0] - 30} ${y1} ${x2 - 30} ${y2} ${x2} ${y2}`);
    if (c.to.guess) p.setAttribute("stroke-dasharray", "3 4");
    svg.append(p); lines.push([p, t.name, c.to.table]);
  }
  const box = h("div.dbmap", { style: `width:${w}px;height:${high}px` });
  box.append(svg);
  const light = (n) => { box.classList.toggle("lit", !!n); for (const [p, a, b] of lines) p.classList.toggle("on", a === n || b === n); for (const e of box.querySelectorAll("button")) e.classList.toggle("on", e.dataset.n === n || lines.some(([, a, b]) => (a === n && b === e.dataset.n) || (b === n && a === e.dataset.n))); };
  for (const [n, [x, y]] of pos) box.append(h("button", { "data-n": n, style: `left:${x}px;top:${y}px;width:${W}px;height:${H}px`, onclick: () => pick(n), onmouseenter: () => light(n), onmouseleave: () => light(), onfocus: () => light(n), onblur: () => light() }, h("span.ell", n)));
  return h("div.dbscroll", { tabindex: "0", role: "group", "aria-label": "How the tables are tied together" }, box);
}

function table(d, t, open) {
  const up = owners(d, t), down = users(d, t), link = (n) => (d.tables.some((x) => x.name === n) ? h("button.txt", { onclick: () => open(n) }, n) : n), many = (l) => l.flatMap((n, i) => [i ? ", " : "", link(n)]);
  return h("section.tin", h("h1.mono", t.name), up.length ? h("p", "Belongs to ", many(up)) : null, down.length ? h("p", "Used by ", many(down)) : null,
    h("ul.cols", t.columns.map((c) => h("li", h("span.mono", c.name), h("span", c.kind), h("span.dim", [c.key && "tells the rows apart", !c.key && c.need && "must be filled in", !c.key && c.unique && "no two the same", c.to && (c.to.guess ? `points to ${c.to.table}, nothing checks it` : `points to ${c.to.table}`)].filter(Boolean).join(", "))))));
}

/** The whole database: its map, and the real file when there is one on this computer. */
const whole = (d, open) => h("section.db", d.tables.length ? chart(d, open) : h("p.none", "There is no table yet."), d.real?.map(real),
  d.note && [h("p.warn", "The files that build it do not run one after another, so this was only read:"), h("pre.snip.dim", d.note)],
  !d.note && !d.tried && h("p.dim", `Read from the files. Revlock does not connect to your ${d.kind === "Prisma" ? "database" : d.kind}.`));

export function drawData(d) {
  const one = d.databases.length === 1, job = (w) => ({ key: "w" + w.id, title: w.title, sub: since(w.at), tone: w.state === "ready" ? "ask" : active(w) ? "on" : "", body: () => work(w) });
  if (!d.databases.length) return right().replaceChildren(h("div.guidebox", h("h1", "No database was found."), h("p", "Revlock looks for SQL migrations, schema.sql, Prisma and SQLite files in the project. It found none.")));
  const base = (x) => {
    const open = (n) => { pick("data", x.name + "/" + n); drawData(d); }, late = x.real?.some((f) => f.open.length);
    return [one ? "Tables" : x.kind + " " + x.name, [{ key: x.name, title: "All of it", sub: late ? "The file here is behind the code" : x.real?.[0]?.file ?? x.kind, tone: late ? "ask" : "", body: () => whole(x, open) },
      ...x.tables.map((t) => ({ key: x.name + "/" + t.name, title: t.name, sub: plural(t.columns.length, "field"), body: () => table(x, t, open) }))]];
  };
  panes("data", [["About to change", d.work.filter(active).map(job)], ...d.databases.map(base), ["Changed lately", d.work.filter((w) => !active(w)).map(job)]]);
}
