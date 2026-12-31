// One screen, nothing to scroll for: what there is on the left, the one thing you picked on the right.
import { h, S, right } from "./app.js";

const at = {}; // what is picked on each screen
/** Picks something before its screen is drawn. */
export const pick = (view, key) => (at[view] = { key, open: true });

/** groups: [[name, [{ key, title, sub, n, tone, body }]]]. n is a short number at the end of the line. body() makes the right side, and only for the one that is picked. */
export function panes(view, groups) {
  const r = right(), all = groups.flatMap(([, l]) => l), s = (at[view] ??= {}), was = r.querySelector(".panes"), same = was?.dataset.of === view + S.repo.id;
  const y = same ? was.querySelector(".plist").scrollTop : 0, dy = same ? was.querySelector(".pd").scrollTop : 0, open = new Set(same ? [...was.querySelectorAll(".pd details[open]>summary")].map((x) => x.textContent) : []);
  const held = same && document.activeElement?.dataset.pane, now = () => all.find((x) => x.key === s.key) ?? all[0];
  const side = h("section.pd", { tabindex: "-1" }), box = h("div.panes" + (s.open ? ".det" : ""), { "data-of": view + S.repo.id });
  const fill = () => {
    const x = now();
    side.replaceChildren(h("button.btn.lnk.pback", { onclick: () => { s.open = false; box.classList.remove("det"); } }, "Back"), ...[x?.body()].flat(3).filter(Boolean));
    for (const b of nav.querySelectorAll("[data-pane]")) b.setAttribute("aria-current", String(b.dataset.pane === x?.key));
  };
  const choose = (key, shown = true) => { s.key = key; s.open = shown; box.classList.toggle("det", shown); fill(); side.scrollTop = 0; };
  const nav = h("nav.plist", { "aria-label": "What there is", onkeydown: (e) => {
    const d = { ArrowDown: 1, ArrowUp: -1 }[e.key], l = [...nav.querySelectorAll("[data-pane]")], to = d && l[l.indexOf(document.activeElement) + d];
    if (to) e.preventDefault(), e.stopPropagation(), to.focus(), choose(to.dataset.pane, false);
  } }, groups.map(([name, l]) => l.length ? [name && h("h2.pg", name), l.map((x) => h("button.pi", { "data-pane": x.key, onclick: () => choose(x.key) }, h("i.pm" + (x.tone ? "." + x.tone : ""), { "aria-hidden": "true" }), h("span.px", h("span.pname", x.title), x.sub && h("span.ps", x.sub)), x.n != null && h("span.pn", x.n)))] : null));
  box.append(nav, side);
  fill();
  r.replaceChildren(box);
  for (const e of side.querySelectorAll("details>summary")) if (open.has(e.textContent)) e.parentElement.open = true;
  nav.scrollTop = y; side.scrollTop = dy;
  if (held) nav.querySelector(`[data-pane="${CSS.escape(held)}"]`)?.focus({ preventScroll: true });
}

const part = {}; // which part of a thing is open
/** Parts of one thing next to each other instead of below each other. parts: [[name, () => nodes]] */
export function parts(key, l) {
  l = l.filter(Boolean);
  if (l.length < 2) return l.map(([, f]) => f());
  const box = h("div.part1"), tabs = h("div.tabs.ptabs", l.map(([n], i) => h("button", { onclick: () => show(i) }, n)));
  const show = (i) => { part[key] = i; box.replaceChildren(...[l[i][1]()].flat(3).filter(Boolean)); [...tabs.children].forEach((b, n) => b.setAttribute("aria-pressed", String(n === i))); };
  show(Math.min(part[key] ?? 0, l.length - 1));
  return [tabs, box];
}
