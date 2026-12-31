// Projects come in here, in three steps: where the project is, what comes in, done. Nothing is looked up before
// somebody asks for it, and nothing is added before they have seen what it holds.
import { h, S, link, demo, api, upload, act, sure, free, coming, ago, toast, attempt, copy, right, pickRepo, go, rebase } from "./app.js";
import { startGoal } from "./goals.js";
import { chooser, chosen, plural, size } from "./choose.js";

const A = { step: "", q: "", all: {}, job: null, found: null, chat: null, adding: null, view: null, gh: null, look: null };
const agoText = (s) => { const a = ago(s); return a === "now" ? "just now" : a + " ago"; };

export async function loadAdd() {
  const fill = (path, put, fail) => api(path).then(put, fail).then(free).then(() => S.view === "add" && drawAdd());
  if (A.step === "github" && (!A.gh?.signed || A.moved)) (A.moved = false), fill("/add/github", (g) => (A.gh = g), (e) => (A.gh = { error: e.message, repos: [] }));
  if (A.step === "computer" && A.scan) fill("/add/found", (l) => ((A.found = l), (A.lost = "")), (e) => (A.lost = e.message));
  if (A.step === "ai") fill("/add/chat", (c) => (A.chat = c), (e) => (A.chat ??= { on: false, grants: [], open: [], error: e.message }));
  if (A.step === "me") fill("/computer", (c) => (A.me = c), (e) => toast(e.message, true));
  return (A.view = await api("/add"));
}
/** Opens the page where AI tools and chats are connected. */
export const connectTools = () => { A.step = "ai"; A.look = null; return go("add"); };
/** Opens the page about this computer and the browsers that may show it. */
export const thisComputer = () => { if (demo) return; A.step = "me"; A.look = null; A.share = null; if (!A.job?.busy) A.job = null; return go("add"); };
const step = (to) => { A.step = to; A.adding = A.pair = null; A.q = ""; A.look = A.bad = null; drawAdd(); right().scrollTop = 0; attempt(loadAdd); right().querySelector("h1")?.focus(); };

// --- bringing one in ---

/** Runs one import and shows its steps. The import goes on if the person looks at another screen meanwhile. */
async function bring(name, run, github) {
  if (A.job?.busy) return toast("One project is still coming in. The next one can start right after.");
  const j = (A.job = { name, busy: true, steps: [] });
  drawAdd();
  right().scrollTop = 0;
  try {
    j.done = await run();
    if (github && !j.done.issues && !j.done.prs) {
      const u = await api("/update", { repo: j.done.id }).catch((e) => ({ notes: [e.message] }));
      Object.assign(j.done, { issues: u.issues, prs: u.prs, notes: [...(j.done.notes ?? []), ...(u.notes ?? [])] });
    }
  } catch (e) {
    j.error = e.message;
  }
  j.busy = false;
  A.moved = true;
  await attempt(rebase);
  if (S.view === "add") await attempt(loadAdd), drawAdd();
  else toast(j.error ?? `${j.done.name} is ready`, !!j.error);
}
export function importStep(text) {
  const j = A.job;
  if (!j?.busy || j.steps.at(-1) === text) return;
  j.steps.push(text);
  if (S.view === "add") drawJob();
}

// --- looking before adding ---

let lookN = 0;
/** Opens a project without adding it, so that the person can choose. */
async function look(name, run) {
  if (A.job?.busy) return toast("One project is still coming in. The next one can start right after.");
  const n = ++lookN;
  A.job = null; A.bad = null;
  A.look = { name, busy: true };
  drawAdd();
  right().scrollTop = 0;
  try {
    const p = await run();
    if (n !== lookN) return;
    A.look = { name: p.name, p, skip: new Set(), state: { open: new Set(), all: false }, items: p.kind === "github", check: p.runner };
  } catch (e) {
    if (n !== lookN) return;
    A.look = null; A.bad = e.message;
  }
  if (S.view === "add") drawAdd(), right().querySelector("h1")?.focus();
}
const lookAt = (source, name) => look(name, () => api("/look", { source }));

function addIt() {
  const { p, skip, items, check } = A.look;
  A.look = null;
  return bring(p.name, () => api("/import", { source: p.source, skip: [...skip], code_only: !items, check }), items && p.kind === "git");
}

