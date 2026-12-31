// Reading what changed: both versions beside each other or one below the other, a tick for what was read, and steps
// from change to change on the keyboard. The ticks stay in this browser and fall off when a file changes again.
import { h, S, rp, api, act, attempt, reopen, cmt, store, toast, refresh, load, jump, demo, inProject } from "./app.js";
import { painter } from "./paint.js";
import { plural } from "./choose.js";

export const counts = (f) => [f.add || !f.del ? h("span.ok", "+" + f.add) : null, f.del ? h("span.bad", "-" + f.del) : null];
const side = () => store.get("side") === "1" && innerWidth >= 1000;

// --- what was read ---

const print = (f) => { let n = 5381; for (const r of f.rows) if (r[0] !== "h") for (const c of r[0] + r[3]) n = ((n * 33) ^ c.codePointAt(0)) >>> 0; return n.toString(36) + "." + f.add + "." + f.del; };
const shelf = (id) => `read/${S.repo.id}/${id}`;
const marks = (id) => { try { return JSON.parse(store.get(shelf(id)) ?? "{}"); } catch { return {}; } };
function mark(id, f, on) {
  const m = marks(id);
  if (on) m[f.path] = print(f); else delete m[f.path];
  store.set(shelf(id), Object.keys(m).length ? JSON.stringify(m) : "");
}

// --- one file ---

/** Rows of one run of removed and added lines, put side by side. */
function pairs(rows) {
  const out = [];
  for (let i = 0; i < rows.length; ) {
    const k = rows[i][0];
    if (k === "h" || k === "k") { out.push([rows[i], rows[i++]]); continue; }
    const a = [], b = [];
    while (rows[i]?.[0] === "r") a.push(rows[i++]);
    while (rows[i]?.[0] === "a") b.push(rows[i++]);
    for (let n = 0; n < Math.max(a.length, b.length); n++) out.push([a[n], b[n]]);
  }
  return out;
}

function table(f, pr, comments) {
  const two = side(), tb = h("tbody"), MAX = 1500, wide = two ? 4 : 3, rows = two ? pairs(f.rows) : f.rows;
  const at = (n) => comments.filter((c) => c.file === f.path && c.line === n);
  const seen = new Set(), was = painter(f.path), is = painter(f.path); // the old and the new text are read apart
  const nodes = (l) => l.map((x) => (typeof x === "string" ? document.createTextNode(x) : h("span.own." + x[0], x[1]))) /* code is never translated */;
  let kind = "k";
  const tail = (tr, b) => {
    if (pr && b) { const n = tr.children[two ? 2 : 1]; n.onclick = inProject(() => lineForm(tr, pr, f.path, b, wide)); n.title = "Write a comment on this line"; }
    tb.append(tr);
    if (b) for (const c of at(b)) seen.add(c), tb.append(h("tr", h("td.cm", { colspan: wide }, cmt(c))));
  };
  // The first line of every run of changes is a place the keyboard stops at.
  const stop = (tr, k) => { if (k !== "k" && kind === "k") tr.dataset.change = ""; kind = k; return tr; };
  const one = ([k, a, b, s]) => {
    if (k === "h") { was(null); is(null); kind = "k"; return tb.append(h("tr.h", h("td.own", { colspan: wide }, s || "\u00a0"))); }
    const o = k === "a" ? null : was(s), t = k === "r" ? o : is(s);
    tail(stop(h("tr." + k, h("td.n", a), h("td.n", b), h("td.x", nodes(t))), k), b);
  };
  const both = ([l, r]) => {
    if (l?.[0] === "h") return one(l);
    const same = l && l === r, o = l && nodes(was(l[3])), t = r && nodes(is(r[3]));
    tail(stop(h("tr.s", h("td.n", l?.[1] ?? ""), h("td.x" + (same ? "" : l ? ".rr" : ".no"), o ?? ""), h("td.n", r?.[2] ?? ""), h("td.x" + (same ? "" : r ? ".aa" : ".no"), t ?? "")), same ? "k" : "c"), r?.[2]);
  };
  const add = (from, to) => {
    for (const x of rows.slice(from, to)) two ? both(x) : one(x);
    if (to < rows.length) { const m = h("tr", h("td.cm", { colspan: wide }, h("button.btn", { onclick: () => { m.remove(); add(to, to + MAX); } }, `Show ${rows.length - to} more lines`))); tb.append(m); }
  };
  add(0, MAX);
  const rest = comments.filter((c) => c.file === f.path && !seen.has(c));
  return [rest.length ? h("div.pad", rest.map(cmt)) : null, f.rows.length ? h("div.scroll", h("table.d" + (pr ? ".c" : "") + (two ? ".two" : ""), two && h("colgroup", h("col.cn"), h("col"), h("col.cn"), h("col")), tb)) : h("div.empty", f.note || "No text changes.")].filter(Boolean);
}

