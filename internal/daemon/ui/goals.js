// Goals: the person says what they want, reads the plan, sets a limit, and Revlock keeps watch over the agents until it is done.
import { h, S, rp, api, act, toast, load, go, since, projectState } from "./app.js";
import { t as said } from "./lang.js";
import { sheet } from "./safety.js";
import { agentName, addToMain } from "./relay.js";
import { goalForecast } from "./routines.js";
import { plural } from "./choose.js";
import { panes, pick } from "./panes.js";

const D = projectState(() => ({ text: "", agent: "", of: {} })); // drafts stay with their project
/** Puts words into the field for a new goal, for the next time it is opened. */
export const startGoal = (text) => (D.text = text);
export const loadGoals = () => rp("/goals");

const words = {
  waits: ["dim", "Waits"], next: ["dim", "Next"], working: ["", "Being worked on"], asked: ["warn", "Waits for your answer"], checking: ["", "Being tested"], look: ["dim", "Waits for a second look"], looking: ["", "A second AI looks at it"],
  ready: ["warn", "Proven, not added yet"], landed: ["ok", "Done"], again: ["dim", "Goes on soon"], stuck: ["bad", "Stands still"], held: ["warn", "You stopped it"],
};
const moving = ["working", "checking", "looking"];
const post = (g, what, body = {}) => rp(`/goals/${g.id}/${what}`, body);
const redo = async () => { await load(true); };
const lane = (id) => { S.sel.team = "lane:" + id; return go("team"); };

export function goalsNow(d) {
  const open = d.goals.filter((g) => !["done", "stopped"].includes(g.state)), on = d.goals.reduce((n, g) => n + (g.state === "running" ? g.tasks.filter((t) => moving.includes(t.state)).length : 0), 0);
  return open.length ? `${plural(open.length, "goal")} open` + (on ? `, ${plural(on, "task")} in progress.` : ". No agent is working on them right now.") : "No goal is open.";
}

function newGoal(d) {
  const can = d.agents.length, t = h("textarea", { rows: 3, "aria-label": "What do you want to have at the end?", placeholder: "For example: Customers can pay by invoice and get a reminder after 14 days", oninput: () => (D.text = t.value) });
  t.value = D.text;
  const who = can > 1 && h("select.in", { "aria-label": "Who makes the plan", onchange: () => (D.agent = who.value) }, d.agents.map((a) => h("option", { value: a.id, selected: a.id === D.agent }, a.title)));
  return h("section.panel.newgoal", h("header", h("h2", "What do you want to have at the end?")),
    h("p.what", "Say it in your own words. An agent reads the project and proposes a plan. Nothing in your project changes, and no work starts before you have read the plan."),
    can ? h("div.form", t, h("div.acts", act("Make a plan", async () => {
      const [title, ...rest] = D.text.trim().split("\n");
      if (!title) return toast("Write down what you want first", true);
      const g = await rp("/goals", { title, body: rest.join("\n"), agent: D.agent });
      D.text = "";
      if (g?.id) pick("goals", "g" + g.id);
      toast("An agent is making the plan. It takes a few minutes.");
      await redo();
    }, ".pri"), who, h("span.dim", "Making the plan is worth up to $2 of your AI tool's use."))) : h("p.none", "This needs Claude Code or Codex on the computer where Revlock runs, on macOS or Linux."));
}

const taskText = (t, g) => h("details", h("summary", "What exactly"), t.body && h("p.prose", t.body), h("h3", "What must work at the end"), h("ul.plain", t.points.map((p) => h("li", p))),
  t.after?.length ? h("p.dim", "Starts after: " + t.after.map((n) => g.tasks[n - 1]?.title).filter(Boolean).join(", ") + ".") : null, t.files?.length ? h("p.faint.mono", t.files.join(", ")) : null);