function takeZip(f) {
  if (!f) return;
  if (!/\.zip$/i.test(f.name)) return toast("Drop a ZIP file here. For a folder, use Choose folder.", true);
  look(f.name.replace(/\.zip$/i, ""), () => upload("/look/zip?name=" + encodeURIComponent(f.name), f));
}
let depth = 0;
const over = (on) => document.querySelector(".add")?.classList.toggle("drop", on);
const files = (e) => S.view === "add" && [...(e.dataTransfer?.types ?? [])].includes("Files");
addEventListener("dragenter", (e) => files(e) && (e.preventDefault(), depth++, over(true)));
addEventListener("dragover", (e) => files(e) && e.preventDefault());
addEventListener("dragleave", (e) => files(e) && --depth <= 0 && ((depth = 0), over(false)));
addEventListener("drop", (e) => {
  if (!files(e)) return;
  e.preventDefault();
  depth = 0;
  over(false);
  const it = e.dataTransfer.items?.[0];
  if (it?.webkitGetAsEntry?.()?.isDirectory) return toast("A browser cannot tell where a folder is. Use Choose folder for it.", true);
  takeZip(e.dataTransfer.files[0]);
});

function job() {
  const j = A.job;
  if (!j) return null;
  const d = j.done, n = j.steps.length;
  const steps = h("ol.stepl", j.steps.map((s, i) => h("li" + (j.busy && i === n - 1 ? ".on" : j.error && i === n - 1 ? ".no" : ""), s)), j.busy && !n && h("li.on", "Starting"));
  if (j.busy) return h("section.job", { "aria-live": "polite" }, h("h2", "Adding " + j.name), steps);
  if (j.error) return h("section.job", { role: "alert" }, h("h2", `${j.name} was not added`), h("p.bad", j.error), h("div.acts", h("button.btn", { onclick: () => { A.job = null; drawAdd(); } }, "Close")));
  const got = [d.commits && plural(d.commits, "commit"), d.issues && plural(d.issues, "issue"), d.prs && plural(d.prs, "change")].filter(Boolean).join(", ");
  return h("section.job", { "aria-live": "polite" }, h("h2", d.known && !got ? `${d.name} was already here` : j.update ? `${d.name} is up to date` : `${d.name} is in Revlock`),
    h("p.dim", got ? got + "." : "Everything is in place.", d.checks ? " Its first check is starting." : ""),
    d.left_out?.length ? h("p.dim", "Not saved in the history, still in your folder: ", h("span.mono", d.left_out.slice(0, 6).join(", ")), d.left_out.length > 6 ? ` and ${d.left_out.length - 6} more` : "") : null,
    (d.notes ?? []).map((x) => h("p.dim", x)),
    h("div.acts", h("button.btn.pri", { onclick: async () => { A.job = null; await pickRepo(d.id, "now"); } }, "Open " + d.name), h("button.btn", { onclick: () => { A.job = null; step(""); } }, "Add another")));
}
function drawJob() {
  const at = document.querySelector(".add .jobs");
  at?.replaceChildren(...[job()].filter(Boolean));
}

// --- the screen ---

const panel = (title, note, ...body) => h("section.panel", h("header", h("h2", title), note && h("span.faint", note)), body);
function rows(key, l, draw, max = 7) {
  const all = A.all[key] || A.q;
  return [l.slice(0, all ? 200 : max).map(draw), !all && l.length > max ? h("button.btn.lnk.more", { onclick: () => { A.all[key] = true; drawAdd(); } }, `Show ${l.length - max} more`) : null];
}
const line = (title, sub, ...end) => h("div.item", h("div.w", h("div.t.ell", { title }, title), h("div.faint.ell", { title: typeof sub === "string" ? sub : null }, sub)), ...end);
const short = (p) => { const cloud = p.split("/Library/Mobile Documents/com~apple~CloudDocs/"); if (cloud[1]) return "iCloud Drive/" + cloud[1]; const home = A.view.dir.replace(/\/[^/]*$/, ""); return p.startsWith(home + "/") ? "~" + p.slice(home.length) : p; };

