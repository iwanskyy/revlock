// Now: one thing, why it matters, and one button. Whatever else there is waits below, closed, until somebody opens it.
import { h, S, api, rp, act, ago, since, toast, attempt, go, jump, load, pickRepo, right, demo, store, refresh, projectState } from "./app.js";
import { needs } from "./screens.js";
import { answers } from "./relay.js";
import { sheet } from "./safety.js";
import { plural } from "./choose.js";
import { swap, settle } from "./motion.js";

const N = projectState(() => ({ more: false, shown: "", how: "", thought: null, draft: "", thread: null, off: null }));

export async function loadNow() {
  const id = S.repo.id, first = N.of !== id;
  const [d, thread] = await Promise.all([api("/now?repo=" + encodeURIComponent(id)), first ? rp("/thread").catch(() => null) : N.thread]);
  if (id !== S.repo?.id) return d;
  if (first) (N.of = id), (N.thread = thread), (N.closed = false);
  return d;
}
/** The person was away for a while, so the next look asks again where they left off. */
let left = 0;
document.addEventListener("visibilitychange", () => { if (document.hidden) left = Date.now(); else if (left && Date.now() - left > 30 * 60_000) N.of = null; });

const own = { go_on: ["Go on", (n) => jump("issues", n.id)], todo: ["Open it", (n) => jump("issues", n.id)], triage: ["Look at it", (n) => jump("issues", n.id)] };
const key = (n) => (n ? [n.repo, n.kind, n.id, n.title].join("/") : "");
/** What to do about one thing. Another project is opened first. */
export function doIt(n, cls) {
  const [label, f] = own[n.kind] ?? needs[n.kind] ?? ["Open", () => go("home")];
  return act(label, async () => { N.how = "done"; if (n.repo !== S.repo.id && n.kind !== "land") await pickRepo(n.repo); await f(n); }, cls);
}

// --- later ---

const at = (day, hour) => { const d = new Date(); d.setDate(d.getDate() + day); d.setHours(hour, 0, 0, 0); return d; };
function times() {
  const now = new Date(), l = [["In an hour", new Date(Date.now() + 3600_000)]];
  if (now.getHours() < 16) l.push(["This evening", at(0, 18)]);
  l.push(["Tomorrow morning", at(now.getHours() < 4 ? 0 : 1, 9)]);
  const mon = (8 - now.getDay()) % 7 || 7;
  if (mon > 1) l.push(["On Monday", at(mon, 9)]);
  return l;
}
const put = (n, until) => api(`/repos/${n.repo}/later`, { kind: n.kind, id: n.id, title: n.title, at: n.at, until });
function laterRow(n) {
  return h("div.latertimes", { role: "group", "aria-label": "When should it come back?" }, h("span.dim", "Bring it back"), times().map(([label, t]) => act(label, async () => {
    await put(n, Math.floor(t / 1000));
    N.how = "later"; N.off = null;
    await load(true);
    toast("Put off. It comes back by itself.");
  })), h("button.btn.lnk", { onclick: () => { N.off = null; drawNow(S.data.now); } }, "Cancel"));
}

// --- the one thing ---

/** A step that waits for a yes: everything it would do, and the two answers. */
function yesNo(n) {
  const dec = (ok) => async () => { N.how = "done"; await api("/mcp/approvals/" + n.id, { approved: ok, note: "" }); S.pending = S.pending.filter((p) => p.id !== n.id); toast(ok ? "It goes on now" : "It was told no"); setTimeout(() => load(true), 250); };
  return [n.what && h("pre.box.plan", n.what), act("Yes, go on", dec(true), ".ask"), act("No", dec(false))];
}
/** A plan that waits: its tasks and one button that sets it going. Whoever wants to change it opens it. */
function planStart(n) {
  return [h("ol.plain.steps1", n.steps.map((s) => h("li", s))), act(`Start, up to $${n.budget}`, async () => {
    await api(`/repos/${n.repo}/goals/${n.id}/start`, { budget: n.budget, land: false, skip: [] });
    N.how = "done"; toast("It has begun. You see here when something waits for you."); await load(true);
  }, ".ask")];
}

