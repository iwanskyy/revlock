// AI tools working together: one goes on where another stopped, one looks at what another made, and all ask the same person.
import { h, S, rp, api, act, toast, load, go, jump, refresh, demo, inProject } from "./app.js";
import { sheet, md, fold, span } from "./safety.js";
import { film } from "./routines.js";
import { plural } from "./choose.js";

const names = { "claude-code": "Claude Code", codex: "Codex" };
export const agentName = (a) => names[a] ?? a;
/** Keeps the names of the tools the daemon knows, so that they read well everywhere. */
export const known = (list) => { for (const a of list ?? []) names[a.id] = a.title; return list; };
const list = (l) => (l.length < 2 ? l.join("") : l.slice(0, -1).join(", ") + " and " + l.at(-1));

/** Adds finished work to the main code. If no second AI found it good, the person can still decide to. */
export async function addToMain(path) {
  const did = async () => { toast("Added to main"); await Promise.all([refresh(), load(true)]); };
  try { await api(path, {}); } catch (e) {
    if (!e.anyway) throw e;
    if (!(await sheet("Add it anyway?", h("p", e.data ? `This waits for you, because ${e.message}. Keep a copy of the database first. Your decision is kept in the log.` : `You asked that a second AI looks at work before it goes in. Here ${e.message}. Your decision is kept in the log.`), "Add it anyway", () => api(path, { anyway: true }), ".ask"))) return;
  }
  await did();
}

/** Buttons with ready answers. One press answers, and the agent goes on. */
export function answers(n, repo = S.repo.id) {
  const send = (answer) => async () => { await api(`/repos/${repo}/asks/${n.id}`, { answer }); toast("Answered. It is kept as a decision, so nobody asks again."); await load(true); };
  return h("div.answers", (n.options ?? []).map((o) => act(o, send(o), o === n.pick ? ".ask" : "")), h("button.btn.lnk", { onclick: () => {
    const t = h("textarea", { "aria-label": "Your answer", placeholder: "Say it in your own words" });
    sheet(n.title, h("div.form", t), "Send", () => send(t.value)());
  } }, "Something else"), n.pick && h("span.dim", `It would take “${n.pick}”.`));
}

const pointText = { works: ["ok", "Works"], broken: ["bad", "Does not work"], look: ["warn", "Look for yourself"], unsure: ["dim", "Not proven"] };
const stepText = (s) => ({ see: `See “${s.text}”`, click: `Press “${s.on}”`, type: `Type “${s.text}” into “${s.on}”` })[s.do] ?? "Wait";
function point(p) {
  const [tone, text] = pointText[p.state] ?? pointText.unsure, pic = p.shot && h("div.shot", h("span.dim", "Loading the picture")), did = p.film && h("ol.did", p.steps.map((s) => h("li", stepText(s)))), mov = p.film && h("div", h("p.dim", "Revlock did this in a browser of its own:"), did, film(p.film, () => { did.remove(); pic?.remove(); }));
  const see = () => pic && rp("/shots/" + p.shot).then((x) => pic.replaceChildren(h("a", { href: "data:image/png;base64," + x.png, download: "proof.png" }, h("img", { src: "data:image/png;base64," + x.png, alt: "The page " + p.page + " with this change" }))), (e) => pic.replaceChildren(h("span.dim", e.message)));
  // What works needs one line. What does not is open at once.
  const more = [p.how && h("p.dim", span(p.how)), mov, pic, p.run && h("pre.snip", p.run), p.out && h("pre.snip" + (p.state === "broken" ? ".bad" : ".dim"), p.out)].filter(Boolean), quiet = p.state === "works";
  const d = more.length ? h("details", { open: !quiet }, h("summary", mov ? "See the proof and the film" : pic ? "See the proof and the picture" : "See the proof"), more) : null;
  if (d && pic) quiet ? d.addEventListener("toggle", inProject(see), { once: true }) : see();
  return h("li", h("div.pt", h("span.t", span(p.text)), h("span.s." + tone, text)), d);
}