function found() {
  if (!A.scan) return panel("Or let Revlock look for projects", null, h("p.none", "It looks up the names of the folders you opened in Claude Code, Codex, Cursor, VS Code and similar tools. It does not read your conversations, and it adds nothing."),
    h("div.acts", h("button.btn", { onclick: () => { A.scan = true; drawAdd(); attempt(loadAdd); } }, "Look for projects")));
  const q = A.q.toLowerCase();
  if (!A.found) return panel("Projects on this computer", null, A.lost ? h("p.none.bad", A.lost) : h("p.none.wait", "Looking for your projects…"));
  const l = A.found.filter((f) => !f.repo && (f.name + f.path).toLowerCase().includes(q)), here = A.found.filter((f) => f.repo).length;
  return panel("Projects on this computer", here ? `${here} already in Revlock` : null, h("p.none.dim", "Nothing here is added yet. Open one to see what it holds."),
    l.length ? rows("found", l, (f) => line(f.name, short(f.path), f.by.length ? h("span.from.faint", "opened in " + f.by[0]) : null, h("button.btn", { "aria-label": "Open " + f.name, onclick: () => lookAt(f.path, f.name) }, "Open")))
      : h("p.none", "Nothing new was found. Use Choose folder."));
}

/** Two presses: one gets a code, the other copies it and opens GitHub. This page notices by itself when it is done. */
function signin() {
  const c = A.code;
  if (!c) return [h("p.none", "Sign in once to see your own projects, private ones too. GitHub's own program on your computer keeps the login. Revlock never sees your password."),
    h("div.acts", { style: "margin-top:0" }, act("Sign in to GitHub", async () => {
      A.code = await api("/github/signin", {});
      drawAdd();
      watch("github", async () => { const g = await api("/add/github"); if (!g.signed) return false; A.gh = g; A.code = null; toast("GitHub is connected"); return true; }, () => (A.code = null));
    }, ".pri"))];
  return [h("p.none", "GitHub asks for this code. Copy it, paste it there and press Authorize."), h("div.bigcode.mono", c.code),
    h("div.acts", { style: "margin-top:0" }, h("button.btn.pri", { onclick: () => { attempt(() => copy(c.code)); open(c.url, "_blank", "noopener"); } }, "Copy the code and open GitHub"), h("button.btn.lnk", { onclick: () => { clearInterval(watching); A.code = null; drawAdd(); } }, "Cancel")),
    h("p.none.wait", "Waiting for GitHub. Your projects appear here on their own.")];
}
let watching;
/** Asks again every few seconds while somebody finishes a connection in another window. Ends when done, or after 15 minutes. */
function watch(on, done, late = () => {}) {
  clearInterval(watching);
  const end = Date.now() + 15 * 60_000;
  let busy = false;
  const id = (watching = setInterval(async () => {
    if (busy) return;
    if (Date.now() > end || S.view !== "add" || A.step !== on) { clearInterval(id); late(); if (S.view === "add") drawAdd(); return; }
    busy = true;
    const ok = await done().catch(() => false);
    busy = false;
    if (ok) { clearInterval(id); if (S.view === "add") drawAdd(); }
  }, 3000));
}

function github() {
  const g = A.gh, q = A.q.toLowerCase();
  if (!g) return panel("On your GitHub", null, coming(4));
  if (g.error) return panel("On your GitHub", null, h("p.none", g.error), h("div.acts", { style: "margin-top:0" }, act("Try again", async () => { A.gh = null; drawAdd(); await loadAdd(); })));
  if (!g.signed) return panel("On your GitHub", null, signin());
  const l = g.repos.filter((r) => r.full_name.toLowerCase().includes(q));
  return panel("Your projects on GitHub", null, h("p.none.dim", "Nothing here is added yet. Open one to see what it holds."), l.length > 7 || q ? filter("Find by name") : null,
    l.length ? rows("github", l, (r) => line(r.full_name, [r.private ? "Private" : "Public", r.archived ? ", archived" : "", `, changed ${agoText(r.pushed_at)}`].join(""),
      r.repo ? h("button.btn", { "aria-label": "Update " + r.full_name, disabled: A.job?.busy, title: "Bring in what is new on GitHub", onclick: () => { const run = bring(r.full_name, async () => ({ ...(await api("/update", { repo: r.repo })), id: r.repo, name: S.repos.find((x) => x.id === r.repo)?.name ?? r.full_name })); A.job.update = true; return run; } }, "Update")
        : h("button.btn", { "aria-label": "Open " + r.full_name, onclick: () => lookAt(r.full_name, r.full_name) }, "Open")))
      : h("p.none", A.q ? "No project of yours has this name." : "There are no projects on this account."));
}

