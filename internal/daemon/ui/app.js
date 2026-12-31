import { t, lang, langs, setLang, keep } from "./lang.js";
import { counts, fileDiff, reviewed, reviewKeys } from "./review.js";
import { meaning, why } from "./why.js";
import { settle, follow } from "./motion.js";
import { drawNow, loadNow, thoughtSheet, makeRoom } from "./now.js";
import { drawAdd, loadAdd, importStep, connectTools, thisComputer } from "./add.js";
import { plural } from "./choose.js";
import { drawSafety, loadSafety, prove, allow, runRow, runPane, runLine, giveButton, whyBox, md } from "./safety.js";
import { addToMain, nextSteps, proofCard, pointsBox, advice, raceBox, swarmSheet } from "./relay.js";
import { bookmark } from "./point.js";
import { drawResults, loadResults, resultsNow } from "./results.js";
import { planProps } from "./plan.js";
import { drawLive, loadLive, liveNow } from "./live.js";
import { drawRoutines, loadRoutines, routinesNow, forecast, recipePick } from "./routines.js";
import { drawGoals, loadGoals, goalsNow } from "./goals.js";
import { drawData, loadData, dataNow } from "./data.js";
import { drawEffects, loadEffects, effectsNow } from "./effects.js";
import { drawHome, drawBrain, drawTeam, askProject, loadBrain, loadTeam, activeLane, list } from "./screens.js";

export const demo = window.REVLOCK_DEMO;
/** Set on the web, where the computer is reached over an encrypted line instead of directly. */
export const link = window.REVLOCK_LINK;
const base = link?.base ?? "/";
const $ = (s, r = document) => r.querySelector(s);

const raw_ = /^(pre|code|td|textarea)$/, said = new Set(["title", "aria-label", "placeholder"]);
let projectGen = 0;
/** A project visit, not just an id: A -> B -> A must still discard A's first answers. */
export function projectScope() {
  const g = projectGen;
  return () => g === projectGen;
}
const staleProject = () => Object.assign(new Error("Project changed"), { staleProject: true });
const checkProject = (current) => { if (!current()) throw staleProject(); };
/** Event callbacks and delayed work belong to the project that created them. */
export function inProject(f) {
  const current = projectScope();
  return function (...args) {
    if (!current()) return;
    const result = f.apply(this, args);
    return result?.catch ? result.catch((e) => { if (!e.staleProject) throw e; }) : result;
  };
}
/** Drafts contain project ids too (documents, recipes, goals). Never reuse them in another project. */
export function projectState(create) {
  const states = new Map();
  const state = () => {
    const id = S.repo?.id;
    if (!states.has(id)) states.set(id, create());
    return states.get(id);
  };
  return new Proxy({}, {
    get: (_, key) => state()[key],
    set: (_, key, value) => ((state()[key] = value), true),
    deleteProperty: (_, key) => delete state()[key],
  });
}
/** h("div#id.cls", {onclick}, ...children). Children are always text or nodes, never HTML. Words come out in the person's language. */
let quiet = 0;
/** Builds something that people wrote themselves, so its words stay as they are. */
export const verbatim = (f) => { quiet++; try { return f(); } finally { quiet--; } };
export function h(tag, props, ...kids) {
  const [head, ...cls] = tag.split("."), [name, id] = head.split("#");
  const el = document.createElement(name);
  if (id) el.id = id;
  if (cls.length) el.className = cls.join(" ");
  if (props && (props.nodeType || typeof props !== "object" || Array.isArray(props))) kids.unshift(props), (props = null);
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v == null || v === false) continue;
    // close must always settle a dismissed sheet, including after a project switch.
    if (k.startsWith("on")) el.addEventListener(k.slice(2), k === "onclose" ? v : inProject(v));
    else if (k === "value" || k === "disabled" || k === "open") el[k] = v;
    else el.setAttribute(k, v === true ? "" : said.has(k) ? t(v) : v);
  }
  const own = quiet || raw_.test(name) || cls.includes("mono") || cls.includes("own");
  for (const c of kids.flat(9)) if (c != null && c !== false) el.append(c.nodeType ? c : own ? String(c) : t(String(c)));
  return el;
}

/** Asks the computer. When it wants proof of the person, or leave for the project, that is asked for and the request sent again. */
export async function api(path, data) {
  const current = projectScope();
  try {
    const result = await raw(path, data);
    checkProject(current);
    return keep(result);
  } catch (e) {
    checkProject(current);
    if (e.confirm) {
      await prove(e.confirm); checkProject(current);
      const result = await raw(path, data); checkProject(current);
      return keep(result);
    }
    if (e.full) {
      const how = await makeRoom(e.full);
      checkProject(current);
      if (!how) throw new Error("Nothing was started.");
      return api(path, how === "anyway" ? { ...data, anyway: true } : data);
    }
    if (e.wants && S.repo) {
      const allowed = await allow(e.wants); checkProject(current);
      if (allowed) return api(path, data);
    }
    throw e;
  }
}
async function raw(path, data) {
  if (demo) return demo.api(path, data);
  if (link) return link.api(path, data);
  const r = await fetch("/api" + path, data === undefined ? {} : { method: "POST", headers: { "X-Revlock-UI": "1", "Content-Type": "application/json" }, body: JSON.stringify(data) });
  const b = await r.json().catch(() => ({ error: r.statusText }));
  if (!r.ok) throw Object.assign(new Error(b.error || r.statusText), { confirm: b.confirm, wants: b.wants, anyway: b.anyway, data: b.data, full: b.full });
  return b;
}
/** Sends a file as it is, without reading it into the page first. */
export async function upload(path, file) {
  const current = projectScope();
  const send = async () => {
    if (demo) return demo.api(path, file.name);
    if (link) return link.upload(path, file);
    const r = await fetch("/api" + path, { method: "POST", headers: { "X-Revlock-UI": "1", "Content-Type": "application/zip" }, body: file });
    const b = await r.json().catch(() => ({ error: r.statusText }));
    if (!r.ok) throw new Error(b.error || r.statusText);
    return b;
  };
  try { const b = await send(); checkProject(current); return b; }
  catch (e) { checkProject(current); throw e; }
}
export const rp = (p, d) => api(`/repos/${S.repo.id}${p}`, d);

export const S = { view: "now", repos: [], repo: null, status: null, pending: [], live: false, sel: {}, q: "", data: {}, onlyErr: false, note: "" };
export const store = { get: (k) => { try { return localStorage.getItem(k); } catch { return null; } }, set: (k, v) => { try { localStorage.setItem(k, v); } catch {} } };

const t_ = t;
let toastT;
export function toast(m, bad) {
  const t = $("#toast");
  t.textContent = t_(m);
  t.className = "on" + (bad ? " bad" : "");
  clearTimeout(toastT);
  toastT = setTimeout(() => (t.className = ""), bad ? 6000 : 2500);
}
export const attempt = async (f) => { try { return await f(); } catch (e) { if (!e.staleProject) toast(e.message, true); } };

export const ago = (s) => {
  const d = Date.now() / 1000 - (typeof s === "string" ? Date.parse(s) / 1000 : s);
  return d < 60 ? "now" : d < 3600 ? `${(d / 60) | 0}m` : d < 172800 ? `${(d / 3600) | 0}h` : `${(d / 86400) | 0}d`;
};
const dur = (ms) => (ms == null ? "" : ms < 60000 ? (ms / 1000).toFixed(1) + "s" : `${(ms / 60000) | 0}m ${Math.round((ms % 60000) / 1000)}s`);
const tone = { PASS: "ok", passed: "ok", healthy: "ok", approved: "ok", done: "ok", merged: "ok", FAIL: "bad", failed: "bad", rejected: "bad", urgent: "bad", rolled_back: "warn", deploying: "warn", pending: "warn", running: "warn", canceled: "warn", triage: "warn", high: "warn", expired: "faint", limit: "warn", waiting: "warn" };
export const names = { in_progress: "in progress", in_review: "in review", in_main: "in the main code", rolled_back: "rolled back", NONE: "not checked", PASS: "check passed", FAIL: "check failed", auto: "allowed", triage: "new", todo: "to do", limit: "out of limit", waiting: "waits for your answer" };
/** Where an issue is. One whose change is in the main code and only waits for a release needs nobody any more. */
export const stage = (o) => (o.state === "in_review" && o.in_main ? "in_main" : o.state);
export const isOpen = (o) => !["done", "in_main"].includes(stage(o));
/** The same small mark everywhere: an empty circle fills up as the work goes on. */
export const ring = (s) => h("span.ring." + s, { role: "img", "aria-label": names[s] ?? s, title: names[s] ?? s });
/** A status word. Good news stays quiet: a check mark and plain text. In a tight row `icon` leaves only the mark. */
export const st = (s, icon) => h("span.s." + (tone[s] ?? "dim") + (icon && /ok|bad/.test(tone[s]) ? ".i" : ""), icon ? { title: names[s] ?? s } : null, names[s] ?? s);

/** What to say when the newest commit has no result of its own: a short text and the whole story. `main` is the project's main branch. */
export function ranWords(ran, main) {
  if (!ran) return ["Never checked", "Press Run check to test it."];
  const other = main && ran.branch !== main, did = `The last check ${ran.status}`, on = other ? ` on ${ran.branch}` : "";
  const again = other ? ` ${main} itself has no result yet.` : " Run it again to get a result you can release.";
  if (ran.dirty) return [`${ran.status === "passed" ? "Passed" : "Failed"} with unsaved files`, `${did}${on}, but some of its files were not in a commit, so the result is not signed.${again}`];
  if (other) return [`${did} on ${ran.branch}`, `${did}${on}.${again}`];
  if (ran.newest) return [`${did}, not signed`, `${did}, but not with every step, so the result is not signed.${again}`];
  return ["Newest commit not checked", `${did} for an older commit. Press Run check to test the newest one.`];
}

