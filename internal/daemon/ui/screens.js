// Overview, Brain and Team: the three screens that show the whole project at once.
import { t as said } from "./lang.js";
import { sheet, fold, span } from "./safety.js";
import { h, S, rp, api, act, sure, coming, ago, st, names, toast, attempt, copy, go, jump, load, refresh, pickRepo, right, newIssue, ranWords, prio, demo, subject, since, toolName, told, ring, stage, isOpen, verbatim, projectScope, inProject } from "./app.js";
import { connectTools } from "./add.js";
import { agentName, addToMain, answers, baton, contractNote, nextSteps, proofCard } from "./relay.js";
import { why } from "./why.js";
import { chooser, plural } from "./choose.js";
import { askView, docsView, lookBack } from "./routines.js";
import { planBoard, cycleLength, numbers } from "./plan.js";
import { River, Tree, Files, still } from "./visual.js";

const who = (s) => (s || "").split("@")[0];
export const list = (l) => (l.length < 2 ? l.join("") : l.slice(0, -1).join(", ") + " and " + l.at(-1));
const base = (p) => p.split("/").pop();
export const activeLane = (l) => !["landed", "dropped"].includes(l.state);
const idle = (l) => l.state === "working" && !!l.baton || l.state === "working" && l.seen_at && Date.now() / 1000 - l.seen_at > 1800;
const by = (l) => l.agent || who(l.owner);
const clashes = (l) => l.overlaps.filter((o) => o.kind === "conflict");

/** What a piece of work is doing, in words anybody understands. */
export function laneNote(l) {
  const w = by(l), c = clashes(l)[0];
  if (l.baton && l.state === "working") return { limit: `${agentName(w)} ran out of its limit`, question: `${agentName(w)} waits for your answer` }[l.baton.why] ?? `${agentName(w)} stopped, somebody can go on`;
  if (c && l.state !== "conflict") return `${w} and ${c.who} changed the same lines`;
  if (idle(l)) return `${w} stopped ${ago(l.seen_at)} ago`;
  return {
    working: `${w} is on it` + (l.files.length ? `, ${plural(l.files.length, "file")} so far` : ""), queued: "waits for its check", checking: "being checked with everything new",
    ready: l.review && !l.review.stale ? { ok: "passed, and a second look found nothing wrong", problems: "passed, but a second look found problems" }[l.review.verdict] ?? "passed, ready to go in" : "passed, ready to go in", failed: l.structure?.length ? "does not fit the structure of the project" : "the check failed", conflict: "clashes with the main code", landed: "done", dropped: "given up",
  }[l.state] ?? l.state;
}

// --- overview ---

let river, riverCurrent;
const needOrder = ["approval", "question", "morning", "plan", "goal", "crash", "main", "diverged", "land", "relay", "fix", "conflict", "review", "recipe", "lesson", "tidy"];
export const needs = {
  question: ["Answer", () => go("agents")], approval: ["Answer", (n) => jump("agents", n.id)], crash: ["Look at it", (n) => jump("issues", n.id)], review: ["Read it", (n) => jump("code", n.id)], main: ["See why", () => go("releases")], diverged: ["See the code", () => go("code")],
  plan: ["Read the plan", () => go("goals")], goal: ["Look at it", () => go("goals")],
  fix: ["See why", (n) => openLane(n.id)], conflict: ["See why", (n) => openLane(n.id)],
  morning: ["See the effects", () => go("effects")], tidy: ["Look at it", () => go("routines")],
  recipe: ["Read it", () => go("routines")], lesson: ["Look at it", () => go("routines")],
  relay: ["Choose who goes on", (n) => openLane(n.id)],
  land: ["Add to main", (n) => addToMain(`/repos/${n.repo}/lanes/${n.id}/land`)],
};
const openLane = (id) => { S.sel.team = "lane:" + id; return go("team"); };

function headline(d, all) {
  const n = all.length, p = d.projects?.find((x) => x.id === S.repo.id), live = p?.live.find((e) => e.name === "prod") ?? p?.live[0], busy = (d.lanes ?? []).filter((l) => activeLane(l) && !idle(l) && l.state === "working").length;
  if (!d.projects) return ["\u00a0", ""];
  const rest = [live ? `${live.version} is live on ${live.name}` + (live.watched ? " and being watched" : "") : "", busy ? `${plural(busy, "piece")} of work in progress` : "", p?.good && !p.since_good ? "the newest code is checked" : ""].filter(Boolean);
  const tail = d.now ? [d.now.text.replace(/ ?(\d+ things? needs? you|Nothing needs you)\.$/, ""), d.now.more].filter(Boolean).join(" ") : rest.length ? list(rest) + "." : "";
  return n ? [n === 1 ? "One thing needs you." : `${n} things need you.`, tail] : ["All good. Nobody needs you.", tail];
}

/** What is going on at this moment: a running check, and work somebody is in the middle of. */
function rightNow(d) {
  const run = d.runs?.find((r) => r.status === "running"), steps = run?.steps ?? [], at = steps.find((s) => s.status === "running"), l = [];
  if (!d.runs || !d.lanes) return coming(3);
  if (run) l.push(h("button.live", { onclick: () => jump("releases", run.id) }, h("i.pulse", { "aria-hidden": "true" }), h("span.t.ell", `Testing “${subject(run, d.commits)}”`),
    h("span.dim", at ? `step ${steps.indexOf(at) + 1} of ${steps.length}` : "starting"), h("span.meter", { "aria-hidden": "true" }, steps.map((s) => h("b." + (s.status === "passed" ? "ok" : s.status === "running" ? "on" : "no"))))));
  const one = (dot) => (x) => h("button.live", { title: x.text, onclick: () => (x.kind === "goal" ? go("goals") : openLane(x.id)) }, h(dot, { "aria-hidden": "true" }), h("span.t.ell", x.text), h("span.dim.ell", x.dim));
  if (d.now) l.push(...d.now.doing.map(one("i.pulse")));
  else for (const w of d.lanes.filter((x) => activeLane(x) && !idle(x) && x.state === "working")) l.push(one("i.pulse")({ id: w.id, text: w.title, dim: laneNote(w) }));
  return l.length ? l.slice(0, 5) : h("p.none", "Nothing is running. No check, and nobody is changing the code.");
}

