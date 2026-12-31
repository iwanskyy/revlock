// What keeps a person in charge: proof that it is them, what each AI tool and each project may do, the log of what
// happened, and messages to the phone. Also the work that agents do on their own.
import { h, S, link, demo, api, rp, act, sure, ago, since, toast, attempt, right, load, go, jump, st, refresh, toolName, told, verbatim } from "./app.js";
import { agentName, baton, known, nextSteps, proofCard, raceSheet, scoreTable } from "./relay.js";
import { askProject } from "./screens.js";
import { lookBack } from "./routines.js";
import { plural } from "./choose.js";
import { panes, pick } from "./panes.js";
import { F } from "./checkup.js";

const b64 = (b) => { let s = ""; for (const x of new Uint8Array(b)) s += String.fromCharCode(x); return btoa(s); };
const url64 = (b) => b64(b).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
const un64 = (s) => Uint8Array.from(atob(s.replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));

/** A question on top of the page. Resolves to what f returns, or to null when it was closed. */
export function sheet(title, body, label, f, cls = ".pri") {
  return new Promise((ok) => {
    let res = null;
    const bad = h("p.bad", { role: "alert", hidden: true }), go = h("button.btn" + cls, { onclick: async () => {
      go.disabled = true; bad.hidden = true;
      try { res = (await f()) ?? true; d.close(); } catch (e) { bad.textContent = e.name === "NotAllowedError" ? "It was not confirmed. Try again." : e.message; bad.hidden = false; go.disabled = false; }
    } }, label);
    const d = h("dialog.sheet", { "aria-label": title, onclose: () => { d.remove(); ok(res); }, onclick: (e) => e.target === d && d.close() }, h("div", h("h1", title), body, bad, h("div.acts", go, h("button.btn", { onclick: () => d.close() }, "Cancel"))));
    document.body.append(d);
    d.showModal();
  });
}

// --- proof that it is the person ---

async function sign(c) {
  const k = await navigator.credentials.get({ publicKey: { challenge: un64(c.challenge), rpId: location.hostname, userVerification: "required", timeout: 110000, allowCredentials: c.keys.map((id) => ({ type: "public-key", id: un64(id) })) } }), r = k.response;
  await api("/confirm", { challenge: c.challenge, id: url64(k.rawId), client: b64(r.clientDataJSON), auth: b64(r.authenticatorData), sig: b64(r.signature) });
}
/** Asks for the passkey. Browsers want a press right before it, so without one there is a button. */
export async function prove(c) {
  if (navigator.userActivation?.isActive) try { return await sign(c); } catch (e) { if (e.name !== "NotAllowedError") throw e; }
  const words = c.what[0].toUpperCase() + c.what.slice(1) + "?";
  if (!(await sheet(words, h("p.dim", "Confirm with your fingerprint, your face or the code of this device."), "Confirm", () => sign(c)))) throw new Error("Not confirmed, so nothing was done.");
}
/** A project asks for more than its checks get by themselves. */
export async function allow(wants) {
  const t = await rp("/trust"), l = t.asks.filter((a) => wants.includes(a.what));
  const rest = wants.filter((w) => !l.some((a) => a.what === w));
  return sheet("This project asks for more", [h("p.dim", `The settings in revlock.toml want the checks of ${S.repo.name} to:`), h("ul.plain", [...l.map((a) => a.words), ...rest].map((w) => h("li", w))), h("p.dim", "Allow it only if you or somebody you trust wrote that. An AI tool that changed the file cannot allow it itself. You can take it back under Safety.")], "Allow", () => rp("/trust/allow", { what: wants }), ".ask");
}

// --- the screen ---

const P = { all: false };
export async function loadSafety() {
  const [people, trust, rules, log, keys, push, runs, team, scores] = await Promise.all([rp("/people").catch(() => []), rp("/trust"), api("/rules"), rp("/audit?limit=200"), api("/passkeys"), api("/push"), rp("/agent-runs"), rp("/team"), rp("/scores").catch(() => null)]);
  return { people, trust, rules, log, keys, push, runs, scores, prefs: team.prefs, gh: await rp("/github") };
}
const panel = (t, what, ...k) => h("section.panel", h("header", h("h2", t)), h("p.what", what), k);
const item = (t, sub, ...end) => h("div.item.full", h("div.w", h("div.t", t), sub && h("div.faint", sub)), end);
const box = (on, label, note, f, off) => { const b = h("input", { type: "checkbox", disabled: off, onchange: async () => { b.disabled = true; await Promise.all([attempt(() => f(b.checked)), new Promise((ok) => setTimeout(ok, 180))]); await load(true); } }); b.checked = on; return h("label.opt", b, h("span", h("span.t", label), h("span.dim", note))); };
const reload = (f) => async () => { await f(); await load(true); };
function slackRow(d) {
  if (d.push.slack) return item("A channel gets your messages", "Its address is stored encrypted on this computer.", sure("Stop", reload(() => api("/push/slack", { url: "" })), ".lnk"));
  const i = h("input.in", { type: "password", autocomplete: "off", placeholder: "https://hooks.slack.com/services/…", "aria-label": "Address of the channel" });
  return [h("p.none.dim", "In Slack: Apps, Incoming Webhooks, add one to a channel and copy its address. In Discord: channel settings, Integrations, Webhooks."), h("form.lf", { onsubmit: (e) => { e.preventDefault(); attempt(reload(() => api("/push/slack", { url: i.value }))); } }, i, h("button.btn", "Connect"))];
}
const personRow = (d) => (p) => {
  const boss = d.people.some((x) => x.you && x.role === "admin" && !x.ended), set = (role) => reload(() => rp("/people", { id: p.id, role }));
  const s = h("select.in", { "aria-label": "Rights", onchange: () => attempt(set(s.value)) }, [["admin", "Admin"], ["member", "Member"]].map(([v, n]) => h("option", { value: v, selected: v === p.role }, n)));
  return item(verbatim(() => h("span", p.owner)), p.you ? "this computer" : p.ended ? "Access ended" : null, p.ended ? null : boss ? [s, !p.you && sure("End access", set(""), ".lnk")] : h("span.dim", p.role === "admin" ? "Admin" : "Member"));
};
const says = { "": "Allowed", allow: "Allowed", ask: "Ask me", deny: "Never" };

function rulesTable(d) {
  const names = ["*", ...new Set([...d.rules.agents, ...Object.keys(d.rules.rules ?? {}).filter((n) => n !== "*")])], lvl = { "": 0, allow: 0, ask: 1, deny: 2 };
  const pick = (n, k) => {
    const all = d.rules.rules?.["*"]?.[k.id] ?? "", now = d.rules.rules?.[n]?.[k.id] ?? "", min = Math.max(k.always_asks ? 1 : 0, n === "*" ? 0 : lvl[all]);
    const s = h("select.in", { "aria-label": `${k.title}, ${n === "*" ? "every AI tool" : n}`, onchange: async () => { await attempt(() => api("/rules", { agent: n, kind: k.id, rule: s.value })); await load(true); } }, ["allow", "ask", "deny"].filter((r) => lvl[r] >= min).map((r) => h("option", { value: r, selected: lvl[r] === Math.max(min, lvl[now]) }, says[r])));
    return s;
  };
  return h("div.rules", names.map((n) => h("details.rest", { open: n === "*" }, h("summary", n === "*" ? "Every AI tool" : n), n !== "*" && h("p.none.dim", "A rule for one tool can only be stricter than the one for all."), d.rules.kinds.map((k) => h("label.rule", h("span", h("span.t", k.title), h("span.faint", k.about)), pick(n, k))))));
}