const icons = {
  live: "M3 12h4l3-8 4 16 3-8h4",
  results: "M4 20V10M10 20V4M16 20v-7M22 20H2",
  now: "M12 3v3M12 18v3M3 12h3M18 12h3M12 8.500a3.500 3.500 0 1 0 0 7 3.500 3.500 0 0 0 0-7", note: "M4 20l1-4L16.500 4.500l3 3L8 19zM14 7l3 3", words: "M4 5h9M8.500 3v2M11 5c-.700 4-3 6.500-6.500 8M6 8c1 2.300 3 4 5.500 5M12.500 20l4-9 4 9M14 17h5", details: "M4 7h16M4 12h16M4 17h10",
  add: "M12 5v14M5 12h14", more: "M5 12h.01M12 12h.01M19 12h.01",
  home: "M4 4h7v7H4zM13 4h7v4h-7zM13 11h7v9h-7zM4 14h7v6H4z",
  brain: "M12 9.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5M12 9.5V5.5M12 3.5a1 1 0 1 0 0 2 1 1 0 0 0 0-2M14.2 13.2l3.5 2M19.5 15.2a1 1 0 1 0 0 2 1 1 0 0 0 0-2M9.8 13.2l-3.5 2M4.5 15.2a1 1 0 1 0 0 2 1 1 0 0 0 0-2",
  routines: "M17 3l4 4-4 4M3 11V9a2 2 0 0 1 2-2h16M7 21l-4-4 4-4M21 13v2a2 2 0 0 1-2 2H3", data: "M4 6c0-1.700 3.600-3 8-3s8 1.300 8 3-3.600 3-8 3-8-1.300-8-3zM4 6v12c0 1.700 3.600 3 8 3s8-1.300 8-3V6M4 12c0 1.700 3.600 3 8 3s8-1.300 8-3", effects: "M3 5h18v14H3zM12 5v14M15 15l2-3 2 3M5.500 12h4", goals: "M12 3a9 9 0 1 0 9 9M12 8a4 4 0 1 0 4 4M12 12l8-8M16 4v4h4",
  team: "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7M2.5 20c0-3.6 2.9-6 6.500-6s6.500 2.400 6.500 6M16 4.500a3.500 3.500 0 0 1 0 6M18 14.500c2.200.800 3.500 2.900 3.500 5.500",
  code: "M8 7l-5 5 5 5M16 7l5 5-5 5", issues: "M12 8v5M12 16v.01M12 3l9.5 17h-19z", releases: "M12 3v12M7 8l5-5 5 5M4 20h16", agents: "M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6zM9 12l2 2 4-4",
  safety: "M6 11V8a6 6 0 0 1 12 0v3M5 11h14v10H5zM12 15v2",
};
const wide = { now: drawNow, home: drawHome, goals: drawGoals, effects: drawEffects, data: drawData, brain: drawBrain, routines: drawRoutines, results: drawResults, live: drawLive, team: drawTeam, add: drawAdd, safety: drawSafety }; // screens without a list on the left
const views = [["now", "Now"], ["goals", "Goals"], ["effects", "Effects"], ["data", "Database"], ["issues", "Issues"], ["routines", "Routines"], ["results", "Results"], ["live", "Live"], ["home", "Overview"], ["team", "Team"], ["brain", "Brain"], ["code", "Code"], ["releases", "Releases"], ["agents", "Agents"], ["safety", "Safety"]];
/** The daily work comes first and has no title. On a phone the first four stay in sight and the rest opens with More. */
const groups = [["", 0, 8], ["Project", 8, 13], ["AI tools", 13, 15]];
const countOf = { code: "files not in a commit yet", issues: "open", agents: "waiting for your answer", team: "in progress" };
const tips = { now: "Now: the one thing to do next", home: "Overview: what needs you and what is going on", data: "Database: what is stored and what is about to change", effects: "Effects: what finished work changed, in pictures", goals: "Goals: what you want to have, and how far it is", brain: "Brain: what the project is made of, and answers about it", routines: "Routines: work that comes back, recipes and lessons", results: "Results: what was spared, what was stopped and what was learned", live: "Live: what your product says while people use it", team: "Team: who does what", code: "Code: what changed", issues: "Issues: things to do and things that broke", releases: "Releases: checks and versions put live", agents: "Agents: what AI tools did", safety: "Safety: what AI tools may do, and who can approve" };
function icon(n) {
  const s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  s.setAttribute("viewBox", "0 0 24 24");
  s.setAttribute("aria-hidden", "true");
  const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
  p.setAttribute("d", icons[n]);
  s.append(p);
  return s;
}

// --- what each screen is for ---

export const since = (s) => { const a = ago(s); return a === "now" ? "just now" : a + " ago"; };
/** One line on what the screen shows, and one on what is happening there right now. */
const about = {
  live: ["What your finished product says about itself while people use it: errors, slow pages, log lines, and recordings of what somebody saw.", (d) => liveNow(d)],
  results: ["What Revlock spared your AI tools, what it stopped before it could do harm, and what it learned from this project. Every number is counted while the work is done.", (d) => resultsNow(d)],
  routines: ["Work that comes back by itself, ways of doing it that worked, and what to learn when something goes wrong.", (d) => routinesNow(d)],
  data: ["What your project stores: the tables, what is in them and how they are tied together. Every change is tried on a copy before it goes in.", (d) => dataNow(d)],
  effects: ["What finished work changed, without any code: one sentence, and the page before and after. Whatever went in can be taken out again.", (d) => effectsNow(d)],
  goals: ["You say what you want. Revlock splits it into tasks, gives them to your AI tools in the right order, has each one proven, and calls you only for a decision.", (d) => goalsNow(d)],
  safety: ["AI tools work on their own up to a line. You draw it here, and only you can move it.", (d) => { const n = ["autofix", "relay", "structure", "second"].filter((k) => d.prefs[k]).length; return d.log.check.ok ? `${n ? plural(n, "helper") + " switched on" : "No agent starts by itself"}. The log is unchanged.` : "The log was changed outside Revlock."; }],
  brain: ["What the project is made of: its features, the files behind them, and what people and AI tools learned on the way.", (d) => {
    const n = d.tree.features.length, on = d.lanes.filter(activeLane).length;
    return d.tree.guessed ? `No features are named yet. ${plural(d.map.files.length, "file")} can be seen under Files.` : `${plural(n, "feature")}, ${plural(d.map.files.length, "file")}` + (on ? `, ${plural(on, "piece")} of work in progress.` : ". Nobody is changing anything right now.");
  }],
  team: ["Who does what. Every card is a task, or work that a person or an AI tool is doing right now.", (d) => {
    const on = d.lanes.filter(activeLane).length, free = d.issues.filter((o) => isOpen(o) && !o.assignee).length;
    return (on ? `${plural(on, "piece")} of work in progress` : "Nobody is working on anything right now") + (free ? `, ${plural(free, "task")} without an owner.` : ".");
  }],
  code: ["What changed in the files, and when. A commit is one saved version of the whole project.", (d) => {
    const w = d.filter((x) => x.g === G.work).length, p = d.filter((x) => x.g === G.open).length, c = d.find((x) => x.sha);
    return list([w ? `${plural(w, "file")} changed and not saved in a commit yet` : "Every change is saved in a commit", p && `${plural(p, "change")} ${p === 1 ? "waits" : "wait"} for review`].filter(Boolean)) + "." + (c ? ` Last commit ${since(c.time)}.` : "");
  }],
  issues: ["Things to do and things that broke. When the live product crashes, the crash is written down here on its own.", (d) => {
    if (S.q) return `${plural(d.length, "match", "matches")} for “${S.q}”.`;
    const o = d.filter(isOpen), u = o.filter((x) => x.priority === "urgent").length;
    return o.length ? `${o.length} open` + (u ? `, ${u} urgent.` : ".") : "Nothing is open.";
  }],
  releases: ["A check runs the project's tests in a clean container. A release puts a version that passed in front of users.", (d) => {
    const c = d.runs[0], l = d.environments[0];
    return (c ? (c.status === "running" ? "A check is running now." : `Last check ${({ passed: "passed", failed: "failed" })[c.status] ?? "was stopped"} ${since(c.started_at)}.`) : "Nothing has been checked yet.") + (l ? ` ${l.active} is live on ${l.name}.` : " Nothing has been released from here yet.");
  }],
  agents: ["Everything AI tools did in this project. Risky steps, such as a release, wait here for your yes.", (d) => {
    const w = d.filter((x) => x.approval === "pending").length, on = d.filter((x) => x.state === "running").length;
    d = d.filter((x) => x.tool);
    if (on && !w) return `${plural(on, "agent")} ${on === 1 ? "is" : "are"} working right now.`;
    return w ? `${plural(w, "step")} ${w === 1 ? "waits" : "wait"} for your answer.` : "Nothing waits for you." + (d[0] ? ` Last step ${since(d[0].requested_at)}, by ${d[0].client}.` : "");
  }],
};
/** The head of a screen. Overview and Add project have their own. */
function intro() {
  const el = $(".intro"), a = about[S.view], d = S.data[S.view];
  if (!el) return;
  el.hidden = !a;
  const what = h("p.about", { hidden: !S.about }, a?.[0]), ask = h("button.btn.lnk.askwhat", { "aria-expanded": String(!!S.about), onclick: () => { S.about = !S.about; what.hidden = !S.about; ask.setAttribute("aria-expanded", String(S.about)); } }, "What is this?");
  if (a) el.replaceChildren(h("div.ih", h("h1", views.find(([k]) => k === S.view)[1]), h("p.nowline.ell", d ? a[1](d) : "\u00a0"), ask), what);
}
/** Shown in place of the details while a list is still empty: what will be here and how to get there. */
const guides = {
  issues: () => ["Nothing to do yet", ["Write down a task or a bug. Give it to a person, or let an AI tool do it.", "Crashes come in on their own once your product sends them. The docs on revlock.app show how, under Crash reporting."], h("button.btn.pri", { onclick: newIssue }, "Write the first one")],
  releases: () => ["Nothing has been checked yet", S.status?.configured ? ["A check copies the newest commit into a clean container, installs it and runs its tests. You see every step here.", "A version can go live only after its check passed."] : ["This project has no revlock.toml, the file that says how to test it. Create it in the project's folder with: revlock init"], S.status?.configured ? h("button.btn.pri", { onclick: runCheck }, "Run the first check") : null],
  agents: () => ["No AI tool has worked here yet", ["Connect Claude Code, Codex, Cursor or another tool, then ask it to work on this project.", "You will see each step it takes. When it wants to do something risky, it stops and asks you here."], h("button.btn.pri", { onclick: connectTools }, "Connect an AI tool")],
  code: () => ["No commits yet", ["A commit saves the whole project as one version you can come back to. The first one will show up here."]],
};
function guide(v) {
  const g = guides[v];
  if (!g) return [];
  const [title, text, ...end] = g();
  return [h("div.guidebox", h("h1", title), text.map((t) => h("p", t)), end.some(Boolean) ? h("div.acts", end) : null)];
}

