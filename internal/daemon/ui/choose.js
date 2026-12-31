// A list of folders and files with a box in front of each. What is not ticked goes into `skip`.
import { h } from "./app.js";

export const plural = (n, one, many = one + "s") => `${n.toLocaleString("en")} ${n === 1 ? one : many}`;
export const size = (b) => (b < 0 ? "" : b < 1000 ? `${b} B` : b < 1e6 ? `${Math.round(b / 1000)} KB` : b < 1e9 ? `${(b / 1e6).toFixed(b < 1e7 ? 1 : 0)} MB` : `${(b / 1e9).toFixed(1)} GB`);
const base = (p) => p.split("/").pop();

/** How many files are still ticked. */
export function chosen(items, skip) {
  let files = 0, bytes = 0;
  for (const t of items) {
    if (skip.has(t.path)) continue;
    const out = (t.inside ?? []).filter((x) => skip.has(x.path));
    files += t.files - out.reduce((n, x) => n + x.files, 0);
    bytes = bytes < 0 || t.bytes < 0 ? -1 : bytes + t.bytes - out.reduce((n, x) => n + x.bytes, 0);
  }
  return { files, bytes };
}

export function chooser(items, skip, change, state = { open: new Set(), all: false }) {
  const el = h("div.choose"), max = 40;
  const box = (x, on, half, name) => { const b = h("input", { type: "checkbox", "aria-label": name, onchange: () => flip(x, b.checked) }); b.checked = on; b.indeterminate = half; return b; };
  function flip(x, on) {
    const top = items.find((t) => t.path === x.path);
    if (top) {
      for (const s of top.inside ?? []) skip.delete(s.path);
      on ? skip.delete(x.path) : skip.add(x.path);
    } else {
      const t = items.find((i) => i.inside?.includes(x));
      if (on && skip.has(t.path)) { skip.delete(t.path); for (const s of t.inside) if (s !== x) skip.add(s.path); } else on ? skip.delete(x.path) : skip.add(x.path);
    }
    draw(x.path);
    change?.();
  }
  const row = (x, sub, off) => {
    const some = !off && x.inside?.some((s) => skip.has(s.path)), more = x.inside?.length > 0, open = state.open.has(x.path);
    const b = box(x, !off && !skip.has(x.path), some, x.path);
    b.dataset.p = x.path;
    return h("div.pickrow" + (sub ? ".sub" : ""), b, h("div.w", h("span.t.ell", { title: x.path }, base(x.path) + (x.dir ? "/" : "")), h("span.dim.ell", x.what)),
      h("span.faint.n", [x.dir && plural(x.files, "file"), size(x.bytes)].filter(Boolean).join(", ")),
      more ? h("button.btn.lnk", { type: "button", "aria-expanded": String(open), "aria-label": (open ? "Close " : "Look inside ") + x.path, onclick: () => { open ? state.open.delete(x.path) : state.open.add(x.path); draw(); } }, open ? "Close" : "Look inside") : h("span.gap"));
  };
  function draw(focus) {
    const l = state.all ? items : items.slice(0, max);
    el.replaceChildren(
      h("div.pickall", h("button.btn.lnk", { type: "button", onclick: () => { skip.clear(); draw(); change?.(); } }, "Tick all"), h("button.btn.lnk", { type: "button", onclick: () => { skip.clear(); for (const t of items) skip.add(t.path); draw(); change?.(); } }, "Untick all")),
      ...l.flatMap((t) => { const off = skip.has(t.path); return [row(t, false, false), ...(state.open.has(t.path) ? t.inside.map((s) => row(s, true, off)) : [])]; }),
      ...(items.length > l.length ? [h("button.btn.lnk.more", { type: "button", onclick: () => { state.all = true; draw(); } }, `Show ${items.length - l.length} more`)] : []));
    if (focus) [...el.querySelectorAll("input")].find((i) => i.dataset.p === focus)?.focus();
  }
  draw();
  return el;
}