/** What the night watch did while nobody looked. */
function morning(n) {
  return [h("ul.plain.steps1", n.steps.map((s) => h("li", s))), act("Got it", async () => { await api(`/repos/${n.repo}/watch/read`, { until: Number(n.id) }); N.how = "done"; await load(true); }, ".pri")];
}

function card(d) {
  const n = d.now, off = n && N.off === key(n);
  if (!n) return h("section.one", { "data-now": "" }, h("h1", "Nothing waits for you"), h("p.why", d.later.length ? "What you put off comes back by itself." : "Take a break, or say what you want to have next."),
    h("div.acts", h("button.btn.pri", { onclick: () => go("goals") }, "Set a goal"), h("button.btn", { onclick: () => go("issues") }, "See the tasks")));
  const ask = n.kind === "question", waits = !own[n.kind], quick = !off && (n.kind === "approval" ? yesNo(n) : n.kind === "plan" && n.steps ? planStart(n) : n.kind === "morning" ? morning(n) : null);
  return h("section.one", { "data-now": key(n) },
    h("p.from", S.repos.length > 1 ? h("button.txt", { onclick: () => pickRepo(n.repo, n.repo === S.repo.id ? "home" : "now") }, n.name) : h("span", n.name), n.at ? h("span.faint", since(n.at)) : null),
    h("h1", n.title), h("p.why", n.why), n.text && h("p.dim", n.text), quick?.[0],
    ask && !off ? answers(n, n.repo) : null,
    off ? laterRow(n) : h("div.acts", quick?.slice(1), !ask && doIt(n, quick ? "" : waits ? ".ask" : ".pri"), h("button.btn", { onclick: () => { N.off = key(n); drawNow(S.data.now); right().querySelector(".latertimes .btn")?.focus(); } }, "Later")));
}

// --- where was I ---

function thread() {
  const t = N.thread;
  if (!t || N.closed || !t.since || t.repo !== S.repo.id || (!t.was && !t.changed.length)) return null;
  const to = () => (t.view === "code" || t.view === "issues" ? jump(t.view, t.id) : t.view === "team" ? ((S.sel.team = "lane:" + t.id), go("team")) : go(t.view));
  const how = { looked: "You had this open", saved: "You saved this", worked: "This was in progress" }[t.how];
  return h("section.thread", h("header", h("h2", "Where you left off"), h("span.faint", since(t.since)), h("span.g"), h("button.btn.lnk", { onclick: () => { N.closed = true; settle(right(), () => drawNow(S.data.now)); } }, "Got it")),
    h("dl.facts", t.was && [h("dt", how), h("dd", h("button.txt", { onclick: to }, t.was))],
      h("dt", "Changed since"), h("dd", t.changed.length ? t.changed.map((x, i) => [i ? ", " : "", h("span", x)]) : "Nothing"),
      t.next && [h("dt", "Next step"), h("dd", t.next.title)]));
}

// --- thoughts ---