const kinds = { put_away: "You put away", asked: "asked:", did: "did:", approved: "You approved:", rejected: "You rejected:", allowed: "You allowed", withdrew: "You took back", rule: "You changed a rule", choices: "You changed a choice", passkey_added: "You added a passkey", passkey_removed: "You removed a passkey", deploy: "You released", rollback: "You rolled back", invited: "You invited", cut_off: "You ended everybody else's access", agent_started: "gave work to an agent:", agent_done: "finished", agent_failed: "failed at", agent_stopped: "was stopped at", agent_limit: "ran out of its limit at", agent_waiting: "waits for your answer at", answered: "You answered:", let_package: "You let in a package that looked harmful:", let_in: "You let in work that does not fit the structure:", let_in_anyway: "You added without a second look:", goal_start: "You started the goal", goal_plan: "You asked for another plan:", goal_done: "reached the goal", goal_added: "added to the main code:", goal_pause: "You paused the goal", goal_go: "You let the goal go on:", goal_stop: "You stopped the goal", job_saved: "You set up a job that comes back:", job_on: "You switched on:", job_off: "You switched off:", job_now: "You started by hand:", job_remove: "You took away the job", recipe_kept: "You kept a recipe:" };
/** A step is written down before it runs and again after it. The second line says it all, so the first is left out. */
const once = (l) => { const id = (r) => { try { return JSON.parse(r.what).id; } catch { return null; } }, did = new Set(l.filter((r) => r.kind === "did").map(id)); return l.filter((r) => r.kind !== "asked" || !did.has(id(r))); };
function logRow(r) {
  let w = r.what, x;
  try { x = JSON.parse(w); } catch {}
  if (x && typeof x === "object") w = (x.tool && toolName(x.tool).replace(/^./, (c) => c.toLowerCase()) + told(x.args)) ?? (x.question && `${x.answer} (${x.question})`) ?? (x.title && x.title + (x.spent_usd ? `, worth $${x.spent_usd.toFixed(2)}` : "")) ?? x.task ?? x.result ?? x.issue ?? (x.kind && `${x.agent}: ${x.kind}, ${says[x.rule]?.toLowerCase()}`) ?? Object.entries(x).map(([k, v]) => `${k}: ${typeof v === "object" ? JSON.stringify(v) : v}`).join(", ");
  const me = r.who === "person", k = me && r.kind === "agent_started" ? "You gave an agent" : kinds[r.kind] ?? r.kind.replaceAll("_", " ");
  return h("div.logrow", h("span.faint", { title: new Date(r.at * 1000).toLocaleString() }, ago(r.at)), h("span.ell", { title: String(w) }, h("b", me ? k : r.who), " ", me ? "" : k + " ", h("span.dim", String(w).slice(0, 300))));
}

const canPush = () => !!link && "serviceWorker" in navigator && "PushManager" in window, phone = /iPhone|iPad/.test(navigator.userAgent), installed = matchMedia("(display-mode: standalone)").matches;
const nameHere = () => { const u = navigator.userAgent; return (/iPhone/.test(u) ? "iPhone" : /iPad/.test(u) ? "iPad" : /Android/.test(u) ? "Android phone" : /Mac/.test(u) ? "Mac" : /Windows/.test(u) ? "Windows" : "This device") + (/Firefox/.test(u) ? ", Firefox" : /Edg\//.test(u) ? ", Edge" : /Chrome/.test(u) ? ", Chrome" : /Safari/.test(u) ? ", Safari" : ""); };
// The page may load no script by address, except this one. The name can be taken only once, so nothing else can use it.
const worker = window.trustedTypes ? trustedTypes.createPolicy("revlock-worker", { createScriptURL: () => "/app/sw.js" }).createScriptURL("") : "/app/sw.js";
async function pushOn() {
  if ((await Notification.requestPermission()) !== "granted") throw new Error("Your browser does not allow messages from this page. Change it in the browser's settings for this address.");
  const { key } = await api("/push/key", {}), reg = await navigator.serviceWorker.register(worker, { scope: "/app/" });
  await navigator.serviceWorker.ready;
  await (await reg.pushManager.getSubscription())?.unsubscribe();
  const s = await Promise.race([reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: un64(key) }), new Promise((_, no) => setTimeout(() => no(new Error("The message service of this browser does not answer. Try again later, or in another browser.")), 20000))]);
  await api("/push/add", { endpoint: s.endpoint, p256dh: url64(s.getKey("p256dh")), auth: url64(s.getKey("auth")), name: nameHere() });
  toast("This device gets messages now");
}
async function keyOn() {
  const n = await api("/passkeys/new", { name: nameHere() });
  const c = await navigator.credentials.create({ publicKey: { challenge: un64(n.challenge), rp: { id: n.rp, name: "Revlock" }, user: { id: crypto.getRandomValues(new Uint8Array(16)), name: n.host, displayName: "Revlock on " + n.host }, pubKeyCredParams: [{ type: "public-key", alg: -7 }], authenticatorSelection: { userVerification: "required", residentKey: "preferred" }, attestation: "none", timeout: 110000 } });
  await api("/passkeys/add", { challenge: n.challenge, id: url64(c.rawId), client: b64(c.response.clientDataJSON), key: b64(c.response.getPublicKey()) });
  toast("This device can approve now");
}

/** What may interrupt the person, and when the rest comes. */
function calmRow(d) {
  const p = d.push, save = (all, hour) => attempt(reload(() => api("/push/calm", { all, hour })));
  const at = h("select.in", { "aria-label": "Hour of the daily message", onchange: () => save(p.all, +at.value) }, [...Array(24).keys()].map((n) => h("option", { value: n, selected: n === p.hour }, String(n).padStart(2, "0") + ":00")));
  const way = (v, t, x) => { const b = h("input", { type: "radio", name: "calm", onchange: () => save(v, p.hour) }); b.checked = p.all === v; return h("label.opt", b, h("span", h("span.t", t), h("span.dim", x))); };
  return [h("h3", "What may interrupt you"), way(false, "Only what cannot go on without you", "A question, a release that waits, a failure, an error people run into. Everything else comes once a day, in one message."),
    !p.all && h("label.limrow", h("span", "Once a day at"), at), way(true, "Everything at once", "Also what is finished and needs nothing from you.")];
}

// --- passwords and keys that got into the project ---

const holes = { file: "A file with keys is part of the project", public: "Every visitor of the page gets this secret", printed: "A secret is written to the log", inject: "A stranger's text runs as a command here", target: "This runs a stranger's code with your keys", robot: "The AI here obeys anybody" };
const L = {}; // the last look at each project
function leaksPanel() {
  const id = S.repo.id, el = h("div.leaks"), draw = () => {
    const l = L[id];
    if (!l) return;
    const row = (f, bad) => h("details.leak", h("summary", h("span.t" + (bad ? ".bad" : ""), f.about), " ", h("span.faint.mono", f.path + ":" + f.line)),
      h("p.dim", f.old ? "Only in older versions, but everybody with the history can read it." : f.new ? "Not committed yet, so it is enough to take it out." : "In the current files."),
      bad && h("ol.plain", h("li", "Make a new key at the service it belongs to. The old one stops working then."), h("li", "Take it out of the file and keep the new one outside the project.")),
      h("div.acts", act("It is harmless", async () => { await rp("/trust/allow", { what: [`secret ${f.path}:${f.id}`] }); toast("Noted. The next ones like it are judged better."); await look(); }, ".lnk"),
        !bad && act("It is a real key", async () => { await rp("/trust/real", { what: [`${f.path}:${f.id}`] }); toast("Noted. The next ones like it are judged better."); await look(); }, ".lnk")));
    const some = (t, x, bad) => (x.length ? [h("h3", t), x.slice(0, 30).map((f) => row(f, bad)), x.length > 30 && h("p.dim", `and ${plural(x.length - 30, "more place")}`)] : null);
    el.replaceChildren(...[h("p", { role: "status" }, l.sure.length ? h("span.bad", `${plural(l.sure.length, "password or key", "passwords or keys")} found`) : h("span.ok", "No password or key found"), h("span.dim", `. ${plural(l.files, "file version")} in ${Math.max(0.1, l.took).toFixed(1)} s.`)),
      some("Act on these", l.sure, true), some("Worth a look", l.look),
      l.rest.length ? h("details.leak", h("summary", h("span.dim", `Very unlikely, only to be complete: ${plural(l.rest.length, "place")}`)), l.rest.slice(0, 30).map((f) => row(f))) : null,
      l.holes.length ? [h("h3", "Ways out"), h("p.dim", "No key is written here, but one can get out."), l.holes.slice(0, 30).map((x) => item(holes[x.kind] ?? x.kind, x.path + ":" + x.line))] : null,
      h("div.acts", act("Look again", look))].flat(3).filter(Boolean));
  }, look = async () => { L[id] = await rp("/leaks"); draw(); };
  if (L[id]) draw(); else { el.append(h("p.dim", { role: "status" }, "Looking through all files and their history…")); attempt(look); }
  return el;
}

