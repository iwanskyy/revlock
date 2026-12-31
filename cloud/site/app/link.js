// Connects this browser to the person's computer. Everything between the two is sealed with a key that only they have:
// the server in the middle passes frames on and cannot open them. The key comes in the part of a link after #, which
// browsers never send, and is swapped for a new one at once, so a link works for one browser and only once.
import { te, un64, saved, save, got, put, forget, secret, open } from "./line.js";
const site = document.documentElement.dataset.version, install = `curl -fsSL ${location.origin}/install.sh | sh`;

// --- the screen before the app ---

const el = (tag, props, ...kids) => { const e = document.createElement(tag); for (const [k, v] of Object.entries(props ?? {})) k.startsWith("on") ? (e[k] = v) : e.setAttribute(k, v); e.append(...kids.flat().filter((x) => x != null)); return e; };
const cmd = (t) => { const b = el("button", { class: "btn", onclick: async () => { await navigator.clipboard.writeText(t); b.textContent = "Copied"; setTimeout(() => (b.textContent = "Copy"), 1600); } }, "Copy"); return el("div", { class: "gatecmd" }, el("code", {}, t), b); };
function gate(title, text, ...rest) {
  if (app) return;
  document.querySelector("#app").replaceChildren(el("main", { class: "gate" }, el("a", { href: "/", "aria-label": "Revlock home" }, el("img", { src: "/app/logo.svg", alt: "Revlock", width: 97, height: 24 })), el("h1", {}, title), text.map((t) => el("p", {}, t)), ...rest));
}
const steps = () => el("ol", { class: "gatesteps" }, el("li", {}, "Paste this into a terminal. It installs Revlock and opens this page, connected.", cmd(install)), el("li", {}, "Already installed? Then only this.", cmd("revlock ui")), el("li", {}, "Choose what to add. Nothing is in here until you add it."));
const start = (why) => gate("Connect your computer", [why ?? "Your projects stay on your computer. This page shows them, and lets you add and change things, from any browser you connect."], steps(),
  // An app on an iPhone's home screen has its own storage and no address bar, so a link can be pasted here too.
  el("form", { class: "gatecmd", onsubmit: (e) => { e.preventDefault(); const l = LINK.exec(e.target.link.value.trim()); l ? pair(l[1], un64(l[2])) : (e.target.link.value = ""); } }, el("input", { name: "link", class: "in", placeholder: "Or paste a link made under Your computer", "aria-label": "Link to your computer", autocomplete: "off" }), el("button", { class: "btn" }, "Connect")),
  el("p", { class: "faint" }, "Everything between this browser and your computer is encrypted with a key that only the two of them have. Revlock's server passes it on and cannot read it."));

// --- while the computer is off ---

// A thought written now waits in this browser and is sent when the computer is back. Notes are here only when the person
// pressed "Keep a copy on this phone" in the app; disconnecting removes both.
const mine = async (k) => { const v = await got(k); return v?.for === me?.link ? v : null; };
let spare;
async function offline() {
  if (spare || !me) return spare;
  const box = el("textarea", { class: "in", rows: 3, maxlength: 4000, "aria-label": "Write down a thought", placeholder: "Something on your mind? It waits here for your computer." });
  const said = el("p", { class: "faint", "aria-live": "polite" });
  const count = async () => { const n = (await mine("thoughts"))?.list.length ?? 0; said.textContent = n ? `${n} ${n === 1 ? "thought waits" : "thoughts wait"} for your computer.` : ""; };
  spare = el("div", {}, el("form", { class: "gatecmd", onsubmit: async (e) => {
    e.preventDefault();
    const text = box.value.trim();
    if (!text) return box.focus();
    await put("thoughts", { for: me.link, list: [...((await mine("thoughts"))?.list ?? []), text] });
    box.value = "";
    count();
  } }, box, el("button", { class: "btn", type: "submit" }, "Keep it")), said);
  count();
  const kept = Object.values((await mine("notes"))?.repos ?? {});
  if (kept.length) spare.append(el("div", { style: "max-height:45vh;overflow:auto;text-align:left" }, kept.flatMap((r) => [el("h2", {}, r.name), ...r.docs.map((d) => el("details", {}, el("summary", {}, d.title), el("pre", { style: "white-space:pre-wrap" }, d.body)))])));
  return spare;
}
let sending;
const send = () => (sending ??= deliver().finally(() => (sending = null))); // never twice at the same time
async function deliver() {
  const v = await mine("thoughts");
  while (v?.list.length) {
    await link.api("/thoughts", { text: v.list[0] });
    v.list.shift();
    await put("thoughts", v);
  }
}
async function copyNotes(id, name) {
  const docs = [];
  for (const d of await link.api(`/repos/${id}/docs`)) docs.push({ title: d.title, body: (await link.api(`/repos/${id}/docs/${d.id}`)).body });
  const v = (await mine("notes")) ?? { for: me.link, repos: {} };
  v.repos[id] = { name, docs, at: Date.now() };
  await put("notes", v);
  return docs.length;
}
async function fresh() {
  await send();
  for (const [id, r] of Object.entries((await mine("notes"))?.repos ?? {})) await copyNotes(id, r.name).catch(() => {}); // a project that is gone keeps its old copy
}

// --- keeping the line open ---

