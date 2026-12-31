// What Revlock does without being asked each time: the night watch over what breaks, and the weekly look for mess.
import { h, S, rp, act, toast, load, go, jump, since } from "./app.js";
import { sheet } from "./safety.js";
import { plural } from "./choose.js";

const redo = () => load(true);
const panel = (id, t, what, ...k) => h("section.panel.goal", { id }, h("header", h("h2", t)), h("p.what", what), k);
const lane = (id) => { S.sel.team = "lane:" + id; return go("team"); };
/** Turns one choice of the person on or off and leaves the others as they are. */
async function pref(k, on) { const { prefs } = await rp("/team"); await rp("/prefs", { ...prefs, [k]: on }); await redo(); }

function night(d) {
  const rule = (t) => h("li", t), on = d.night;
  return panel("night", "Night watch", "When something breaks, an AI tool repairs it, day and night, as long as this computer is on. Small repairs go in by themselves. Large ones wait for you in the morning.",
    h("details", h("summary", "What counts as small"), h("ul.plain", ["It changes at most 4 files and 60 lines, tests not counted", "It brings a test that fails with the old code and passes with the new one. Revlock tries both itself", "A second AI looked at it and found nothing", "It does not touch the database, logins, payments, passwords, packages or settings, and takes nothing out of a test"].map(rule)), h("p.dim", "If one of these is missing, it waits and says why. Nothing is put live by this, and what went in can be taken out again under Effects.")),
    !d.agents ? h("p.none", "This needs Claude Code or Codex on the computer where Revlock runs, on macOS or Linux.") : !d.checks ? h("p.none", "This project has no check yet, so nothing can tell whether a repair works. Set one up first.") : null,
    on && h("p", h("span.s.ok", "On"), h("span.dim", `. ${d.crashes ? "It reacts to errors your users run into, and to a check that fails." : "It reacts to a check that fails. Errors of your users reach it once the project reports them."} Up to ${d.most} times a day, up to $${d.each} each.`)),
    d.watched.length ? h("ol.tasks.flat", d.watched.map((w) => h("li", h("div", h("div.t", w.title), h("div.dim", w.state === "landed" ? `Went in by itself, ${since(new Date(w.at * 1000).toISOString())}.` : `Waits for you, because ${w.note}.`), h("div.acts", h("button.btn", { onclick: () => lane(w.lane) }, "See the work")))))) : on && h("p.dim", "Nothing broke so far."),
    h("div.acts", on ? act("Switch it off", () => pref("night", false)) : d.agents && d.checks && act("Switch it on", async () => { await pref("night", true); toast("It is on. You read in the morning what happened."); }, ".pri")));
}

const doing = { twice: "Let an agent join them", unused: "Let an agent look and remove", long: "Let an agent split it" };
function mess(m, d) {
  const post = (what) => rp(`/tidy/${m.key}/${what}`, {});
  const go_ = m.issue ? h("button.btn", { onclick: () => jump("issues", m.issue) }, "An agent is at it") : doing[m.kind] ? d.agents && act(doing[m.kind], async () => { const a = await post("agent"); toast("Started. The result waits for you, nothing goes in by itself."); await jump("agents", a.id); }) :
    m.kind === "branches" ? act("Remove them", async () => { if (await sheet("Remove these branches?", [h("p", "Their work is in the main code and stays there. Only the names go."), h("ul.plain.mono", m.where.map((w) => h("li", w)))], "Remove them", () => post("branches"))) await redo(); }) :
    h("button.btn", { onclick: () => go(m.kind === "lanes" ? "team" : "issues") }, "Look at them");
  return h("li", { "data-k": m.key }, h("div", h("div.t", m.title), h("div.dim", m.text), h("details", h("summary", "Where"), h("ul.plain.mono", m.where.map((w) => h("li", w)))), h("div.acts", go_, act("Leave it", async () => { await post("leave"); toast("Left as it is. It does not come up again."); await redo(); }, ".lnk"))));
}
function tidy(d) {
  const t = d.tidy;
  return panel("tidy", "Tidying up", "Once a week Revlock looks for what piles up: the same thing written twice, code nobody uses, files that grew too long, work that was left. It asks no AI for that, so it costs nothing, and it changes nothing without you.",
    t.mess.length ? h("ol.tasks.flat", t.mess.map((m) => mess(m, d))) : t.at ? h("p", h("span.s.ok", "Tidy"), h("span.dim", ". The last look found nothing.")) : null,
    h("div.acts", act(t.at ? "Look again" : "Look now", async () => { await rp("/tidy", {}); await redo(); }, t.at ? "" : ".pri"), act(d.clean ? "Stop looking every week" : "Look every week", () => pref("clean", !d.clean)), t.at ? h("span.dim", `Last look ${since(new Date(t.at * 1000).toISOString())}` + (t.left ? `, ${t.left} left as they are` : "")) : null));
}

export const loadWatch = () => rp("/watch");
/** Both as things to pick on the left. */
export const watchItems = (d) => !d ? [] : [
  { key: "night", title: "Night watch", sub: d.night ? "On" : "Off", tone: d.night ? "ok" : "", body: () => night(d) },
  { key: "tidy", title: "Tidying up", sub: d.tidy.mess.length ? plural(d.tidy.mess.length, "suggestion") : d.clean ? "On" : "Off", tone: d.tidy.mess.length ? "ask" : d.clean ? "ok" : "", body: () => { if (!d.tidy.seen && d.tidy.mess.length) d.tidy.seen = true, rp("/tidy/seen", {}).catch(() => {}); return tidy(d); } }];
