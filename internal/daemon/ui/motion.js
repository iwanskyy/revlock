// Movement that shows what happened: what is done leaves, what comes next takes its place. Nothing moves for show.
export const calm = matchMedia("(prefers-reduced-motion: reduce)");
const ease = "cubic-bezier(.2,.8,.2,1)";

/** Puts `next` where `old` was. `how` is "done" when the old one is finished and "later" when it only steps aside. */
export async function swap(old, next, how) {
  if (!old?.isConnected || calm.matches || document.hidden) return void old?.replaceWith(next);
  const h = old.offsetHeight;
  if (how === "done") old.classList.add("ticked");
  await old.animate(how === "later" ? [{ transform: "none", opacity: 1 }, { transform: "translateX(40px)", opacity: 0 }] : [{ transform: "none", opacity: 1 }, { opacity: 1, offset: how === "done" ? 0.55 : 0 }, { transform: "translateY(-14px)", opacity: 0 }], { duration: how === "done" ? 520 : 200, easing: ease, fill: "forwards" }).finished.catch(() => {});
  if (!old.isConnected) return;
  old.replaceWith(next);
  next.animate([{ transform: "translateY(22px)", opacity: 0 }, { transform: "none", opacity: 1 }], { duration: 320, easing: ease });
  if (Math.abs(next.offsetHeight - h) > 8) next.parentElement?.animate([{ paddingBottom: Math.max(0, h - next.offsetHeight) + "px" }, { paddingBottom: 0 }], { duration: 320, easing: ease });
}

/** Redraws a list whose rows carry data-k. Rows that stay slide to their new place, new ones fade in, gone ones fade out. */
export function settle(root, draw) {
  if (calm.matches || document.hidden || !root?.isConnected) return draw();
  const see = () => new Map([...root.querySelectorAll("[data-k]")].map((e) => [e.dataset.k, [e, e.getBoundingClientRect()]])), was = see(), box = root.getBoundingClientRect();
  draw();
  if (!was.size) return;
  const is = see();
  if (is.size > 300) return;
  let moved = 0;
  for (const [k, [e, b]] of is) {
    const a = was.get(k)?.[1];
    if (!a) e.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 260, easing: "ease-out" });
    else if (Math.abs(a.top - b.top) + Math.abs(a.left - b.left) > 1 && b.top < innerHeight && a.top < innerHeight * 2 && moved++ < 60) e.animate([{ transform: `translate(${a.left - b.left}px,${a.top - b.top}px)` }, { transform: "none" }], { duration: 300, easing: ease });
  }
  let n = 0;
  for (const [k, [e, a]] of was) if (!is.has(k) && a.height && a.bottom > box.top && a.top < innerHeight && n++ < 6) {
    const g = e.cloneNode(true);
    g.removeAttribute("data-k"); g.setAttribute("aria-hidden", "true"); g.inert = true;
    Object.assign(g.style, { position: "fixed", left: a.left + "px", top: a.top + "px", width: a.width + "px", height: a.height + "px", margin: 0, pointerEvents: "none", listStyle: "none" });
    root.append(g);
    g.animate([{ opacity: 1, transform: "none" }, { opacity: 0, transform: "translateX(24px)" }], { duration: 240, easing: "ease-out" }).finished.finally(() => g.remove());
  }
}

const kinds = [[".rail", "[aria-current=page]"], [".plist", ".pi[aria-current=true]"], [".tabs", "[aria-pressed=true]"], [".projs", "[aria-pressed=true]"]];
/** The mark of what is picked moves to the new place instead of jumping. Only for the pointer: keys are pressed too often for that. */
export function follow() {
  document.addEventListener("click", (e) => {
    if (!e.detail || calm.matches) return;
    const k = kinds.find(([box, one]) => e.target.closest(`${box} button`) && e.target.closest(box)?.querySelector(one));
    if (!k) return;
    const box = e.target.closest(k[0]), n = [...document.querySelectorAll(k[0])].indexOf(box), a = box.querySelector(k[1]).getBoundingClientRect();
    requestAnimationFrame(() => {
      const to = (box.isConnected ? box : document.querySelectorAll(k[0])[n])?.querySelector(k[1]), b = to?.getBoundingClientRect();
      if (!b?.width || !a.width || Math.abs(a.top - b.top) + Math.abs(a.left - b.left) < 2) return;
      to.animate([{ transformOrigin: "0 0", transform: `translate(${a.left - b.left}px,${a.top - b.top}px) scale(${a.width / b.width},${a.height / b.height})` }, { transformOrigin: "0 0", transform: "none" }], { duration: 220, easing: "cubic-bezier(.23,1,.32,1)", pseudoElement: "::before" });
    });
  }, true);
}
