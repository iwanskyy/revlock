// Routines: work that comes back, ways of doing it that worked, and what is learned when something goes wrong. Also the forecast
// before work starts, the look back after it, the film of a proof, and questions about the project.
import { h, S, rp, act, sure, toast, attempt, load, go, jump, refresh, right, since, demo, link, projectState, projectScope, inProject } from "./app.js";
import { sheet, md, fold, span } from "./safety.js";
import { agentName } from "./relay.js";
import { loadWatch, watchItems } from "./night.js";
import { checkupItem, loadCheckup } from "./checkup.js";
import { panes, pick } from "./panes.js";
import { showDoc, tied, toFile } from "./screens.js";
import { readTable, tableView, tableEdit, sheetView, notesGraph } from "./desk.js";
import { plural } from "./choose.js";

const panel = (id, t, what, ...k) => h("section.panel.goal", { id }, h("header", h("h2", t)), h("p.what", what), k);
const usd = (x) => "$" + (Number.isInteger(x) ? x : x.toFixed(2));
const redo = () => load(true);

// --- the screen ---

const D = projectState(() => ({ job: null, recipe: null, fresh: null, lesson: {} }));
export const loadRoutines = () => Promise.all([rp("/routines"), rp("/lessons"), demo ? null : loadWatch(), demo ? null : loadCheckup()]).then(([d, lessons, watch, checkup]) => ({ ...d, lessons, watch, checkup }));
export function routinesNow(d) {
  const on = d.jobs.filter((j) => j.on).length + (d.watch?.night ? 1 : 0) + (d.watch?.clean ? 1 : 0), wait = d.recipes.filter((r) => r.state === "proposed").length + d.ideas.length + d.lessons.filter((l) => l.rule).length;
  return (on ? `${plural(on, "job")} ${on === 1 ? "runs" : "run"} by itself.` : "Nothing runs by itself.").replace("jobs run by itself", "jobs run by themselves") + (wait ? ` ${plural(wait, "suggestion")} for you.` : "");
}

const days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"], hour = (n) => String(n).padStart(2, "0") + ":00";
const when = (j) => ({ night: `Every day at ${hour(j.hour)}`, week: `Every ${days[j.day]} at ${hour(j.hour)}`, failed: "When the newest version fails its check" })[j.when];
const ready = [
  ["Renew old packages", { title: "Renew old packages", when: "week", day: 1, hour: 3, each: 2, month: 10, text: "Look which packages are outdated. Renew those that fix a security problem, and those with small, safe steps. Leave big new versions out and name them in your summary.", points: ["The check still passes with the new packages"] }],
  ["Repair a failed check", { title: "Repair the check", when: "failed", day: 1, hour: 3, each: 3, month: 20, text: "The newest version fails its check. Find the cause and repair that. Never switch a test off or make it weaker to get it to pass.", points: ["The check passes"] }],
  ["Test what no test reaches", { title: "Test what no test reaches", when: "week", day: 6, hour: 4, each: 3, month: 12, text: "Find the part that matters most and that no test reaches. Write tests for it that would fail if it broke. Change no other code.", points: ["The new tests pass"] }],
  ["Bring the README up to date", { title: "Bring the README up to date", when: "week", day: 0, hour: 5, each: 1, month: 4, text: "Compare the README and the docs with what the code does now. Correct what is no longer true. Add nothing that the code does not show.", points: [] }],
];