// --- shell ---

/** Whether the person wants to see everything. Without it the app speaks plainly and shows what everybody needs. */
export const details = () => demo || store.get("details") === "1";
export function shell() {
  document.body.classList.toggle("simple", !details());
  const s = S.status, app = $("#app");
  const open = (S.data.issues ?? S.data.home?.issues)?.filter(isOpen).length;
  const count = { code: s?.changes?.length, issues: open, agents: S.pending.length, team: (S.data.team ?? S.data.home)?.lanes?.filter(activeLane).length };
  const pro = details(), at = views.findIndex(([k]) => k === S.view), item = ([k, n], i) => h("button" + (i > 3 ? ".far" : ""), { "aria-current": S.view === k ? "page" : null, title: tips[k], onclick: () => go(k) }, icon(k), h("span.n", n), count[k] ? h("span.c" + (k === "agents" ? ".hot" : ""), { title: `${count[k]} ${countOf[k]}` }, count[k]) : null);
  const rail = h("nav.rail", { "aria-label": "Screens" }, h("img", { src: (demo ? "" : base) + "logo.svg", alt: "Revlock", width: 97, height: 24 }),
    groups.map(([name, from, to]) => [name && pro && h("div.rh", name), views.slice(from, to).map((v, i) => (v[0] === "data" && !s?.database && S.view !== "data" ? null : pro || !from || S.more || S.view === v[0] ? item(v, from + i) : null)),
      !name && h("button.morebtn", { "aria-expanded": String(!!S.more), "aria-current": at > 3 ? "page" : null, onclick: () => { S.more = !S.more; shell(); $(".morebtn")?.focus(); } }, icon("more"), h("span.n", S.more ? "Less" : "More"), count.agents ? h("span.c.hot", count.agents) : null)]),
    h("button.pros.far", { "aria-pressed": String(pro), title: "Branches, commits, checks and the screens that show them", onclick: () => { store.set("details", pro ? "" : "1"); shell(); load(true); $(".pros")?.focus(); } }, icon("details"), h("span.n", pro ? "Hide details" : "Show details"), !pro && count.agents ? h("span.c.hot", count.agents) : null),
    h("div.sp"), !demo && S.repos.length ? h("button.thinkbtn.far", { title: "Keep a thought without leaving what you do", onclick: thoughtSheet }, icon("note"), h("span.n", "Write it down")) : null,
    h("button.plus", { title: "Add project", "aria-current": S.view === "add" ? "page" : null, onclick: () => go("add") }, icon("add"), h("span.n", "Add project")),
    h("button.lang.far", { title: "Language", onclick: () => setLang(langs[(langs.findIndex(([l]) => l === lang) + 1) % langs.length][0]) }, icon("words"), h("span.n.own", langs[(langs.findIndex(([l]) => l === lang) + 1) % langs.length][1])),
    h("button.net", { title: "Your computer and the browsers connected to it", onclick: thisComputer }, h("span.dot" + (S.live ? ".on" : "")), h("span.ell", S.live ? link?.host ?? "Connected" : "Reconnecting")));
  const ready = s?.check === "PASS" && !s.dirty && s.environments.length;
  const top = h("header.top",
    S.repos.length ? h("select", { "aria-label": "Project", onchange: (e) => { if (e.target.value !== "+") return pickRepo(e.target.value, S.view === "add" ? "now" : S.view); e.target.value = S.repo?.id; go("add"); } }, S.repos.map((r) => h("option", { value: r.id, selected: r.id === S.repo?.id }, r.name)), h("option", { value: "+" }, "Add a project…")) : null,
    demo && h("span.tag", "Sample data"), s && !demo && pro && h("span.dim.ell", { title: "The branch that is open in the project folder" }, "Branch ", h("span.mono", s.branch || "none")), s && (s.ran ? h("span.chk-now.dim", { title: ranWords(s.ran)[1] }, s.ran.status === "passed" ? "passed, not signed" : "check failed") : h("span.chk-now", { title: "The result for the newest commit" }, s.check === "NONE" ? h("span.dim", "newest commit not checked") : st(s.check))), h("span.g"),
    h("div.do", h("button.btn.lnk", { onclick: palette }, "Search ", h("kbd", "⌘K")),
      s?.remote && h("button.btn", { onclick: sync, title: "Exchange changes with the team" }, s.unpushed || s.behind ? ["Sync", s.unpushed ? " ↑" + s.unpushed : "", s.behind ? " ↓" + s.behind : ""] : "Synced"),
      s && [h("button.btn", { onclick: newIssue }, "New issue"), pro && h("button.btn" + (s.check === "PASS" && !s.dirty ? "" : ".pri"), { onclick: runCheck, disabled: !s.configured, title: "Test the newest version in a clean container" }, "Run check"), pro && h("button.btn" + (ready ? ".pri" : ""), { onclick: openShip, title: "Put a version that passed in front of users" }, "Ship")]));
  rail.classList.toggle("open", !!S.more);
  const p = S.pending[0];
  const banner = h("div.banner", { hidden: !p || S.view === "agents" || S.view === "home" || S.view === "now" }, p && [h("b", p.client), h("span.ell", { style: "flex:1" }, p.impact.split("\n")[0]), h("button.btn.ask", { onclick: () => { S.sel.agents = p.id; go("agents"); } }, "Review")]);
  const off = link && (S.live === null ? h("div.banner", { role: "status" }, h("span.warn", `${link.host} cannot be reached.`), h("span.dim", "It is off, asleep or without internet. This goes on by itself when it is back.")) : link.old ? h("div.banner", h("span.warn", `Revlock on ${link.host} is older than this page.`), h("button.btn", { onclick: () => attempt(() => copy(link.old)) }, "Copy the update command")) : null);
  const old = $(".main") ?? h("div.main", { role: "main" }, h("header.intro"), h("section.left"), splitter(), h("section.right", { tabindex: "-1" }));
  old.classList.toggle("one", S.view in wide);
  const around = [h("button.btn.skip", { onclick: () => { const x = old.querySelector(".pd") ?? (old.classList.contains("one") ? $(".main>.right") : $(".main>.left button") ?? $(".main>.right")); x.focus(); } }, "Skip to content"), rail, top, off || banner];
  // The screen itself stays where it is. Taken out and put back, it would lose its place, the focus and a button that is being held.
  if (old.parentElement !== app) app.replaceChildren(...around, old);
  else { for (const e of [...app.children]) if (e !== old) e.remove(); old.before(...around); }
  intro();
}
/** The divider between list and detail. Drag it or use the arrow keys; the position is remembered. */
function splitter() {
  const el = h("div.split", { role: "separator", tabindex: "0", "aria-orientation": "vertical", "aria-label": "Resize list" });
  let at = Math.min(65, Math.max(18, +store.get("split") || 35));
  const put = (v) => { at = Math.min(65, Math.max(18, v)); el.setAttribute("aria-valuenow", Math.round(at)); document.documentElement.style.setProperty("--split", at + "%"); store.set("split", at); };
  put(at);
  el.onpointerdown = (e) => { e.preventDefault(); el.setPointerCapture(e.pointerId); el.onpointermove = (m) => { const b = el.parentElement.getBoundingClientRect(); put(((m.clientX - b.left) / b.width) * 100); }; };
  el.onpointerup = el.onpointercancel = () => (el.onpointermove = null);
  el.ondblclick = () => put(35);
  el.onkeydown = (e) => { const d = { ArrowLeft: -2, ArrowRight: 2 }[e.key]; if (d) e.preventDefault(), e.stopPropagation(), put(at + d); };
  return el;
}
const L = () => $(".main>.left"), R = () => $(".main>.right");
const detail = (on) => $(".main").classList.toggle("det", on);

