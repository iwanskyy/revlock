// Results: what Revlock spared and stopped in this project, and what the project taught it. Only things that happened here
// and were counted one by one, never an estimate.
import { h, S, rp, go, since, demo, verbatim } from "./app.js";
import { panes, pick } from "./panes.js";
import { plural } from "./choose.js";
import { lang } from "./lang.js";

export const loadResults = () => (demo ? demo.results : rp("/results"));

const [thousand, million] = lang === "pl" ? ["\u00a0tys.", "\u00a0mln"] : ["k", "M"], num = (n, d = 0) => n.toLocaleString(lang, { maximumFractionDigits: d });
const short = (n) => (n >= 1e6 ? num(n / 1e6, n < 1e7 ? 1 : 0) + million : n >= 1e4 ? num(Math.round(n / 1e3)) + thousand : num(n));
const pct = (a, b) => (b ? Math.round((100 * a) / b) : 0);
const tested = (m) => m?.asked >= 10; // two right answers out of two say nothing
const panel = (t, what, ...k) => h("section.panel.goal.res", h("header", h("h2", t)), h("p.what", what), k);
const day = (s) => new Date(s + "T12:00").toLocaleDateString(lang, { day: "numeric", month: "short" });
const ago = (t) => since(new Date(t * 1000).toISOString());
const big = (n, words, sub) => h("div.bign", h("b", n), h("span", words), sub && h("p.dim", sub));

const saved = {
  pack: ["Went straight to the right code", "It said what it wants to do and got only the functions that matter. Otherwise it reads the likely files whole."],
  code: ["Read one function, not the whole file", "The rest of the file stayed out of the conversation."],
  repeat: ["Did not hear the same thing twice", "When an answer was the same as before, only the difference was sent."],
  log: ["Got short check results", "The errors stay. Lines that only repeat are counted instead of shown."],
};
const guarded = {
  key: ["Passwords and keys", "Stopped before they were saved with a check or sent away.", "password or key", "passwords or keys"],
  hidden: ["Hidden from AI tools", "Values that look like a password were taken out before an AI tool could read them.", "value", "values"],
  action: ["Actions of AI tools", "You said no, nobody answered, or a rule of yours forbids it. Nothing was run.", "action", "actions"],
  host: ["Connections", "A program tried to reach an address that is not on the list. It got nowhere.", "address", "addresses"],
  package: ["Dangerous packages", "Reported as malicious, or too new to be trusted. The check failed, so they did not get in.", "package", "packages"],
  hole: ["Ways out", "Finished work opened a place where a key could get out. It was pointed out before the work went in.", "place", "places"],
  danger: ["Holes in new work", "Finished work brought in a place that a stranger could use. It was pointed out before the work went in.", "hole", "holes"],
  change: ["Faulty changes", "They did not pass their check, so they did not go into your project.", "change", "changes"],
};
const signs = { words: "The words of the task stand in the code", names: "Names of functions match", paths: "Names of files match", past: "Similar tasks led there before", habit: "Changed often or lately", links: "Belongs together with other likely files" };

/** Thirty days next to each other. The filled part is what the AI read, the rest is what it was spared. */
function chart(d) {
  const most = Math.max(1, ...d.days.map((x) => x.whole)), note = h("p.cnote", { "aria-live": "polite" }, "\u00a0");
  const say = (x) => () => { note.textContent = x.whole ? `${day(x.day)}: ${short(x.given)} read, ${short(x.whole - x.given)} spared` : `${day(x.day)}: nothing counted`; };
  const bars = d.days.map((x) => { const b = h("div.cb", { onpointerenter: say(x) }, h("i.kept"), h("i.got")); b.firstChild.style.height = (100 * (x.whole - x.given)) / most + "%"; b.lastChild.style.height = (100 * x.given) / most + "%"; return b; });
  const wide = h("div.cbars", { tabindex: "0", role: "img", "aria-label": "Tokens on each of the last thirty days", onpointerleave: () => (note.textContent = "\u00a0") }, bars);
  let at = d.days.length;
  wide.onkeydown = (e) => { const s = { ArrowLeft: -1, ArrowRight: 1 }[e.key]; if (!s) return; e.preventDefault(); e.stopPropagation(); at = Math.min(d.days.length - 1, Math.max(0, at + s)); say(d.days[at])(); };
  return h("div.chart", h("div.clegend", h("span", h("i.got"), "Read"), h("span", h("i.kept"), "Spared")), wide, h("div.cax", h("span", day(d.days[0].day)), h("span", "Today")), note);
}