const LINK = /#c=(\w+)\.([\w-]{43})$/;
let app = false, conn = null, me = null, hear = () => {}, wait = 500, timer, tries = 0;
let waiting = [];
/** The open connection, after a short wait when the line is just being restored. */
const ready = () => (link.online ? Promise.resolve(conn) : new Promise((ok, no) => {
  const t = setTimeout(() => { waiting = waiting.filter((x) => x !== go); no(new Error("Your computer cannot be reached right now.")); }, 12000), go = () => { clearTimeout(t); ok(conn); };
  waiting.push(go);
}));
const link = {
  base: "/app/", host: "", old: "", online: false,
  async api(p, data) {
    const read = data === undefined, go = async () => (await ready()).call(read ? "GET" : "POST", "/api" + p, "application/json", read ? null : te.encode(JSON.stringify(data)));
    // A read that the line cut off is asked again. A change never is: it may have been made already.
    try { return await go(); } catch (e) { if (!read || !e.broke) throw e; return go(); }
  },
  upload: async (p, file) => (await ready()).call("POST", "/api" + p, "application/zip", file),
  connect(f) { hear = f; if (link.online) f("connected", {}); },
  async leave() { await forget(); location.replace("/app/"); },
  copied: async (id) => (await mine("notes"))?.repos[id] ?? null,
  copyNotes,
  async dropNotes(id) { const v = await mine("notes"); if (!v) return; delete v.repos[id]; await put("notes", v); },
};
const number = (v) => /^v?(\d+)\.(\d+)\.(\d+)/.exec(v)?.slice(1).reduce((n, x) => n * 1000 + +x, 0) ?? Infinity;
const down = () => { link.online = false; hear("lost", {}); };
async function run() {
  clearTimeout(timer);
  const c = (conn = await open(me.key, {
    async hi(h) {
      Object.assign(link, { host: h.host, online: true, old: number(h.version) < number(site) ? install : "" });
      wait = 500; tries = 0;
      for (const f of waiting.splice(0)) f();
      fresh().catch(() => {}); // what did not go now goes the next time
      if (!app) { app = true; document.querySelector("#app").replaceChildren(); window.REVLOCK_LINK = link; await import("/app/app.js"); }
      else hear("connected", {});
    },
    event: (k, d) => hear(k, d),
    pair() {},
    async away() { down(); const more = await offline(); if (!link.online) gate(`${me.host} is not there`, ["It is off, asleep or without internet. This page opens on its own when it is back.", "If it is on, start Revlock there:"], cmd("revlock ui"), more); },
    async end(code) {
      if (conn !== c && conn) return;
      down();
      if (code === 4401 && !app && m) return pair(m[1], un64(m[2])); // let in again with the link that was just opened
      if (code === 4401) { await forget(); app ? location.replace("/app/") : start("This browser is not connected any more. Connect it again from your computer."); return; }
      if (++tries > 2) offline().then((more) => link.online || gate("Connecting to " + me.host, ["This takes longer than usual. It goes on trying."], more));
      timer = setTimeout(run, wait * (1 + Math.random() / 2));
      wait = Math.min(wait * 2, 15000);
    },
  }));
}
addEventListener("online", () => me && !link.online && ((wait = 500), clearTimeout(timer), run()));

const browserName = () => { const u = navigator.userAgent, b = /Edg\//.test(u) ? "Edge" : /OPR\//.test(u) ? "Opera" : /Firefox\//.test(u) ? "Firefox" : /Chrome\//.test(u) ? "Chrome" : /Safari\//.test(u) ? "Safari" : "Browser"; return `${b} on ${/iPhone/.test(u) ? "iPhone" : /iPad/.test(u) ? "iPad" : /Android/.test(u) ? "Android" : /Mac/.test(u) ? "Mac" : /Windows/.test(u) ? "Windows" : /Linux/.test(u) ? "Linux" : "another device"}`; };
/** Uses a link once and keeps the secret that comes back. */
async function pair(id, raw) {
  gate("Connecting", ["Joining this browser to your computer."]);
  const key = await secret(raw);
  raw.fill(0);
  let host = "", done = false;
  const c = await open(key, {
    hi(h) { host = h.host; if (h.link !== id || !h.fresh) return c2().end(0); c2().pair(browserName()); },
    async pair(p) { done = true; const s = un64(p.secret); me = { link: id, host, key: await secret(s) }; s.fill(0); await save(me); c2().end(0); run(); },
    event() {},
    away: () => gate("Waiting for your computer", ["Keep this page open. It goes on as soon as Revlock on your computer is connected to the internet."]),
    end(code) { if (!done) start(code === 4401 ? "This link was used already or has run out. Get a new one:" : "The line broke before this browser was connected. Get a new link:"); },
  });
  function c2() { return c; }
}

const m = /^#c=(\w+)\.([\w-]{43})$/.exec(location.hash);
if (location.hash) history.replaceState(null, "", location.pathname); // the link must not stay in the history
me = await saved();
if (!window.isSecureContext || !crypto.subtle) gate("This browser cannot open the app", ["It has no support for the encryption that protects your data. Use a current version of Chrome, Firefox, Safari or Edge."]);
else if (m && me?.link !== m[1] && me) gate("Connect to another computer?", [`This browser shows ${me.host}. The link you opened leads to a different computer. Go on only if you made this link yourself.`], el("div", { class: "acts" }, el("button", { class: "btn pri", onclick: () => pair(m[1], un64(m[2])) }, "Connect to the other one"), el("button", { class: "btn", onclick: run }, `Stay with ${me.host}`)));
else if (me) run();
else if (m) pair(m[1], un64(m[2]));
else start();
