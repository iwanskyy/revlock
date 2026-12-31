// The check-up: an AI reads the whole project in small parts, repairs what it is sure about and lists the rest.
import { h, S, rp, act, toast, load, go, jump, since, verbatim } from "./app.js";
import { plural } from "./choose.js";
import { parts } from "./panes.js";

export const F = { budget: 10, agent: "", attack: null }; // what was picked and not started yet
const redo = () => load(true);
const why = { budget: "It stopped at your limit.", stopped: "You stopped it.", limit: "The AI tool ran out of its limit. Go on later.", failed: "It did not work twice in a row, so it stopped." };
const word = { open: "Not read yet", running: "Being read now", done: "Read", same: "Not changed since it was read", failed: "Did not work" };
const lane = (id) => { S.sel.team = "lane:" + id; return go("team"); };

// Folders keep their names, only the words between them are translated.
const named = (s) => { const [a, b] = s.split(" and "); return b ? [verbatim(() => h("span", a)), " and ", /^\d+ more$/.test(b) ? b : verbatim(() => h("span", b))] : verbatim(() => h("span", s)); };
const row = (p) => h("li", h("div", h("div.t", p.state === "running" && h("i.pulse"), named(p.title)), h("div.dim", `${word[p.state]}. `, plural(p.files.length, "file"), p.at && p.state !== "open" ? `, ${since(new Date(p.at * 1000).toISOString())}` : "")),
  h("div.num", p.run && p.state !== "open" ? h("button.btn.lnk", { onclick: () => jump("agents", p.run) }, "What it did") : null));

function rest(c) {
  if (!c.rest.length) return h("p.dim", "Nothing waits for you.");
  return h("ol.tasks.flat.restl", c.rest.map((x) => h("li", h("div", h("div.t", verbatim(() => h("span", x.text))), h("div.acts", act("Make it a task", async () => { const o = await rp(`/rest/${x.id}/issue`, {}); toast("Written down"); await jump("issues", o.id); }), act("Leave it", async () => { await rp(`/rest/${x.id}/leave`, {}); await redo(); }, ".lnk"))))));
}

function panel(c, d) {
  const read = c.parts.filter((p) => p.state === "done").length, all = c.parts.length, repaired = [...new Set(c.parts.filter((p) => p.state === "done" && p.lane).map((p) => p.lane))];
  const attack = F.attack ?? !!c.attack, other = attack !== !!c.attack; // the other reading has parts of its own
  const start = (again) => async () => { await rp("/checkup/start", { budget: F.budget, agent: F.agent, again, attack }); F.attack = null; toast("It reads now. Repairs wait for you, nothing goes in by itself."); await redo(); };
  const form = d.agents.length ? h("div.form.jobform", h("div", h("div.lb", "What it looks for"), [[false, "Everything that is broken", "Mistakes, contradictions, slow places and code nobody needs."], [true, "Holes, like an attacker", "It tries to get in, proves each hole with a test in a closed container, and closes it. It never touches your running page."]].map(([v, t, x]) => { const b = h("input", { type: "radio", name: "attack", onchange: () => { F.attack = v; load(true); } }); b.checked = v === attack; return h("label.opt", b, h("span", h("span.t", t), h("span.dim", x))); })), d.agents.length > 1 ? h("label", "Who reads", h("select.in", { "aria-label": "Who reads", onchange: (e) => (F.agent = e.target.value) }, [["", "Whoever is there"], ...d.agents.map((a) => [a.id, a.title])].map(([v, n]) => h("option", { value: v, selected: v === F.agent }, n)))) : null,
    h("div", h("div.lb", "Limit"), h("div.limit", h("span", "$"), h("input.in", { type: "number", min: 1, max: 200, step: 1, value: F.budget, "aria-label": "Dollars for all of it", oninput: (e) => (F.budget = Number(e.target.value)) }), h("span", "for all of it")), h("p.dim", "What matters most is read first. With a subscription no money is taken: it is what the work would cost.")),
    h("div.acts", other || c.left ? act(c.start && !other ? "Go on reading" : attack ? "Start the attack" : "Read all of it", start(false), ".ask") : null, !other && (!c.left || c.newer) ? act(c.newer ? `Read it again with ${c.newer}` : "Read it again", start(true), c.left ? "" : ".ask") : null)) : h("p.none", "This needs Claude Code or Codex on the computer where Revlock runs, on macOS or Linux.");
  return h("section.panel.goal.res", { id: "checkup" }, h("header", h("h2", "Check-up")), h("p.what", "An AI tool reads your whole project and finds what is broken, contradicts itself, is slow or is no longer needed. It repairs what it is sure about. The rest is listed here for you."),
    c.start || c.same ? h("div.bign", h("b", `${read + c.same} / ${all}`), h("span", "parts read"), h("p.dim", c.on ? `It is at work. ${c.spent > 0 ? `$${c.spent.toFixed(2)} of $${c.budget} used.` : ""}` : why[c.note] ?? (c.left ? "" : "Everything is read."), c.model ? verbatim(() => h("span", " " + c.model)) : null)) : null,
    c.newer && !c.on ? h("p", `A newer model works here now: ${c.newer}. It may see what the last one did not.`) : null,
    ...parts("checkup", [["For you to decide" + (c.rest.length ? ` (${c.rest.length})` : ""), () => rest(c)], ["Parts", () => h("ul.res1", c.parts.slice(0, 60).map(row))], repaired.length && ["Repairs", () => h("ul.res1", repaired.map((id) => h("li", h("div.t", `Work ${id}`), h("button.btn.lnk", { onclick: () => lane(id) }, "See the work"))))]]),
    c.on ? h("div.acts", act("Stop", async () => { await rp("/checkup/stop", {}); await redo(); })) : c.rest.length && !other ? h("details", h("summary", c.left ? "Go on reading" : "Read it again"), form) : form,
    h("details", h("summary", "How it saves tokens"), h("p.dim", `The project is cut into ${plural(all, "part")} that every model can read to the end, so a small one does not skim. Copies, unused code and ways out for keys are found first without any AI. What did not change since the same model read it is left out.`)));
}
export const loadCheckup = () => rp("/checkup");
export const checkupItem = (d) => d.checkup ? [{ key: "checkup", title: "Check-up", sub: d.checkup.on ? "At work" : d.checkup.rest.length ? plural(d.checkup.rest.length, "suggestion") : d.checkup.newer ? "New model" : "", tone: d.checkup.on ? "ok" : d.checkup.rest.length ? "ask" : "", body: () => panel(d.checkup, d) }] : [];