// --- holes in the code, the packages and the settings ---

const D = {}, asking = {}; // the last look at each project, and the one that is on its way
const weights = { critical: "Critical", high: "High", medium: "Medium", low: "Low" };
const lookFor = (id) => (asking[id] ??= rp("/dangers").then((x) => { D[id] = x; delete W[id]; }).finally(() => { delete asking[id]; }));
const of = (x, group, level) => (x ? x.list.filter((f) => f.group === group && (!level || f.level === level)) : []);

function danger(f, d, again) {
  const at = f.line ? f.path + ":" + f.line : f.path, snip = (t) => h("pre.snip", verbatim(() => h("code", t)));
  return h("details.leak", h("summary", h("span.t" + (f.level === "sure" ? ".bad" : ""), f.name), " ", h("span.faint.mono", f.package ?? at)),
    f.weight && h("p.dim", `${weights[f.weight]}. `, f.used === "yes" ? "Your code brings this package in itself." : f.used === "no" ? "Your code does not bring it in itself. Another package may." : "", f.dev && " Only needed to build and test."),
    f.called === "no" ? h("p", "Your code does not call the part with the hole itself.") : f.called === "unclear" ? h("p", "Your code does not name the part with the hole. The package may still use it when you call something else.") : f.called ? h("p", "Your code calls the part with the hole here: ", verbatim(() => h("span.mono", f.called))) : null,
    f.through && h("p", f.read ? "Your code gets there through: " : "The lock file says it comes in through: ", verbatim(() => h("span.mono", [...f.through, f.package.split(" ")[0]].join(" → ")))),
    f.group === "package" && f.kind === "known" && f.to && upgradeLine(f),
    f.funcs && f.called && h("p.dim", "The part with the hole: ", verbatim(() => h("span.mono", f.funcs.join(", ")))),
    !f.package && f.text && snip(f.text), f.from && [h("p.dim", "What a stranger sends comes in here:"), h("p.mono.faint", f.from), snip(f.entry)],
    f.known && h("ul.plain", verbatim(() => f.known.slice(0, 6).map((k) => h("li", k)))), f.known?.length > 6 && h("p.dim", `and ${f.known.length - 6} more`),
    f.second && h("p." + (f.second === "real" ? "bad" : f.second === "harmless" ? "ok" : "warn"), { real: "An AI read it: this is a real hole.", harmless: "An AI read it: looks like a false alarm.", unsure: "An AI read it and is not sure." }[f.second], " ", verbatim(() => h("span.dim", f.why))),
    h("p", h("b", "How to close it: "), f.fix), f.package && f.path && h("p.faint.mono", f.path),
    h("div.acts", f.issue ? h("button.btn", { onclick: () => jump("issues", f.issue) }, "See the task") : [
      d.runs.agents.length ? act("Let an AI close it", async () => { const a = await rp(`/dangers/${f.id}/agent`, {}); toast("Started. The result waits for you, nothing goes in by itself."); await jump("agents", a.id); }) : null,
      act("Make it a task", async () => { const o = await rp(`/dangers/${f.id}/task`, {}); toast("Written down."); await jump("issues", o.id); }, d.runs.agents.length ? ".lnk" : "")],
    act("It is harmless", async () => { await rp("/trust/allow", { what: ["danger " + f.id] }); toast("Noted. It does not come up again."); await again(); }, ".lnk")));
}

function dangerPanel(group, d, none, extra) {
  const id = S.repo.id, el = h("div.leaks"), draw = () => {
    const x = D[id], some = (t, level) => { const l = of(x, group, level); return l.length ? [h("h3", t), l.slice(0, 25).map((f) => danger(f, d, look)), l.length > 25 && h("p.dim", `and ${plural(l.length - 25, "more place")}`)] : null; };
    const sure = of(x, group, "sure").length, all = of(x, group).length - of(x, group, "note").length, notes = of(x, group, "note");
    el.replaceChildren(...[h("p", { role: "status" }, sure ? h("span.bad", plural(sure, "hole to close", "holes to close")) : all ? h("span.warn", `${plural(all, "place")} worth a look`) : h("span.ok", none), h("span.dim", group === "site" ? `. ${plural(x.site.asked, "question")} asked.` : group === "cloud" || group === "server" ? `. ${plural(x[group].asked, "question")} asked.` : group === "image" ? `. ${plural(x.image.packages, "package")} in the image.` : group === "package" ? `. ${plural(x.packages, "package")} in ${Math.max(0.1, x.took).toFixed(1)} s.` : `. ${plural(x.files, "file")} in ${Math.max(0.1, x.took).toFixed(1)} s.`)),
      group === "package" && x.problem && h("p.warn", x.problem),
      group === "code" && d.runs.agents.length && of(x, group).some((f) => !f.second) ? h("div.acts", act("Let an AI sort them", async () => { await rp("/dangers-sort?lang=" + (localStorage.lang === "pl" ? "pl" : "en"), {}); toast("An AI is reading them. The answers appear here when it is done."); })) : null,
      some("Close these", "sure"), some("Worth a look", "look"),
      notes.length ? h("details.leak", h("summary", h("span.dim", `Good to know: ${plural(notes.length, "smaller thing")}`)), notes.slice(0, 25).map((f) => danger(f, d, look)), notes.length > 25 && h("p.dim", `and ${plural(notes.length - 25, "more place")}`)) : null,
      extra?.(x), h("div.acts", !["site", "image", "cloud", "server"].includes(group) && act("Look again", look), group === "package" && x.packages ? act("Save the list of packages", async () => {
        const a = h("a", { href: URL.createObjectURL(new Blob([JSON.stringify(await rp("/parts"), null, 1)], { type: "application/json" })), download: S.repo.name + "-sbom.json" });
        a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 1000);
      }, ".lnk") : null)].flat(3).filter(Boolean));
  }, look = async () => { delete asking[id]; await lookFor(id); if (S.repo.id === id) drawSafety(d); };
  if (D[id]) draw(); else el.append(h("p.dim", { role: "status" }, "Looking through the code, the packages and the settings…"));
  return el;
}

function siteForm(x, d) {
  const id = S.repo.id, i = h("input.in", { type: "text", inputmode: "url", autocomplete: "off", spellcheck: "false", placeholder: "https://example.com", value: x?.site?.address ?? "", "aria-label": "Address of your page" });
  const run = act(x?.site ? "Look again" : "Look at it", async () => { D[id] = await rp("/site", { address: i.value }); if (S.repo.id === id) drawSafety(d); }, x?.site ? "" : ".pri");
  i.onkeydown = (e) => { if (e.key === "Enter") e.preventDefault(), run.click(); };
  return h("div.form.siteform", h("label", "Address of your page", i), h("p.dim", "Only enter a page that belongs to you. Revlock asks it about thirty questions, once."), h("div.acts", run, x?.site && h("span.dim", `Last look ${since(new Date(x.site.at * 1000).toISOString())}`)));
}