/** What the second AI said, and the proof for each point. */
export function proofCard(l, wanted) {
  const v = l?.review;
  if (!v) return wanted?.length ? h("section.proof", h("h2", "What must work"), h("ul.plain", wanted.map((p) => h("li", span(p)))), h("p.dim", "Nothing is proven yet. That happens when a second AI looks at the finished work.")) : null;
  const done = v.points.filter((p) => p.state === "works").length;
  return h("section.proof", h("h2", v.stale ? "What the second AI said about an older version" : "What the second AI said"),
    v.stale && h("p.warn", "The work changed since then, so this no longer counts."),
    h("p", h("span.s." + ({ ok: "ok", problems: "bad" }[v.verdict] ?? "warn"), { ok: "Nothing wrong found", problems: "Found problems", unsure: "Could not judge it" }[v.verdict]), h("span.dim", `. By ${agentName(v.by)}${v.same ? ", in a new session, not another tool." : "."}`)),
    v.summary && fold(md(v.summary)),
    v.findings.length ? h("ul.finds", v.findings.map((f) => h("li", f.file && h("div.mono.faint", f.file + (f.line ? ":" + f.line : "")), span(f.problem)))) : null,
    v.points.length ? [h("h3", `${done} of ${v.points.length} points proven`), h("p.dim", "Revlock tried each one itself in a clean container. It does not rely on what an AI says."), h("ol.points", v.points.map(point))] : null);
}

/** What can be done next with a piece of work: go on with it, or have it looked at. */
export function nextSteps(l, busy) {
  if (demo || !l || ["landed", "dropped"].includes(l.state)) return null;
  const slot = h("span.slot"), start = (agent, role, say) => async () => { const r = await rp(`/lanes/${l.id}/agent`, { agent, role }); toast(say); await refresh(); await jump("agents", r.id); };
  rp("/agent-runs").then((d) => {
    const on = d.runs.find((a) => a.lane === l.id && a.state === "running");
    if (on) return busy ? null : slot.append(h("button.btn", { onclick: () => jump("agents", on.id) }, h("span.pulse"), " An agent is on it"));
    if (!l.local) return;
    const bad = l.review && !l.review.stale && l.review.verdict === "problems";
    if (l.state === "ready" && !bad) {
      const judges = d.agents.filter((a) => a.full), others = judges.filter((a) => a.id !== l.agent), who = others.length ? others : judges;
      slot.append(...who.map((a) => act(others.length ? `Let ${a.title} look at it` : `Let ${a.title} look at it in a new session`, start(a.id, "check", `${a.title} is looking at it. It cannot change anything.`), l.review && !l.review.stale ? "" : ".pri")));
    }
    if (l.state !== "ready" || bad) slot.append(...d.agents.map((a) => act(bad ? `Let ${a.title} correct it` : `Go on with ${a.title}`, start(a.id, "", `${a.title} goes on where the work stopped.`))));
  }, () => {});
  return slot;
}

/** What the one before left. */
export const baton = (l) => { const b = l?.baton; if (!b) return null;
  const why = { limit: "ran out of its usage limit", question: "stopped to ask you", stopped: "was stopped", failed: "ended with an error", handover: "handed this over" }[b.why] ?? "stopped";
  return h("section.proof", h("h2", "Where it stopped"), h("p", `${agentName(b.from)} ${why}. Whoever goes on gets all of this.`),
    b.done && [h("h3", "Done"), fold(md(b.done))], b.left && [h("h3", "Still to do"), md(b.left)], b.tried?.length ? [h("h3", "Tried, did not work"), h("ul.plain", b.tried.map((t) => h("li", t)))] : null);
};