function tools() {
  const l = A.view.agents.filter((a) => a.installed), rest = A.view.agents.filter((a) => !a.installed).map((a) => a.name);
  const flip = (a, on) => async () => { const r = await api(`/agents/${a.id}/${on ? "on" : "off"}`, {}); toast(on ? `${a.name} is connected` + (a.restart ? ". Restart it once." : "") : `${a.name} is disconnected`); Object.assign(a, r); await loadAdd(); drawAdd(); };
  const open = l.filter((a) => !a.connected || a.stale);
  return h("section.panel", h("header", h("h2", "AI tools on this computer"), h("span.g"), open.length > 1 && act("Connect all", async () => { for (const a of open) await api(`/agents/${a.id}/on`, {}); toast("Connected. Restart the ones that are open."); await loadAdd(); drawAdd(); }, ".lnk")),
    h("p.none.dim", "A connected tool can read and change the projects in Revlock. It asks you before anything goes live."),
    l.length ? l.map((a) => line(a.name, a.error ? h("span.bad", a.error) : a.stale ? h("span.warn", "Points at an old copy of Revlock") : a.connected ? "Connected" : "Not connected",
      a.connected && !a.stale ? sure("Disconnect", flip(a, false), ".lnk") : act("Connect", flip(a, true)))) : h("p.none", "None of the AI tools Revlock knows is installed here."),
    h("p.none", "Once connected, open your project in the tool and ask: ", h("b", "“Add this project to Revlock”"), "."),
    rest.length ? h("p.faint.tight", "Also works with " + rest.join(", ") + ".") : null);
}

/** Claude Code shortens long conversations. This lets Revlock give back what was lost. */
function memory() {
  if (!A.view.agents.some((a) => a.id === "claude" && a.installed)) return null;
  const on = A.view.memory;
  return h("section.panel", h("header", h("h2", "Memory for Claude Code")), h("p.none.dim", "Claude Code shortens a long conversation and forgets parts of it. Revlock can give it back your rules, the goal, decisions and what did not work, at every start and after each shortening."),
    h("div.item.full", h("div.w", h("div.t", on ? "On" : "Off"), h("div.faint", on ? "Holds for every project that is in Revlock." : "Adds two entries to Claude Code's settings. The old file is kept beside it.")),
      act(on ? "Switch off" : "Switch on", async () => { A.view.memory = (await api("/memory", { on: !on })).on; toast(A.view.memory ? "On from the next conversation" : "Switched off"); drawAdd(); })));
}


const snip = (t) => h("div.copy", h("code.ell", { title: t }, t), h("button.btn.lnk", { onclick: () => attempt(() => copy(t)) }, "Copy"));
// Claude's link opens its own form with everything filled in. The others have no such link, so the address is copied.
// A function: `link` comes from app.js, which imports this file, so it is not there yet while this file loads.
const server = () => `${link ? location.origin : A.chat?.server}/mcp`;
const chatApps = {
  Claude: { url: () => `https://claude.ai/customize/connectors?modal=add-custom-connector&connectorName=Revlock&connectorUrl=${encodeURIComponent(server())}`, then: ["In Claude press Add, then Connect.", "Revlock asks you once. Press Connect."] },
  ChatGPT: { url: () => "https://chatgpt.com/plugins", copy: true, then: ["Press +, Add custom MCP server, paste the address, choose OAuth.", "Revlock asks you once. Press Connect."] },
  Grok: { url: () => "https://grok.com/connectors", copy: true, then: ["Choose New Connector, Custom, and paste the address.", "Revlock asks you once. Press Connect."] },
};
function chats() {
  const c = A.chat ?? { on: false, grants: [], open: [] }, k = A.adding;
  if (A.chat && !c.server && !c.on) return panel("Chats in the browser", null, h("p.none", "A chat on a web page cannot reach this computer. Download what it built as a ZIP and drop it here, or use a tool on this computer, such as Claude Code or Codex."));
  const save = async (path, d) => { A.chat = await api("/chat/" + path, d); drawAdd(); };
  const add = (name) => h("button.btn" + (name === "Claude" ? ".pri" : ""), { onclick: () => {
    const a = chatApps[name];
    open(a.url(), "_blank", "noopener"); // first, while the press still counts, or the browser blocks the window
    if (a.copy) attempt(() => copy(server()));
    A.adding = name;
    drawAdd();
    const had = new Set(c.grants.map((g) => g.id));
    watch("ai", async () => {
      const n = await api("/add/chat"), g = n.grants.find((x) => !had.has(x.id));
      if (!g) return false;
      A.chat = n; A.adding = A.pair = null;
      toast(`${g.name} is connected`);
      return true;
    });
    // The line to chats has to be on before the chat knocks.
    if (!c.on) attempt(async () => { await api("/chat/code", {}); await loadAdd(); drawAdd(); });
  } }, "Add to " + name);
  const pair = A.pair && A.pair.until > Date.now() ? A.pair : null;
  return panel("Chats in the browser", null,
    h("p.none", "ChatGPT, Claude and Grok can send what they build straight to Revlock. New projects appear by themselves. Changes to a project wait for your yes."),
    h("div.chatadd", Object.keys(chatApps).map(add)),
    k ? h("div.pairing", h("ol.how", chatApps[k].then.map((t) => h("li", t))), chatApps[k].copy ? [h("p.none.dim", "The address is copied. Here it is again:"), snip(server())] : null, h("p.none.wait", `Waiting for ${k}. This page notices on its own.`)) : null,
    pair ? [h("p.none", "Type this code on the page that the chat opened. It works once, for 10 minutes."), h("div.bigcode.mono", pair.code)]
      : h("div.acts", { style: "margin-top:0" }, act("Chat in another browser? Show a code", async () => { A.pair = { ...(await api("/chat/code", {})), until: Date.now() + 600_000 }; await loadAdd(); drawAdd(); }, ".lnk")),
    c.grants.map((g) => line(g.name, `Connected ${agoText(g.created_at)}, last used ${agoText(g.used_at)}`, sure("Remove", () => save("revoke", { id: g.id }), ".lnk"))),
    c.error ? h("p.none.bad", c.error) : c.on && !c.online ? h("p.none.faint", "The line to the chats is opening…") : null,
    c.on && h("div.acts", sure("Turn off all chats", async () => { A.adding = null; await save("off", {}); }, ".lnk")),
    c.on && S.repos.length ? [h("h3", "Projects these chats may read and change"), h("div.allow", S.repos.map((r) => h("label.chk", h("input", { type: "checkbox", checked: c.open.includes(r.id), onchange: (e) => attempt(() => save("allow", { id: r.id, on: e.target.checked })) }), h("span.ell", r.name))))] : null);
}