function jobForm(d) {
  const j = D.job, set = (k) => (e) => (j[k] = e.target.value), t = h("input.in", { value: j.title, placeholder: "For example: Look after the packages", "aria-label": "What is to be done", oninput: set("title") });
  const text = h("textarea", { rows: 4, placeholder: "What exactly, and what must not be touched", "aria-label": "What exactly", oninput: set("text") }), pts = h("textarea", { rows: 2, placeholder: "One point per line, for example: The check still passes", "aria-label": "What must work at the end", oninput: (e) => (j.points = e.target.value.split("\n")) });
  text.value = j.text ?? ""; pts.value = (j.points ?? []).join("\n");
  const pick = (label, l, now, f) => h("select.in", { "aria-label": label, onchange: (e) => { f(e.target.value); drawRoutines(d); } }, l.map(([v, n]) => h("option", { value: v, selected: String(v) === String(now) }, n)));
  const num = (label, k, min, max) => h("input.in", { type: "number", min, max, step: 0.5, value: j[k], "aria-label": label, oninput: (e) => (j[k] = Number(e.target.value)) });
  const kept = d.recipes.filter((r) => r.state === "kept");
  return h("div.form.jobform", h("label", "What is to be done", t), h("label", "What exactly", text), h("label", "What must work at the end", pts),
    kept.length ? h("label", "By a recipe", pick("By a recipe", [["", "None"], ...kept.map((r) => [r.id, r.title])], j.recipe ?? "", (v) => (j.recipe = v))) : null,
    h("div", h("div.lb", "When"), h("div.pair", pick("When", [["night", "Every day"], ["week", "Every week"], ["failed", "When a check fails"]], j.when, (v) => (j.when = v)), j.when === "week" && pick("Day", days.map((n, i) => [i, n]), j.day, (v) => (j.day = Number(v))), j.when !== "failed" && pick("Hour", Array.from({ length: 24 }, (_, i) => [i, hour(i)]), j.hour, (v) => (j.hour = Number(v))))),
    d.agents.length > 1 ? h("label", "Who does it", pick("Who does it", [["", "Whoever is there"], ...d.agents.map((a) => [a.id, a.title])], j.agent ?? "", (v) => (j.agent = v))) : null,
    h("div", h("div.lb", "Limits"), h("div.limit", h("span", "$"), num("Dollars each time", "each", 0.5, 100), h("span", "each time, $"), num("Dollars a month", "month", 0.5, 1000), h("span", "a month")), h("p.dim", "At the limit it stops. With a subscription no money is taken: it is what the work would cost, so a job cannot use up your whole limit.")),
    h("div.acts", act(j.id ? "Save" : "Switch it on", async () => { await rp("/jobs", { ...j, points: (j.points ?? []).filter((p) => p.trim()) }); toast(j.id ? "Saved" : "It is on. What it makes waits for you."); D.job = null; await redo(); }, ".ask"), h("button.btn", { onclick: () => { D.job = null; drawRoutines(d); } }, "Cancel")));
}
function jobRow(j, d) {
  const does = (what, say) => async () => { const r = await rp(`/jobs/${j.id}/${what}`, {}); toast(say ?? r.note ?? "Done"); await redo(); }, used = j.spent > 0 ? `, ${usd(+j.spent.toFixed(2))} of ${usd(j.month)} used this month` : `, up to ${usd(j.month)} a month`;
  return h("li", h("div", h("div.t", j.note === "At work now." && h("i.pulse"), j.title), h("div.dim", (j.on ? when(j) : "Switched off") + `, up to ${usd(j.each)} each time${used}.`),
    h("div.dim", j.last ? `Last time ${since(new Date(j.last * 1000).toISOString())}. ${j.note ?? ""}` : j.on ? "It has not run yet." : ""),
    h("div.acts", act("Do it now", does("now")), j.issue && h("button.btn", { onclick: () => jump("issues", j.issue) }, "Open " + j.issue), h("button.btn", { onclick: () => { D.job = { ...j }; drawRoutines(d); } }, "Change"), act(j.on ? "Switch off" : "Switch on", does(j.on ? "off" : "on", j.on ? "Switched off" : "It is on again")),
      h("button.btn.lnk", { onclick: async () => { if (await sheet("Take this job away?", h("p", "What it made so far stays."), "Take it away", () => rp(`/jobs/${j.id}/remove`, {}), ".dan")) await redo(); } }, "Take away"))));
}