/** What must work before an issue counts as solved, one point per line. */
export function pointsBox(o) {
  const now = (o.points ?? "").split("\n").filter(Boolean), slot = h("section.proof");
  const show = () => slot.replaceChildren(h("h2", "What must work"), now.length ? h("ul.plain", now.map((p) => h("li", span(p)))) : h("p.dim", "Say in plain words what must work at the end. A second AI finds a way to try each point, and Revlock runs it."),
    ...(o.points_by === "agent" && now.length ? [h("p.dim", "An AI tool wrote these. Read them: they decide what is proven.")] : []), o.state !== "done" ? h("button.btn", { onclick: edit }, now.length ? "Change" : "Write down points") : "");
  const edit = () => {
    const t = h("textarea", { rows: 5, "aria-label": "What must work, one point per line", placeholder: "One point per line, for example:\nAn empty cart shows a message\nThe total includes tax" });
    t.value = now.join("\n");
    slot.replaceChildren(h("h2", "What must work"), h("div.form", t, h("div.acts", act("Save", async () => { await rp("/issues/" + o.id, { points: t.value.split("\n") }); await load(); }, ".pri"), h("button.btn", { onclick: show }, "Cancel"))));
    t.focus();
  };
  show();
  return slot;
}

/** Who should get this issue, going by what happened in this project. */
export function advice(o) {
  const p = h("p.dim.advice", { hidden: true });
  if (!demo && o.state !== "done") rp("/scores?issue=" + encodeURIComponent(o.id)).then((s) => { p.textContent = s.advice && s.all.length > 1 ? `${agentName(s.advice.agent)} fits best. ${s.advice.why}` : ""; p.hidden = !p.textContent; }, () => {});
  return p;
}

const each = (x, n) => (n ? x / n : 0);
const held = (t) => (t?.n ? h("p.dim", `Forecasts so far: ${t.held} of ${t.n} pieces of work stayed within the cost Revlock named before they started.`) : null);
/** What became of the work of each AI tool here. */
export function scoreTable(s) {
  if (!s?.all.length) return h("p.none", "Nothing yet. Once an AI tool has finished some work here, you see how much of it was right the first time.");
  return h("div.scores", { role: "table", "aria-label": "Results of each AI tool" }, h("div.sc.hd", { role: "row" }, ["Tool", "Went in", "Right first time", "Time each", "Worth each"].map((t) => h("span", { role: "columnheader" }, t))),
    s.all.map((a) => h("div.sc", { role: "row" }, h("span.t", { role: "cell" }, agentName(a.agent)), h("span", { role: "cell", "data-n": "Went in" }, `${a.landed} of ${a.given}`), h("span", { role: "cell", "data-n": "Right first time" }, a.given ? `${a.clean} of ${a.given}` : "–"),
      h("span", { role: "cell", "data-n": "Time each" }, a.timed ? `${Math.max(1, Math.round(each(a.minutes, a.timed)))} min` : "–"), h("span", { role: "cell", "data-n": "Worth each" }, a.costed ? "$" + each(a.cost_usd, a.costed).toFixed(2) : "–"), a.limits ? h("span.wide.faint", { role: "cell" }, `Ran out of its limit ${plural(a.limits, "time")}.`) : null)), held(s.foretold));
}

/** A warning that somebody changes something this work relies on. */
export const contractNote = (o) => h("div.note", h("div.warn", `${o.who} is changing something this uses`), (o.uses ?? []).slice(0, 6).map((u) => h("div.use", h("div.mono", u.was), h("div.mono" + (u.now ? "" : ".bad"), u.now ? "→ " + u.now : "→ gone"), h("div.dim", "Used in ", h("span.mono", list(u.at))))));