const filter = (label) => { const i = h("input#src.in", { value: A.q, type: "search", placeholder: label, "aria-label": label, oninput: () => { A.q = i.value; drawAdd(); } }); return h("div.find", i); };

// --- this computer ---

function computer() {
  const c = A.me;
  if (!c) return [coming(4)];
  const cut = (b) => sure("Disconnect", async () => { if (b.me) { await api("/computer/drop", { id: b.id }).catch(() => {}); return link.leave(); } A.me = await api("/computer/drop", { id: b.id }); toast(`${b.name} can no longer see anything here`); drawAdd(); }, ".lnk");
  const left = A.share ? Math.max(0, Math.ceil((A.share.until - Date.now()) / 60000)) : 0;
  const start = (why) => panel("After a restart", null, h("label.opt", (() => { const b = h("input", { type: "checkbox", onchange: () => attempt(async () => { A.me = await api("/computer/autostart", { on: b.checked }); toast(b.checked ? "Revlock starts with this computer" : "Revlock no longer starts on its own"); }).then(drawAdd) }); b.checked = c.autostart; return b; })(),
    h("span", h("span.t", "Start Revlock when I log in"), h("span.dim", why))));
  if (!c.web && !c.browsers.length) return [h("div.grid", h("div", panel("Only on this computer", null, h("ul.plain", h("li", "Your projects, issues and results are kept here. There is no server of ours and no account"), h("li", "The app opens from this computer and no other device can reach it"), h("li", "Code leaves only where you send it: a team copy, a deploy, or an AI tool or chat you connected")), h("p.faint.tight", `${c.host}, Revlock ${c.version}`))), h("div", start("Without it, start Revlock yourself with revlock ui.")))];
  return [h("div.grid", h("div", panel("Connected browsers", null, h("p.none.dim", "These can see and change everything in Revlock on this computer. Disconnect any you do not know. One that is not used for 30 days is disconnected on its own."),
    c.browsers.length ? c.browsers.map((b) => { const l = line(b.name + (b.me ? ", this one" : ""), `Connected ${agoText(b.created_at)}, last used ${agoText(b.used_at)}`, cut(b)); l.classList.add("full"); return l; }) : h("p.none", "None. Revlock is only open on this computer."),
    h("div.acts", act(left ? "New link" : "Connect a browser", async () => { A.share = { ...(await api("/computer/link", {})), until: Date.now() + 600000 }; drawAdd(); }, left ? "" : ".pri")),
    left ? [h("p.none", `Open this link in the other browser, for example on your phone. It works once, for ${plural(left, "minute")}. Send it only to yourself: whoever opens it first gets in.`), snip(A.share.url)] : null)),
    h("div", start("Browsers and chats stay connected after a restart. Without it, start Revlock yourself with revlock ui."), panel("What is protected", null, h("ul.plain", h("li", "Your projects, issues and results are kept on this computer, not on the server"), h("li", "Between it and a browser everything is encrypted. The server passes it on and cannot read it"), h("li", "A browser gets in only with a link made on this computer or in a connected browser"), h("li", "Code leaves only where you send it: a team copy, a deploy, or an AI tool or chat you connected")),
      h("p.faint.tight", `${c.host}, Revlock ${c.version}`)), panel("What the server knows", null, h("p.none.dim", "A number for this computer, for its browsers and for its chats, so that they find each other. Nothing of your projects. Erasing it disconnects all of them. What is on this computer stays."),
      h("div.acts", sure("Erase what the server knows", async () => { const web = c.browsers.some((b) => b.me); A.me = await api("/computer/forget", {}); toast("Erased. No browser and no chat is connected any more."); if (web) return setTimeout(() => link.leave(), 1500); await loadAdd(); drawAdd(); }, ".dan"))))) ];
}