/** One changed file. `o.id` is what is being read, and lets the file be ticked off. */
export function fileDiff(f, o = {}) {
  let full = f.more ? null : f, drawn = false;
  const was = o.id ? marks(o.id)[f.path] : null, tick = o.id && !demo ? h("input", { type: "checkbox", "aria-label": `Read ${f.path}`, onclick: (e) => e.stopPropagation(), onchange: () => attempt(async () => { full ??= { ...f, ...(await f.more()) }; mark(o.id, full, tick.checked); d.open = !tick.checked; o.onread?.(); }) }) : null;
  const body = async () => { if (drawn) return; drawn = true; full ??= { ...f, ...(await f.more()) }; d.append(...table(full, o.pr, o.comments ?? [])); };
  const d = h("details.file", { "data-path": f.path }, h("summary.fh", h("span.ell.own", { style: "flex:1" }, f.path), counts(f), tick && h("label.rd", { onclick: (e) => e.stopPropagation() }, tick, h("span", "Read"))));
  d.ontoggle = inProject(() => d.open && attempt(body));
  const read = !!was && !!full && was === print(full);
  if (tick) tick.checked = read || (!!was && !full);
  if (!o.closed && !read) { d.open = true; if (full) { drawn = true; d.append(...table(full, o.pr, o.comments ?? [])); } }
  return d;
}

function lineForm(tr, pr, file, line, wide) {
  if (tr.nextSibling?.dataset?.form) return tr.nextSibling.remove();
  const ta = h("textarea", { "aria-label": `Comment on line ${line}`, placeholder: `Comment on line ${line}` });
  const f = h("tr", { "data-form": 1 }, h("td.cm", { colspan: wide }, h("div.form", ta, h("div", act("Comment", async () => { await rp(`/prs/${pr.id}/comment`, { file, line, body: ta.value }); reopen(); })))));
  tr.after(f);
  ta.focus();
}

// --- all files ---

/** The files of one change, with how far the reading is. */
export function reviewed(files, o) {
  const list = h("div.files"), say = h("span.dim", { role: "status" }), bar = h("i"), hint = h("span.faint.keys", [[".", "next change"], ["]", "next file"], ["v", "read"]].map(([k, n]) => h("span", h("kbd", k), h("span", n))));
  const count = () => { const n = [...list.querySelectorAll(".rd input")].filter((x) => x.checked).length; say.textContent = ""; say.append(h("span", n === files.length ? "Everything is read" : `${n} of ${files.length} files read`)); bar.style.width = (100 * n) / files.length + "%"; };
  const draw = () => { list.replaceChildren(...files.map((f) => fileDiff(f, { ...o, onread: count }))); count(); };
  const how = h("div.tabs.small", { role: "group", "aria-label": "How to show changes" }, [["", "One column"], ["1", "Side by side"]].map(([v, n]) => h("button", { "aria-pressed": String((store.get("side") ?? "") === v), onclick: (e) => { store.set("side", v); for (const b of e.currentTarget.parentElement.children) b.setAttribute("aria-pressed", String(b === e.currentTarget)); draw(); } }, n)));
  draw();
  return h("section.review", demo ? null : h("div.rbar", say, h("span.rline", { "aria-hidden": "true" }, bar), hint, h("span.g"), how), o.pr && toAgent(o.pr), list);
}

/** Comments become a task: the agent that did the work, or another one, gets every remark written since it stopped. */
function toAgent(pr) {
  const slot = h("div");
  if (!pr.comments?.length || demo) return slot;
  rp("/lanes").then(async (l) => {
    const lane = l.find((x) => x.pr === pr.id && x.local && !["landed", "dropped"].includes(x.state));
    if (!lane) return;
    const d = await rp("/agent-runs"), last = Math.max(0, ...d.runs.filter((a) => a.lane === lane.id && !a.role).map((a) => a.started_at));
    const mine = pr.comments.filter((c) => Date.parse(c.created_at) / 1000 > last);
    if (!mine.length || !d.agents.length || d.runs.some((a) => a.lane === lane.id && a.state === "running")) return;
    const note = "The person read the change and wrote:\n" + mine.map((c) => `- ${c.file ? `${c.file}:${c.line}: ` : ""}${c.body}`).join("\n");
    const who = d.agents.find((a) => a.id === lane.agent) ?? d.agents[0];
    slot.append(h("div.box.acts", h("span", `${plural(mine.length, "comment")} the agent has not seen.`), act(`Let ${who.title} work through them`, async () => { const r = await rp(`/lanes/${lane.id}/agent`, { agent: who.id, note }); toast(`${who.title} got your comments.`); await refresh(); await jump("agents", r.id); }, ".pri")));
  }).catch(() => {});
  return slot;
}

// --- keyboard ---

/** Steps through what is open on the right. Says whether the key was meant for it. */
export function reviewKeys(k) {
  const box = document.querySelector(".review"), all = box && [...box.querySelectorAll(".file")];
  if (!all?.length || !".,][v".includes(k)) return false;
  const pane = box.closest(".right"), top = pane.getBoundingClientRect().top, y = (e) => e.getBoundingClientRect().top - top;
  const to = (e, gap) => { pane.scrollTop += y(e) - gap; box.querySelector(".here")?.classList.remove("here"); e.classList.add("here"); };
  const now = all.findLast((f) => y(f) <= 60) ?? all[0];
  if (k === "v") { const t = now.querySelector(".rd input"); t?.click(); const next = all[all.indexOf(now) + 1]; if (t?.checked && next) to(next, 0); return true; }
  if (k === "]" || k === "[") { const f = k === "]" ? all.find((x) => y(x) > 4) : all.findLast((x) => y(x) < -4); if (f) to(f, 0); return true; }
  const l = [...box.querySelectorAll("details[open] [data-change]")], c = k === "." ? l.find((x) => y(x) > 84) : l.findLast((x) => y(x) < 76);
  if (c) to(c, 80);
  return true;
}