let gen = 0;
export async function go(v) {
  openGen++;
  if (!S.repo) v = "add";
  S.view = v; S.more = false;
  if (!demo) history.replaceState(null, "", v === "now" ? base : base + v);
  shell();
  detail(false);
  L().replaceChildren(waits(v));
  R().replaceChildren(...(v in wide ? [waits(v)] : []));
  await load();
}
export async function load(keep) {
  const keep_on = keep || S.shown === S.view + S.repo?.id;
  S.shown = S.view + S.repo?.id;
  if (!S.repo && S.view !== "add") return;
  const g = ++gen, v = S.view, current = projectScope();
  await attempt(async () => {
    const d = await loaders[v]();
    if (keep) await free();
    if (g !== gen) return;
    S.data[v] = d;
    v === "issues" || v in wide ? shell() : intro();
    if (v in wide) return void (keep_on && (v === "home" || v === "goals" || v === "effects") ? settle(R(), () => wide[v](d)) : wide[v](d));
    renderList();
    if (!keep) openSelected();
  });
  checkProject(current);
}
export async function refresh() {
  if (!S.repo) return;
  const current = projectScope();
  const id = S.repo.id, s = await attempt(() => rp("/status"));
  checkProject(current);
  if (s && id === S.repo.id) S.status = s, shell();
}
/** Reads the list of projects again and keeps the one that is open. */
export async function rebase() {
  const b = await api("/bootstrap");
  S.repos = b.repos; S.pending = b.pending;
  S.repo = S.repos.find((r) => r.id === S.repo?.id) ?? null;
  shell();
}
/** What each project showed last, kept while the page is open so that switching back is instant. */
const seen = new Map();
export async function pickRepo(id, view) {
  projectGen++; gen++; openGen++;
  const current = projectScope();
  clearTimeout(lookT); clearTimeout(deb); clearTimeout(later);
  closePal();
  for (const d of document.querySelectorAll("dialog[open]")) { d.close(); d.remove(); }
  detail(false);
  L().replaceChildren(); R().replaceChildren();
  if (S.repo) seen.set(S.repo.id, { status: S.status, data: S.data });
  S.repo = S.repos.find((r) => r.id === id) ?? S.repos[0];
  store.set("repo", S.repo?.id);
  const was = seen.get(S.repo?.id);
  S.status = was?.status ?? null; S.sel = {}; S.data = was?.data ?? {};
  S.q = ""; S.shown = null; S.onlyErr = false; S.showLog = null;
  if (!S.repo) return go("add");
  if (view) S.view = view;
  if (view && !demo) history.replaceState(null, "", view === "now" ? base : base + view);
  shell();
  const old = S.data[S.view];
  if (old && S.view === "home") drawHome(old);
  else if (old && S.view === "now") drawNow(old);
  else if (old && !(S.view in wide)) renderList();
  else (S.view in wide ? R() : L()).replaceChildren(waits(S.view));
  await Promise.all([refresh(), load()]);
  checkProject(current);
}

// --- lists ---

const id = (x) => x.id, key = { code: (x) => x.path ?? x.sha ?? x.id, issues: id, releases: id, agents: id };
/** A diff as a list of files. In one that is too large the later files come without their lines, which are fetched when opened. */
async function changes(q = "") {
  const repo = S.repo.id, request = (p) => api(`/repos/${repo}${p}`);
  const r = await request("/diff" + (q ? "?" + q : "")), l = parseDiff(r.diff);
  if (!r.files) return l;
  const have = new Map(l.slice(0, -1).map((f) => [f.path, f])); // the last one was cut in the middle
  return r.files.map((f) => have.get(f.path) ?? { ...f, rows: [], note: "", more: () => request(`/diff?${q}&path=${encodeURIComponent(f.path)}`).then((x) => parseDiff(x.diff)[0] ?? f) });
}
const work = () => changes();
const loaders = {
  now: loadNow,
  // Each panel fills in on its own, so one slow answer does not hold back the rest.
  async home() {
    const g = gen, d = { ...S.data.home }, get = { files: work, prs: () => rp("/prs"), commits: () => rp("/commits?limit=9"), issues: () => rp("/issues"), runs: () => rp("/runs"), rel: () => rp("/releases"), calls: () => rp("/mcp"), projects: () => api("/projects"), lanes: () => rp("/lanes"), now: () => (demo ? null : rp("/now")), tree: () => rp("/tree") };
    await Promise.all(Object.entries(get).map(([k, f]) => attempt(async () => { d[k] = await f(); if (g === gen) S.data.home = d, drawHome(d); }))); // slow parts, such as reading all code for the first time, come last
    return d;
  },
  goals: loadGoals,
  effects: loadEffects,
  data: loadData,
  brain: loadBrain,
  routines: loadRoutines,
  results: loadResults,
  live: loadLive,
  add: loadAdd,
  team: loadTeam,
  async code() {
    const [files, prs, commits] = await Promise.all([work(), rp("/prs"), rp("/commits?limit=100")]);
    const live = prs.filter((p) => p.state === "open");
    return [...grp(G.work, files), ...grp(G.open, live), ...grp(G.commits, commits), ...grp(G.closed, prs.filter((p) => !live.includes(p)))];
  },
  issues: () => rp("/issues" + (S.q ? "?q=" + encodeURIComponent(S.q) : "")),
  async releases() {
    const [runs, rel, commits] = await Promise.all([rp("/runs"), rp("/releases"), rp("/commits?limit=100")]);
    return { runs, ...rel, commits };
  },
  safety: loadSafety,
  async agents() {
    const [calls, d] = await Promise.all([rp("/mcp"), rp("/agent-runs")]), wait = calls.filter((c) => c.approval === "pending");
    return [...grp("Waiting for your answer", wait), ...grp("Tasks given to an agent", d.runs), ...grp("Single steps, newest first", calls.filter((c) => !wait.includes(c)))];
  },
};
const G = { work: "Not in a commit yet", open: "Waiting for review", commits: "Commits, newest first", closed: "Closed changes" };
const grp = (g, l) => l.map((x) => ({ ...x, g }));
const stages = [["triage", "New", "nobody looked yet"], ["in_review", "In review", "finished, waits to be read"], ["in_progress", "In progress", "somebody is on it"], ["todo", "To do", "free to take"], ["in_main", "In the main code", "goes live with the next release"], ["done", "Done", ""]];
export const prio = { urgent: 0, high: 1, normal: 2, low: 3 };

const byPrio = (l) => [...l].sort((a, b) => prio[a.priority] - prio[b.priority]);
const timeline = (d) => [...d.runs.map((r) => ({ ...r, kind: "run" })), ...d.releases.map((r) => ({ ...r, kind: "rel" }))].sort((a, b) => b.started_at - a.started_at || (a.id < b.id ? 1 : -1));

/** The same step again and again is one row with a number. */
const folded = (l) => l.reduce((o, x) => { const p = o.at(-1); if (p?.tool && x.tool === p.tool && x.client === p.client && x.g === p.g && !x.is_error && !p.is_error && x.approval === "auto" && p.approval === "auto" && told(x.arguments) === told(p.arguments)) o[o.length - 1] = { ...p, n: (p.n ?? 1) + 1 }; else o.push(x); return o; }, []);
function items() {
  const d = S.data[S.view];
  if (!d || S.view in wide) return [];
  if (S.view === "issues") return stages.flatMap(([k, n]) => grp(n, byPrio(d.filter((o) => stage(o) === k))));
  const l = S.view === "releases" ? timeline(d) : S.view === "agents" ? folded(d) : d, q = S.q.toLowerCase();
  return q ? l.filter((x) => JSON.stringify([x.path, x.subject, x.sha, x.title, x.version, x.commit_sha, x.tool, x.client, x.status, x.issue, x.agent]).toLowerCase().includes(q)) : l;
}

const envCards = (d) => h("div.envs", { hidden: !d.targets.length }, [...d.targets].sort().map((n) => {
  const e = d.environments.find((x) => x.name === n), left = e ? Math.ceil((e.watch_until * 1000 - Date.now()) / 60000) : 0;
  return h("div.env", h("span.dim", n), h("b", e?.active ?? "nothing yet"), h("span.faint", e ? (left > 0 ? h("span.warn", `watched for ${left} min`) : ago(e.deployed_at) + (ago(e.deployed_at) === "now" ? "" : " ago")) : "\u00a0"),
    e?.previous ? h("button.btn", { onclick: () => confirmRollback(n, e) }, "Roll back to " + e.previous) : null);
}));

// --- overview ---

export const right = () => R();
export { newIssue };
const stepWords = { certificates: "Prepare the container", install: "Install packages", typecheck: "Check the types", types: "Check the types", lint: "Check the style", test: "Run the tests", tests: "Run the tests", build: "Build it", vet: "Look for mistakes", format: "Check the formatting" };
const stepName = (n) => stepWords[n] ?? n;
const stepState = (x) => h("span.end", x.status === "pending" ? h("span.faint", "waiting") : [st(x.status), " ", h("span.faint", dur(x.duration_ms))]);
const toolWords = {
  db_schema: "Looked at the database", repo_status: "Looked at the state of the project", repo_diff: "Read what changed", repo_log: "Read the commits", ci_run: "Ran the check", ci_logs: "Read the check's output", ci_status: "Looked at the check", issue_list: "Read the issues", issue_create: "Wrote down an issue", issue_update: "Changed an issue", issue_context: "Read an issue",
  pr_create: "Asked for a review", pr_list: "Read the open changes", pr_read: "Read a change", pr_comment: "Commented on a change", pr_merge: "Merged a change", release_plan: "Prepared a release", release_ship: "Release a version", release_rollback: "Roll back a version", release_status: "Looked at what is live",
  brain_ask: "Searched the project", brain_file: "Looked at a file", brain_remember: "Wrote down a note", brain_tree: "Read the feature map", brain_feature: "Changed the feature map", work_start: "Started a piece of work", work_status: "Looked at who does what", work_finish: "Finished its work", work_say: "Wrote a message", work_drop: "Gave up a piece of work",
  brain_recall: "Recalled the notes", goal_plan: "Proposed a plan", goal_start: "Asked to start a goal", goal_status: "Looked at the goals",
  work_handover: "Handed its work over", work_take: "Went on with work somebody left", ask_person: "Asked you something", review_give: "Reviewed a change", brain_doc: "Read a document", recipe_read: "Read a recipe", recipe_propose: "Suggested a recipe", answer_give: "Answered a question",
};
/** What a step was about, taken from what the tool was asked for. */
export const told = (args) => { try { const a = typeof args === "string" ? JSON.parse(args) : args ?? {}, s = String(a.title || a.question || a.summary || a.path || a.file || a.query || a.issue_id || "").split("\n")[0]; return s ? `: ${s.length > 90 ? s.slice(0, 88) + "…" : s}` : ""; } catch { return ""; } };
export const toolName = (t) => toolWords[t] ?? t.replaceAll("_", " ").replace(/^./, (c) => c.toUpperCase());
/** Names a check by the commit it looked at. A row of letters and digits tells nobody anything. */
export const subject = (x, commits) => (commits?.find((c) => c.sha === x.commit_sha)?.subject ?? "Commit " + (x.commit_sha || "").slice(0, 7)) + (x.dirty ? ", with unsaved changes" : "");

