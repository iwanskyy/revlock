// Effects: what finished work changed, told without code. One sentence, the page before and after, and the film of the proof.
import { h, S, rp, act, toast, load, go, jump, since, right, inProject } from "./app.js";
import { sheet, span } from "./safety.js";
import { agentName, addToMain } from "./relay.js";
import { film } from "./routines.js";
import { plural } from "./choose.js";
import { panes, parts } from "./panes.js";

const E = { shots: new Map(), at: {} };
export const loadEffects = () => rp("/effects");
export function effectsNow(d) {
  const w = d.effects.filter((x) => x.state === "ready").length, n = d.effects.length - w;
  return d.effects.length ? `${w ? `${plural(w, "finished thing")} ${w === 1 ? "waits" : "wait"} for you` : "Nothing waits for you"}${n ? `, ${n} went in.` : "."}` : "Nothing is finished yet.";
}

const shot = (name) => {
  const key = S.repo.id + "/" + name;
  if (!E.shots.has(key)) E.shots.set(key, rp("/shots/" + name).then((x) => "data:image/png;base64," + x.png, (e) => { E.shots.delete(key); throw e; }));
  return E.shots.get(key);
};
/** Loads a picture when it comes into view. */
const eye = new IntersectionObserver((l) => l.forEach((x) => { if (x.isIntersecting) eye.unobserve(x.target), x.target.see(); }), { rootMargin: "300px" });
function pic(name, alt) {
  const i = h("img", { alt, width: 1280, height: 800 });
  i.see = inProject(() => shot(name).then((u) => (i.src = u), (e) => i.closest(".ba")?.replaceWith(h("p.dim", e.message))));
  eye.observe(i);
  return i;
}
/** Both pictures on top of each other. Pulling the line shows one or the other. */
function pair(x, p) {
  const key = x.id + p.page, page = p.page === "/" ? "The first page" : h("span.mono", p.page), cap = (t) => h("figcaption", page, h("span.dim", t));
  if (!p.before || !p.after) return h("figure.look1", cap(p.before ? " is gone now. This is how it was." : " is new."), h("div.ba", pic(p.before || p.after, p.before ? "The page before" : "The page now")));
  const [l, t, w, b] = p.box, big = w * b > 0.7, mark = big ? null : h("i.mark", { "aria-hidden": "true", style: `left:${Math.max(0, l * 100 - 1)}%;top:${Math.max(0, t * 100 - 1.5)}%;width:${Math.min(100, w * 100 + 2)}%;height:${Math.min(100, b * 100 + 3)}%` });
  const set = (v) => { box.style.setProperty("--at", v + "%"); E.at[key] = v; }, bar = h("input", { type: "range", min: 0, max: 100, value: E.at[key] ?? (big ? 50 : Math.max(3, l * 100 - 2)), "aria-label": "How much of the page before is shown", oninput: () => set(bar.value) });
  const to = (v) => h("button.btn.lnk", { onclick: () => { bar.value = v; set(v); } }, v ? "Before" : "After");
  const box = h("div.ba.two", pic(p.after, "The page after"), h("div.was", pic(p.before, "The page before")), mark, h("i.line", { "aria-hidden": "true" }), bar);
  set(bar.value);
  return h("figure.look1", cap(mark ? ". The frame shows where it changed." : ". Most of it changed."), box, h("div.bafoot", to(100), h("span.faint", "Pull the line"), to(0)));
}