export const emptyRecipe = () => ({ title: "", when: "", steps: "", points: [], files: [] });
function recipeForm(d, own) {
  const x = own ? (D.fresh ??= emptyRecipe()) : D.recipe, area = (rows, label, v, hint, f) => { const t = h("textarea", { rows, "aria-label": label, placeholder: hint, oninput: () => f(t.value) }); t.value = v; return h("label", label, t); }, split = (s) => s.split("\n").map((l) => l.trim()).filter(Boolean);
  return h("div.form.jobform.recform", h("label", "Name", h("input.in", { value: x.title, placeholder: "For example: Add a language", "aria-label": "Name", oninput: (e) => (x.title = e.target.value) })), h("label", "For which work", h("input.in", { value: x.when, placeholder: "For example: Whenever a new language is wanted", "aria-label": "For which work", oninput: (e) => (x.when = e.target.value) })),
    area(6, "The steps", x.steps, "1. Copy en.json\n2. Translate each text\n3. Add the language to the menu", (v) => (x.steps = v)), area(6, "What must work at the end", x.points.join("\n"), "One point per line", (v) => (x.points = split(v))), area(2, "Files it usually changes", x.files.join("\n"), "One per line", (v) => (x.files = split(v))),
    h("div.acts", act("Keep it", async () => { await rp("/recipes", x); toast("Kept. AI tools know it from now on."); if (own) D.fresh = null; else D.recipe = null; await redo(); }, ".ask"), h("button.btn", { onclick: () => { if (own) D.fresh = null; else D.recipe = null; drawRoutines(d); } }, own ? "Clear" : "Cancel")));
}
function recipeRow(x, d, first) {
  const idea = x.state === "idea", open = x.state !== "kept", edit = (label, cls = "") => h("button.btn" + cls, { onclick: () => { D.recipe = structuredClone(x); drawRoutines(d); } }, label);
  return h("li", h("div", h("div.t", x.title), h("div.dim", idea ? x.why : open ? `${agentName(x.by)} suggests this for: ${x.when}` : x.when, !open && x.uses ? ` Used ${plural(x.uses, "time")}, ${x.clean} right the first time.` : ""),
    h("details", h("summary", "Read it"), md(x.steps), x.points.length ? [h("h3", "What must work at the end"), h("ul.plain", x.points.map((p) => h("li", span(p))))] : null, x.files.length ? h("p.faint.mono", x.files.join(", ")) : null),
    h("div.acts", open ? [act("Keep it", async () => { await rp("/recipes", x); toast("Kept. AI tools know it from now on."); await redo(); }, first ? ".ask" : ""), edit("Change it first"), act("No", async () => { await rp(idea ? `/recipe-ideas/${x.from}/drop` : `/recipes/${x.id}/drop`, {}); await redo(); })]
      : [h("button.btn", { onclick: () => useRecipe(x) }, "Use it"), edit("Change"), sure("Take away", async () => { await rp(`/recipes/${x.id}/drop`, {}); await redo(); }, ".lnk")])));
}
/** A new issue that is done by a recipe. */
async function useRecipe(x) {
  const t = h("input.in", { placeholder: "What needs doing this time?", "aria-label": "What needs doing this time?" });
  const o = await sheet("Use “" + x.title + "”", [h("p.dim", "This writes down an issue that is to be done by this recipe. You then choose who does it."), h("div.form", t)], "Write it down", () => rp("/issues", { title: t.value, points: x.points, recipe: x.id }));
  if (o) await jump("issues", o.id);
}

function lessonRow(l, first) {
  const slot = h("div"), say = (text) => async () => { await rp("/lessons/" + l.key, { text }); delete D.lesson[l.key]; toast(text ? "It is a rule now. Every AI tool gets it before it starts." : "Put away"); await redo(); };
  const show = () => {
    if (D.lesson[l.key] == null) return slot.replaceChildren(...[l.rule && h("p", h("span.dim", "Rule that would prevent it: "), span(l.rule)), l.tip && h("p.dim", l.tip), l.by && l.rule && h("p.faint", "Worded by " + agentName(l.by) + "."),
      h("div.acts", l.rule && act("Make it a rule", say(l.rule), first ? ".ask" : ""), h("button.btn", { onclick: () => { D.lesson[l.key] = l.rule ?? ""; show(); } }, l.rule ? "Change it first" : "Write a rule"), act("Put away", say(""), ".lnk"))].filter(Boolean));
    const t = h("textarea", { rows: 3, "aria-label": "The rule", placeholder: "One plain sentence", oninput: () => (D.lesson[l.key] = t.value) });
    t.value = D.lesson[l.key];
    slot.replaceChildren(h("div.form", t, h("div.acts", act("Make it a rule", () => (t.value.trim() ? say(t.value)() : toast("Write the rule first", true)), ".ask"), h("button.btn", { onclick: () => { delete D.lesson[l.key]; show(); } }, "Cancel"))));
  };
  show();
  return h("li", h("div", h("div.t", span(l.what)), h("div.dim", l.times > 1 ? `${plural(l.times, "time")} in the last weeks.` : "Once in the last weeks."),
    h("details", h("summary", "Where it happened"), l.cases.map((c) => h("div.case", h("button.txt", { onclick: () => { S.sel.team = "lane:" + c.lane; go("team"); } }, c.title), h("span.faint", " " + since(new Date(c.at * 1000).toISOString())), h("pre.snip.dim", c.text)))), slot));
}