const raceWords = { working: "working", queued: "waiting for the check", checking: "being checked", ready: "ready", failed: "did not pass", landed: "in the main code" };
/** Two answers to one issue, beside each other. Taking one adds it to the main code and drops the other. */
export function raceBox(o) {
  const slot = h("section.proof");
  if (demo) return null;
  Promise.all([rp("/lanes"), rp("/agent-runs")]).then(async ([all, d]) => {
    known(d.agents);
    const two = all.filter((l) => l.race && l.issue === o.id && l.state !== "dropped");
    if (!two.length) return;
    const cards = await Promise.all(two.map(async (l) => {
      const diff = l.pr ? (await rp("/prs/" + l.pr)).diff : "", count = (re) => (diff.match(re) ?? []).length;
      const cost = d.runs.filter((a) => a.lane === l.id).reduce((n, a) => n + (a.cost_usd || 0), 0);
      const take = async () => {
        await addToMain(`/repos/${S.repo.id}/lanes/${l.id}/land`);
        const now = await rp("/lanes");
        if (now.find((x) => x.id === l.id)?.state !== "landed") return;
        for (const x of two) if (x.id !== l.id && x.state !== "landed") await rp(`/lanes/${x.id}/drop`, {});
        await load(true);
      };
      return h("div.box", h("b", agentName(l.agent)), h("p.dim", raceWords[l.state] ?? l.state),
        diff && h("p", h("span.ok", "+" + count(/^\+(?!\+\+ )/gm)), " ", h("span.bad", "-" + count(/^-(?!-- )/gm)), " ", h("span.faint", plural((l.files ?? []).length, "file"))),
        cost ? h("p.faint", `work worth $${cost.toFixed(2)}`) : null, proofCard(l),
        h("div.acts", l.pr && h("button.btn", { onclick: () => jump("code", l.pr) }, "Read the change"), l.state === "ready" && act("Take this one", take, ".pri")));
    }));
    slot.append(h("h2", "Two answers"), h("p.dim", "Neither goes in by itself. Read both and take one."), h("div.race", cards));
  }).catch(() => {});
  return slot;
}

/** A number of workers for each installed tool. `value` gives the list back, a tool once for each. */
function crew(agents, first) {
  const picks = known(agents).map((a, i) => [a, h("select.in", { "aria-label": a.title }, Array.from({ length: 11 }, (_, n) => h("option", { value: n, selected: n === (i < first ? 1 : 0) }, String(n))))]);
  return { el: h("div.crew", picks.map(([a, s]) => h("label", h("span", a.title), s))), value: () => picks.flatMap(([a, s]) => Array(Number(s.value)).fill(a.id)) };
}
/** The same issue for several at once. */
export async function raceSheet(o, agents) {
  const c = crew(agents, 2);
  await sheet("Several answers to one issue", h("div", h("p.dim", "Each works in its own copy and you take the best. Each one costs."), c.el), "Start", async () => {
    await rp(`/issues/${o.id}/race`, { agents: c.value() });
    toast("Started. Each works in its own copy.");
    await refresh();
    await load(true);
  });
}
/** A swarm: many agents working through the list of issues. Says how it goes, or lets one be started. */
export async function swarmSheet() {
  const [d, s, issues] = await Promise.all([rp("/agent-runs"), rp("/swarm"), rp("/issues")]);
  known(d.agents);
  const title = (id) => issues.find((x) => x.id === id)?.title ?? id, waiting = issues.filter((x) => x.state === "todo").length;
  const x = s.swarm;
  if (x && (x.workers.some((w) => w.run) || x.queue.length)) {
    const body = h("div", h("p", `Waiting: ${x.queue.length}. Done: ${x.done.length}.`), h("ul.plain", x.workers.map((w) => h("li", h("b", agentName(w.agent)), " ", h("span.own", w.issue ? title(w.issue) : "—")))), x.note && h("p.warn", x.note), h("p.dim", "Stopping ends the agents at work. What they did stays in their lanes, and the next swarm goes on with it."));
    return sheet("The swarm", body, "Stop the swarm", async () => { await rp("/swarm/stop", {}); toast("The swarm is stopped."); await refresh(); await load(true); }, "");
  }
  if (!d.agents.length) return sheet("The swarm", h("p", "No AI tool is installed on this computer."), "Close", async () => {});
  const c = crew(d.agents, 2);
  const body = h("div", h("p.dim", "Each agent takes the next issue whose files nobody else is in, knows what the others do, and then takes the next one. Nothing goes in by itself unless you switched that on."),
    x?.done.length ? h("p", `Last time done: ${x.done.length}.`) : null, x?.note && h("p.warn", x.note), c.el, h("p.faint", `Issues under To do: ${waiting}. Each may cost up to $${s.each}. At once: ${s.most}.`), s.begun ? h("p", `Interrupted, to be gone on with first: ${s.begun}.`) : null);
  return sheet("Start a swarm", body, "Start the swarm", async () => { await rp("/swarm", { agents: c.value() }); toast("The swarm is at work."); await refresh(); await load(true); });
}