/** Writes a thought down and says where it went. */
export async function jot(text) {
  const t = await api("/thoughts", { text, repo: S.repo?.id ?? "" });
  N.thought = t;
  return t;
}
const place = (t, repo) => async () => { N.thought = await api("/thoughts/" + t.id, { repo }); toast(`Kept in ${N.thought.name}`); await load(true); };
const drop = (t) => async () => { await api("/thoughts/" + t.id, { drop: true }); if (N.thought?.id === t.id) N.thought = null; await load(true); };
/** Where a thought went, or where it could go. */
function went(t, redraw = () => {}) {
  const wrap = (f) => async () => { await f(); redraw(); };
  const others = () => { const s = h("select.in", { "aria-label": "Another project", onchange: () => attempt(wrap(place(t, s.value))) }, h("option", { value: "" }, "Another project…"), S.repos.filter((r) => r.id !== t.repo).map((r) => h("option", { value: r.id }, r.name))); return s; };
  if (t.repo) return h("div.went", h("span.dim", "Kept in ", h("b", t.name), "."), h("button.btn.lnk", { onclick: async () => { document.querySelector("dialog.sheet")?.close(); if (t.repo !== S.repo.id) await pickRepo(t.repo); await jump("issues", t.issue); } }, "Open"), S.repos.length > 1 && others(), act("Take it back", wrap(drop(t)), ".lnk"));
  return h("div.went", h("span.dim", "Which project is it about?"), (t.maybe ?? []).slice(0, 3).map((p) => act(p.name, wrap(place(t, p.repo)))), S.repos.length > 3 && others(), act("Throw it away", wrap(drop(t)), ".lnk"));
}
function jotForm(after) {
  const i = h("textarea.in", { rows: 1, id: "jot", placeholder: innerWidth < 600 ? "Something on your mind?" : "Something on your mind? Write it down and go on.", "aria-label": "Write down a thought", oninput: () => { N.draft = i.value; grow(); }, onkeydown: (e) => { if (e.key === "Enter" && !e.shiftKey && !e.isComposing) e.preventDefault(), f.requestSubmit(); } });
  const grow = () => { i.style.height = "auto"; i.style.height = Math.min(180, i.scrollHeight + 2) + "px"; };
  i.value = N.draft;
  const f = h("form.jot", { onsubmit: (e) => { e.preventDefault(); if (!i.value.trim()) return i.focus(); go_.disabled = true; attempt(async () => { await jot(i.value); N.draft = i.value = ""; grow(); await after(); }).then(() => (go_.disabled = false)); } }, i), go_ = h("button.btn", "Keep it");
  f.append(go_);
  return f;
}
/** The same field from any screen. */
export function thoughtSheet() {
  if (demo || !S.repos.length) return;
  const out = h("div", { "aria-live": "polite" }), draw = () => out.replaceChildren(...(N.thought ? [went(N.thought, draw)] : [])), form = jotForm(async () => { draw(); if (S.view === "now") load(true); });
  N.thought = null;
  sheet("Write it down and go on", [h("p.dim", "Revlock puts it into the project it belongs to. You can look at it when you have time."), form, out], "Done", () => true);
  form.querySelector("textarea").focus();
}

// --- everything else ---

const line = (n, ...end) => h("li", { "data-k": key(n) }, h("div", h("div.t", n.title), h("div.dim", S.repos.length > 1 && h("span.faint", n.name + " · "), n.why)), h("div.ends", end));
const back = (n) => act("Bring it back", async () => { await put(n, 0); N.how = ""; await load(true); });
const when = (t) => { const d = new Date(t * 1000), day = d.toDateString() === new Date().toDateString(); return d.toLocaleString(document.documentElement.lang, { ...(day ? {} : { weekday: "long" }), hour: "2-digit", minute: "2-digit" }); };
const away = (w, b) => api(`/repos/${w.repo}/away`, { kind: w.kind, id: w.id, ...b });
const kind = { goal: "Goal", lane: "Work", issue: "Task" };
export const openWork = async (w) => { if (w.repo !== S.repo.id) await pickRepo(w.repo); if (w.kind === "issue") return jump("issues", w.id); if (w.kind === "goal") return go("goals"); S.sel.team = "lane:" + w.id; return go("team"); };
const work = (w, ...end) => h("li", { "data-k": w.repo + w.kind + w.id }, h("div", h("button.txt.t", { onclick: () => openWork(w) }, w.title), h("div.dim", S.repos.length > 1 && h("span.faint", w.name + " · "), w.busy ? [h("i.pulse"), " An agent is on it"] : kind[w.kind])), h("div.ends", end));
const group = (title, what, ...k) => h("section.grp", h("h2", title), what && h("p.what", what), k);