const keyed = (el, k) => ((el.dataset.k = k), el);
function renderList() {
  const d = S.data[S.view], l = items(), sel = S.sel[S.view], head = [];
  if (S.view === "releases" && d) head.push(envCards(d));
  if (S.view === "issues" && !demo) head.push(h("div.acts.lhead", h("button.btn", { onclick: () => attempt(swarmSheet) }, "Swarm")));
  const focused = document.activeElement?.classList.contains("search"), pos = focused && document.activeElement.selectionStart;
  const search = h("input.search", { type: "search", placeholder: "Filter", "aria-label": "Filter", value: S.q, oninput: (e) => { S.q = e.target.value; S.view === "issues" ? debounced() : renderList(); } });
  const list = h("div.list", { role: "listbox", "aria-label": S.view }, l.length ? l.map((x, i) => [x.g && x.g !== l[i - 1]?.g ? secHead(x.g, l.filter((o) => o.g === x.g).length) : null, keyed(row(x, key[S.view](x) === sel), key[S.view](x))]) : d ? emptyBox() : null);
  const y = $(".list", L())?.scrollTop ?? 0;
  settle(L(), () => L().replaceChildren(...head, search, list));
  list.scrollTop = y;
  if (focused) search.focus(), search.setSelectionRange(pos, pos);
}
/** A group in a list: its name, how many, and in a few words what it means. */
const secHead = (g, n) => { const s = S.view === "issues" && stages.find((x) => x[1] === g); return h("div.sec", s && ring(s[0]), g, h("span", { "aria-label": "Count" }, n), s && s[2] && h("span.ell.means", s[2])); };
let deb;
const debounced = () => { clearTimeout(deb); deb = setTimeout(() => load(true), 120); };
function emptyBox() {
  if (S.q) return h("div.empty", "No matches.");
  return h("div.empty", h("p", { code: "No commits yet.", issues: "No issues.", releases: "No checks and no releases.", agents: "No steps." }[S.view]));
}
function row(x, on, view = S.view, open = () => select(key[view](x), true)) {
  const r = (...k) => h("button.row", { "aria-selected": view === S.view ? String(!!on) : null, role: view === S.view ? "option" : null, onclick: open }, k);
  if (view === "code") {
    if (x.path) return r(h("span.t.ell.mono", { title: x.path }, x.path), h("span.mono", counts(x).map((c) => [c, " "])));
    if (x.sha) return r(h("span.t.ell", { title: `${x.subject} (${x.sha.slice(0, 7)})` }, x.subject), x.check !== "NONE" && st(x.check, true), h("span.faint", ago(x.time)));
    return r(h("span.mono.faint", "#" + x.id), h("span.t.ell", { title: x.title }, x.title), x.comments.length ? h("span.faint", x.comments.length + (x.comments.length === 1 ? " comment" : " comments")) : null, x.state !== "open" ? st(x.state) : h("span.faint", ago(x.updated_at)));
  }
  if (view === "issues") return r(ring(stage(x)), h("span.mono.faint.id", x.id), h("span.t.ell", { title: x.title }, x.title), x.occurrences ? h("span.bad", { title: "How often it happened" }, x.occurrences + "×") : null, ["urgent", "high"].includes(x.priority) ? h("span." + (x.priority === "urgent" ? "bad" : "dim"), x.priority) : null, h("span.faint", view !== S.view ? names[stage(x)] ?? x.state : x.assignee ? x.assignee.split("@")[0] : ago(x.updated_at)));
  if (view === "releases") return x.kind === "run"
    ? r(h("span.faint", "Check"), h("span.t.ell", { title: "Commit " + (x.commit_sha || "").slice(0, 7) }, subject(x, (S.data.releases ?? S.data.home)?.commits)), st(x.status), h("span.faint", ago(x.started_at)))
    : r(h("span.faint", x.action === "ship" ? "Release" : "Roll back"), h("span.t.ell", x.version, h("span.faint", " to " + x.env)), st(x.status), h("span.faint", ago(x.started_at)));
  if (!x.tool) return r(runRow(x));
  return r(h("span.faint.cl", x.client), h("span.t.ell", { title: x.tool }, toolName(x.tool), h("span.faint", told(x.arguments)), x.n && h("span.faint", ` ${x.n} times`)), x.approval === "auto" ? (x.is_error ? h("span.bad", "error") : null) : st(x.approval), h("span.faint", ago(x.requested_at)));
}

/** Scrolls only the list. scrollIntoView would also move a page that embeds this one. */
function reveal(el) {
  const l = el.parentElement, a = el.getBoundingClientRect(), b = l.getBoundingClientRect();
  if (a.top < b.top) l.scrollTop -= b.top - a.top;
  else if (a.bottom > b.bottom) l.scrollTop += a.bottom - b.bottom;
}
function select(id, user) {
  S.sel[S.view] = id;
  for (const [i, el] of [...document.querySelectorAll(".left .row")].entries()) {
    const on = key[S.view](items()[i]) === id;
    el.setAttribute("aria-selected", String(on));
    if (on) reveal(el);
  }
  if (user) detail(true);
  if (user && S.view === "issues" && !demo) looked(items().find((x) => x.id === id));
  open(items().find((x) => key[S.view](x) === id));
}
/** What the person opened last, so that they find back to it after a break. */
let lookT;
function looked(o) { clearTimeout(lookT); if (o) lookT = setTimeout(inProject(() => rp("/looked", { view: "issues", id: o.id, title: o.title }).catch(() => {})), 1500); }
function openSelected() {
  const l = items();
  let x = l.find((i) => key[S.view](i) === S.sel[S.view]);
  if (!x && S.view === "agents") x = l.find((i) => i.approval === "pending");
  x ??= l[0];
  if (x) select(key[S.view](x));
  else show(...(S.q ? [] : guide(S.view)));
}
const show = (...n) => R().replaceChildren(h("button.btn.lnk.back", { onclick: () => detail(false) }, "← Back"), ...n);

let openGen = 0;
async function open(x) {
  if (!x) return;
  const g = ++openGen, v = S.view, current = projectScope();
  await attempt(async () => {
    const n = await panes[v](x);
    if (current() && g === openGen && v === S.view) show(n), (R().scrollTop = 0);
  });
}
follow();
/** Forms and confirmations: anything still loading for the detail pane must not replace them. */
const form = (...n) => { openGen++; detail(true); show(...n); };
export const reopen = () => open(items().find((x) => key[S.view](x) === S.sel[S.view]));

// --- detail panes ---

const busy = async (b, f) => { b.disabled = true; b.setAttribute("aria-busy", "true"); await attempt(f); b.removeAttribute("aria-busy"); if (b.isConnected) b.disabled = false; };
export const act = (label, f, cls = "") => h("button.btn" + cls, { onclick: (e) => busy(e.currentTarget, f) }, label);
/** Waits while a button that needs a longer press is in use: drawing the page again would take it away from under the finger. */
export const free = async () => { while (document.querySelector(".sure.held,.sure.armed")) await new Promise((ok) => setTimeout(ok, 60)); };
/** For what cannot be taken back with one press: hold the button until it is full, or press it twice. */
export function sure(label, f, cls = "", name) {
  let armed = 0, down = 0, off;
  const word = h("span", label), b = h("button.btn.sure" + cls, { "aria-label": name, onclick: (e) => {
    const held = e.detail && down && performance.now() - down > 850;
    down = 0;
    if (held || (armed && performance.now() - armed > 250)) { rest(); return busy(b, f); }
    if (armed) return;
    armed = performance.now(); b.classList.add("armed"); word.replaceChildren(h("span", "Press again"));
    b.setAttribute("aria-label", t("Press again") + ": " + t(name ?? label));
    off = setTimeout(rest, 4000);
  }, onpointerdown: () => { down = performance.now(); b.classList.add("held"); }, onpointerup: () => setTimeout(() => b.classList.remove("held"), 30), onpointercancel: () => { down = 0; b.classList.remove("held"); }, onpointerleave: () => { down = 0; b.classList.remove("held"); }, onblur: () => rest() }, word);
  const rest = () => { clearTimeout(off); armed = 0; b.classList.remove("armed"); word.replaceChildren(h("span", label)); name ? b.setAttribute("aria-label", t(name)) : b.removeAttribute("aria-label"); };
  return b;
}
/** The shape of what is coming, so that nothing jumps when it arrives. */
export const coming = (n = 5, cls = "") => h("div.coming" + cls, { role: "status" }, h("span.sr", "Loading…"), [...Array(n).keys()].map((i) => h("div", { "aria-hidden": "true" }, h("i", { style: `width:${[62, 48, 70, 40, 56][i % 5]}%` }), h("i", { style: `width:${[84, 72, 58, 78, 66][i % 5]}%` }))));
const waits = (v) => (v in wide ? (v === "now" || v === "add" ? coming(3, ".mid") : v === "home" || v === "team" || v === "brain" ? coming(6, ".two") : h("div.panes", coming(6, ".plist"), coming(3, ".pd"))) : coming(7, ".rows"));