function tokens(d) {
  const less = d.whole - d.given;
  if (!d.times) return panel("Tokens", "An AI tool pays for every word it reads. Revlock gives it only what it needs.", h("p", "Nothing counted yet. It starts with the next question an AI tool asks here."), h("div.acts", h("button.btn", { onclick: () => go("agents") }, "See your AI tools")));
  return panel("Tokens", "An AI tool pays for every word it reads. Revlock gives it only what it needs.",
    big(short(less), "tokens spared", `${pct(less, d.whole)}% less to read. ${short(d.given)} instead of ${short(d.whole)}.`), chart(d),
    h("ul.res1", d.kinds.map((k) => h("li", h("div", h("div.t", (saved[k.what] ?? [k.what])[0]), h("div.dim", (saved[k.what] ?? ["", ""])[1])), h("div.num", h("b", short(k.whole - k.given)), h("span.faint", plural(k.times, "time")))))),
    h("details", h("summary", "How this is counted"), h("p.dim", "Each time an AI tool gets a part instead of the whole, both are measured and the difference is added. For a task, the whole is the files it was shown parts of. What the AI does on its own, without asking Revlock, is not in here. A token is about four letters.")));
}

function guard(g) {
  const [title, what, one, many] = guarded[g.what] ?? [g.what, "", "thing", "things"];
  return panel(title, what, big(short(g.things), g.things === 1 ? one : many, g.times > g.things ? `Tried ${plural(g.times, "time")} in all.` : null),
    h("h3", "The latest"), h("ul.res1", g.some.map((x) => h("li", h("div", h("div.t", verbatim(() => h("span", x.note)))), h("div.num", h("span.faint", ago(x.last)))))));
}

const bar = (label, n, cls) => { const f = h("i" + cls); f.style.width = n + "%"; return h("div.hb", h("span", label), h("div.hbt", f), h("b", num(n, 1) + "%")); };
function memory(m) {
  const what = "Revlock learns from the history of this project which code a task will touch, so an AI tool does not have to search for it.";
  if (!m) return panel("Memory", what, h("p", "It is still learning. The first result comes a few minutes after Revlock starts."));
  if (!tested(m)) return panel("Memory", what, h("p", "There are too few saved versions here to test it. It works with what it learned from other projects and gets better with every change."));
  const live = m.live?.asked ? h("p", `Since then AI tools asked it ${plural(m.live.asked, "time")} for work that is finished. It was right ${plural(m.live.right, "time")}.`) : null;
  return panel("Memory", what, big(pct(m.five, m.asked) + "%", "found the right place", `Asked about ${plural(m.asked, "later change")} it had never seen. One of the first five files it named was right.`),
    h("div.hbs", bar("This memory", pct(m.five, m.asked), ".got"), bar("Searching for the words", pct(m.plain, m.asked), ".kept")), h("p.dim", `The very first file was right in ${pct(m.first, m.asked)}%.`), live,
    h("details", h("summary", "What it goes by"), h("div.hbs", m.signs.slice().sort((a, b) => b.share - a.share).map((s) => bar(signs[s.name] ?? s.name, Math.round(s.share * 100), ".got")))),
    m.tried?.length ? h("details", h("summary", "Examples from the test"), h("ul.res1", m.tried.slice(0, 6).map((t) => h("li", h("div", h("div.t", verbatim(() => h("span", t.task))), h("div.dim", t.hit ? "Right: " : "Missed. It was: ", verbatim(() => h("span.mono", (t.hit ? t.said.filter((x) => t.right.includes(x)) : t.right).slice(0, 2).join(", ")))))))) ) : null);
}

function lessons(l) {
  const n = l.harmless + l.real;
  return panel("Your decisions", "When you say that a find is harmless or real, Revlock judges the next ones like it better, only in this project. What it keeps are numbers, never the value.",
    n ? big(String(n), n === 1 ? "decision learned from" : "decisions learned from", `${plural(l.harmless, "time")} harmless, ${plural(l.real, "time")} real.`) : h("p", "You have not decided about any find yet."),
    h("div.acts", h("button.btn", { onclick: () => { pick("safety", "Leaks"); go("safety"); } }, "Look for leaks")));
}