function rest(d) {
  const lim = h("select.in", { "aria-label": "How many things may be open at once", onchange: () => attempt(async () => { await api("/limit", { limit: +lim.value }); await load(true); }) }, [1, 2, 3, 4, 5, 7, 10, 0].map((n) => h("option", { value: n, selected: n === d.limit }, n ? String(n) : "No limit")));
  return h("div.others",
    d.thoughts.length ? group("Thoughts without a project", null, h("ul.needs", d.thoughts.map((t) => h("li.q", { "data-k": "t" + t.id }, h("div", h("div.t", t.text), went(t)))))) : null,
    d.next.length ? group("After that", "In the order that makes sense. What others wait for comes first.", h("ul.needs", d.next.slice(0, 20).map((n) => line(n, doIt(n, ""))))) : null,
    group("Open right now", null, h("p.what", "What was begun and is not finished, in all projects. Few things at once get done sooner."), h("label.limrow", h("span", "At most"), lim, h("span.dim", "at once. When you start one more, Revlock asks what to put away.")),
      d.open.length ? h("ul.needs", d.open.map((w) => work(w, act("Put away", async () => { await away(w); toast("Put away. Nothing of it is lost."); await load(true); })))) : h("p.none", "Nothing is open.")),
    d.later.length ? group("Put off", null, h("ul.needs", d.later.map((n) => line(n, h("span.faint", when(n.back)), back(n))))) : null,
    d.away.length ? group("Put away", "It waits here until you take it out again.", h("ul.needs", d.away.map((w) => work(w, act("Take it out", async () => { await away(w, { back: true }); await openWork(w); }))))) : null);
}

export function drawNow(d) {
  if (!d) return;
  const r = right(), y = r.scrollTop, f = document.activeElement, typing = f?.id === "jot" && [f.selectionStart, f.selectionEnd], old = r.querySelector(".one"), next = card(d), k = next.dataset.now;
  const more = d.next.length + d.thoughts.length + d.later.length + d.away.length, box = h("div.onebox"), full = d.limit && d.open.length >= d.limit;
  const say = [d.next.length && plural(d.next.length, "more thing"), d.thoughts.length && `${plural(d.thoughts.length, "thought")} to sort`, d.open.length && (d.limit ? d.open.length > d.limit ? `${d.open.length} open, your limit is ${d.limit}` : `${d.open.length} of ${d.limit} open` : `${d.open.length} open`)].filter(Boolean);
  const btn = h("button.btn.lnk.all", { "aria-expanded": String(N.more), onclick: () => { N.more = !N.more; drawNow(S.data.now); } }, N.more ? "Hide the rest" : "Show the rest", !N.more && say.length ? h("span.faint", { style: "margin-left:10px" }, say.map((x, i) => [i ? ", " : "", h("span", x)])) : null);
  const fresh = old && N.shown !== k, parts = () => [h("div.nowpage", thread(), box, demo ? null : jotForm(() => load(true)), N.thought && h("div", { "aria-live": "polite" }, went(N.thought)), more || d.open.length || N.more ? btn : null, N.more ? rest(d) : null)];
  const page = parts();
  box.append(fresh ? old : next);
  if (r.querySelector(".nowpage")) settle(r, () => r.replaceChildren(...page)); else r.replaceChildren(...page);
  if (fresh) swap(old, next, N.how);
  N.shown = k; N.how = "";
  r.scrollTop = y;
  if (typing) { const i = document.querySelector("#jot"); i?.focus(); i?.setSelectionRange(...typing); }
}

/** Enough is open already. Something is put away first, or the person begins anyway. Resolves to "room", "anyway" or null. */
export async function makeRoom(full) {
  let did = null;
  const l = h("ul.needs", full.open.map((w) => h("li", h("div", h("div.t", w.title), h("div.dim", w.name, w.busy ? h("span", " · ", h("span", "An agent is on it")) : null)), act("Put away", async (e) => { await away(w); did = "room"; l.closest("dialog").close(); }))));
  const any = await sheet("One more would be too much", [h("p.dim", "This many things are open already. Which one can wait? Nothing of it is lost, and an agent that works on it stops."), l], "Start anyway", () => "anyway", "");
  if (did) toast("Put away. Nothing of it is lost."), refresh();
  return any ?? did;
}