const panes = {
  async code(x) {
    if (x.path) return fileDiff(x.more ? { ...x, ...(await x.more()), more: null } : x);
    if (x.sha) {
      const d = await changes("target=" + x.sha);
      const all = items().filter((i) => i.sha), first = !S.q && all.length < 100 && all.at(-1)?.sha === x.sha, add = d.reduce((n, f) => n + f.add, 0), del = d.reduce((n, f) => n + f.del, 0), long = d.length > 6 || add + del > 600;
      return h("div", h("div.pad", h("h1", x.subject), h("div.meta", h("span", x.author.split("@")[0]), h("span", since(x.time)), st(x.check), h("span.mono.faint", { title: "The commit's number in git" }, x.sha.slice(0, 10)), x.refs && h("span.faint", x.refs)),
        h("p.dim", first ? "This is the first version, so every file in it counts as new. " : "", d.length ? [`${plural(d.length, "file")} changed: `, add ? h("span.ok", plural(add, "line") + " added") : null, add && del ? ", " : "", del ? h("span.bad", plural(del, "line") + " removed") : null, add || del ? ". " : "no lines of text. "] : "No file changed. ", long ? "Press a file to see what changed in it." : ""), whyBox(x.sha)), reviewed(d, { id: x.sha, closed: long }));
    }
    const v = await rp("/prs/" + x.id), p = v.pr, d = parseDiff(v.diff), open = p.state === "open";
    const general = p.comments.filter((c) => !c.file || !d.some((f) => f.path === c.file));
    const ta = h("textarea", { placeholder: "Comment", "aria-label": "Comment" });
    return h("div", h("div.pad", h("h1", p.title), h("div.meta", h("span.mono.pro", "#" + p.id), h("span.mono.pro", `${p.source} → ${p.target}`), st(p.state), st(v.check), p.issue && h("button.btn.lnk", { style: "height:auto;padding:0", onclick: () => jump("issues", p.issue) }, p.issue)),
      p.summary && md(p.summary),
      open && v.reads?.length ? h("div.box.guide", h("div", v.reach ? `${v.reach} other files could notice this change.` : "No other file depends on this change."), v.reads.length > 1 && h("div.dim", "Read in this order: ", h("span.mono", v.reads.slice(0, 6).join(", "))), v.bare?.length ? h("div.warn", "No test reaches ", h("span.mono", v.bare.slice(0, 5).join(", "))) : null, v.knows?.length ? h("div.dim", "Knows these files best: " + v.knows.slice(0, 3).map((k) => k.name).join(", ")) : null) : null,
      open && h("div.acts", act("Add to the main code", () => addToMain(`/repos/${S.repo.id}/prs/${p.id}/merge`), ".pri"), act("Close", async () => { await rp(`/prs/${p.id}/close`, {}); await load(); }), who("Reviewer", p.reviewer, (x) => rp(`/prs/${p.id}/reviewer`, { reviewer: x }))),
      open && laneBox(p),
      general.length ? h("h2", "Comments") : null, general.map(cmt), open && h("div.form", ta, h("div", act("Comment", async () => { await rp(`/prs/${p.id}/comment`, { body: ta.value }); reopen(); })))),
      d.length ? reviewed(d, { id: "pr" + p.id, pr: open && p, comments: p.comments }) : h("div.empty", v.diff || "No differences."));
  },
  async issues(x) {
    const c = await rp(`/issues/${x.id}/context`), o = c.issue, ta = h("textarea", { placeholder: "Comment", "aria-label": "Comment" });
    const up = (d) => async () => { await rp(`/issues/${o.id}`, d); await load(); };
    const now = stage({ ...o, in_main: x.in_main }), pick = (label, l, is, f) => h("select.in", { "aria-label": label, onchange: (e) => attempt(f(e.target.value)) }, l.map(([v, n]) => h("option", { value: v, selected: v === is }, n)));
    const props = h("dl.props", { "aria-label": "Details" }, [
      ["Status", h("span.with", ring(now), pick("Status", [["triage", "New"], ["todo", "To do"], ["in_progress", "In progress"], ["in_review", x.in_main ? "In the main code" : "In review"], ["done", "Done"]], o.state, (v) => up({ state: v })))],
      ["Priority", pick("Priority", ["urgent", "high", "normal", "low"].map((p) => [p, p[0].toUpperCase() + p.slice(1)]), o.priority, (v) => up({ priority: v }))], ["Assignee", who("Assignee", o.assignee, (x) => rp(`/issues/${o.id}`, { assignee: x }))],
      ...planProps(o, up, S.status?.weeks),
      c.occurrences ? ["Happened", c.occurrences + " times"] : null, o.introduced_in_release && ["Since", o.introduced_in_release], o.fixed_in_release && ["Fixed in", o.fixed_in_release], ["Written", since(o.created_at) + ", by " + o.author.split("@")[0]],
      o.pr && ["Change", h("button.txt", { onclick: () => jump("code", o.pr) }, "#" + o.pr)], o.branch && ["Branch", h("button.txt.mono", { title: "Copy the name", onclick: () => attempt(() => copy(o.branch)) }, o.branch)]].filter(Boolean).map(([a, b]) => [h("dt", a), h("dd", b)]));
    return h("div.doc", h("div.pad", h("div.faint.mono", o.id), h("h1", o.title), props,
      o.body && md(o.body),
      h("div.acts", o.state !== "done" && !o.branch && act("Start branch", async () => { const r = await rp(`/issues/${o.id}/start`, {}); toast(r.switched ? "On " + r.issue.branch : `Created ${r.issue.branch}. Commit your changes to switch.`); await Promise.all([refresh(), load()]); }, ".pri"),
        giveButton(o), o.state !== "done" ? act("Mark as done", up({ state: "done" })) : act("Open again", up({ state: "todo" })), act("Copy prompt for agent", () => copy(c.prompt), ".lnk")),
      raceBox(o), forecast(o), advice(o), pointsBox(o), recipePick(o),
      c.warnings?.map((w) => h("p.warn", w)),
      c.error && [h("h2", "Error"), h("pre.bad", c.error)],
      c.stack && [h("h2", "Stack, most recent first"), h("ul.stack", c.stack.map((f) => h("li" + (f.in_app ? "" : ".faint"), h("span", f.function || "anonymous"), " ", h("span.dim", `${f.file}:${f.line}`), f.source && h("div.dim", "\u00a0\u00a0" + f.source))))],
      c.breadcrumbs && [h("h2", "What happened before"), h("pre.dim", c.breadcrumbs.join("\n"))],
      o.comments.length ? h("h2", "Comments") : null, o.comments.map(cmt),
      h("div.form", { style: "margin-top:14px" }, ta, h("div", act("Comment", async () => { await rp(`/issues/${o.id}`, { body: ta.value }); reopen(); }))),
      c.diff && h("h2", `Changed between ${c.diff_range.replace("..", " and ")}`)), c.diff && parseDiff(c.diff).map((f) => fileDiff(f)));
  },
  async releases(x) {
    if (x.kind === "rel") {
      const v = S.data.releases.versions.find((v) => v.version === x.version);
      return h("div.pad", h("h1", `${x.version} to ${x.env}`), h("div.meta", st(x.status), h("span", x.action), h("span.mono", x.commit_sha.slice(0, 10)), x.healthcheck_code ? h("span", "HTTP " + x.healthcheck_code) : null, x.finished_at ? h("span", dur((x.finished_at - x.started_at) * 1000)) : null),
        x.notes && h("div.prose", x.notes), x.error && h("p.bad", x.error),
        v?.artifacts?.length ? [h("h2", "Artifacts"), h("pre", v.artifacts.map((a) => `${a.sha256.slice(0, 16)}  ${a.name}`).join("\n"))] : null, h("h2", "What the release command printed"), h("pre#log", { "data-id": x.id }, x.log));
    }
    const logs = await rp(`/runs/${x.id}/logs?only_errors=${S.onlyErr}`);
    const flip = (v) => () => { S.onlyErr = v; S.showLog = x.id; reopen(); };
    const run = x.status === "running", bad = x.steps.find((s) => s.status === "failed");
    const text = logs.filter((l) => l.content).map((l) => `── ${l.name}\n${l.content}${l.content && !l.content.endsWith("\n") ? "\n" : ""}`).join("\n");
    const box = h("details.rest", { open: run || S.showLog === x.id }, h("summary", "Everything the container printed"),
      h("div.tabs", { style: "padding:10px 0 8px;border:0" }, h("button", { "aria-pressed": String(!S.onlyErr), onclick: flip(false) }, "Full log"), h("button", { "aria-pressed": String(S.onlyErr), onclick: flip(true) }, "Errors only")),
      h("pre#log", { "data-id": x.id }, text || (S.onlyErr ? "No errors." : "")));
    box.addEventListener("toggle", () => (S.showLog = box.open ? x.id : null));
    return h("div.pad", h("h1", { passed: "The check passed", failed: "The check failed", running: "Checking now", canceled: "The check was stopped" }[x.status] ?? "Check"),
      h("p.dim", "For the commit “", h("b", subject(x, S.data.releases.commits)), "”. ", { passed: "Every step below worked in a clean container.", failed: bad ? `It stopped at: ${stepName(bad.name)}.` : "It could not finish.", running: "The steps below run one after another in a clean container." }[x.status] ?? ""),
      x.error && [h("p.bad", x.error), !bad?.error && why(x.error)],
      h("ol.steplist.big", x.steps.map((s) => h("li", h("span", { title: s.name }, stepName(s.name)), stepState(s)))),
      bad?.error && [h("h2", "What went wrong"), why(bad.error, stepName(bad.name)), h("pre.snip.bad", bad.error.split("\n").slice(0, 30).join("\n"))],
      h("div.meta", { style: "margin-top:14px" }, h("span", "Took " + (dur(x.duration_ms) || "no time yet")), x.attestation_id && h("span", { title: "Signed with this computer's key, so nobody can fake it" }, "Result is signed"), h("span", "Branch ", h("span.mono", x.branch)), h("span", "Container ", h("span.mono", x.image)), h("span.mono.faint", (x.commit_sha || "").slice(0, 10))),
      box);
  },
  async agents(x) {
    if (!x.tool) return runPane(x);
    const wait = x.approval === "pending", ta = h("textarea", { placeholder: "Note for the agent, for example: add a test for the empty token first", "aria-label": "Note for the agent" });
    let args = x.arguments;
    try { args = JSON.stringify(JSON.parse(args), null, 2); } catch {}
    const dec = (ok) => async () => { await api("/mcp/approvals/" + x.id, { approved: ok, note: ta.value }); S.pending = S.pending.filter((p) => p.id !== x.id); shell(); setTimeout(() => load(), 250); };
    const total = x.expires_at - x.requested_at, left = Math.max(0, x.expires_at - Date.now() / 1000);
    return h("div.pad", h("h1", wait ? `${x.client} is waiting for you` : toolName(x.tool)), h("p.dim", wait ? "Read what it wants to do. It goes on only if you approve." : `${x.client} did this ${since(x.requested_at)}.`), h("div.meta", h("span", x.client), h("span.mono", x.tool), st(x.approval), x.duration_ms != null && h("span", dur(x.duration_ms))),
      x.impact && h("pre.box", x.impact),
      wait && [h("div.bar", { title: "Time left" }, h("i", { style: `width:${(left / total) * 100}%` })), h("div.form", ta), h("div.acts", act("Approve", dec(true), ".ask"), act("Reject", dec(false), ".dan"), h("span.faint", { style: "align-self:center" }, h("kbd", "⇧A"), " ", h("kbd", "⇧X")))],
      x.note && [h("h2", "Note"), h("div.prose", x.note)], h("h2", "What it asked for"), h("pre", args), x.result && [h("h2", "What it got back"), h("pre" + (x.is_error ? ".bad" : ".dim"), x.result)]);
  },
};
/** What the second AI said about the work behind a change. */
function laneBox(p) {
  const b = h("div");
  rp("/lanes").then((l) => { const x = l.find((l) => l.pr === p.id && activeLane(l)); if (x) b.append(...[h("div.acts", nextSteps(x)), proofCard(x)].filter(Boolean)); }, () => {});
  return b;
}
let people = {};
/** A menu with everyone on the project. It is filled when the list arrives, so the pane does not wait for it. */
function who(label, now, set) {
  const s = h("select.in", { "aria-label": label, onchange: () => attempt(async () => { await set(s.value); await load(true); }) }), id = S.repo.id;
  const fill = (l) => s.replaceChildren(h("option", { value: "" }, "No " + label.toLowerCase()), ...[...new Set([...l, now].filter(Boolean))].map((n) => h("option", { value: n, selected: n === now }, n)));
  fill(people[id] ?? []);
  rp("/team").then((t) => fill((people[id] = t.people.map((p) => p.name))), () => {});
  return s;
}
export const cmt = (c) => h("div.cmt", h("div.h", c.author, " ", h("span.faint", ago(c.created_at)), c.file && h("span.mono", ` ${c.file}:${c.line}`)), md(c.body));