/** A plan that waits: which tasks, how much, and whether to ask before each one goes in. */
function planCard(g, d) {
  const s = (D.of[g.id] ??= { skip: [], budget: Math.max(5, g.tasks.length * 5), land: false });
  const again = act("Make another plan", async () => { await post(g, "plan", { agent: D.agent }); delete D.of[g.id]; await redo(); });
  const away = act("Throw it away", async () => { await post(g, "stop"); await redo(); }, ".dan");
  if (!g.tasks.length) return [h("p.warn", g.why || "No plan came out of it."), h("div.acts", again, away)];
  const go_ = act("", async () => {
    const n = g.tasks.length - s.skip.length;
    if (!n) return toast("Leave at least one task in", true);
    await post(g, "start", { budget: Number(s.budget), land: s.land, skip: s.skip });
    delete D.of[g.id];
    toast(`Started. ${plural(n, "task")} will be done in order, you see each one here.`);
    await redo();
  }, ".ask");
  const label = () => (go_.textContent = said(`Start, up to $${s.budget || 0}`));
  const limit = h("input.in", { type: "number", min: 1, max: 1000, step: 1, value: s.budget, "aria-label": "Limit in dollars", oninput: () => { s.budget = limit.value; label(); } });
  const way = (v, t, x) => { const b = h("input", { type: "radio", name: "land" + g.id, onchange: () => (s.land = v) }); b.checked = s.land === v; return h("label.opt", b, h("span", h("span.t", t), h("span.dim", x))); };
  label();
  const fc = goalForecast(g, () => s.skip);
  return [g.notes && h("p.prose.dim", g.notes), h("div.planned", h("div", h("h3", "Take the tick away from what you do not want."), h("ol.tasks", g.tasks.map((t, i) => {
      const b = h("input", { type: "checkbox", "aria-label": "Do this: " + t.title, onchange: () => { s.skip = b.checked ? s.skip.filter((n) => n !== i + 1) : [...s.skip, i + 1]; fc.again(); } });
      b.checked = !s.skip.includes(i + 1);
      return h("li", b, h("div", h("div.t", t.title), taskText(t, g)));
    }))), h("div",
    h("h3", "What to expect"), fc,
    h("h3", "When a task is proven"), way(false, "Ask me before it goes in", "You press Add to main for each task. What builds on it waits until then."), way(true, "Add it to the main code by itself", "Only after its test passed and a second AI found nothing wrong. Nothing goes live because of it."),
    h("h3", "Limit"), h("div.limit", h("span", "$"), limit, h("span.dim", "At this point everything stops and asks you. With a subscription no money is taken: it is what the work would cost, so agents cannot use up your whole limit.")),
    h("div.acts", go_, again, away)))];
}

function taskRow(t, i, g) {
  const [tone, text] = words[t.state] ?? ["dim", ""], open = t.lane ? h("button.btn", { onclick: () => lane(t.lane) }, "Open") : null, on = !["done", "stopped"].includes(g.state);
  return h("li", h("span.n", { "aria-hidden": "true" }, moving.includes(t.state) ? h("i.pulse") : t.state === "landed" ? "✓" : i + 1), h("div",
    h("div.t", t.title), h("div", h("span.s." + (tone || "t"), text), h("span.dim", [t.agent && t.state !== "landed" && agentName(t.agent), t.tries > 1 && `try ${t.tries}`, t.cost_usd ? "$" + t.cost_usd.toFixed(2) : ""].filter(Boolean).map((x) => ", " + x).join(""))),
    t.why && !["landed", "working"].includes(t.state) && h("div.dim", t.why), taskText(t, g),
    on && ["ready", "stuck", "held", "asked"].includes(t.state) ? h("div.acts", t.state === "ready" && act("Add to main", () => addToMain(`/repos/${S.repo.id}/lanes/${t.lane}/land`), ".ask"), open,
      ["stuck", "held"].includes(t.state) && act("It is done, go on", async () => { if (await sheet("Count this task as done?", h("p", "Revlock has no proof for it. What waits for it will start."), "Count it as done", () => post(g, "done", { task: i + 1 }))) await redo(); }, ".lnk")) : null));
}