const redo = () => load(true);
function pics(x, d) {
  if (x.pics === "making") return h("p.making", h("i.pulse"), "Revlock takes pictures of the page before and after. This takes a few minutes.");
  if (x.pics === "done") return x.pairs.map((p) => pair(x, p));
  if (x.pics === "same") return h("p.dim", "The pages look the same as before. The change is in what happens behind them.");
  if (x.pics === "failed") return h("details", h("summary", "No pictures came out"), h("pre.snip.dim", x.note));
  return null;
}
const again = (x, d) => d.site && ["", "failed"].includes(x.pics) && act(x.pics ? "Try the pictures again" : "Take pictures", async () => { await rp(`/effects/${x.id}/pictures`, {}); toast("It takes a few minutes. You can go on meanwhile."); await redo(); }, x.state === "ready" ? "" : ".lnk");
async function undo(x) {
  if (await sheet("Take this out again?", [h("p", x.plain || x.title), h("p.dim", "Revlock prepares a change that takes only this out and leaves everything after it. It is checked first, then you add it to the main code. Nothing is deleted: you can bring it back the same way.")], "Take it out of the main code", () => rp(`/effects/${x.id}/undo`, {}))) toast("It is being checked. Then it waits for you here."), await redo();
}

function card(x, d) {
  const works = x.points.filter((p) => p.state === "works"), films = x.points.filter((p) => p.film), ready = x.state === "ready", shown = pics(x, d);
  return h("article.effect",
    h("p.from", ready ? h("span.warn", "Waits for you") : h("span", "In the main code"), h("span.faint", since(x.at)), h("span.faint", agentName(x.who))),
    h("h1", x.plain || x.title),
    parts("e" + x.id, [
      ...(Array.isArray(shown) ? x.pairs.map((p, i) => [x.pairs.length > 1 ? (p.page === "/" ? "The first page" : p.page) : "Before and after", () => pair(x, p)]) : []),
      x.db && ["Database", () => h("ul.plain", x.db.map((t) => h("li", t)))],
      ...films.map((p) => ["Film", () => [h("p.dim", span(p.text)), film(p.film, () => {})]]),
      x.points.length && ["Proof", () => [h("p.dim", `${works.length} of ${x.points.length} points proven`), h("ul.plain", x.points.map((p) => h("li", span(p.text), h("span.s." + (p.state === "works" ? "ok" : "dim"), p.state === "works" ? " Works" : " Not proven"))))]],
      shown && !Array.isArray(shown) && ["Before and after", () => shown],
    ]),
    h("div.acts.stay", ready && act("Add to main", () => addToMain(`/repos/${S.repo.id}/lanes/${x.id}/land`), ".ask"), again(x, d),
      h("button.btn" + (ready ? "" : ".lnk"), { onclick: () => { S.sel.team = "lane:" + x.id; go("team"); } }, "How it was made"),
      x.undo === "yes" && !x.undoes && h("button.btn.lnk", { onclick: () => undo(x) }, "Take it out again"), x.undo === "asked" && h("span.dim", "Being taken out again"), x.undo === "done" && h("span.dim", "Taken out again")));
}
const setup = (d) => h("section.panel", h("header", h("h2", "See it in pictures")), h("p.what", "Revlock can start your site before and after a change, in a closed container, and show you both. It has to know how the site is started."),
  d.agents ? h("div.acts", act("Let an agent find out", async () => { const a = await rp("/effects/setup", {}); toast("An agent looks how the site starts. Its change waits for you here."); await jump("agents", a.id); }, ".pri"), h("span.dim", "Only for projects with a page to look at.")) : h("p.dim", "Add [preview] with command and port to revlock.toml. The docs on revlock.app show how."));

export function drawEffects(d) {
  const item = (x) => ({ key: String(x.id), title: x.plain || x.title, sub: since(x.at), tone: x.state === "ready" ? "ask" : "", body: () => card(x, d) });
  if (!d.effects.length) return right().replaceChildren(h("div.guidebox", h("h1", "Nothing is finished yet."), h("p", "When an agent or a person finishes something, it shows up here: in one sentence, with pictures of the page before and after."), !d.site && setup(d)));
  panes("effects", [["Finished, waits for you", d.effects.filter((x) => x.state === "ready").map(item)], ["Went in", d.effects.filter((x) => x.state !== "ready").map(item)], ["", d.site ? [] : [{ key: "setup", title: "See it in pictures", body: () => setup(d) }]]]);
}