/** Everything that was done, newest first, each as one sentence. */
function events(d) {
  const l = [], add = (at, key, tone, who, text, to) => at && l.push({ at: typeof at === "string" ? Date.parse(at) / 1000 : at, key, tone, who, text, to });
  for (const c of d.commits ?? []) add(c.time, "c" + c.sha, "", who(c.author), ((m) => (m ? `added “${m[1]}” to the main code` : `saved “${c.subject}”`))(/^Merge #\d+: (.+)/.exec(c.subject)), () => jump("code", c.sha));
  for (const r of d.runs ?? []) if (r.status !== "running") add(r.started_at, "r" + r.id + r.status, r.status === "passed" ? "ok" : r.status === "failed" ? "bad" : "", "Check", `${r.status === "passed" ? "passed" : r.status === "failed" ? "failed" : "was stopped"} for “${subject(r, d.commits)}”`, () => jump("releases", r.id));
  for (const r of d.rel?.releases ?? []) add(r.started_at, "v" + r.id + r.status, r.status === "healthy" ? "ok" : r.status === "failed" || r.status === "rolled_back" ? "bad" : "warn", r.action === "ship" ? "Release" : "Roll back", `${r.version} to ${r.env}: ${names[r.status] ?? r.status}`, () => jump("releases", r.id));
  for (const c of d.calls ?? []) if (c.is_error || c.approval === "pending" || !readOnly.test(c.tool)) add(c.requested_at, "m" + c.id, c.is_error ? "bad" : c.approval === "pending" ? "warn" : "", c.client, toolName(c.tool).replace(/^./, (x) => x.toLowerCase()) + told(c.arguments), () => jump("agents", c.id));
  for (const i of d.issues ?? []) add(i.created_at, "i" + i.id, i.source === "crash" ? "bad" : "", i.source === "crash" ? "Crash" : "Issue", `${i.source === "crash" ? "reported" : "written down"}: ${i.title}`, () => jump("issues", i.id));
  // The same thing done again and again is one line with a number.
  return l.sort((a, b) => b.at - a.at).reduce((o, e) => { const p = o.at(-1); if (p && p.who === e.who && p.text === e.text && p.tone === e.tone) p.n = (p.n ?? 1) + 1, (p.key = e.key); else o.push(e); return o; }, []);
}
/** Looking at something changes nothing, so it is no news. Every step is still under Agents. */
const readOnly = /^(repo_(status|diff|log)|issue_(list|context)|pr_(list|read)|brain_(ask|file|tree|recall)|goal_status|work_status|ci_(logs|status|run)|release_(plan|status))$/;
function happened(d) {
  if (!d.commits && !d.runs) return coming(5);
  const l = events(d).slice(0, 30);
  return l.length ? h("ol.events", l.map((e) => h("li", h("button", { title: `${said(e.who)} ${said(e.text)}`, onclick: e.to }, h("i" + (e.tone ? "." + e.tone : ""), { "aria-hidden": "true" }), h("span.t.ell", h("b", e.who), " ", h("span", e.text), e.n && h("span.faint", ` ${e.n} times`)), h("span.faint", since(e.at))))))
    : h("p.none", "Nothing yet. Saved versions, checks, releases and what AI tools do will show up here.");
}
/** One line of facts. Each opens the screen it is about. */
function facts(d) {
  const p = d.projects?.find((x) => x.id === S.repo.id), last = d.runs?.[0], open = d.issues?.filter(isOpen).length, read = d.prs?.filter((x) => x.state === "open").length;
  const one = (name, value, view) => h("button.fact", { onclick: () => go(view) }, h("span.faint", name), h("span.v.ell", value ?? "\u00a0"));
  return h("div.facts1", one("Live", p && (p.live[0]?.version ?? "Not yet"), "releases"), one("Last check", d.runs && (last ? st(last.status) : "Never"), "releases"), one("Issues", d.issues && String(open), "issues"), one("Waiting for review", d.prs && String(read), "code"), one("Not in a commit yet", d.files && String(d.files.length), "code"));
}

/** Everything at a glance, on one screen: what waits, what runs, what happened, and where the work is. */
export function drawHome(d) {
  const r = right(), had = r.contains(document.activeElement) && document.activeElement.textContent, was = [...r.querySelectorAll(".cell>.in1")].map((e) => e.scrollTop);
  const all = (d.projects ?? []).flatMap((p) => p.needs).sort((a, b) => needOrder.indexOf(a.kind) - needOrder.indexOf(b.kind)), [big, small] = headline(d, all), many = S.repos.length > 1;
  if (!riverCurrent?.()) { riverCurrent = projectScope(); river = new River(inProject((l) => openLane(l.id))); }
  const need = (n) => {
    const [label, f] = needs[n.kind] ?? ["Open", () => go("home")], ask = n.kind === "question";
    return h("li", { "data-k": n.repo + n.kind + n.id }, h("div", h("div.t.ell", { title: n.title }, n.title), h("div.dim.ell", { title: n.text }, many && h("span.faint", n.name + " · "), n.text)), act(label, async () => { if (n.repo !== S.repo.id && n.kind !== "land") await pickRepo(n.repo); await (ask ? go("now") : f(n)); }, n === all[0] ? ".ask" : ""));
  };
  const cell = (name, title, end, ...k) => h("section.cell." + name, h("header", h("h2", title), h("span.g"), end), h("div.in1", { tabindex: "-1" }, k)), to = (label, view) => h("button.btn.lnk", { onclick: () => go(view) }, label);
  r.replaceChildren(h("div.bento",
    h("header.say", h("h1", big), small && h("p.ell", { title: small }, /^v\d/.test(small) ? small : small[0].toUpperCase() + small.slice(1)),
      many && d.projects && h("div.projs", d.projects.map((p) => h("button.proj", { "aria-pressed": String(p.id === S.repo.id), title: p.error || null, onclick: () => p.id !== S.repo.id && pickRepo(p.id) }, h("span.ell", p.name), p.needs.length ? h("span.faint", { "aria-label": plural(p.needs.length, "thing") + " to do" }, p.needs.length) : null)))),
    facts(d),
    cell("c-need", "Waits for you", all.length > 1 && to("One at a time", "now"), all.length ? h("ul.needs", all.map(need)) : d.projects ? h("p.none", "Nothing waits for you.") : coming(6)),
    cell("c-now", "Right now", to("Who does what", "team"), rightNow(d), d.lanes?.some(activeLane) ? river.el : null),
    cell("c-done", "What happened", null, happened(d))));
  if (d.lanes) river.set({ main: r.clientWidth < 1100 ? "main" : said("main code"), commits: d.commits ?? [], live: (d.projects?.find((p) => p.id === S.repo.id)?.live ?? []).map((e) => ({ ...e, sha: d.rel?.versions.find((v) => v.version === e.version)?.commit_sha })), lanes: d.lanes.map((l) => ({ ...l, active: activeLane(l), busy: activeLane(l) && !idle(l) && !["ready", "failed", "conflict"].includes(l.state), note: laneNote(l) })) });
  r.querySelectorAll(".cell>.in1").forEach((e, i) => (e.scrollTop = was[i] ?? 0));
  if (had) [...r.querySelectorAll("button")].find((b) => b.textContent === had)?.focus();
}
/** Where the work of the last two weeks went: into what matters, or around it. */
function focus(t) {
  const l = [["core", "core"], ["key", "key"], ["support", "supporting"], ["side", "side"]].filter(([k]) => t.focus[k]);
  if (!l.length) return null;
  return h("div.focus", h("div.fbar", { "aria-hidden": "true" }, l.map(([k]) => h("i.f-" + k, { style: `flex:${t.focus[k]}` }))), h("div.dim", "Work of the last two weeks: " + list(l.map(([k, n]) => `${t.focus[k]}% ${n}`)) + "."), t.advice.map((a) => h("div.warn", a)));
}

// --- brain ---

const B = { mode: "tree", tree: null, files: null, q: "", bar: null };
const roleText = { core: "Core: what the product is for", key: "Key: pointless without it", support: "Supporting: others build on it", side: "Side: nice to have" };
const roleName = { core: "Core", key: "Key feature", support: "Supporting feature", side: "Side feature", "": "Folder" };

export async function loadBrain() {
  const none = () => [];
  const [tree, map, lanes, docs, answers, runs, ties] = await Promise.all([rp("/tree"), rp("/brain"), rp("/lanes"), demo ? [] : rp("/docs").catch(none), demo ? [] : rp("/answers").catch(none), demo ? {} : rp("/agent-runs").catch(none), demo ? {} : rp("/ties").catch(() => ({}))]);
  return { tree, map, lanes, docs, answers, ties, agents: runs.agents ?? [] };
}
/** Goes to the place where the project answers questions. */
export async function askProject() { B.mode = "ask"; B.repo = S.repo?.id; await go("brain"); document.querySelector(".askform textarea")?.focus(); }
export async function showDoc(id) { S.sel.doc = id; B.mode = "docs"; B.repo = S.repo.id; await go("brain"); }
const pages = { notes: notesView, rules: rulesView, ask: (d) => askView(d, toFile), docs: docsView };

export function drawBrain(d) {
  if (B.repo !== S.repo.id || !B.current?.()) Object.assign(B, { repo: S.repo.id, current: projectScope(), tree: null, files: null, q: "", sel: null, found: null, draw: null });
  const mode = (m) => { B.mode = m; B.sel = null; search(""); drawBrain(S.data.brain); };
  const scene = () => (B.mode === "tree" ? B.tree : B.files);
  B.tree ??= new Tree(inProject((n) => pickNode(n && { feature: n.f.id })));
  B.files ??= new Files(inProject((n) => pickNode(n && { file: n.f.path })));
  const live = new Set(d.lanes.filter(activeLane).flatMap((l) => l.files));
  const keep = document.activeElement?.classList.contains("askin") && document.activeElement.selectionStart;
  const ask = h("input.in.askin", { type: "search", value: B.q, placeholder: B.mode === "tree" ? "Where is…" : "Find a file or a function", "aria-label": "Search the project", oninput: (e) => search(e.target.value) });
  const tick = h("span.faint.when", { "aria-live": "off" });
  const grow = h("button.btn.grow", { onclick: () => { grow.disabled = true; B.tree.play((k, t) => (tick.textContent = new Date(t * 1000).toLocaleDateString("en", { day: "numeric", month: "short", year: "numeric" })), () => { grow.disabled = false; tick.textContent = ""; }); } }, "Watch it grow");
  const tab = (m, n, c) => h("button", { "aria-pressed": String(B.mode === m), onclick: () => mode(m) }, n, c ? h("span.faint", " " + c) : null);
  const empty = B.mode === "files" && !d.map.files.length, blank = empty || (B.mode === "tree" && d.tree.guessed);
  const tabs = h("div.tabs", tab("tree", "Features"), tab("files", "Files"), tab("ask", "Ask"), tab("docs", "Documents", d.docs?.length), tab("notes", "Notes", d.map.notes.filter((o) => o.kind !== "rule").length), tab("rules", "Rules", d.map.notes.filter((o) => o.kind === "rule").length));
  if (pages[B.mode]) {
    const r = right(), y = r.scrollTop;
    r.replaceChildren(h("div.tools", tabs), h("div.text", pages[B.mode](d)));
    r.scrollTop = y;
    B.draw = null;
    return;
  }
  B.side = h("aside.side", { tabindex: "-1" });
  const stage = h("div.stage", h("div.tools", tabs, ask, h("button.btn", { onclick: chooseFolders }, "Choose folders"), B.mode === "tree" && !still.matches && !blank && grow, tick),
    empty ? h("div.view", h("div.guidebox", h("h1", "No files to show"), h("p", "This is a map of the code: every file, and which files use it. It fills up as soon as the project holds code. If you hid folders, bring them back with Choose folders."))) : blank ? h("div.view", h("div.guidebox", h("h1", "No features yet"), h("p", "Revlock does not guess what your folders mean. Name the one thing the product must do, and add the features around it. Or let an AI tool read the project and draw the whole map for you."), h("p.dim", "Each feature then shows its files, how well it is tested, what broke in it and who is working on it."),
      h("div.acts", act("Copy the request for an AI tool", () => copy(d.tree.prompt), ".pri"), h("button.btn", { onclick: () => mode("files") }, "Look at the files")))) : h("div.view", scene().el, h("div.zoom", h("button.btn", { onclick: () => scene().zoom(1.35), "aria-label": "Zoom in" }, "+"), h("button.btn", { onclick: () => scene().zoom(1 / 1.35), "aria-label": "Zoom out" }, "−"), h("button.btn", { onclick: () => scene().fit() }, "Fit"))), blank ? null : legend());
  right().replaceChildren(h("div.duo", stage, B.side));
  if (blank) return void ((B.draw = () => pickNode(B.sel, true)), pickNode(B.sel, true));
  scene().el.setAttribute("role", "img");
  scene().el.setAttribute("aria-label", B.mode === "tree" ? "Tree of features. The same list follows in the panel." : "Map of files. Search to open one from the panel.");
  B.tree.set(d.tree);
  if (B.mode === "files") (B.files.live = live), B.files.set(d.map, d.tree);
  scene().size();
  B.draw = () => pickNode(B.sel, true);
  if (keep !== false && keep != null) ask.focus(), ask.setSelectionRange(keep, keep);
  pickNode(B.sel, true);
}
const legend = () => h("div.legend", B.mode === "tree" ? [h("span", "Each circle is a feature. Press one to open it."), h("span", h("i.l1"), "someone is working on it"), h("span", h("i.l2"), "worth a look"), h("span", h("i.l3"), "crashes"), h("span", h("i.l4"), "ring: how much is tested")]
  : [h("span", "Each dot is a file. A line means one uses the other."), h("span", h("i.l1"), "bright: changed lately"), h("span", h("i.l3"), "named in an open issue"), h("span", "size: how many files need it")]);

/** The person decides which folders the map and the file list show. */
async function chooseFolders() {
  const l = await attempt(() => rp("/folders"));
  if (!l) return;
  sideN++; B.sel = null;
  const skip = new Set();
  for (const t of l) t.hidden ? skip.add(t.path) : (t.inside ?? []).forEach((x) => x.hidden && skip.add(x.path));
  B.side.classList.add("on");
  B.side.replaceChildren(h("button.btn.lnk.x", { onclick: () => pickNode(null) }, "Close"), h("h1", "Which folders should be here?"), h("p.dim", "Untick what you do not want to see in Brain, such as translations or old copies. The files stay as they are, and checks still run on all of them."), chooser(l, skip),
    h("div.acts.stay", act("Save", async () => { await rp("/hide", { paths: [...skip] }); toast("Saved"); await load(true); pickNode(null); }, ".pri"), h("button.btn", { onclick: () => pickNode(null) }, "Cancel")));
}

const mode_ = (m) => { B.mode = m; B.sel = null; B.q = ""; B.found = null; drawBrain(S.data.brain); };
let askT, askN = 0;
function search(q) {
  B.q = q;
  clearTimeout(askT);
  const n = ++askN, current = projectScope();
  if (q.trim().length < 2) { B.tree.match = B.files.match = null; B.found = null; B.tree.wake(); B.files.wake(); return B.draw?.(); }
  askT = setTimeout(inProject(async () => {
    const a = await rp("/brain/ask?q=" + encodeURIComponent(q)).catch(() => null), d = S.data.brain;
    if (!current() || n !== askN || !d) return;
    const w = q.toLowerCase(), files = new Set((a?.files ?? []).map((f) => f.path));
    for (const f of d.map.files) if (f.path.toLowerCase().includes(w)) files.add(f.path);
    const named = d.tree.features.filter((f) => (f.title + " " + (f.about ?? "")).toLowerCase().includes(w)), owners = named.length ? named : d.tree.features.filter((f) => f.files.some((p) => files.has(p)));
    B.files.match = files; B.tree.match = new Set(owners.map((f) => f.id));
    B.found = { a, files: [...files].slice(0, 12), owners };
    B.sel = null; B.tree.sel = B.files.sel = null;
    B.tree.wake(); B.files.wake(); B.draw();
  }), 180);
}
const link = (label, f, extra) => h("button.row", { onclick: f }, h("span.t.ell", label), extra);
const block = (title, ...k) => (k.flat(9).some((x) => x) ? [h("h2", title), ...k] : null);
const toFeature = (id) => { B.mode === "tree" ? pickNode({ feature: id }) : ((B.mode = "tree"), (B.sel = { feature: id }), drawBrain(S.data.brain)); };
export const openAsk = () => { B.mode = "ask"; return go("brain"); };
export const toFile = (p) => { B.mode === "files" ? pickNode({ file: p }) : ((B.mode = "files"), (B.sel = { file: p }), drawBrain(S.data.brain)); };

let sideN = 0;
async function pickNode(s, quiet) {
  B.sel = s ?? null;
  const d = S.data.brain, n = ++sideN, el = B.side, put = (...k) => { if (n === sideN) el.replaceChildren(...k.flat(9).filter(Boolean)), quiet || (el.scrollTop = 0); };
  B.tree.focus(s?.feature); B.files.focus(s?.file);
  el.classList.toggle("on", !!s || !!B.found);
  const back = h("button.btn.lnk.x", { onclick: () => pickNode(null) }, "Close");
  if (s?.feature) { const f = d.tree.features.find((x) => x.id === s.feature); if (f) return put(back, featureView(f, d.tree)); }
  if (s?.file) { put(back, coming(4)); const v = await attempt(() => rp("/brain/file?path=" + encodeURIComponent(s.file))); return v && put(back, fileView(v)); }
  if (B.found) return put(foundView(B.found, d));
  put(aboutView(d));
}
function foundView({ a, files, owners }, d) {
  if (!files.length && !owners.length && !a?.notes.length && !a?.docs?.length) return [h("p.none", "Nothing in this project matches that."), h("div.acts", h("button.btn", { onclick: () => mode_("ask") }, "Ask an AI tool instead"))];
  return [block("Features", owners.slice(0, 6).map((f) => link(f.title, () => toFeature(f.id), h("span.faint", roleName[f.role])))),
    block("Files", files.map((p) => link(base(p), () => toFile(p), h("span.faint.ell", { style: "max-width:55%" }, p.split("/").slice(0, -1).join("/"))))),
    block("Documents", a?.docs?.map((x) => link(x.title, () => { S.sel.doc = x.id; mode_("docs"); }))), block("Notes", a?.notes.slice(0, 5).map(note)), block("Issues", a?.issues.slice(0, 5).map((o) => link(o.title, () => jump("issues", o.id), h("span.faint", o.id)))),
    block("Commits", a?.commits.slice(0, 5).map((c) => link(c.subject, () => jump("code", c.sha), h("span.faint", ago(c.time)))))];
}
const noteKind = { rule: "Your rule", decision: "Decided", tried: "Tried, did not work", fact: "Good to know" };
const openTie = { note: () => mode_("notes"), doc: (id) => { S.sel.doc = id; mode_("docs"); }, issue: (id) => jump("issues", id), feature: (id) => { mode_("tree"); toFeature(id); }, file: (id) => { mode_("files"); toFile(id); } };
/** What a note or a document names in [[brackets]], and what names it. */
export function tied(kind, id) {
  const t = S.data.brain?.ties, chip = (x) => (x.id ? h("button.btn.lnk", { onclick: () => openTie[x.kind](x.id) }, verbatim(() => h("span", x.name))) : h("span.faint", { title: "There is no such thing yet" }, verbatim(() => h("span", x.name))));
  const to = t?.to?.[`${kind}:${id}`], from = t?.from?.[`${kind}:${id}`];
  return [to && h("div.tied", h("span.faint", "Leads to"), to.map(chip)), from && h("div.tied", h("span.faint", "Named in"), from.map(chip))];
}
const note = (o) => h("div.note", h("div.t", span(o.title)), o.body && fold(h("div.prose.dim", span(o.body))), tied("note", o.id), o.doubt && h("div.warn", o.doubt),
  h("div.nf", h("span.faint", noteKind[o.kind] ?? "Note", " · ", o.author.split("@")[0], " · ", since(o.created_at)), h("button.btn.lnk", { onclick: () => attempt(async () => { await rp(`/notes/${o.id}/forget`, {}); await load(true); }) }, o.kind === "rule" ? "Take the rule away" : "No longer true")));

function aboutView(d) {
  const t = d.tree, core = t.features.find((f) => f.role === "core"), doubt = t.features.filter((f) => f.doubt);
  if (t.guessed) return [h("h1", "What is this product for?"), h("p.dim", "Start with the core: the one thing that has to work. For example “Send documents to sign”."),
    featureForm({ role: "core" }, "Set the core")];
  return [core ? [h("div.faint", "The core, the one thing that has to work"), h("h1", core.title), core.about && h("p.prose", core.about)] : h("h1", "No core yet"), focus(t),
    block("Worth a look", doubt.map((f) => h("button.doubt", { onclick: () => toFeature(f.id) }, h("b", f.title), " ", f.doubt))),
    block("Features", t.features.filter((f) => f !== core).map((f) => link(f.title, () => toFeature(f.id), h("span.faint", f.state === "planned" ? "planned" : { key: "key", support: "supporting", side: "side" }[f.role])))),
    t.unplaced.length ? block(`${plural(t.unplaced.length, "file")} without a feature`, h("p.dim", "Nobody has said yet what they are for."), t.unplaced.slice(0, 6).map((p) => link(p, () => toFile(p))), act("Ask an agent to place them", () => copy(t.prompt + "\n\nThe core and the features so far are already there. Place these files: " + t.unplaced.join(", ")))) : null,
    h("div.acts", h("button.btn", { onclick: () => B.side.replaceChildren(h("h1", "New feature"), featureForm({ parent: core?.id }, "Add")) }, "New feature"))];
}
/** Rules of the person. The first three are checked by Revlock before work goes in, the last one is told to every agent. */
const ruleKind = { place: ["Certain files belong in one folder", "Files, for example *.test.js", "Folder, for example tests"], apart: ["One folder must not use another", "This folder", "Must not use this one"], packages: ["No new packages without asking me"], shape: ["This code must not come in", "For example console.log(...)", "Except inside (optional)", "Why (optional)"], said: ["Something else, in my words", "For example: All texts are in English"] };
function rulesView(d) {
  const k = h("select.in", { "aria-label": "Kind of rule", onchange: () => fields() }, Object.entries(ruleKind).map(([v, [n]]) => h("option", { value: v }, n))), slot = h("div.pair"), l = d.map.notes.filter((o) => o.kind === "rule");
  let x = [];
  const seen = h("div"), help = h("p.dim", { hidden: true }, "Write the code the way it looks. Three dots stand for anything, $X for any one thing, and spaces do not count. It works in every language. What is there already may stay.");
  const tryIt = act("See where it is today", async () => { const [a, b] = x.map((i) => i.value), t = await rp("/rules/try", { a, b }); seen.replaceChildren(h("p", { role: "status" }, t.places ? h("span.warn", plural(t.places, "place")) : h("span.ok", "Nowhere"), h("span.dim", ` in ${plural(t.files, "file")}.`)), ...t.list.slice(0, 8).map((p) => h("div.note", link(verbatim(() => h("span", `${p.file}:${p.line}`)), () => openTie.file(p.file)), h("div.faint.mono", { style: "overflow-wrap:anywhere" }, verbatim(() => h("span", p.text)))))); });
  const fields = () => { x = ruleKind[k.value].slice(1).map((p) => h("input.in", { placeholder: p, "aria-label": p })); slot.replaceChildren(...x); help.hidden = tryIt.hidden = k.value !== "shape"; seen.replaceChildren(); };
  fields();
  return [h("h1", "Your rules"), h("p.dim", "Every AI tool gets them before it starts and after its memory was shortened. Work that breaks a rule does not go in. Only what you say in your own words is not checked by Revlock itself."), l.map(note),
    h("form.form", { onsubmit: (e) => { e.preventDefault(); attempt(async () => { const [a, b, text] = x.map((i) => i.value); await rp("/rules", k.value === "said" ? { kind: "said", text: a } : { kind: k.value, a, b, text }); toast("The rule holds from now on"); await load(true); }); } }, k, help, slot, h("div.acts", h("button.btn.pri", "Add the rule"), tryIt), seen)];
}
const KINDS = [["decision", "Decided"], ["tried", "Tried, did not work"], ["fact", "Good to know"]];
function notesView(d) {
  const notes = d.map.notes.filter((o) => o.kind !== "rule");
  const t = h("input.in", { placeholder: "A decision, or something that did not work", "aria-label": "New note" }), k = h("select.in", { "aria-label": "Kind of note" }, Object.entries(noteKind).filter(([v]) => v !== "rule").map(([v, n]) => h("option", { value: v }, n)));
  return [h("h1", "What the project remembers"), h("p.dim", "Agents read these notes before they start, so nobody repeats a mistake. Write [[a name]] to lead to another note, a document, a file, a feature or an issue."), h("form.form", { onsubmit: (e) => { e.preventDefault(); attempt(async () => { await rp("/notes", { title: t.value, kind: k.value }); toast("Agents will know this from now on"); await load(true); }); } }, t, h("div.pair", k, h("button.btn", "Remember"))), KINDS.map(([kind, name]) => block(name, notes.filter((o) => kind === (KINDS.some(([k]) => k === o.kind) ? o.kind : "fact")).map(note)))];
}
function featureForm(f, label) {
  const t = S.data.brain.tree, title = h("input.in", { value: f.title ?? "", placeholder: f.role === "core" ? "For example: Send documents" : "Name it the way users would" }), about = h("textarea", { placeholder: "What it does, and for whom" });
  about.value = f.about ?? "";
  const role = h("select.in", Object.entries(roleText).filter(([k]) => k !== "core" || f.role === "core" || !t.features.some((x) => x.role === "core")).map(([k, n]) => h("option", { value: k, selected: k === (f.role || "side") }, n)));
  const parent = h("select.in", t.features.filter((x) => x.role && x.id !== f.id).map((x) => h("option", { value: x.id, selected: x.id === f.parent }, x.title)));
  const files = h("textarea.mono", { placeholder: "src/documents\nsrc/mail/send.ts" });
  files.value = (f.paths ?? []).join("\n");
  const plan = h("input", { type: "checkbox" }); plan.checked = f.state === "planned";
  return h("form.form", { onsubmit: (e) => { e.preventDefault(); attempt(async () => {
    const o = await rp("/features", { feature_id: f.id, title: title.value, about: about.value, role: role.value, parent: role.value === "core" ? "" : parent.value, files: files.value.split("\n").map((s) => s.trim()).filter(Boolean), state: plan.checked ? "planned" : "live" });
    B.sel = { feature: o.id }; await load(true);
  }); } }, h("label", "Name", title), h("label", "What it does", about), f.role !== "core" && [h("label", "How important it is", role), parent.options.length ? h("label", "It serves", parent) : null], h("label", "Files or folders, one per line", files), f.role !== "core" && h("label.chk", plan, "Not built yet"), h("div", h("button.btn.pri", label)));
}
function featureView(f, t) {
  const n = (ids) => ids.map((i) => t.features.find((x) => x.id === i)).filter(Boolean), kids = t.features.filter((x) => x.parent === f.id), lanes = S.data.brain.lanes.filter((l) => f.lanes.includes(l.id));
  return [h("div.faint", roleName[f.role] + (f.state === "planned" ? ", planned" : "") + (f.fixed ? ", decided by a person" : "")), h("h1", f.title), f.about && h("p.prose", f.about),
    f.doubt && h("p.warn", f.doubt),
    h("dl.facts", [["Size", `${plural(f.files.length, "file")}, ${f.lines.toLocaleString("en")} lines`], f.tested >= 0 && ["Tested", `tests reach ${f.tested}% of its code files`], f.born && ["Started", ago(f.born) + " ago"], f.last && ["Changed", ago(f.last) + (ago(f.last) === "now" ? "" : " ago") + (f.work ? `, ${plural(f.work, "commit")} in two weeks` : "")]].filter(Boolean).map(([a, b]) => [h("dt", a), h("dd", b)])),
    f.role && h("div.acts", h("button.btn", { onclick: () => B.side.replaceChildren(h("h1", "Change " + f.title), featureForm(f, "Save"), f.role !== "core" && h("div.acts", sure("Remove from the tree", async () => { await rp("/features", { feature_id: f.id, state: "dropped" }); B.sel = null; await load(true); }, ".dan"))) }, "Change"), h("button.btn", { onclick: () => B.side.replaceChildren(h("h1", "New feature under " + f.title), featureForm({ parent: f.id }, "Add")) }, "Extend it")),
    block("Being worked on", lanes.map((l) => link(l.title, () => openLane(l.id), h("span.faint", by(l))))),
    block("Extended by", kids.map((x) => link(x.title, () => toFeature(x.id), h("span.faint", roleName[x.role])))),
    block("Builds on", n(f.builds_on).map((x) => link(x.title, () => toFeature(x.id)))), block("Needed by", n(f.carries).map((x) => link(x.title, () => toFeature(x.id)))),
    block("Open issues", f.issues.slice(0, 8).map((i) => link(i, () => jump("issues", i)))),
    block("Files", f.files.slice(0, 40).map((p) => link(p, () => toFile(p))), f.files.length > 40 && h("p.dim", `and ${f.files.length - 40} more`))];
}
/** How two files hang together, step by step. */
function wayForm(from) {
  const n = h("input.in", { placeholder: "Another file or function", "aria-label": "Another file or function" }), out = h("div", { role: "status" });
  const HOW = { uses: "uses", used: "is used by", together: "usually changes together with" };
  const go_ = act("Show the way", async () => {
    if (!n.value.trim()) return toast("Name the other end first.");
    const w = await rp(`/brain/way?from=${encodeURIComponent(from)}&to=${encodeURIComponent(n.value.trim())}`);
    out.replaceChildren(...(w.steps.length ? w.steps.map((s) => h("div.note", h("span.faint", HOW[s.how]), link(verbatim(() => h("span", s.path)), () => toFile(s.path)), s.text && h("div.faint.mono", { style: "overflow-wrap:anywhere" }, verbatim(() => h("span", `${s.line}  ${s.text}`))))) : [h("p.none", "Nothing connects these two: no code, no document and no common changes.")]));
  });
  return h("form.form", { onsubmit: (e) => { e.preventDefault(); go_.click(); } }, h("div.pair", n, go_), out);
}
function fileView(v) {
  const files = (title, l) => block(title, l.slice(0, 12).map((p) => link(base(p), () => toFile(p), h("span.faint.ell", { style: "max-width:55%" }, p.split("/").slice(0, -1).join("/")))), l.length > 12 && h("p.dim", `and ${l.length - 12} more`));
  return [h("div.faint.mono", v.path.split("/").slice(0, -1).join("/") || "top folder"), h("h1", base(v.path)),
    v.feature && h("p", "Part of ", h("button.txt", { onclick: () => toFeature(v.feature.id) }, v.feature.title), h("span.faint", ", " + roleName[v.feature.role].toLowerCase())),
    v.lanes.map((l) => h("p.warn", `${by(l)} is changing this now: ${l.title}`)),
    h("dl.facts", [["A change here", v.reaches ? `can reach ${plural(v.reaches, "other file")}` : "stays in this file"], ["Tested", v.tests.length ? `by ${plural(v.tests.length, "test file")}` : "no test reaches it"], v.changes && ["Changed", `${plural(v.changes, "time")} in a year, last ${ago(v.last)}${ago(v.last) === "now" ? "" : " ago"}`], v.knows.length && ["Ask", list(v.knows.slice(0, 3).map((k) => k.name))]].filter(Boolean).map(([a, b]) => [h("dt", a), h("dd", b)])),
    block("How is it connected with…", wayForm(v.path)), block("Notes", v.notes.map(note)), block("Open issues", v.issues.map((o) => link(o.title, () => jump("issues", o.id), h("span.faint", o.id)))),
    block("Remarks in the code", v.remarks.slice(0, 8).map((r) => h("div.note", h("div.faint", `${r.tag}, line ${r.line}`), h("div.dim", r.text)))),
    files("Needed by", v.used_by), files("Needs", v.uses), files("Usually changes together with", v.together.map((x) => x.path)),
    block("Last commits", v.commits.map((c) => link(c.subject, () => jump("code", c.sha), h("span.faint", ago(c.time))))), 
    block("Inside", v.symbols.length ? h("p.mono.dim.syms", v.symbols.slice(0, 40).map((s) => s.name).join("  ")) : null)];
}

// --- team ---

const T = { by: "people" };
export async function loadTeam() {
  const [team, lanes, issues, prs] = await Promise.all([rp("/team"), rp("/lanes"), rp("/issues"), rp("/prs")]);
  return { team, lanes, issues, prs };
}
const setAs = (id, d) => attempt(async () => { await rp("/issues/" + id, d); await load(true); });
let draggedIssue;

function card(x, d, extra) {
  const lane = x.overlaps, sel = S.sel.team === (lane ? "lane:" : "") + x.id, on = lane && activeLane(x) && !idle(x) && x.state === "working";
  const el = h("button.card" + (lane && ["failed", "conflict"].includes(x.state) ? ".stop" : ""), { "aria-pressed": String(sel), draggable: lane ? null : "true", onclick: () => (lane ? pickLane(x.id) : jump("issues", x.id)) },
    h("span.k", on && h("i.pulse"), lane ? (x.issue || extra || by(x)) : [ring(stage(x)), x.id, ["urgent", "high"].includes(x.priority) && h("span." + (x.priority === "urgent" ? "bad" : "dim"), x.priority)], extra && !(lane && !x.issue) && h("span.faint.ell", { style: "margin-left:auto" }, extra)),
    h("span.t", x.title), lane && h("span.dim", laneNote(x)));
  if (!lane) {
    el.ondragstart = inProject((e) => { draggedIssue = { id: x.id, current: projectScope() }; e.dataTransfer.setData("text/plain", x.id); e.dataTransfer.effectAllowed = "move"; });
    el.ondragend = inProject(() => { draggedIssue = null; });
  }
  el.dataset.k = (lane ? "l" : "i") + x.id;
  return el;
}
function drop(el, f) {
  el.ondragover = inProject((e) => { e.preventDefault(); el.classList.add("over"); });
  el.ondragleave = inProject((e) => el.contains(e.relatedTarget) || el.classList.remove("over"));
  el.ondrop = inProject((e) => { e.preventDefault(); el.classList.remove("over"); const id = e.dataTransfer.getData("text/plain"); if (id && draggedIssue?.id === id && draggedIssue.current()) f(id); });
  return el;
}
/** Cards that changed place glide there, so a move by a colleague or an agent is seen and not only noticed later. */
function glide(root, paint) {
  const old = new Map([...root.querySelectorAll("[data-k]")].map((e) => [e.dataset.k, e.getBoundingClientRect()]));
  paint();
  if (still.matches || !old.size) return;
  for (const e of root.querySelectorAll("[data-k]")) {
    const a = old.get(e.dataset.k), b = e.getBoundingClientRect();
    if (!a) e.animate([{ opacity: 0, transform: "translateY(6px)" }, { opacity: 1, transform: "none" }], { duration: 220, easing: "cubic-bezier(.2,.8,.2,1)" });
    else if (Math.abs(a.x - b.x) + Math.abs(a.y - b.y) > 2) e.animate([{ transform: `translate(${a.x - b.x}px,${a.y - b.y}px)` }, { transform: "none" }], { duration: 320, easing: "cubic-bezier(.2,.8,.2,1)" });
  }
}
export function drawTeam(d) {
  const r = right(), y = r.querySelector(".board")?.scrollTop ?? 0, x = r.querySelector(".board")?.scrollLeft ?? 0;
  glide(r, () => {
    const day = Date.now() - 864e5, rank = (l) => [...l].sort((a, b) => prio[a.priority] - prio[b.priority]), live = d.lanes.filter(activeLane), taken = new Set(live.map((l) => l.issue).filter(Boolean));
    const open = d.issues.filter((o) => isOpen(o) && !taken.has(o.id)), prs = d.prs.filter((p) => p.state === "open" && !live.some((l) => l.pr === p.id));
    const tab = (k, n) => h("button", { "aria-pressed": String(T.by === k), onclick: () => { T.by = k; drawTeam(d); } }, n);
    const part = (n, l, most = 99) => (l.length ? h("div.part", h("h3", n), l.slice(0, most), l.length > most && h("p.faint", `and ${l.length - most} more`)) : null);
    const pr = (p) => { const b = h("button.card", { onclick: () => jump("code", p.id) }, h("span.k", "#" + p.id, h("span.faint", { style: "margin-left:auto" }, "from " + who(p.author))), h("span.t", p.title)); b.dataset.k = "p" + p.id; return b; };
    const col = (n, sub, f, ...k) => { const c = h("section.col", h("header", h("b.ell", n), h("span.faint", sub)), k); return f ? drop(c, f) : c; };
    const people = () => [...d.team.people.map((p) => {
      const now = live.filter((l) => who(l.owner) === p.name), next = rank(open.filter((o) => who(o.assignee) === p.name)), rev = prs.filter((q) => who(q.reviewer) === p.name), did = d.lanes.filter((l) => l.state === "landed" && who(l.owner) === p.name && Date.parse(l.updated_at) > day), fin = d.issues.filter((o) => o.state === "done" && who(o.assignee) === p.name && Date.parse(o.updated_at) > day);
      return col(p.name, p.you ? "you" : "", (id) => setAs(id, { assignee: p.name }), part("Now", now.map((l) => card(l, d, l.agent))), part("Has to review", rev.map(pr)), part("Next", next.map((o) => card(o, d, { triage: "new", todo: "" }[o.state] ?? names[o.state] ?? o.state))), part("Done today", [...did.map((l) => card(l, d)), ...fin.map((o) => card(o, d))], 2), !now.length && !next.length && !rev.length && !did.length && !fin.length && h("p.dim", "Free. Drag an issue here."));
    }), col("Nobody yet", String(open.filter((o) => !o.assignee).length), (id) => setAs(id, { assignee: "" }), rank(open.filter((o) => !o.assignee)).slice(0, 30).map((o) => card(o, d)), prs.filter((p) => !p.reviewer).map(pr))];
    const stage = () => [["triage", "New"], ["todo", "To do"], ["in_progress", "In progress"], ["in_review", "In review"], ["done", "Done"]].map(([k, n]) => {
      const l = k === "in_progress" ? live.filter((l) => ["working", "failed", "conflict"].includes(l.state)) : k === "in_review" ? live.filter((l) => ["queued", "checking", "ready"].includes(l.state)) : [], i = k === "done" ? d.issues.filter((o) => !isOpen(o)).slice(0, 12) : rank(open.filter((o) => o.state === k));
      return col(n, String(l.length + i.length), (id) => setAs(id, { state: k }), l.map((x) => card(x, d, who(x.owner))), i.map((o) => card(o, d, who(o.assignee))));
    });
    const landed = d.lanes.filter((l) => l.state === "landed" && Date.parse(l.updated_at) > day).length, closed = d.issues.filter((o) => o.state === "done" && Date.parse(o.updated_at) > day).length, pref = (k, label, title) => { const c = h("input", { type: "checkbox", onchange: () => attempt(async () => { await rp("/prefs", { ...d.team.prefs, [k]: c.checked }); await load(true); }) }); c.checked = d.team.prefs[k]; return h("label.chk", { title }, c, label); };
    const none = !open.length && !live.length && !prs.length && !d.issues.length && !d.lanes.length;
    const side = h("aside.side"), board = none ? h("div.board", h("div.guidebox", h("h1", "Nobody has anything to do yet"), h("p", "Write down a task and it appears here as a card. Drag it onto a person to give it to them."), h("p", "Start work gives you, or an AI tool, a separate copy of the project to work in. When it is done and tested, it goes into the main code."),
      h("div.acts", h("button.btn.pri", { onclick: newIssue }, "Write a task"), h("button.btn", { onclick: () => start() }, "Start work"), h("button.btn", { onclick: connectTools }, "Connect an AI tool")))) : h("div.board", T.by === "people" ? people() : T.by === "plan" ? planBoard(d, col, card, setAs, rank) : T.by === "numbers" ? numbers(d) : stage());
    r.replaceChildren(h("div.duo.team", h("div.stage", h("div.tools", h("div.tabs", tab("people", "By person"), tab("stage", "By stage"), tab("plan", "Plan"), tab("numbers", "Numbers")), T.by === "plan" && cycleLength(d), h("span.dim.ell", landed || closed ? `Last 24 hours: ${list([landed && plural(landed, "change") + " added", closed && plural(closed, "issue") + " done"].filter(Boolean))}` : ""), h("span.g"),
      d.team.remote && pref("live", "Share what I work on", "Titles, states, file names and the first lines of changed functions go to the team as you work, so others are warned in time. The code itself stays here until you sync."), pref("autoland", "Add finished work on its own", "Work that passed together with the newest code goes in without asking."),
      h("button.btn", { onclick: () => start() }, "Start work"), d.team.remote && h("button.btn", { onclick: () => attempt(invite) }, "Invite")), board), side));
    board.scrollTop = y; board.scrollLeft = x;
    T.side = side;
    const l = S.sel.team?.startsWith("lane:") && d.lanes.find((x) => "lane:" + x.id === S.sel.team);
    if (l) laneView(l), side.classList.add("on");
  });
}
async function invite() {
  const pick = (v, t, d) => { const b = h("input", { type: "radio", name: "may", value: v }); b.checked = v === "work"; return h("label.opt", b, h("span", h("span.t", t), h("span.dim", d))); };
  const body = h("div", pick("work", "They can work on it", "Read everything, send code, issues and releases."), pick("look", "They can only look", "Read everything. The server refuses any change they send."));
  const s = await sheet("Invite to " + S.repo.name, [body, h("p.dim", "The invitation holds the key to the code. Send it over something private.")], "Copy the invitation", async () => (await rp("/invite", { look: body.querySelector(":checked").value === "look" })).invite);
  if (s) await copy(s);
}
function pickLane(id) { S.sel.team = S.sel.team === "lane:" + id ? null : "lane:" + id; drawTeam(S.data.team); }
function start() {
  const t = h("input.in", { placeholder: "What will you do?", "aria-label": "What will you do?" });
  T.side.classList.add("on");
  T.side.replaceChildren(h("h1", "Start work"), h("p.dim", "You get a separate folder that starts from the last version that passed. Your own files stay as they are."), h("form.form", { onsubmit: (e) => { e.preventDefault(); attempt(async () => { const r = await rp("/lanes", { title: t.value }); S.sel.team = "lane:" + r.lane.id; await load(true); }); } }, t, h("div", h("button.btn.pri", "Start"))));
  t.focus();
}
const overlapText = { conflict: "Both changed the same lines", same_file: "Working in the same files", depends: "Uses files that are being changed", area: "Planned for the same place" };
/** What a finished piece of work may break, each line with what it was counted from. */
const outWords = {
  gone: (w) => [`${w.name} is gone but still used`, list(w.at)], contract: (w) => [`${w.name} is called differently now, and these places are not adjusted`, list(w.at)],
  danger: (w) => [w.name, w.file + ":" + w.times], hole: (w) => ["A key can get out here", w.file + ":" + w.times], together: (w) => [`Usually changes together with another file, ${w.times} of ${w.of} times, but not now`, w.file + " + " + w.name],
  untested: (w) => ["No test covers this", w.file], past: (w) => [`Work here had to be corrected ${w.times} of ${w.of} times`, w.file],
};
const outlook = (o) => o && (o.watch.length || o.tests) ? h("section.proof", h("h2", "What this may break"),
  o.watch.length ? h("ul.finds", o.watch.map((w) => { const [a, b] = outWords[w.kind]?.(w) ?? [w.kind, w.file]; return h("li", h("div" + (["gone", "contract", "hole", "danger"].includes(w.kind) ? ".warn" : ".t"), a), h("div.mono.faint", b)); })) : h("p", h("span.ok", "Nothing found")),
  h("p.dim", o.tests ? `${plural(o.tests, "test file")} ${o.tests === 1 ? "covers" : "cover"} what it changes.` : "No test file covers what it changes.")) : null;
function laneView(l) {
  const ta = h("textarea", { placeholder: `Message for ${by(l)}`, "aria-label": "Message" }), post = (a) => async () => { if (a === "land") return addToMain(`/repos/${S.repo.id}/lanes/${l.id}/land`); await rp(`/lanes/${l.id}/${a}`, {}); await Promise.all([refresh(), load(true)]); }, on = activeLane(l);
  T.side.replaceChildren(h("button.btn.lnk.x", { onclick: () => pickLane(l.id) }, "Close"), h("div.faint", l.agent ? `${l.agent} for ${who(l.owner)}` : who(l.owner)), h("h1", l.title), h("p", laneNote(l)[0].toUpperCase() + laneNote(l).slice(1) + "."),
    ...[on && l.structure?.length ? h("section.proof", h("h2", "It does not fit the structure"), h("ul.finds", l.structure.map((p) => h("li", h("div.mono.faint", p.file + (p.line ? ":" + p.line : "")), p.text))), h("p.dim", "Whoever goes on with it gets this list. If it is meant to be so, you can let it in."),
      h("div.acts", act("Let it in anyway", async () => { await rp(`/lanes/${l.id}/fits`, {}); toast("It is checked again, without this list"); await load(true); }))) : null,
      l.message && !l.structure?.length && ["failed", "conflict"].includes(l.state) && [l.state === "failed" && why(l.message), h("pre.snip.bad", l.message.split("\n").slice(0, 14).join("\n"))],
      on && h("div.acts", l.state === "ready" && act("Add to main", post("land"), ".ask"), l.local && ["working", "failed", "conflict"].includes(l.state) && act("Finished, check it", post("finish"), ".pri"), l.path && h("button.btn", { onclick: () => copy(l.path) }, "Copy folder path"), l.issue && h("button.btn", { onclick: () => jump("issues", l.issue) }, l.issue), l.pr && h("button.btn", { onclick: () => jump("code", l.pr) }, "See the changes"), nextSteps(l)),
      baton(l), on && outlook(l.outlook), proofCard(l), lookBack(l),
      block("Watch out", l.overlaps.map((o) => o.kind === "contract" ? contractNote(o) : h("div.note", h("div" + (o.kind === "conflict" ? ".warn" : ".t"), `${overlapText[o.kind] ?? o.kind}: ${o.who}`), h("div.faint.mono", o.files.slice(0, 5).join(", "))))),
      h("dl.facts", [["Branch", h("span.mono", l.branch)], l.behind ? ["Behind", `${plural(l.behind, "commit")}, brought in when it is checked`] : null, l.hands?.length ? ["Before", l.hands.map(agentName).join(", ")] : null, l.created_at && ["Started", ago(l.created_at) + (ago(l.created_at) === "now" ? "" : " ago")]].filter(Boolean).map(([a, b]) => [h("dt", a), h("dd", b)])),
      block("Files", l.files.slice(0, 20).map((p) => h("div.mono.dim.ell", { title: p }, p))),
      block("Messages", l.comments.map((c) => h("div.note", h("div.faint", who(c.author), " · ", ago(c.created_at)), h("div.prose", c.body)))),
      on && h("div.form", { style: "margin-top:14px" }, ta, h("div", act("Send", async () => { await rp(`/lanes/${l.id}/say`, { body: ta.value }); toast(l.agent ? "The agent sees this at its next step" : "Sent"); await load(true); }))),
      on && l.local && h("div.acts", confirmDrop(l))].flat(9).filter(Boolean));
}
function confirmDrop(l) {
  return sure(l.dirty ? "Give up, unsaved changes included" : "Give up", async () => { await rp(`/lanes/${l.id}/drop`, {}); S.sel.team = null; await load(true); }, ".dan");
}