// Measured by us on the public set CredData: 11,030 files of 336 projects, each judged only by what was learned from others.
const measured = { found: 95.6, right: 79, sure: 96, others: [["Betterleaks", 70], ["Gitleaks", 54]] };
const search = () => panel("How well keys are found", "Tested on 336 public projects in which people had marked 12,676 passwords and keys. Every project was judged by a search that had never seen it.",
  big(num(measured.found, 1) + "%", "of them found", "No search finds everything. Keep keys out of the files all the same."), h("div.hbs", bar("Revlock", measured.found, ".got"), measured.others.map(([n, x]) => bar(n, x, ".kept"))),
  h("p.dim", `Of the finds that people had judged, ${measured.right}% were real, and ${measured.sure}% of those it was sure about. Only what it is sure about stops the work. The rest waits for a look, and it learns from what you say.`),
  h("details", h("summary", "How this was measured"), h("p.dim", "With CredData, a set made by Samsung, and the newest code of all three tools in December 2026, on the same files and the same computer. Ours had learned from the other projects of this set, the others had not. Public names such as user numbers do not count as a leak.")));

// Snyk's VulnBench 2.0 and the OWASP Benchmark. The numbers of the others on the first one are those that Snyk published.
const holes = { found: 81.6, first: 54, closed: 81.2, others: [["Snyk Code", 82.4], ["Claude Code", 79.3], ["Codex Security", 41.2]] };
const flaws = () => panel("How well holes are found", "Tested on 20 apps in which Snyk had placed 108 holes. Snyk made the test and published the answers.",
  big(num(holes.found, 1) + "%", "of them found", "92 of 108, in less than a second for all 20 apps. Snyk Code found 89."), h("div.hbs", bar("Revlock", holes.found, ".got"), holes.others.map(([n, x]) => bar(n, x, ".kept"))),
  h("p.dim", `The first time it found only ${holes.first}%. Then we learned from the mistakes in 11 of the apps. In the 9 others, whose answers we never read, it now finds ${num(holes.closed, 1)}%.`),
  h("details", h("summary", "How this was measured"), h("p.dim", "The percentage is the average over the apps, as Snyk counts it. We ran Revlock ourselves in December 2026 and wrote Snyk's rules for counting again in our own program. In the older test of OWASP, with 3,970 small cases in Java and Python, Revlock finds every hole and calls nothing harmless a hole. Real code is harder than any test.")));

export function resultsNow(d) {
  const n = d.guarded.reduce((a, g) => a + g.things, 0), t = d.whole - d.given;
  return !d.times && !n ? "Nothing counted yet." : `${short(t)} tokens spared, ${plural(n, "thing")} stopped.`;
}

export function drawResults(d) {
  const n = d.guarded.reduce((a, g) => a + g.things, 0), less = d.whole - d.given, m = d.memory;
  const tile = (key, num, words, sub) => h("button.tile", { onclick: () => { pick("results", key); drawResults(d); } }, h("b", num), h("span", words), h("span.dim", sub));
  const all = () => panel("At a glance", d.since ? `Counted here since ${new Date(d.since * 1000).toLocaleDateString(lang, { day: "numeric", month: "long", year: "numeric" })}.` : "Counting starts with the next thing that happens here.",
    h("div.tiles", tile("tokens", short(less), "tokens spared", d.whole ? `${pct(less, d.whole)}% less to read` : "Nothing yet"),
      tile(d.guarded[0]?.what ?? "search", short(n), "things stopped", n ? plural(d.guarded.length, "kind") : "Nothing yet"),
      tile("memory", tested(m) ? pct(m.five, m.asked) + "%" : "…", "right place found", tested(m) ? `Word search: ${pct(m.plain, m.asked)}%` : m ? "Too few versions yet" : "Still learning"),
      tile("search", num(measured.found, 1) + "%", "of keys found", "In 336 public projects")),
    h("p.dim", "All of this is counted on this computer and stays here."));
  panes("results", [["", [{ key: "all", title: "At a glance", body: all }, { key: "tokens", title: "Tokens", n: d.whole ? `${pct(less, d.whole)}% less` : "0", body: () => tokens(d) }]],
    ["Stopped", d.guarded.map((g) => ({ key: g.what, title: (guarded[g.what] ?? [g.what])[0], n: short(g.things), body: () => guard(g) }))],
    ["Learned", [{ key: "memory", title: "Memory", n: tested(m) ? `${pct(m.five, m.asked)}% right` : "…", body: () => memory(m) }, { key: "lessons", title: "Your decisions", n: String(d.lessons.harmless + d.lessons.real), body: () => lessons(d.lessons) }, { key: "search", title: "How well keys are found", n: num(measured.found, 1) + "%", body: search }, { key: "holes", title: "How well holes are found", n: num(holes.found, 1) + "%", body: flaws }]]]);
}