function goalCard(g, d) {
  const n = g.tasks.filter((t) => t.state === "landed").length, all = g.tasks.length, head = (say, tone) => h("header", h("h2", g.title), h("span.g"), h("span.s." + (tone || "dim"), say));
  if (g.state === "planning") return h("section.panel.goal", head("Making a plan"), g.body && h("p.prose.dim", g.body), h("p", h("i.pulse"), " An agent reads the project and splits the goal into tasks."), h("div.acts", h("button.btn", { onclick: () => go("agents") }, "Watch it"), act("Give up", async () => { await post(g, "stop"); await redo(); }, ".dan")));
  if (g.state === "plan") return h("section.panel.goal", head("Waits for you", "warn"), g.body && h("p.prose.dim", g.body), planCard(g, d));
  const used = g.budget_usd ? Math.min(100, (g.spent_usd / g.budget_usd) * 100) : 0, s = (D.of[g.id] ??= { more: Math.ceil(g.budget_usd + 5) });
  const raise = h("input.in", { type: "number", min: 1, max: 1000, value: s.more, "aria-label": "New limit in dollars", oninput: () => (s.more = raise.value) });
  const stop = h("button.btn.dan", { onclick: async () => { if (await sheet("Stop this goal?", h("p", "Agents that work on it stop now. What went in stays, and unfinished work stays under Team."), "Stop it", () => post(g, "stop"), ".dan")) await redo(); } }, "Stop for good");
  return h("section.panel.goal", head(g.state === "paused" ? "Paused" : `${n} of ${all} done`, g.state === "paused" ? "warn" : ""), g.why && h("p.warn", g.why),
    h("div.meter.big", { role: "img", "aria-label": `${n} of ${all} tasks done` }, g.tasks.map((t) => h("b." + (t.state === "landed" ? "ok" : moving.includes(t.state) ? "on" : "no")))),
    g.mine ? h("p.dim", `$${g.spent_usd.toFixed(2)} of $${g.budget_usd.toFixed(0)} used` + (g.unknown ? `, and ${plural(g.unknown, "run")} of Codex, which does not say what it costs` : "") + `. ${g.land ? "What is proven goes in by itself." : "You add each task yourself."}`) : h("p.dim", "This goal runs on another computer."),
    h("ol.tasks", g.tasks.map((t, i) => taskRow(t, i, g))),
    g.mine && h("div.acts", g.state === "running" ? act("Pause", async () => { await post(g, "pause"); await redo(); }) : [act("Go on", async () => { await post(g, "go", { budget: used > 90 || Number(s.more) !== Math.ceil(g.budget_usd + 5) ? Number(s.more) : 0 }); delete D.of[g.id]; await redo(); }, ".pri"), used > 90 && h("label.limit", h("span", "New limit $"), raise)], stop));
}

export function drawGoals(d) {
  const over = d.goals.filter((g) => ["done", "stopped"].includes(g.state)), live = d.goals.filter((g) => !over.includes(g)), did = (g) => `${g.tasks.filter((t) => t.state === "landed").length} of ${g.tasks.length} done`;
  const old = (g) => h("section.panel.goal", h("header", h("h2", g.title)), h("p.what", `${g.state === "done" ? "Reached" : "Stopped"} ${since(g.updated_at)}, ${g.tasks.filter((t) => t.state === "landed").length} of ${g.tasks.length} tasks, $${g.spent_usd.toFixed(2)}`), h("ol.tasks", g.tasks.map((t, i) => taskRow(t, i, g))));
  const sub = (g) => ({ planning: "Making a plan", plan: "Waits for you", paused: "Paused" })[g.state] ?? did(g);
  panes("goals", [["Open goals", live.map((g) => ({ key: "g" + g.id, title: g.title, sub: sub(g), tone: ["plan", "paused"].includes(g.state) ? "ask" : "on", body: () => goalCard(g, d) }))],
    ["", [{ key: "new", title: "New goal", tone: "add", body: () => newGoal(d) }]],
    ["Earlier goals", over.map((g) => ({ key: "g" + g.id, title: g.title, sub: g.state === "done" ? "Reached" : "Stopped", body: () => old(g) }))]]);
}