export function drawRoutines(d) {
  const can = d.agents.length, one = (row) => h("ol.tasks.flat.one1", row), title = (l) => l.what.replace(/[`*]/g, "");
  const start = (v) => { D.job = { hour: 3, day: 1, when: "night", each: 2, month: 20, title: "", text: "", points: [], ...structuredClone(v) }; drawRoutines(d); document.querySelector(".jobform input")?.focus(); };
  const props = [...d.recipes.filter((x) => x.state === "proposed"), ...d.ideas], kept = d.recipes.filter((x) => x.state === "kept");
  const recipe = (x, i) => ({ key: "r" + (x.id ?? x.from), title: x.title, sub: x.state === "kept" ? "Kept" : "Suggested", tone: x.state === "kept" ? "" : "ask", body: () => D.recipe && D.recipe.title === x.title ? recipeForm(d) : one(recipeRow(x, d, !i)) });
  panes("routines", [
    ["By itself", [...checkupItem(d), ...watchItems(d.watch), ...d.jobs.map((j) => ({ key: "j" + j.id, title: j.title, sub: j.on ? when(j) : "Off", tone: j.on ? "ok" : "", body: () => (D.job?.id === j.id ? jobForm(d) : one(jobRow(j, d))) })),
      { key: "job", title: "Add a job", tone: "add", body: () => panel("jobs", "Work that comes back", "An AI tool does it at the time you set, as long as this computer is on. If it was off, it is done once when it is back. Nothing goes in without you.",
        !can ? h("p.none", "This needs Claude Code or Codex on the computer where Revlock runs, on macOS or Linux.") : D.job && !D.job.id ? jobForm(d) : h("div.picks", ready.map(([n, v]) => h("button.btn", { onclick: () => start(v) }, n)), h("button.btn", { onclick: () => start({}) }, "Something else"))) }]],
    ["Recipes", [...props.map(recipe), ...kept.map(recipe),
      { key: "recipe", title: "Write a recipe", tone: "add", body: () => panel("recipes", "Recipes", "A way of doing something that worked here. AI tools read the ones you keep before they start, so the next time does not begin from nothing.", recipeForm(d, true)) }]],
    ["What went wrong", d.lessons.map((l, i) => ({ key: "l" + l.key, title: title(l), sub: l.times > 1 ? plural(l.times, "time") : "", body: () => one(lessonRow(l, !i)) }))]]);
}
/** Opens the form for a recipe drawn from finished work. */
export async function recipeFrom(lane) { D.fresh = await rp("/recipes/draft/" + lane); pick("routines", "recipe"); await go("routines"); }

// --- before and after a piece of work ---

/** What it will probably cost, counted from finished work and never guessed. */
export function forecast(o) {
  const box = h("div.advice", { hidden: true });
  if (!demo && o.state !== "done") rp("/forecast?issue=" + encodeURIComponent(o.id)).then((f) => { box.replaceChildren(h("h2", "What to expect"), h("p" + (f.known ? "" : ".dim"), f.text), ...f.hints.map((t) => h("p.dim", t))); box.hidden = false; }, () => {});
  return box;
}
export function goalForecast(g, skip) {
  const p = h("p.dim", "\u00a0"), at = { n: 0 };
  p.again = () => { const n = ++at.n; rp(`/goals/${g.id}/forecast?skip=${skip().join(",")}`).then((f) => { if (n === at.n) p.textContent = [f.text, ...f.hints].join(" "); }, () => p.remove()); };
  if (demo) p.hidden = true; else p.again();
  return p;
}

/** Which recipe an issue follows. Shown once there is one to choose. */
export function recipePick(o) {
  const box = h("section.proof", { hidden: true });
  if (!demo && o.state !== "done") rp("/recipes").then((l) => {
    const kept = l.filter((x) => x.state === "kept"), now = kept.find((x) => x.id === o.recipe);
    if (!kept.length) return;
    box.append(h("h2", "By a recipe"), h("select.in", { "aria-label": "Recipe", onchange: (e) => attempt(async () => { await rp("/issues/" + o.id, { recipe: e.target.value }); await load(); }) }, h("option", { value: "" }, "None"), kept.map((x) => h("option", { value: x.id, selected: x === now }, x.title))), h("p.dim", now ? now.when : "A way that worked before. Whoever does this gets it and follows it."));
    box.hidden = false;
  }, () => {});
  return box;
}

const wrong = { check: "Failed its check", conflict: "Changed the same as somebody else", structure: "Did not fit the structure", review: "A second AI found", circle: "Went in circles", time: "Took too long", limit: "Ran out of its limit", blocked: "Wanted to reach a closed place" };
/** What a piece of work cost against what was expected, and what went wrong on the way. */
export function lookBack(l) {
  const box = h("section.proof", { hidden: true });
  if (!demo && l?.agent) rp(`/lanes/${l.id}/back`).then((b) => {
    if (!b.runs && !b.troubles.length) return;
    const e = b.expected, over = e && b.cost_usd > e.high * 1.1, open = b.lessons.filter((x) => x.rule);
    box.append(...[h("h2", "Looking back"), b.runs ? h("p", `${b.minutes >= 1 ? plural(Math.round(b.minutes), "minute") : "Under a minute"} of work` + (b.cost_usd ? `, worth $${b.cost_usd.toFixed(2)}` : "") + (e ? `. Expected were $${e.low.toFixed(2)} to $${e.high.toFixed(2)}` + (over ? ", so it took more than usual." : ".") : ".")) : null,
      b.troubles.length ? h("ul.finds", b.troubles.map((t) => h("li", h("div.t", wrong[t.kind] ?? t.kind), h("div.dim", span(t.text.split("\n")[0]))))) : b.runs ? h("p.dim", "Nothing went wrong on the way.") : null,
      h("div.acts", open.length ? h("button.btn.ask", { onclick: () => go("routines") }, `See ${plural(open.length, "lesson")}`) : null, l.state === "landed" ? act("Make a recipe of it", () => recipeFrom(l.id)) : null)].filter(Boolean));
    box.hidden = false;
  }, () => {});
  return box;
}

// --- the film of a proof ---

/** Plays the pictures one after another. It never starts by itself, and each step can be pressed. */
export function film(name, opened) {
  const box = h("div.film", h("button.btn", { onclick: () => attempt(async () => { box.firstChild.disabled = true; try { play(await rp("/films/" + name)); opened(); } catch (e) { box.firstChild.disabled = false; throw e; } }) }, "Watch the film"));
  const play = (f) => {
    const img = h("img", { alt: "Film of the page being used" }), ring = h("i.press", { hidden: true }), bar = h("input", { type: "range", min: 0, max: f.length, value: 0, step: 10, "aria-label": "Place in the film", oninput: () => { stop(); show(Number(bar.value)); } });
    const btn = h("button.btn", { onclick: () => (on ? stop() : start()) }, "Pause"), rows = f.steps.map((s) => h("li", h("button.row", { onclick: () => { stop(); show(Math.max(0, s.at - 300)); } }, h("span.t", s.text), h("span." + (s.ok ? "ok" : "bad"), s.ok ? "Worked" : "Did not work"))));
    let on = 0, at = 0, last = 0, shown = -1;
    const show = (t) => {
      at = Math.min(t, f.length);
      let i = f.frames.findIndex((x) => x.at > at);
      i = i < 0 ? f.frames.length - 1 : Math.max(0, i - 1);
      if (i !== shown) img.src = "data:image/jpeg;base64," + f.frames[(shown = i)].jpg;
      bar.value = at;
      const p = f.steps.find((s) => s.x && at >= s.at - 250 && at < s.at + 550);
      ring.hidden = !p;
      if (p) ring.style.left = p.x * 100 + "%", (ring.style.top = p.y * 100 + "%");
      const now = f.steps.findLastIndex((s) => at >= s.at - 250);
      rows.forEach((r, n) => r.classList.toggle("now", n === now));
    };
    const tick = (t) => { if (!on || !box.isConnected) return (on = 0); show(at + Math.min(100, t - last)); last = t; if (at >= f.length) return stop(); on = requestAnimationFrame(tick); };
    const start = () => { if (at >= f.length) at = 0; btn.textContent = "Pause"; last = performance.now(); on = requestAnimationFrame(tick); }, stop = () => { cancelAnimationFrame(on); on = 0; btn.textContent = at >= f.length ? "Again" : "Play"; };
    box.replaceChildren(h("div.screen", img, ring), h("div.filmbar", btn, bar), h("ol.filmsteps", rows));
    show(0); start(); btn.focus();
  };
  return box;
}

// --- questions about the project ---

const Q = projectState(() => ({ text: "", agent: "", prev: "", doc: null }));
const placeNote = { changed: "This line is different now", moved: "", gone: "This is not there any more", same: "" };
const named = (x) => { const id = x.file.startsWith("doc:") && x.file.slice(4), t = id && S.data.brain?.docs?.find((v) => String(v.id) === id)?.title; return id ? `${t ?? "Document " + id}, line ${x.now || x.line}` : `${x.file}:${x.now || x.line}`; };
function place(x, open) {
  return h("li", h("button.txt.mono", { onclick: () => open(x) }, named(x)), x.note && h("span.dim", "  " + x.note), h("pre.snip", x.text), placeNote[x.state] && h("div.warn", placeNote[x.state] + "."));
}
function reply(x, first, open) {
  const again = () => { Q.prev = x.id; load(true).then(() => document.querySelector(".askform textarea")?.focus()); };
  return h("section.answer", h("h2", x.question), x.state === "running" ? h("p", h("i.pulse"), ` ${agentName(x.agent)} reads the project. `, h("button.txt", { onclick: () => jump("agents", x.id) }, "Watch it"))
    : [x.stale ? h("p.warn", `${plural(x.stale, "place")} this rests on changed since then, so it may no longer be true.`) : x.commits_since ? h("p.dim", `${plural(x.commits_since, "commit")} later, every place it rests on still says the same.`) : null,
      x.state === "failed" ? h("p.warn", x.text) : first ? md(x.text) : fold(md(x.text)),
      x.outdated.length ? [h("h3", "Descriptions that are out of date"), h("ul.refs", x.outdated.map((o) => h("li", h("button.txt.mono", { onclick: () => open(o) }, named(o)), h("div.warn", "Says: " + o.says), h("div", "True is: " + o.but))))] : null,
      x.refs.length ? h("details", h("summary", `Where this is written, ${plural(x.refs.length, "place")}`), h("ul.refs", x.refs.map((r) => place(r, open)))) : null,
      h("div.nf", h("span.faint", `${agentName(x.agent)} · ${since(new Date(x.at * 1000).toISOString())}${x.cost_usd ? ` · worth $${x.cost_usd.toFixed(2)}` : ""}`), h("span", x.state === "done" && h("button.btn.lnk", { onclick: again }, "Ask further"), (x.stale || x.state === "failed") && act("Ask again", async () => { await rp("/answers", { question: x.question, agent: Q.agent }); await rp(`/answers/${x.id}/drop`, {}); await redo(); }, ".lnk"), act("Remove", async () => { await rp(`/answers/${x.id}/drop`, {}); await redo(); }, ".lnk")))]);
}
export function askView(d, toFile) {
  const t = h("textarea", { rows: 2, "aria-label": "Your question", placeholder: "For example: What happens when a payment fails?", oninput: () => (Q.text = t.value), onkeydown: (e) => { if (e.key === "Enter" && !e.shiftKey) e.preventDefault(), ask.click(); } }), prev = d.answers.find((a) => a.id === Q.prev);
  t.value = Q.text;
  const can = d.agents ?? [], who = can.length > 1 && h("select.in", { "aria-label": "Who answers", onchange: () => (Q.agent = who.value) }, can.map((a) => h("option", { value: a.id, selected: a.id === Q.agent }, a.title)));
  const ask = act("Ask", async () => { if (!Q.text.trim()) return toast("Write down your question", true); await rp("/answers", { question: Q.text, prev: Q.prev, agent: Q.agent }); Q.text = Q.prev = ""; toast("An AI tool reads the project now. It takes a minute or two."); await redo(); }, ".pri");
  const open = (x) => (x.file.startsWith("doc:") ? showDoc(x.file.slice(4)) : toFile(x.file));
  return [h("h1", "Ask the project"), h("p.dim", "An AI tool reads the code, your notes and your documents and answers in plain words. Every answer names the lines it rests on. Revlock looks them up itself, and warns you when they change."),
    can.length ? h("div.form.askform", prev && h("p", h("span.dim", "Further to: "), prev.question, " ", h("button.btn.lnk", { onclick: () => { Q.prev = ""; load(true); } }, "Not that")), t, h("div.acts", ask, who, h("span.dim", "Worth up to $1 of your AI tool's use. It cannot change anything."))) : h("p.none", "This needs Claude Code or Codex on the computer where Revlock runs, on macOS or Linux."),
    d.answers.map((x, i) => reply(x, !i, open)), !d.answers.length && can.length ? h("p.none", "Nothing asked yet.") : null];
}

const kb = (n) => (n < 1000 ? n + " letters" : Math.round(n / 1000) + " KB of text");
const b64 = (f) => new Promise((ok, no) => { const current = projectScope(), r = new FileReader(); r.onload = () => current() ? ok(r.result.split(",")[1] ?? "") : no(Object.assign(new Error("Project changed"), { staleProject: true })); r.onerror = no; r.readAsDataURL(f); });
const kinds = { table: "Table", canvas: "Sheet", text: "" };
export function docsView(d) {
  if (Q.doc) {
    const x = Q.doc, title = h("input.in", { value: x.title, placeholder: "Name, for example: What customers asked for", "aria-label": "Name", oninput: () => (x.title = title.value) }), save = act("Save", async () => { await rp("/docs", { id: x.id, title: x.title, body: x.body }); Q.doc = null; toast("Saved. AI tools can read it from now on."); await redo(); }, ".pri"), off = h("button.btn", { onclick: () => { Q.doc = null; load(true); } }, "Cancel");
    if (x.kind === "table" || x.kind === "canvas") return [h("h1", x.kind === "table" ? "Table" : "Sheet"), h("div.form.docform.wide", title, x.kind === "table" ? tableEdit(x) : sheetView(x, true), h("div.acts", save, off))];
    const t = h("textarea.doctext", { rows: 14, placeholder: "Paste the text here, or choose a file. [[Name]] leads to another note, issue or file.", "aria-label": "Text", oninput: () => (x.body = t.value) });
    t.value = x.body;
    const file = h("input", { type: "file", accept: ".md,.txt,.markdown,.csv,.tsv,.json,.canvas,.html,.pdf,.docx,.pptx,.xlsx,.png,.jpg,.jpeg,.heic,.webp,text/*", hidden: true, onchange: () => attempt(async () => { const f = file.files[0]; if (!f) return; if (f.size > 5e6) throw new Error("This file is too long: 5 MB are the most here."); say.textContent = ""; const r = await rp("/docs/read", { name: f.name, data: await b64(f) }); x.body = t.value = r.text; if (!x.title) x.title = title.value = f.name.replace(/\.\w+$/, ""); }) }), say = h("span.dim");
    return [h("h1", x.id ? "Change the document" : "Add a document"), h("div.form.docform", title, t, file, h("div.acts", save, h("button.btn", { onclick: () => file.click() }, "Choose a file"), off, say), h("p.dim", "PDF, Word, PowerPoint, Excel, web pages and pictures work too. They are read on your computer, and only the text is kept."))];
  }
  if (Q.graph) return [h("h1", "How it hangs together"), h("p.dim", "Every point is a note or a document, or something they name. Press one to open it."), h("div.acts", h("button.btn", { onclick: () => { Q.graph = false; load(true); } }, "Back to the list")), notesGraph(d, (n) => { const id = n.key.slice(n.key.indexOf(":") + 1); Q.graph = false; if (n.kind === "issue") jump("issues", id); else if (n.kind === "doc") showDoc(id); else if (n.kind === "file") toFile(id); else load(true); })];
  const fresh = (kind) => () => { Q.doc = { title: "", body: "", kind }; load(true); };
  const list = d.docs.map((x) => {
    const body = h("div"), el = h("details.doc1", { open: S.sel.doc === x.id }, h("summary", h("span.t", x.title), h("span.faint", " ", kinds[x.kind] ? [kinds[x.kind], ", "] : null, `${kb(x.size)}, ${since(x.at)}`)), body);
    const show = () => rp("/docs/" + x.id).then((v) => body.replaceChildren(...[v.kind === "table" ? tableView(readTable(v.body)) : v.kind === "canvas" ? sheetView(v) : fold(md(v.body))].flat().filter(Boolean), ...tied("doc", x.id).filter(Boolean), h("div.acts", h("button.btn", { onclick: () => { Q.doc = { id: v.id, title: v.title, body: v.body, kind: v.kind }; load(true); } }, "Change"), sure("Take away", async () => { await rp(`/docs/${x.id}/drop`, {}); await redo(); }, ".lnk"))), (e) => body.replaceChildren(h("p.bad", e.message)));
    el.addEventListener("toggle", inProject(() => { if (el.open) S.sel.doc = x.id, show(); else if (S.sel.doc === x.id) S.sel.doc = null; }));
    return el;
  });
  const site = h("div");
  const phoneCopy = () => {
    const box = h("div"), id = S.repo.id;
    const draw = async () => {
      const c = await link.copied(id);
      box.replaceChildren(h("div.acts", c ? [act("Refresh the copy", async () => { await link.copyNotes(id, S.repo.name); await draw(); }), act("Remove the copy", async () => { await link.dropNotes(id); await draw(); }, ".lnk")] : act("Keep a copy on this device", async () => { await link.copyNotes(id, S.repo.name); await draw(); })),
        h("p.faint", c ? `${plural(c.docs.length, "document")} can be read here while your computer is off.` : "To read the documents here while your computer is off. The copy lies in this browser until you remove it or disconnect."));
    };
    draw();
    return box;
  };
  return [h("h1", "Documents"), h("p.dim", "What the code cannot say: what customers want, how prices work, who decides what. AI tools see the names before they start and read what they need. The text is kept with the project, so your team has it too."),
    h("div.acts", h("button.btn.pri", { onclick: fresh("text") }, "Add a document"), h("button.btn", { onclick: fresh("table") }, "New table"), h("button.btn", { onclick: fresh("canvas") }, "New sheet"), d.docs.length || d.map.notes.length ? h("button.btn", { onclick: () => { Q.graph = true; load(true); } }, "Show how it hangs together") : null, d.docs.length ? act("Make a website", async () => { const r = await rp("/docs/site", {}); site.replaceChildren(h("div.box.guide", h("p", `${plural(r.pages, "page")} written on your computer into `, h("span.mono", r.dir), "."), h("p.dim", "Nothing is public yet. Open index.html to look at it. To publish it, drop the folder on Cloudflare Pages, GitHub Pages or any other free host. All documents of this project are in it, so look through them first."))); }) : null, d.docs.length ? sure("Publish the website", async () => { const r = await rp("/docs/publish", {}); site.replaceChildren(h("div.box.guide", h("p", `${plural(r.pages, "page")} sent to the gh-pages branch of your server.`), r.address ? h("p.dim", "On GitHub, turn on Pages for that branch once. After that the website is here: ", h("a", { href: r.address, target: "_blank", rel: "noopener" }, r.address)) : h("p.dim", "Turn on pages for that branch on your server."))); }) : null), d.docs.length ? h("p.dim", "Publishing makes all documents of this project readable by everybody.") : null, site, link ? phoneCopy() : null, list, !d.docs.length && h("p.none", "None yet. A whole folder of notes comes in with: revlock doc add FOLDER")];
}