// --- step 1: where is it ---

const ways = [
  ["new", "Something new", "You have an idea and no project yet. Start with a few files that already work."],
  ["computer", "A folder on this computer", "The folder stays where it is. You choose which parts of it Revlock saves."],
  ["github", "A project on GitHub", "Copied here with its history. Issues and pull requests come along if you want them."],
  ["zip", "A ZIP file", "For example one you downloaded from a chat. You can also drop it anywhere on this page."],
  ["link", "A link or an invite", "The address of any git project, or an invite from someone on your team."],
  ["ai", "Let an AI tool bring it in", "Connect Claude, ChatGPT, Codex, Cursor or another tool, and ask it to add a project."],
];
function where() {
  const pick = h("input", { type: "file", accept: ".zip", hidden: true, onchange: () => takeZip(pick.files[0]) });
  return [h("div.ways", ways.map(([k, t, d]) => h("button.way", { onclick: () => (k === "zip" ? pick.click() : step(k)) }, h("span.t", t), h("span.dim", d)))), pick, here(), demo ? null : h("p.me", h("button.btn.lnk.backup", { onclick: () => step("me") }, "Your computer and connected browsers"))];
}
function here() {
  if (!S.repos.length) return null;
  const out = (r) => sure("Take out", async () => { await api("/remove", { repo: r.id }); toast(`${r.name} is no longer in Revlock. Its folder is untouched.`); await rebase(); drawAdd(); }, ".lnk", "Take out " + r.name);
  return h("div.already", panel("Already in Revlock", null, h("p.none.dim", "Taking a project out removes it from this list, with the results of its checks. The folder, its files and its git history stay on your computer."),
    S.repos.map((r) => line(r.name, r.local_path ? short(r.local_path) : "On this computer", h("button.btn.lnk", { "aria-label": "Show " + r.name, onclick: () => pickRepo(r.id, "now") }, "Show"), out(r)))));
}
const field = (label, text, more) => {
  const i = h("input.in", { placeholder: text, "aria-label": label, spellcheck: "false", autocomplete: "off" });
  return h("form.src", { onsubmit: (e) => { e.preventDefault(); const v = i.value.trim(); if (!v) return i.focus(); lookAt(v, v.startsWith("rlk1_") || v.length > 80 ? "the project" : v.replace(/\/+$/, "").split("/").pop().replace(/\.git$/, "")); } }, i, h("button.btn.pri", "Open"), more);
};
const N = { kind: "", name: "", idea: "" };
const kinds = [
  ["site", "A website", "One page that opens in a browser. Easy to change and to put online.", "HTML, CSS and JavaScript"],
  ["app", "An app in the browser", "Pages with a program behind them that keeps what people type in.", "JavaScript, on Node"],
  ["tool", "A small tool", "A program that does one job for you, for example with files.", "Python"],
  ["api", "A service for other programs", "Answers requests over the web. No pages of its own.", "Go"],
  ["empty", "Only an empty folder", "Let your AI tool choose everything."],
];
function fresh() {
  const idea = h("textarea", { rows: 3, "aria-label": "What should it do?", placeholder: "For example: A page for my tea shop where people can order and pay", oninput: () => (N.idea = idea.value) });
  const name = h("input.in", { "aria-label": "Name", placeholder: "Name, for example Tea shop", maxlength: 60, autocomplete: "off", oninput: () => { N.name = name.value; go_.disabled = !N.kind || !N.name.trim(); } });
  idea.value = N.idea; name.value = N.name;
  const go_ = h("button.btn.pri", { disabled: !N.kind || !N.name.trim(), onclick: () => bring(N.name.trim(), async () => { const r = await api("/begin", N), said = N.idea.trim(); Object.assign(N, { kind: "", name: "", idea: "" }); if (said) startGoal(said); return r; }) }, "Make it");
  return h("div.form.fresh", h("h2", "What should it do?"), idea, h("h2", "What kind of thing is it?"),
    h("div.ways.kinds", { role: "radiogroup", "aria-label": "What kind of thing is it?" }, kinds.map(([k, t, d, w]) => h("button.way", { type: "button", role: "radio", "aria-checked": String(N.kind === k), onclick: (e) => { N.kind = k; for (const b of e.currentTarget.parentElement.children) b.setAttribute("aria-checked", String(b === e.currentTarget)); go_.disabled = !N.name.trim(); } }, h("span.t", t), h("span.dim", d), w && h("span.faint", w)))),
    h("h2", "What is it called?"), name, h("p.dim", "Revlock makes a folder with these files on your computer, saves the first version and tests it. Your description is then ready under Goals, where an AI tool can turn it into a plan."), h("div.acts", go_));
}
const pages = {
  new: () => ["Something new", "Three answers, and you have a project that works. You can change everything later.", fresh()],
  computer: () => ["Which folder?", "Pick the folder that holds one project. Nothing is saved until you have seen what is inside.",
    field("Folder path", "Paste the folder's path", h("button.btn", { type: "button", onclick: () => attempt(async () => { const { path } = await api("/pick", {}); if (path) await lookAt(path, path.split("/").pop()); }) }, "Choose folder")), found()],
  github: () => ["Which project on GitHub?", "Choose one of yours, or paste the link of any public project.", field("GitHub link", "owner/name or a link"), github()],
  link: () => ["What is the address?", "A link that git can copy, or an invite that starts with rlk1_.", field("Link or invite", "https://example.com/project.git")],
  me: () => ["Your computer", "Where Revlock runs, and who can look at it from a browser.", computer()],
  ai: () => ["Let an AI tool bring it in", "Two ways: tools installed on this computer, and chats in your browser.", h("div.grid", h("div", tools(), memory()), h("div", chats()))],
};