// --- diff ---

function parseDiff(t) {
  const files = [];
  let f, a = 0, b = 0;
  for (const l of t.split("\n")) {
    if (l.startsWith("diff --git ")) { files.push((f = { path: unq(l.replace(/^.* "?b\//, (m) => (m.endsWith('"b/') ? '"' : ""))), add: 0, del: 0, rows: [], note: "" })); a = b = 0; continue; }
    if (!f) continue;
    if (l.startsWith("@@")) { const m = l.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)/); if (m) (a = +m[1]), (b = +m[2]), f.rows.push(["h", "", "", m[3].trim()]); }
    else if (!a && !b) { if (/^(new|deleted) file|^rename (from|to)|^Binary/.test(l)) f.note = l; }
    else if (l[0] === "+") f.rows.push(["a", "", b++, l.slice(1)]), f.add++;
    else if (l[0] === "-") f.rows.push(["r", a++, "", l.slice(1)]), f.del++;
    else if (l[0] === " ") f.rows.push(["k", a++, b++, l.slice(1)]);
  }
  return files;
}
/** Git quotes unusual paths as octal bytes. */
function unq(p) {
  if (!p.startsWith('"')) return p;
  const s = p.slice(1).replace(/"$/, ""), out = [];
  for (let i = 0; i < s.length; i++) {
    if (s[i] !== "\\") { out.push(...new TextEncoder().encode(s[i])); continue; }
    const o = s.slice(i + 1, i + 4);
    if (/^[0-7]{3}$/.test(o)) out.push(parseInt(o, 8)), (i += 3);
    else out.push({ n: 10, t: 9 }[s[++i]] ?? s.charCodeAt(i));
  }
  return new TextDecoder().decode(new Uint8Array(out));
}

// --- actions ---

export const copy = async (t) => { await navigator.clipboard.writeText(t); toast("Copied"); };
export const jump = async (v, id) => { S.q = ""; S.sel[v] = id; await go(v); detail(true); };
const runCheck = () => attempt(async () => { const r = await rp("/ci/run", {}); S.onlyErr = false; S.sel.releases = r.run_id; await go("releases"); detail(true); });
const sync = () => attempt(async () => { const r = await rp("/sync", {}); toast(r.diverged?.length ? `${r.diverged.join(", ")} diverged: merge revlock/${r.diverged[0]} first` : "In sync", r.diverged?.length); await Promise.all([refresh(), load(true)]); });

async function openShip() {
  if (S.view !== "releases") await go("releases");
  const d = S.data.releases, s = S.status;
  if (!d) return;
  const last = d.versions[0]?.version.match(/^v(\d+)\.(\d+)\.(\d+)/), same = d.versions.find((v) => v.commit_sha === s.commit);
  const ver = h("input.in", { value: same ? same.version : last ? `v${last[1]}.${last[2]}.${+last[3] + 1}` : "v0.1.0", spellcheck: "false" });
  const env = h("select.in", d.targets.map((t) => h("option", { value: t }, t))), notes = h("textarea");
  const out = h("div"), blocked = s.check !== "PASS" ? s.check_reason || "HEAD has no signed passing check." : s.dirty ? "Commit your changes first." : !d.targets.length ? "Add a [deploy.prod] section to revlock.toml first." : "";
  const plan = act("Review", async () => {
    const p = await rp("/releases/plan", { version: ver.value, target: env.value, notes: notes.value });
    out.replaceChildren(h("div.box", h("div", `${p.version} replaces ${p.previous || "nothing"} on ${p.env}`), h("div.dim", p.subject), h("pre.dim", { style: "margin:8px 0" }, "$ " + p.command.trim() + (p.diff_stat ? "\n\n" + p.diff_stat : "")),
      act(`Deploy ${p.version} to ${p.env}`, async () => {
        out.replaceChildren(h("pre#log", { "data-id": "ship" }, ""));
        const r = await rp("/releases/ship", { version: p.version, target: p.env, notes: notes.value });
        toast(r.status === "healthy" ? `${r.version} is live on ${r.env}` + (r.warning ? `. ${r.warning}` : "") : `${r.version} failed: ${r.error}`, r.status !== "healthy");
        S.sel.releases = r.id;
        await Promise.all([refresh(), load()]);
      }, ".pri")));
  }, ".pri");
  plan.disabled = !!blocked;
  form(h("div.pad", h("h1", "Ship " + s.commit.slice(0, 10)), blocked && h("p.warn", blocked), h("div.form", h("label", "Version", ver), h("label", "Environment", env), h("label", "Notes", notes), h("div", plan)), h("div", { style: "margin-top:16px" }, out)));
  ver.focus();
}
async function confirmRollback(env, e) {
  if (S.view !== "releases") await go("releases");
  form(h("div.pad", h("h1", `Roll ${env} back to ${e.previous}?`), h("p.dim", `${e.active} is live now. The stored build of ${e.previous} is deployed again, nothing is rebuilt.`), h("div.acts", act("Roll back", async () => {
    const r = await rp("/releases/rollback", { target: env, to_version: e.previous });
    toast(r.status === "healthy" ? `${r.version} is live on ${env}` : r.error, r.status !== "healthy");
    S.sel.releases = r.id;
    await load();
  }, ".pri"), h("button.btn", { onclick: reopen }, "Cancel")), h("pre#log", { "data-id": "ship" }, "")));
}
async function newIssue() {
  if (!S.repo) return;
  if (S.view !== "issues") await go("issues");
  const t = h("input.in", { placeholder: "What needs doing?", "aria-label": "Title" }), p = h("select.in", { "aria-label": "Priority" }, ["normal", "urgent", "high", "low"].map((x) => h("option", { value: x }, x)));
  const more = h("textarea", { rows: 4, placeholder: "Details, or paste what you pointed at", "aria-label": "Details" });
  const add = async () => { const o = await rp("/issues", { title: t.value, body: more.value, priority: p.value }); await jump("issues", o.id); };
  form(h("form.pad", { onsubmit: (e) => { e.preventDefault(); attempt(add); } }, h("h1", "New issue"), h("div.form", t, p, more, h("div", h("button.btn.pri", "Create"))),
    h("h2", "Point at what is wrong"), h("p.dim", "Drag this to your bookmarks bar. On your page press it, then press the thing that is wrong, and paste above."),
    h("div.acts", h("a.btn", { href: bookmark(), draggable: "true", onclick: (e) => { e.preventDefault(); toast("Drag it to your bookmarks bar"); } }, "Point at it"), act("Copy the bookmark", () => copy(bookmark()), ".lnk"))));
  t.focus();
}

// --- command palette ---

let pal = null;
function palette() {
  if (pal) return closePal();
  const box = $("#palette"), from = document.activeElement, input = h("input", { placeholder: "Search issues or run a command", "aria-label": "Search issues or run a command" }), list = h("div.list");
  const cmds = [["Run check", runCheck, null, "⇧R"], ["Ship the newest version", openShip, null, "⇧S"], ["Write down a thought", thoughtSheet, null, "N"], ["New issue", newIssue, null, "C"], ["Ask the project", () => askProject()], ["Sync with team", sync], ["Add a project", () => go("add")], ["Connect an AI tool", connectTools], ...views.map(([k, n]) => ["Go to " + n, () => go(k), null, "G then " + ({ goals: "L", routines: "U", results: "W", live: "M", home: "O" }[k] ?? n[0])]), ...S.repos.filter((r) => r.id !== S.repo?.id).map((r) => ["Switch to " + r.name, () => pickRepo(r.id, S.view === "add" ? "now" : S.view)])];
  let l = [], i = 0, g = 0;
  const draw = () => list.replaceChildren(...l.map((x, n) => h("button.row", { "aria-selected": String(n === i), onclick: () => pick(n) }, x[2] && h("span.mono.faint", x[2]), h("span.t.ell", x[0]), x[3] && h("kbd", x[3]))));
  const pick = (n) => { const x = l[n]; closePal(); if (x) x[1](); };
  const find = async () => {
    const q = input.value.trim().toLowerCase(), my = ++g;
    l = cmds.filter((c) => (c[0] + " " + t(c[0])).toLowerCase().includes(q)); i = 0; draw();
    if (q && S.repo) { const r = await rp("/issues?q=" + encodeURIComponent(q)).catch(() => []); if (my === g && pal) l = [...l, ...r.slice(0, 12).map((o) => [o.title, () => jump("issues", o.id), o.id])], draw(); }
  };
  input.oninput = find;
  box.onkeydown = (e) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); i = (i + (e.key === "ArrowDown" ? 1 : -1) + l.length) % (l.length || 1); draw(); if (list.children[i]) reveal(list.children[i]); }
    else if (e.key === "Enter") e.preventDefault(), pick(i);
    else if (e.key === "Escape") closePal();
    else if (e.key === "Tab") e.preventDefault();
    e.stopPropagation();
  };
  box.onclick = (e) => e.target === box && closePal();
  box.replaceChildren(h("div", { role: "dialog", "aria-modal": "true", "aria-label": "Commands" }, input, list));
  box.hidden = false;
  pal = from;
  input.focus();
  find();
}
function closePal() { $("#palette").hidden = true; pal?.focus?.(); pal = null; }

// --- keyboard ---

let gAt = 0;
document.addEventListener("keydown", (e) => {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") return e.preventDefault(), palette();
  if (e.metaKey || e.ctrlKey || e.altKey) return;
  const typing = /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName);
  if (e.key === "Escape") { if (typing) e.target.blur(); else if (S.q) (S.q = ""), load(true); else detail(false); return; }
  if (typing) return;
  const k = e.key, l = items(), cur = l.findIndex((x) => key[S.view](x) === S.sel[S.view]);
  const map = Object.fromEntries(views.map(([v], i) => [i + 1, v]));
  if (Date.now() - gAt < 900) { const v = { n: "now", o: "home", l: "goals", e: "effects", d: "data", b: "brain", u: "routines", w: "results", m: "live", t: "team", p: "add", c: "code", i: "issues", r: "releases", a: "agents", s: "safety" }[k]; gAt = 0; if (v) return go(v); }
  const x = l[cur];
  if (reviewKeys(k)) return e.preventDefault();
  const f = {
    g: () => (gAt = Date.now()), j: () => l[cur + 1] && select(key[S.view](l[cur + 1])), k: () => cur > 0 && select(key[S.view](l[cur - 1])),
    ArrowDown: () => l[cur + 1] && select(key[S.view](l[cur + 1])), ArrowUp: () => cur > 0 && select(key[S.view](l[cur - 1])),
    "/": () => $(".search")?.focus(), c: newIssue, n: thoughtSheet, R: runCheck, S: () => S.repo && openShip(),
    A: () => S.view === "agents" && x?.approval === "pending" && $(".right .btn.ask")?.click(), X: () => S.view === "agents" && x?.approval === "pending" && $(".right .btn.dan")?.click(),
    y: () => x && ["code", "issues", "releases"].includes(S.view) && attempt(() => copy(x.path ?? x.sha ?? x.commit_sha ?? x.id)),
  }[k] ?? (map[k] && (() => go(map[k])));
  if (!f || (k.startsWith("Arrow") && !(e.target === document.body || e.target.closest?.(".left")))) return;
  e.preventDefault();
  attempt(f);
});

// --- live events ---

let later;
const soon = () => { clearTimeout(later); later = setTimeout(inProject(() => attempt(async () => { await refresh(); if (!R()?.contains(document.activeElement) || !/TEXTAREA|INPUT/.test(document.activeElement.tagName)) await load(true); })), 150); };
function log(id, line, step) {
  const p = $("#log");
  if (!p || (p.dataset.id !== id && p.dataset.id !== "ship")) return;
  const r = R(), stick = r.scrollHeight - r.scrollTop - r.clientHeight < 80;
  if (step && p.dataset.step !== step) p.append(`${p.textContent ? "\n" : ""}── ${step}\n`), (p.dataset.step = step);
  p.append(line + "\n");
  if (stick) r.scrollTop = r.scrollHeight;
}
const at = (...v) => v.includes(S.view) && soon();
const on = {
  "ci.log": (d) => !S.onlyErr && log(d.run_id, d.line, d.step),
  "ci.step": () => at("now", "home", "releases"),
  "ci.status": (d) => { soon(); if (d.status !== "running" && S.view === "releases" && S.sel.releases === d.run_id) setTimeout(inProject(() => load()), 250); },
  "release.status": (d) => (d.line ? log(d.release_id, d.line) : soon()),
  "issue.changed": () => at("now", "home", "issues", "team"), "pr.changed": () => at("now", "home", "code", "team"), "thought.changed": () => at("now", "issues"), "lane.changed": () => at("now", "effects", "data", "home", "goals", "team", "brain", "routines"), "note.changed": () => at("now", "home", "brain", "routines"), "job.changed": () => at("routines"), "memory.changed": () => at("results"), "checkup.changed": () => at("routines"), "goal.changed": () => at("now", "home", "goals"), "repo.synced": soon,
  "import.step": (d) => importStep(d.text),
  "project.added": (d) => { if (S.view !== "add") toast(d.name + " is in Revlock"); attempt(async () => { await rebase(); if (!S.repo && S.view !== "add") await go("add"); else at("now", "home", "add"); }); },
  "chat.sent": (d) => { toast(d.client + (d.tool === "issue_create" ? " wrote down an issue" : " sent files")); at("now", "home", "team", "add"); },
  "import.failed": (d) => toast(d.error, true),
  "chat.failed": (d) => toast(`${d.client}: ${d.error}`, true), "chat.link": () => at("add"), "computer.changed": (d) => { toast(`${d.name} is connected`); at("add"); },
  "live.alert": (d) => { toast(d.text, true); at("live"); },
  "crash.detected": (d) => { toast(`${d.id}: ${d.title}`, true); at("now", "home", "issues"); },
  "agent.run": (d) => { at("now", "home", "goals", "agents", "team", "routines", "brain"); if (S.view === "agents" && d.id === S.sel.agents) setTimeout(inProject(reopen), 200); },
  "agent.line": runLine, "ask.changed": () => at("now", "home", "agents", "team"),
  "mcp.event": (d) => { at("now", "home", "agents"); if (S.view === "agents" && d.id === S.sel.agents) setTimeout(inProject(reopen), 400); },
  "mcp.approval_required": async (d) => { S.pending = [...S.pending.filter((p) => p.id !== d.id), d]; shell(); document.title = `(${S.pending.length}) Revlock`; at("now"); if (S.view === "agents" && d.repo_id === S.repo.id) S.sel.agents = d.id, load(); },
  "mcp.approval_resolved": (d) => { S.pending = S.pending.filter((p) => p.id !== d.id); document.title = S.pending.length ? `(${S.pending.length}) Revlock` : "Revlock"; shell(); if (S.view === "agents") load(S.sel.agents !== d.id); at("now", "home"); },
};
function connect() {
  if (demo) return (S.live = true), demo.connect((ev, d) => on[ev]?.(d));
  const up = async () => { const again = S.live === null; S.live = true; shell(); if (again) await boot(true); }, lost = () => { S.live = null; shell(); };
  // News about another project only refreshes the overview.
  const hear = (k, d) => { if (d.repo_id && S.repo && d.repo_id !== S.repo.id && !k.startsWith("mcp.approval") && k !== "project.added" && k !== "import.failed") return void at("now", "home"); on[k]?.(d); };
  if (link) return link.connect((k, d) => (k === "connected" ? up() : k === "lost" ? lost() : hear(k, d)));
  const es = new EventSource("/api/events");
  es.addEventListener("connected", up);
  es.onerror = lost;
  for (const k of Object.keys(on)) es.addEventListener(k, (e) => hear(k, JSON.parse(e.data)));
}
async function boot(again) {
  await attempt(async () => {
    const b = await api("/bootstrap");
    S.repos = b.repos; S.pending = b.pending;
    if (again && S.repo) return void (shell(), soon());
    const v = location.pathname.slice(base.length);
    if (!demo && (v === "add" || views.some(([k]) => k === v))) S.view = v;
    await pickRepo(store.get("repo"));
  });
}
shell();
connect();
boot();
if (link && "serviceWorker" in navigator) navigator.serviceWorker.addEventListener("message", (e) => S.repo && go(views.some(([k]) => k === e.data?.go) ? e.data.go : "now"));
addEventListener("focus", () => S.repo && !demo && soon());