/** Which image to build on, counted today. */
function basesPanel() {
  const id = S.repo.id, el = h("div.leaks"), draw = () => {
    const x = W[id]?.bases;
    const line = (s, best, now) => h("div.item.full", h("div.w", h("div.t.mono", { style: "overflow-wrap:anywhere" }, verbatim(() => h("span", s.name))), h("div.faint", s.problem ? s.problem : s.unsure ? "Its packages could not be compared." : `${plural(s.packages, "package")}, ${s.mb} MB`, !s.problem && s.signer ? [". Signature checked, made by ", verbatim(() => h("span.mono", s.signer.split("@refs/")[0].replace(/^github\.com\//, ""))), "."] : !s.problem && s.signed ? ". A signature lies next to it, but it could not be checked." : null), s.before && h("div.bad", "Last time somebody else signed it: ", verbatim(() => h("span.mono", s.before)), ". Do not build on it before you know why."), (now || best) && s.digest && !s.problem && h("details", h("summary", "Pin this exact image"), h("p.dim", "With this line you always get the image that was looked at here, even when somebody replaces what the name stands for."), h("pre.snip", verbatim(() => h("code", `FROM ${s.name.split("@")[0]}@${s.digest}`))))), h("span." + (best ? "ok" : s.problem || s.unsure ? "dim" : s.heavy ? "warn" : "dim"), s.problem || s.unsure ? "" : plural(s.holes, "known hole", "known holes"), best ? " · best" : now ? " · now" : ""));
    el.replaceChildren(...[(x?.list ?? []).map((b) => [h("h3", verbatim(() => h("span.mono", b.path))), b.ended ? h("p.bad", `This version gets no more repairs since ${b.ended}.`) : null, line(b.now, false, true), b.others.map((s) => line(s, s.name === b.best)),
      b.best ? h("p.dim", "Try it: put this name behind FROM, build, and run your checks. A smaller system can lack something your program needs.") : null]),
    h("div.acts", act(x ? "Count again" : "Compare base images", async () => { W[id] = { ...W[id], bases: await rp("/bases", {}) }; if (S.repo.id === id) draw(); }))].flat(3).filter(Boolean));
  };
  draw();
  if (W[id]?.bases === undefined) rp("/bases").then((b) => { W[id] = { ...W[id], bases: b }; draw(); }, () => {});
  return [h("h3", "What to build on"), h("p.dim", "Reads the image from your Dockerfile and smaller ones that do the same, and counts the known holes of today. Nothing is installed."), el];
}

function imageForm(x, d) {
  const id = S.repo.id, el = h("div.form.siteform");
  if (!P.images || Date.now() - P.imagesAt > 6e4) {
    el.append(h("p.dim", { role: "status" }, "Looking for images on this computer…"));
    rp("/images").then((l) => { P.images = l; }, (e) => { P.images = String(e.message ?? e); }).then(() => { P.imagesAt = Date.now(); if (S.repo.id === id && S.view === "safety") drawSafety(d); });
    return el;
  }
  if (typeof P.images === "string" || !P.images.length) {
    el.append(h("p.warn", typeof P.images === "string" ? "Docker or Podman is not running on this computer. Start it, then look again." : "There is no image on this computer. Build one first."), h("div.acts", act("Look again", () => { P.images = null; drawSafety(d); })));
    return el;
  }
  const s = h("select.in", { "aria-label": "Image" }, h("option", { value: "" }, "Pick one"), verbatim(() => P.images.map((n) => h("option", { value: n, selected: n === x?.image?.name }, n))));
  el.append(h("label", "Image", s), h("p.dim", x?.online ? "Names and versions of its packages are compared with the public list at osv.dev." : "To compare its packages with the public list of holes, turn that on under Packages."),
    h("div.acts", act(x?.image ? "Look again" : "Look inside", async () => { if (!s.value) return toast("Pick an image first."); D[id] = await rp("/image", { name: s.value }); if (S.repo.id === id) drawSafety(d); }, x?.image ? "" : ".pri"), x?.image && h("span.dim", `Last look ${since(new Date(x.image.at * 1000).toISOString())}`)));
  return el;
}

const ANSWER = { no: ["bad", "Do not install it"], look: ["warn", "Look first"], yes: ["ok", "Nothing speaks against it"] };
/** A package is read before it gets onto the computer. */
function upgradeLine(f) {
  const el = h("div"), name = f.package.slice(0, f.package.lastIndexOf(" "));
  const run = act("What would the new version break?", async () => {
    const x = await rp("/upgrade", { name, to: f.to });
    el.replaceChildren(...[h("p", { role: "status" }, h("span." + (x.harm || x.gone.length ? "bad" : "ok"), x.harm ? "The new version looks harmful. Do not install it." : x.gone.length ? plural(x.gone.length, "part you use is gone", "parts you use are gone") : "Everything you use is still there"), h("span.dim", `. ${plural(x.uses, "part")} compared.`)),
      x.gone.map((g) => h("div.note", verbatim(() => h("span.mono", g.name)), " ", h("span.faint.mono", verbatim(() => h("span", g.at))))),
      x.major && h("p.dim", "Its makers changed the first number: they expect that something breaks."),
      x.open && h("p.dim", "A part of the package was too big to read, so this is not everything."),
      h("p.dim", "Names were compared, not what they do. Run your checks after the change.")].flat().filter(Boolean));
  }, ".lnk");
  el.append(h("div.acts", run));
  return el;
}

function beforeForm(d) {
  const n = h("input.in", { value: P.want ?? "", placeholder: "For example: express or express@4.19.2", "aria-label": "Name of the package", autocomplete: "off", spellcheck: "false" }), from = h("select.in", { "aria-label": "Where it comes from" }, verbatim(() => ["npm", "PyPI", "crates.io"].map((x) => h("option", { value: x, selected: x === P.from }, x))));
  const run = act("Read it", async () => { if (!n.value.trim()) return toast("Write the name of a package first."); P.want = n.value.trim(); P.from = from.value; P.inside = await rp("/inside", { eco: P.from, name: P.want }); if (S.view === "safety") drawSafety(d); }, ".pri");
  n.onkeydown = (e) => { if (e.key === "Enter") e.preventDefault(), run.click(); };
  const x = P.inside, [tone, says] = ANSWER[x?.answer] ?? [];
  return [h("div.form.siteform", h("div.pair", n, from), h("p.dim", "Revlock fetches the package from its registry and reads it in memory. Nothing of it is installed or run. The name goes to the registry, to osv.dev and to deps.dev."), h("div.acts", run)),
    x && [h("h3", verbatim(() => h("span", `${x.name} ${x.version}`))), h("p", { role: "status" }, h("span." + tone, says), h("span.dim", `. ${plural(x.files, "file")} read.`)),
      (x.points ?? []).map((p) => h("div.note", h("div.t", p.level === "sure" ? h("span.bad", p.text) : p.level === "look" ? h("span.warn", p.text) : p.text), (p.at || p.code) && h("div.faint.mono", { style: "overflow-wrap:anywhere" }, verbatim(() => h("span", [p.at, p.code].filter(Boolean).join("  ")))))),
      x.stand && [h("h3", "How well it is looked after"), h("p", h("span." + (x.stand.score >= 70 ? "ok" : x.stand.score >= 45 ? "warn" : "bad"), `${x.stand.score} of 100`)), x.stand.points.map((p) => h("div.item.full", h("div.w", h("div", p.text)), h("span.dim", verbatim(() => h("span", `${p.got}/${p.of}`)))))],
      x.level === "sure" && (x.let ? h("p.dim", "You let it in.") : h("div.acts", sure("I read it, let it in", async () => { P.inside = await rp("/inside", { eco: x.eco, name: x.name, version: x.version, let: true }); drawSafety(d); }, ".dan")))]];
}

/** What a pull request on GitHub adds, and remarks next to its lines. */
function prPanel() {
  const id = S.repo.id, el = h("div.leaks"), draw = () => {
    const l = W[id]?.prs, x = W[id]?.pr;
    if (x) {
      const fresh = x.notes.filter((n) => !n.there && n.level !== "note").length;
      return el.replaceChildren(...[h("p", { role: "status" }, h("span." + (x.notes.some((n) => n.level === "sure") ? "bad" : x.notes.length ? "warn" : "ok"), x.notes.length ? plural(x.notes.length, "remark") : "Nothing found"), h("span.dim", `. ${plural(x.files, "file")} in ${Math.max(0.1, x.took).toFixed(1)} s.`)),
        x.notes.map((n) => h("div.note", h("div.t", n.level === "sure" ? h("span.bad", n.name) : n.name), h("div.faint.mono", { style: "overflow-wrap:anywhere" }, verbatim(() => h("span", `${n.path}:${n.line}`))), h("p.dim", n.fix), n.there && h("div.faint", "Already on GitHub"))),
        x.sent ? h("p.ok", `${plural(x.sent, "remark")} written on GitHub.`) : null,
        h("div.acts", fresh && !x.sent ? sure("Write them on GitHub", async () => { W[id].pr = await rp("/pr-look", { number: x.number, send: true }); draw(); }, ".pri") : null, act("Another pull request", () => { W[id].pr = null; draw(); }, ".lnk"))].flat(2).filter(Boolean));
    }
    el.replaceChildren(...[l.length ? l.map((p) => h("div.item.full", h("div.w", h("div.t", verbatim(() => h("span", p.title))), h("div.faint", verbatim(() => h("span", `#${p.number} ${p.who}`)))), act("Read it", async () => { W[id].pr = await rp("/pr-look", { number: p.number }); draw(); }))) : h("p.none.dim", "No pull request is open."),
      h("div.acts", act("Look again", look, ".lnk"))].flat(2));
  }, look = async () => { W[id] = { ...W[id], prs: await rp("/pr-look") }; draw(); };
  if (W[id]?.prs || W[id]?.pr) draw(); else { el.append(h("p.dim", { role: "status" }, "Asking GitHub…")); attempt(look); }
  return el;
}

const said = (l) => h("span." + ({ sure: "bad", look: "warn" }[l] ?? "faint"), { sure: "Do it now", look: "Look at it", note: "Good to know" }[l] ?? "Good to know");

/** What is installed on the person's own computer, and how it is protected. */
function laptopPanel() {
  const el = h("div.leaks"), draw = (x) => {
    if (!x) return el.replaceChildren(h("p.none.dim", "Nobody looked yet."), h("div.acts", go(".pri", "Look at this computer")));
    const n = x.spots.filter((s) => s.level !== "note").length;
    el.replaceChildren(h("p", { role: "status" }, h("span." + (n ? "warn" : "ok"), n ? plural(n, "thing") + " to close" : "Nothing to close"), h("span.dim", `. ${plural(x.programs, "program")}, ${plural(x.editors, "editor extension")}, ${plural(x.browsers, "browser extension")}, ${plural(x.servers, "AI tool")}.`)),
      ...(x.asked ? [] : [h("p.dim", "The programs were not compared with the list of harmful ones. Turn that on under Packages.")]),
      ...x.spots.map((s) => h("div.note", h("div.t", said(s.level), " ", s.name), h("div.faint.mono", { style: "overflow-wrap:anywhere" }, verbatim(() => h("span", s.where ?? ""))), h("p.dim", s.fix))),
      h("div.acts", go("", "Look again")));
  }, go = (c, t) => act(t, async () => draw((await rp("/laptop", {})).seen), c);
  attempt(async () => draw((await rp("/laptop")).seen));
  return el;
}

/** A file for the person's own program, that stops attacks while it runs. */
function shieldPanel() {
  const el = h("div.leaks"), names = { node: "Node", python: "Python", ruby: "Ruby" }, draw = (x) => el.replaceChildren(
    ...(x.list.length ? x.list.flatMap((s) => [
      h("div.item.full", h("div.w", h("div.t", names[s.kind], " ", h("span." + (s.have && !s.old ? "ok" : "faint"), s.old ? "There is a newer one" : s.have ? "In place" : "Not there yet")), h("div.faint.mono", verbatim(() => h("span", s.file)))), s.have && !s.old ? null : act(s.old ? "Bring it up to date" : "Put it in", async () => draw(await rp("/shield", { kind: s.kind })), ".pri")),
      s.have && h("div.note", h("div.t", "Start your program with it"), h("pre.mono", { style: "white-space:pre-wrap;overflow-wrap:anywhere" }, verbatim(() => h("span", s.start))), h("p.dim", "At first it only watches. Set REVLOCK_SHIELD=block to stop attacks.", " ", x.dsn ? "Set REVLOCK_DSN to the address from Errors, then every attack shows up here." : "To see attacks here, turn on Errors first.")),
    ].filter(Boolean)) : [h("p.none.dim", "It works for programs in Node, Python and Ruby. This project has none.")]),
    ...(x.seen.length ? [h("div.note", h("div.t", "What it saw"), x.seen.map((a) => h("div", h("span." + (a.done ? "ok" : "warn"), a.done ? "Stopped" : "Seen"), " ", verbatim(() => h("span", a.title.replace(/^Attack (stopped|seen): /, ""))), " ", h("span.faint", plural(a.times, "time")))))] : x.list.some((s) => s.have) ? [h("p.dim", "No attack so far.")] : []));
  attempt(async () => draw(await rp("/shield")));
  return el;
}

// --- the big picture ---

const W = {}; // ways in and reports, per project, until the next look
function waysPanel() {
  const id = S.repo.id, el = h("div.leaks"), draw = () => {
    const x = W[id].ways, by = Map.groupBy(x.ways, (w) => w.goal);
    el.replaceChildren(...[h("p", { role: "status" }, x.ways.length ? h("span." + (x.ways[0].level === "sure" ? "bad" : "warn"), plural(x.ways.length, "way in", "ways in")) : h("span.ok", "No way in found")),
      x.first.length ? [h("h3", "Close these first"), x.first.map((c) => h("div.note", h("div.t", c.what), h("div.faint.mono", { style: "overflow-wrap:anywhere" }, verbatim(() => h("span", c.at))), h("p.dim", c.fix), h("p.dim", `Closes ${c.ways} of ${x.ways.length} ways in.`)))] : null,
      x.ways.length ? [h("h3", "Where they lead"), [...by].map(([goal, l]) => h("details.leak", h("summary", h("span.t" + (l[0].level === "sure" ? ".bad" : ""), goal), " ", h("span.faint", String(l.length))), l.slice(0, 12).map((w) => h("ol.plain", w.steps.map((s) => h("li", s.what, " ", verbatim(() => h("span.faint.mono", s.at))))))))] : null,
      x.stops.length ? [h("h3", "Nobody looked at"), h("ul.plain", x.stops.map((s) => h("li.dim", s)))] : null,
      h("div.acts", act("Look again", look))].flat(3).filter(Boolean));
  }, look = async () => { W[id] = { ...W[id], ways: await rp("/ways") }; draw(); };
  if (W[id]?.ways) draw(); else { el.append(h("p.dim", { role: "status" }, "Putting everything together…")); attempt(look); }
  return el;
}

const STATE = { open: ["bad", "Open"], look: ["warn", "Look at it"], clean: ["ok", "Nothing found"], unseen: ["dim", "Not looked at"] };
function reportPanel() {
  const id = S.repo.id, el = h("div.leaks"), draw = () => {
    const x = W[id].report;
    el.replaceChildren(...[h("p", { role: "status" }, h("span." + (x.counts[0] + x.keys ? "bad" : "ok"), plural(x.counts[0] + x.keys, "thing to close", "things to close")), h("span.dim", `. ${plural(x.signed, "check")} passed in the last 30 days.`)),
      h("div.acts", act("Save the report", () => { const a = h("a", { href: URL.createObjectURL(new Blob([x.html], { type: "text/html" })), download: S.repo.name + "-security.html" }); a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 1000); }, ".pri"), act("Look again", look, ".lnk")),
      x.standards.map((s) => h("details.leak", h("summary", h("span.t", verbatim(() => h("span", s.name))), " ", h("span.faint", `nothing found in ${s.clean} of ${s.seen}`)), s.rules.map((r) => h("div.item.full", h("div.w", h("div.t", r.name), h("div.faint", verbatim(() => h("span.mono", r.id)), r.why && " ", r.why), r.at && h("div.faint.mono", { style: "overflow-wrap:anywhere" }, verbatim(() => h("span", r.at.join(", "))))), h("span." + STATE[r.state][0], STATE[r.state][1]))))),
      h("p.dim", "It covers what can be read in the code, the packages, the settings and the history. It is not a certificate.")].flat(3).filter(Boolean));
  }, look = async () => { W[id] = { ...W[id], report: await rp("/report") }; draw(); };
  if (W[id]?.report) draw(); else { el.append(h("p.dim", { role: "status" }, "Writing the report…")); attempt(look); }
  return el;
}

const CLOUD = { aws: ["Amazon (AWS)", "aws"], google: ["Google Cloud", "gcloud"], azure: ["Microsoft Azure", "az"] };
function outsideForm(what, x, d) {
  const id = S.repo.id, seen = x?.[what], el = h("div.form.siteform");
  const run = (name) => act(seen ? "Look again" : "Look at it", async () => { const v = name(); if (!v) return toast(what === "cloud" ? "Pick a cloud first." : "Write the name of the server first."); D[id] = await rp("/outside", { what, name: v }); if (S.repo.id === id) drawSafety(d); }, seen ? "" : ".pri");
  const last = seen && h("span.dim", `Last look ${since(new Date(seen.at * 1000).toISOString())}`);
  if (what === "server") {
    const i = h("input.in", { value: seen?.name ?? "", placeholder: "me@example.com", autocomplete: "off", spellcheck: "false", "aria-label": "Server" }), b = run(() => i.value.trim());
    i.onkeydown = (e) => { if (e.key === "Enter") e.preventDefault(), b.click(); };
    el.append(h("label", "Server", i), h("p.dim", "The way you write it after ssh in a terminal. Revlock uses your key from there and never sees a password."), h("div.acts", b, last || null));
    return el;
  }
  if (!P.clouds) {
    el.append(h("p.dim", { role: "status" }, "Looking for the tools of the clouds…"));
    rp("/outside").then((r) => { P.clouds = r.clouds; }, () => { P.clouds = []; }).then(() => { if (S.repo.id === id && S.view === "safety") drawSafety(d); });
    return el;
  }
  if (!P.clouds.length) {
    el.append(h("p", "Revlock asks your cloud with the tool of the cloud itself, so it never needs your keys. None of them is on this computer:"), h("ul.plain", verbatim(() => Object.values(CLOUD).map(([n, t]) => h("li", `${n}: ${t}`)))), h("p.dim", "Install the one of your cloud, sign in to it, and look again."), h("div.acts", act("Look again", () => { P.clouds = null; drawSafety(d); })));
    return el;
  }
  const s = h("select.in", { "aria-label": "Cloud" }, h("option", { value: "" }, "Pick one"), verbatim(() => P.clouds.map((n) => h("option", { value: n, selected: n === seen?.name }, CLOUD[n][0]))));
  el.append(h("label", "Cloud", s), h("p.dim", "It asks only what is there and changes nothing. The answers stay on this computer."), h("div.acts", run(() => s.value), last || null));
  return el;
}
const outsideItem = (what, title, about, x, d) => ({ key: what, title, n: of(x, what).filter((f) => f.level !== "note").length || null, tone: of(x, what, "sure").length ? "bad" : of(x, what, "look").length ? "ask" : x?.[what] ? "ok" : "",
  body: () => panel(title, about, outsideForm(what, x, d), x?.[what] && [x[what].about && h("p.dim", verbatim(() => h("span.mono", x[what].about))), x[what].problem && h("p.warn", x[what].problem), x[what].refused?.length ? h("p.warn", `${plural(x[what].refused.length, "question")} got no answer, so this is not the whole picture.`) : null, dangerPanel(what, d, "Nothing found")]) });

/** The three as things to pick on the left. The first look starts by itself. */
function dangerItems(d) {
  const x = D[S.repo.id];
  if (!x && !asking[S.repo.id]) { const id = S.repo.id; attempt(async () => { await lookFor(id); if (S.repo.id === id && S.view === "safety") drawSafety(d); }); }
  const one = (key, group, title, what, none, extra) => {
    const sure = of(x, group, "sure").length, n = sure + of(x, group, "look").length;
    return { key, title, n: x && n ? n : null, tone: sure ? "bad" : n ? "ask" : x ? "ok" : "", body: () => panel(title, what, dangerPanel(group, d, none, extra)) };
  };
  return [
    { key: "Ways", title: "Ways in", tone: W[S.repo.id]?.ways?.ways.length ? (W[S.repo.id].ways.ways[0].level === "sure" ? "bad" : "ask") : "", body: () => panel("Ways in", "Small holes can add up to something big. Revlock joins everything it found, and shows which repair closes the most ways at once.", waysPanel()) },
    one("Code", "code", "Your code", "Places where a stranger could make your program do what they want. Revlock follows what comes in from outside through all files. Nothing leaves this computer for it.", "No hole found"),
    one("Packages", "package", "Packages", "What others wrote and your project uses: known holes, harmful packages, imitated names and licences.", "Nothing to do", () => [
      box(d.rules.packages === "online", "Compare with the public list of holes", "Sends names and versions of public packages to osv.dev, which is run by Google. No code and no names of yours. Harmful packages then stop the check.", async (on) => { const r = await api("/packages", { on }); await lookFor(S.repo.id); return r; }),
      box(d.rules.ripe, "Hold back versions younger than three days", "Most harmful versions are found within days. For new packages, Revlock asks the registry they come from when they were published.", (ripe) => api("/packages", { ripe }))]),
    { key: "Before", title: "Before you install", tone: "", body: () => panel("Before you install", "Reads the code of a package before it gets onto your computer: does it steal passwords, hide something, or run by itself? New packages in your project are read the same way with every check, when the public list is on.", beforeForm(d)) },
    ...(d.gh.name ? [{ key: "PRs", title: "Pull requests", body: () => panel("Pull requests", "Reads what a pull request on GitHub adds, on this computer: holes, passwords and new packages. You can have the remarks written next to the lines, under your name.", prPanel()) }] : []),
    { key: "Shield", title: "Shield in your app", body: () => panel("Shield in your app", "One file, no packages. It watches what each request does inside your program and stops it when text from outside becomes part of a database question, a command, a file path or an inner address.", shieldPanel()) },
    { key: "Laptop", title: "This computer", body: () => panel("This computer", "Reads which programs, editor extensions, browser extensions and AI tools are installed here, whether keys lie open, and whether the disk and the firewall are on. It changes nothing.", laptopPanel()) },
    { key: "Site", title: "Your live page", n: of(x, "site").filter((f) => f.level !== "note").length || null, tone: of(x, "site", "sure").length ? "bad" : of(x, "site", "look").length ? "ask" : x?.site ? "ok" : "", body: () => panel("Your live page", "What a stranger sees when they look at your page: missing encryption, files that should not be there, keys in the scripts. Revlock only reads, it changes nothing.", siteForm(x, d), x?.site && dangerPanel("site", d, "Nothing found")) },
    { key: "Image", title: "Container image", n: of(x, "image").filter((f) => f.level !== "note").length || null, tone: of(x, "image", "sure").length ? "bad" : of(x, "image", "look").length ? "ask" : x?.image ? "ok" : "", body: () => panel("Container image", "What is really inside when your program is packed up: old system parts, packages with holes, and keys that somebody thought were deleted. Revlock opens it without starting it.", imageForm(x, d), x?.image?.problem && h("p.warn", x.image.problem), x?.image && dangerPanel("image", d, "Nothing to do"), basesPanel()) },
    { key: "Attack", title: "Attack by an AI", body: () => panel("Attack by an AI", "An AI tool reads your code the way an attacker would. A hole counts only when it can prove it with a test in a closed container. Then it closes it, and the repair waits for you.", d.runs.agents.length ? h("div.acts", h("button.btn.ask", { onclick: () => { F.attack = true; pick("routines", "checkup"); go("routines"); } }, "Set it up")) : h("p.none", "This needs Claude Code or Codex on the computer where Revlock runs, on macOS or Linux.")) },
    one("Settings", "setting", "Settings", "How your project is run: containers, cloud, database rules and build machines.", "Nothing to do"),
    outsideItem("cloud", "Cloud account", "What is open in your account at Amazon, Google or Microsoft: storage everybody can read, databases on the internet, accounts that may do everything.", x, d),
    outsideItem("server", "Server", "What a server of yours looks like from the inside: old programs with known holes, databases that listen to everybody, and how one can sign in.", x, d),
    { key: "Report", title: "Report", body: () => panel("Report", "For a customer, your boss or an auditor: what was found, set against OWASP, SOC 2 and ISO 27001. Passwords are never in it.", reportPanel()) }];
}

export function drawSafety(d) {
  const c = d.log.check, web = !!link;
  const pref = (k, label, note, off) => box(d.prefs[k], label, note, (on) => rp("/prefs", { ...d.prefs, [k]: on }), off);
  const can = d.runs.agents.length, rows = once(d.log.rows);
  const group = (name, ...l) => [name, l.filter(Boolean).map((e) => { const t = e.querySelector("h2").textContent; return { key: t, title: t, body: () => e }; })];
  panes("safety", [
    demo ? ["", []] : ["Your project", [...dangerItems(d), { key: "Leaks", title: "Leaks", tone: L[S.repo.id]?.sure.length ? "bad" : "", body: () => panel("Leaks", "Passwords and keys in your files and in everything you ever committed. Nothing leaves this computer for it.", leaksPanel()) }]],
    group("AI tools",
      panel("What AI tools may do", "Reading is always allowed. Releasing and sending code away always ask you first.", rulesTable(d)),
      panel("What the checks may do", `Checks of ${S.repo.name} run in a closed container. They see the project, can download packages, and nothing else.`,
        d.trust.asks.length ? h("div.box.asks", h("p", "revlock.toml asks for more:"), h("ul.plain", d.trust.asks.map((a) => h("li", a.words))), h("div.acts", h("button.btn.ask", { onclick: () => attempt(reload(() => allow(d.trust.asks.map((a) => a.what)))) }, "Look and decide"))) : null,
        d.trust.given.map((g) => item(g.words, "Allowed " + since(g.since), act("Take back", reload(() => rp("/trust/withdraw", { what: [g.what] })), ".lnk"))),
        !d.trust.asks.length && !d.trust.given.length && h("p.none", "Nothing more was asked for.")),
      d.gh.name && panel("The same on GitHub", `Issues and their comments are kept the same here and on ${d.gh.name}.`,
        pref("github", "Keep both sides the same", "What is new there comes here. What you do here from now on appears there under your name: new issues, comments, changed titles and texts, open or done. Code never goes along, and nothing an AI writes does.", false),
        d.prefs.github && (d.gh.error ? h("p.warn", d.gh.error) : h("p.none.dim", d.gh.at ? `Last looked ${since(new Date(d.gh.at * 1000).toISOString())}.` : "The first round is on its way."))),
      panel("Agents that start by themselves", "Off until you turn it on. Their work still waits for your review.",
        pref("autofix", "Give new crashes to an agent", can ? `It looks for the cause in its own copy of the project. At most 5 a day, and up to $${d.runs.budget_usd} each.` : "Needs Claude Code or Codex on this computer, on macOS or Linux.", !can && !d.prefs.autofix),
        pref("relay", "Let another AI go on when one runs out", can > 1 ? "When a tool hits its usage limit, the next one continues in the same place and knows what was done and what did not work." : "Needs two AI tools on this computer, for example Claude Code and Codex. Until then you can go on with the same tool later.", can < 2 && !d.prefs.relay),
        pref("structure", "Nothing goes in that is there already", "Revlock compares every new function with those in the project. A second version of the same one goes back to whoever wrote it, with the place of the first. You can still let it in.", false),
        pref("second", "Nothing goes in before a second AI has looked", can ? `An AI that did not write the work looks for mistakes and proves your points. Up to 3 times for one piece of work, and up to $2 each. You can still add something yourself.` : "Needs Claude Code or Codex on this computer, on macOS or Linux.", !can && !d.prefs.second))),
    group("You",
      panel("Prove that it is you", "Nobody can approve a release with stolen access alone.",
        d.keys.ask_here && item("On this computer", "Touch ID or your password"),
        d.keys.keys.map((k) => item(k.name, "Passkey, added " + since(k.created_at), sure("Remove", reload(() => api("/passkeys/drop", { id: k.id })), ".lnk"))),
        !d.keys.ask_here && !d.keys.keys.length && h("p.warn", "Nothing proves it yet: this computer cannot ask, and there is no passkey."),
        web ? [h("p.none.dim", "A passkey lets this device approve with a fingerprint, a face or its code. You confirm adding it once on your computer."), h("div.acts", act("Add this device", reload(keyOn)))] : d.keys.server && h("p.none.dim", "To approve from your phone, open Safety there and add it.")),
      panel("Messages to you", "The text is encrypted for your device.",
        d.push.can_here && box(d.push.here, "Show them on this computer", "In the corner of the screen where Revlock runs.", (on) => api("/push/here", { on })),
        d.push.devices.map((p) => item(p.name, null, sure("Remove", reload(() => api("/push/drop", { id: p.id })), ".lnk"))),
        web && !canPush() && phone && !installed ? h("p.none", "On an iPhone or iPad, first press Share and then Add to Home Screen. Open Revlock from there, connect it, and come back to this page.")
          : web ? h("div.acts", canPush() && act("Send them to this device", reload(pushOn)), (d.push.devices.length || d.push.here) && act("Send a test", () => api("/push/test", {}).then(() => toast("Sent")), ".lnk")) : d.keys.server && h("p.none.dim", "For your phone, open the app there and turn them on under Safety."),
        calmRow(d)),
      panel("Slack and Discord", "The same messages in a channel of your team. They hold titles, never code.", slackRow(d)),
      panel("People and their rights", "An admin may change rights and end access. A member works on everything. Somebody you invite only to look can change nothing.", d.people.length ? d.people.map(personRow(d)) : h("p.none.dim", "Nobody else is here yet. Invite people on the Team screen."))),
    group("What happened",
      panel("Which AI does what best", `Counted from finished work in ${S.repo.name}. When you open an issue, Revlock says who fits it.`, scoreTable(d.scores)),
      panel("Log", "Every step of an AI tool and every decision of yours, in order.",
        h("p." + (c.ok ? "none" : "bad"), { role: "status" }, c.ok ? `${plural(c.rows, "entry", "entries")}, none changed or removed since.` : `The log was changed outside Revlock${c.bad ? " at entry " + c.bad : ""}. ${c.why ?? ""}`),
        h("div.log", rows.slice(0, P.all ? 200 : 14).map(logRow)), !P.all && rows.length > 14 && h("button.btn.lnk", { onclick: () => { P.all = true; drawSafety(d); } }, "Show more")))]);
}

// --- agents at work ---

/** Text from an AI tool with its light markup: headings, bold, code and lists. Only text and nodes, never HTML. */
export const span = (s) => s.split(/(\*\*[^*\n]+\*\*|`[^`\n]+`)/).map((x) => (/^\*\*.+\*\*$/.test(x) ? h("b", x.slice(2, -2)) : /^`.+`$/.test(x) ? h("span.mono", x.slice(1, -1)) : x));
/** Long text shows its beginning. The rest is one press away, and short text has no button at all. */
export function fold(...k) {
  const box = h("div.fb", k), b = h("button.btn.lnk", { hidden: true, onclick: () => { const all = el.classList.toggle("all"); b.textContent = all ? "Show less" : "Show all"; } }, "Show all"), el = h("div.fold", box, b);
  const see = new ResizeObserver(() => { if (!el.isConnected) return see.disconnect(); if (!el.classList.contains("all")) { const cut = box.scrollHeight > box.clientHeight + 6; b.hidden = !cut; el.classList.toggle("cut", cut); } });
  see.observe(box);
  return el;
}
export const md = (t) => verbatim(() => marked(t));
function marked(t) {
  const out = []; let ul, pre, p, tb;
  for (const l of t.split("\n")) {
    if (/^\s*```/.test(l)) { pre = pre ? null : (out.push(h("pre.snip")), out.at(-1)); ul = p = null; continue; }
    if (pre) { pre.append(l + "\n"); continue; }
    if (/^\s*\|.*\|\s*$/.test(l)) { const c = l.trim().replace(/^\||\|$/g, "").split(/(?<!\\)\|/).map((x) => x.trim().replace(/\\\|/g, "|")); if (!tb) tb = h("table"), out.push(h("div.grid1", tb)), tb.append(h("tr", c.map((x) => h("th", span(x))))); else if (!c.every((x) => /^:?-+:?$/.test(x))) tb.append(h("tr", c.map((x) => h("td", span(x))))); ul = p = null; continue; }
    tb = null;
    const li = /^\s*(?:[-*]|\d+\.)\s+(.*)/.exec(l), hd = /^#+\s+(.*)/.exec(l);
    if (li) { if (!ul) out.push((ul = h("ul.plain"))); ul.append(h("li", span(li[1].replace(/^\[ \] /, "☐ ").replace(/^\[[xX]\] /, "☑ ")))); p = null; }
    else if (hd) out.push(h("p", h("b", hd[1]))), (ul = p = null);
    else if (!l.trim()) p = null, ul = null;
    else if (p) p.append(" ", ...span(l));
    else out.push((p = h("p", span(l)))), (ul = null);
  }
  return h("div.md", out);
}

export const runWords = { running: "working", done: "done", failed: "failed", stopped: "stopped" };
const money = (x) => (x >= 0.01 ? "$" + x.toFixed(2) : x > 0 ? "under $0.01" : "");
const many = (n) => (n > 999999 ? (n / 1e6).toFixed(1) + "M" : n > 999 ? Math.round(n / 1000) + "k" : String(n));
const took = (a) => { const s = (a.finished_at || Date.now() / 1000) - a.started_at; return s < 60 ? Math.round(s) + "s" : Math.round(s / 60) + " min"; };
export const runRow = (a) => [a.state === "running" ? h("span.pulse", { role: "img", "aria-label": "working" }) : null, h("span.t.ell", { title: a.title }, a.issue ? h("span.faint", a.issue + " ") : null, a.role === "check" ? "Second look: " : a.role === "plan" ? "Plan: " : a.role === "ask" ? "Question: " : "", a.title), a.state === "running" ? h("span.faint", took(a)) : [st(a.state, true), h("span.faint", ago(a.started_at))]];
const lineEl = (l) => { const [w, ...t] = l.text.split(" "); return h("li." + l.kind, h("span.ell2", l.kind === "did" && /^[a-z]+_[a-z_]+$/.test(w) ? [toolName(w), t.length ? ": " : "", t.join(" ")] : l.kind === "said" ? md(l.text) : l.text)); };
export async function runPane(x) {
  const { run: a, lines, lane } = await rp("/agent-runs/" + x.id), on = a.state === "running", who = agentName(a.agent), look = a.role === "check", ask = a.role === "ask";
  if (on) {
    const t = setInterval(() => { const e = document.querySelector("#runtime"); if (document.querySelector("#runlog")?.dataset.id !== a.id) return clearInterval(t); e.textContent = took(a); }, 1000);
  }
  return h("div.pad", h("h1", a.title), h("p.dim", `${who} ${on ? (look ? "is looking at this and cannot change it" : ask ? "is reading the project to answer this and cannot change it" : "is working on this") : { done: look ? "looked at this" : ask ? "answered this" : "finished this", stopped: "was stopped", failed: "did not manage this", limit: "ran out of its usage limit. The work so far is kept", waiting: "asked you something and goes on when you answer" }[a.state] ?? a.state}. ${{ crash: "It started on its own after a crash.", relay: "It took over when another tool ran out.", check: "It corrects what the second AI found.", auto: "It started because you want a second AI to look at all work.", answer: "It went on after your answer.", job: "A job that comes back started it.", goal: "It is part of a goal." }[a.by] ?? (ask ? "You asked." : "You gave it the task.")}`),
    h("div.meta", st(a.state), h("span", { id: "runtime" }, took(a)), a.cost_usd > 0 && h("span", { title: "What the tool itself reported. With a subscription you do not pay it on top." }, "Worth " + money(a.cost_usd)), a.tokens_in + a.tokens_out > 0 && h("span", `${many(a.tokens_in)} tokens read, ${many(a.tokens_out)} written`), h("span.mono.ell", a.branch)),
    h("div.acts", on && act("Stop it", async () => { await rp(`/agent-runs/${a.id}/stop`, {}); toast("Stopped. What it did so far stays on its branch."); }, ".dan"), a.issue && h("button.btn", { onclick: () => jump("issues", a.issue) }, "Open " + a.issue), a.commits?.length ? h("button.btn", { onclick: () => go("code") }, `See ${plural(a.commits.length, "commit")}`) : null, !on && nextSteps(lane, true), ask && h("button.btn", { onclick: () => askProject() }, "All questions")),
    !on && baton(lane), (look ? lane?.review?.run === a.id : !on) && proofCard(lane), !on && !look && lane && lookBack(lane),
    a.summary && !(look && lane?.review?.run === a.id) && [h("h2", a.state === "failed" ? "Why it stopped" : "What it says"), md(a.summary)],
    h("h2", "Step by step"), h("ol.runlog", { id: "runlog", "data-id": a.id }, lines.map(lineEl)));
}
export function runLine(d) {
  const o = document.querySelector("#runlog"), r = right();
  if (o?.dataset.id !== d.id) return;
  const stick = r.scrollHeight - r.scrollTop - r.clientHeight < 80;
  o.append(lineEl(d));
  if (stick) r.scrollTop = r.scrollHeight;
}
/** The button that gives an issue to an agent on this computer. */
export function giveButton(o) {
  if (demo || o.state === "done") return null;
  const slot = h("span.slot");
  rp("/agent-runs").then((d) => {
    const on = d.runs.find((a) => a.issue === o.id && a.state === "running");
    if (on) return slot.append(h("button.btn", { onclick: () => jump("agents", on.id) }, h("span.pulse"), " An agent is on it"));
    const give = async (a) => { const r = await rp(`/issues/${o.id}/agent`, { agent: a.id }); toast(`${a.title} started. It works in its own copy of the project.`); await refresh(); await jump("agents", r.id); };
    known(d.agents);
    slot.append(...d.agents.slice(0, 3).map((a) => act("Give to " + a.title, () => give(a))));
    if (d.agents.length > 3) slot.append(h("select.in", { "aria-label": "Give to another", onchange: (e) => { const a = d.agents.find((x) => x.id === e.target.value); if (a) attempt(() => give(a)); } }, h("option", { value: "" }, "Give to another"), d.agents.slice(3).map((a) => h("option", { value: a.id }, a.title))));
    if (d.agents.length && !o.branch) slot.append(act("Let several try", () => raceSheet(o, d.agents)));
  }, () => {});
  return slot;
}
/** Why a commit exists: the task, the agent and the change it came with. */
export function whyBox(sha) {
  const b = h("div.whybox", { hidden: true });
  rp("/why/" + sha).then((a) => {
    if (!a) return;
    b.append(h("h2", "Why this exists"), h("dl.facts",
      a.issue && [h("dt", "Task"), h("dd", h("button.txt", { onclick: () => jump("issues", a.issue) }, `${a.issue} ${a.title}`))],
      h("dt", "Written by"), h("dd", h("button.txt", { onclick: () => jump("agents", a.id) }, a.agent), a.cost_usd ? `, work worth ${money(a.cost_usd)}` : ""),
      h("dt", "Started by"), h("dd", a.by === "crash" ? "a crash of the live product" : "a person")));
    b.hidden = false;
  }, () => {});
  return b;
}