// --- step 2: what comes in ---

function preview() {
  const l = A.look, p = l.p;
  if (l.busy) return [h("p.none.wait", "Opening it. Nothing is being added yet.")];
  if (p.repo) {
    const r = S.repos.find((x) => x.id === p.repo);
    return [h("p", `${r?.name ?? p.name} is already in Revlock.`), h("div.acts", h("button.btn.pri", { onclick: () => pickRepo(p.repo, "now") }, "Show it"), p.github && h("button.btn", { onclick: () => { A.look = null; const run = bring(p.name, async () => ({ ...(await api("/update", { repo: p.repo })), id: p.repo, name: r?.name ?? p.name })); A.job.update = true; return run; } }, "Bring in what is new on GitHub"))];
  }
  const total = h("p.total", { "aria-live": "polite" }), go = h("button.btn.pri", { onclick: addIt }, `Add ${p.name}`), known = p.items.length > 0;
  const count = () => {
    const c = chosen(p.items, l.skip);
    total.textContent = c.files === p.files ? `All ${plural(p.files, "file")}${p.bytes >= 0 ? ", " + size(p.bytes) : ""}` : `${plural(c.files, "file")} of ${p.files.toLocaleString("en")}${c.bytes >= 0 ? ", " + size(c.bytes) : ""}`;
    go.disabled = known && !c.files;
  };
  count();
  const opt = (k, label, note, off) => { const b = h("input", { type: "checkbox", disabled: off, onchange: () => (l[k] = b.checked) }); b.checked = !off && l[k]; return h("label.opt", b, h("span", h("span.t", label), h("span.dim", note))); };
  const local = p.kind === "folder" || p.kind === "git", does = [
    local ? "The folder stays where it is: " + short(p.path) : `A copy goes to ${short(A.view.dir)}/${p.name}`,
    p.first ? "The ticked files are saved as the first version, so you can always go back to them" : p.commits > 0 ? `Its history comes along: ${plural(p.commits, "saved version")}` : p.commits < 0 && p.kind !== "invite" ? "Its whole history comes along" : null,
    p.toml ? "Its settings are read from revlock.toml, which it already has" : "One small file is added, revlock.toml. It says how to test the project",
    p.changed ? `${plural(p.changed, "file")} you are still working on ${p.changed === 1 ? "stays" : "stay"} exactly as ${p.changed === 1 ? "it is" : "they are"}` : null,
    local || p.kind === "zip" ? "Nothing leaves this computer" : "Nothing is changed at the source"].filter(Boolean);
  return [p.about && h("p.dim", p.about), p.notes.map((n) => h("p.dim", n)),
    h("div.grid.look", h("div", known ? panel("Folders and files", null, h("p.none.dim", p.first ? "Untick what Revlock should leave alone. It stays in your folder, only without a saved history." : "Untick what you do not want to see in Revlock. The history already holds every file, so they are hidden and not deleted."), chooser(p.items, l.skip, count, l.state)) : panel("Folders and files", null, h("p.none", "There is nothing to choose from yet."))),
      h("div", panel("What will happen", null, h("ul.plain", does.map((x) => h("li", x)))),
        p.github || !p.toml ? panel("Your choice", null,
          p.github ? opt("items", "Bring issues and pull requests from GitHub", p.open >= 0 ? `${p.open.toLocaleString("en")} open now. Closed ones come too, with their comments.` : "With their comments, authors and dates.") : null,
          !p.toml ? opt("check", "Test it right after", p.runner ? "Runs its tests in a container. The first time downloads what the project needs." : "Start Docker, Colima or Podman first. You can also do this later with Run check.", !p.runner) : null) : null,
        p.out.length ? panel("Stays out on its own", null, h("p.none.dim", "Revlock never saves these. They stay in your folder."), p.out.slice(0, 8).map((o) => h("div.outrow", h("span.mono.ell", { title: o.path }, o.path), h("span.faint", o.why))),
          p.out.length > 8 && h("details.rest", h("summary", `Show ${p.out.length - 8} more`), p.out.slice(8).map((o) => h("div.outrow", h("span.mono.ell", { title: o.path }, o.path), h("span.faint", o.why))))) : null)),
    h("div.confirm", known ? total : null, h("span.g"), h("button.btn", { onclick: () => { lookN++; A.look = null; drawAdd(); } }, "Cancel"), go)];
}

export function drawAdd() {
  if (!A.view) return;
  const r = right(), y = r.scrollTop, f = document.activeElement, typing = f?.id === "src" && [f.selectionStart, f.selectionEnd];
  // Half-typed text survives a redraw that somebody else caused.
  const kept = [...r.querySelectorAll(".src .in")].map((i) => [i.value, i === f])[0];
  const at = A.job ? 2 : A.look ? 1 : 0, page = !A.job && !A.look && pages[A.step]?.();
  const [title, text] = A.job ? [A.job.busy ? "Adding it" : A.job.error ? "That did not work" : "Done", ""] : A.look ? (A.look.busy ? ["Opening " + A.look.name, ""] : A.look.p.repo ? ["You have this one", ""] : ["What should come in from " + A.look.name + "?", "Nothing has been added yet. Look through it, then decide."])
    : page ? page : [S.repos.length ? "Where is the project?" : "Add your first project", "A project is one folder with the files of one app or website. You choose what comes in, and nothing is added before you say so."];
  const steps = h("ol.trail", { "aria-label": "Steps" }, ["Where it is", "What comes in", "Done"].map((s, i) => h("li", { "aria-current": i === at ? "step" : null }, s)));
  const back = !A.job && (A.look || page) && h("button.btn.lnk.backup", { onclick: () => (A.look ? (lookN++, (A.look = null), drawAdd()) : step("")) }, "← Back");
  r.replaceChildren(h("div.over.add", back, /^(ai|me|new)$/.test(A.step) && !A.look && !A.job ? null : steps, h("div.say", h("h1", { tabindex: "-1" }, title), text && h("p", text)), A.bad && !A.look ? h("p.bad.oops", { role: "alert" }, A.bad) : null,
    h("div.jobs", job()), A.job ? null : A.look ? preview() : page ? page.slice(2) : where(),
    h("div.dropzone", { "aria-hidden": "true" }, "Drop the ZIP file to look inside")));
  r.scrollTop = y;
  const i = r.querySelector(".src .in");
  if (kept && i) (i.value = kept[0]), kept[1] && i.focus();
  if (typing) { const q = r.querySelector("#src"); q?.focus(); q?.setSelectionRange(...typing); }
}
