// Plays the recording of a visit. A recording is a list of changes to a page, written by the free rrweb format. Everything
// in it comes from strangers: it is built up in a closed frame that runs no scripts and loads nothing from anywhere.
import { h, verbatim } from "./app.js";
import { lang } from "./lang.js";

const NO = new Set(["script", "noscript", "iframe", "object", "embed", "base", "link", "frame", "applet", "portal"]);
const clean = (s) => String(s).replace(/@import[^;]*;?/gi, "").replace(/url\(\s*(['"]?)(?!data:image|#)[^)]*\)/gi, "none");
const SVG = "http://www.w3.org/2000/svg";

function setAttr(el, k, v) {
  k = k.toLowerCase();
  if (v === null || v === false) return el.removeAttribute(k);
  if (/^on|^srcdoc$|^srcset$|^action$|^formaction$|^ping$|^http-equiv$|^target$|^autofocus$/.test(k)) return;
  if (/^(src|href|xlink:href|poster|data|background)$/.test(k)) { if (!/^(data:image\/|#)/i.test(String(v))) return; }
  if (k === "style") { if (typeof v === "object") { for (const [p, x] of Object.entries(v)) x === false ? el.style.removeProperty(p) : el.style.setProperty(p, clean(Array.isArray(x) ? x[0] : x)); return; } el.style.cssText = clean(v); return; }
  if (k === "rr_width") el.style.width = v; else if (k === "rr_height") el.style.height = v;
  else if (k.startsWith("rr_") || k === "_csstext") return;
  try { el.setAttribute(k, v === true ? "" : String(v)); } catch { /* a name that no page accepts */ }
}

class Page {
  constructor(frame) { this.doc = frame.contentDocument; this.win = frame.contentWindow; this.by = new Map(); }
  make(n, svg) {
    const d = this.doc;
    let el;
    if (n.type === 3 || n.type === 4) el = d.createTextNode(n.isStyle ? clean(n.textContent) : n.textContent ?? "");
    else if (n.type === 2) {
      const tag = String(n.tagName).toLowerCase(), css = n.attributes?._cssText;
      if (NO.has(tag) && !css) el = d.createComment("");
      else {
        svg = svg || n.isSVG || tag === "svg";
        try { el = css ? d.createElement("style") : svg ? d.createElementNS(SVG, n.tagName) : d.createElement(/^[a-z][\w-]*$/.test(tag) ? tag : "div"); } catch { el = d.createElement("div"); }
        if (css) el.textContent = clean(css);
        for (const [k, v] of Object.entries(n.attributes ?? {})) setAttr(el, k, v);
        if (n.attributes?.value !== undefined && "value" in el) el.value = n.attributes.value;
        for (const c of n.childNodes ?? []) if (!css) el.append(this.make(c, svg && tag !== "foreignobject"));
      }
    } else el = d.createComment("");
    this.by.set(n.id, el);
    return el;
  }
  full(data) {
    this.by.clear();
    const root = (data.node.childNodes ?? []).find((n) => n.type === 2) ?? data.node, el = this.make(root);
    this.doc.documentElement?.remove(); // a page may have only one root, even for a moment
    this.doc.append(el);
    this.by.set(data.node.id, this.doc);
    this.scroll = [data.initialOffset?.left ?? 0, data.initialOffset?.top ?? 0];
    this.win.scrollTo(...this.scroll);
  }
  change(d) {
    if (d.source === 0) {
      for (const x of d.removes ?? []) this.by.get(x.id)?.remove();
      let l = d.adds ?? [];
      for (let round = 0; l.length && round < 20; round++) { // a neighbour can come later in the list
        const wait = [];
        for (const x of l) {
          const p = this.by.get(x.parentId), next = x.nextId ? this.by.get(x.nextId) : null;
          if (!p?.append && p !== this.doc || x.nextId && !next && round < 19) { wait.push(x); continue; }
          const n = this.make(x.node, p.namespaceURI === SVG);
          try { p.insertBefore(n, next?.parentNode === p ? next : null); } catch { /* it does not fit there */ }
        }
        if (wait.length === l.length) break;
        l = wait;
      }
      for (const x of d.texts ?? []) { const n = this.by.get(x.id); if (n) n.textContent = n.parentNode?.nodeName === "STYLE" ? clean(x.value ?? "") : x.value ?? ""; }
      for (const x of d.attributes ?? []) { const n = this.by.get(x.id); if (n?.setAttribute) for (const [k, v] of Object.entries(x.attributes)) setAttr(n, k, v); }
    } else if (d.source === 3) {
      const n = this.by.get(d.id);
      if (n === this.doc) this.win.scrollTo(d.x, d.y); else if (n && "scrollTop" in n) { n.scrollTop = d.y; n.scrollLeft = d.x; }
    } else if (d.source === 5) {
      const n = this.by.get(d.id);
      if (n && "value" in n) { if (/^(checkbox|radio)$/.test(n.type)) n.checked = d.isChecked; else n.value = d.text ?? ""; }
    } else if (d.source === 8) {
      const s = this.by.get(d.id)?.sheet;
      if (s) for (const a of d.adds ?? []) try { s.insertRule(clean(a.rule), Math.min(Array.isArray(a.index) ? 0 : a.index ?? s.cssRules.length, s.cssRules.length)); } catch { /* a rule this browser does not know */ }
    }
  }
}

const clock = (ms) => `${Math.floor(ms / 60000)}:${String(Math.floor(ms / 1000) % 60).padStart(2, "0")}`;

/** What somebody did, in words next to the picture. */
function steps(l, from) {
  const out = [];
  for (const e of l) {
    if (e.type === 5 && e.data?.tag === "breadcrumb") {
      const p = e.data.payload ?? {}, c = String(p.category ?? ""), at = (p.timestamp > 1e11 ? p.timestamp : p.timestamp * 1000) - from, last = String(p.message ?? "").split(" > ").pop().slice(0, 80);
      if (/^ui\.(click|slowClickDetected|multiClick)$/.test(c)) out.push([at, c === "ui.click" ? "Pressed" : "Pressed, and nothing happened", last, c === "ui.click" ? "" : "warn"]);
      else if (c === "ui.input") out.push([at, "Typed into", last, ""]);
      else if (c === "navigation") out.push([at, "Went to", String(p.data?.to ?? "").slice(0, 80), ""]);
      else if (p.level === "error" || c === "sentry.event") out.push([at, "Error", String(p.message ?? "").slice(0, 120), "bad"]);
    }
  }
  return out.sort((a, b) => a[0] - b[0]).filter((x, i, a) => !i || x[2] !== a[i - 1][2] || x[0] - a[i - 1][0] > 400).slice(0, 200);
}

export function player(events) {
  const l = events.filter((e) => e && typeof e.timestamp === "number" && e.data).map((e) => (e.timestamp < 1e11 ? { ...e, timestamp: e.timestamp * 1000 } : e)).sort((a, b) => a.timestamp - b.timestamp);
  const first = l.findIndex((e) => e.type === 2);
  if (first < 0) return h("p.warn", "This recording has no picture of the page. The start of it did not arrive.");
  const from = l[first].timestamp, end = Math.max(1, l[l.length - 1].timestamp - from), meta = l.slice(0, first + 1).reverse().find((e) => e.type === 4)?.data ?? { width: 1280, height: 800 };
  const frame = h("iframe.vf", { sandbox: "allow-same-origin", srcdoc: "<!doctype html>", tabindex: "-1", title: "Recording" }), dot = h("i.vdot"), stage = h("div.vs", frame, dot), wrap = h("div.vw", stage);
  let W = meta.width || 1280, H = meta.height || 800, page, at = 0, i = first, on = false, last = 0, fast = 1, raf = 0;
  const fit = () => { const k = Math.min(1, el.clientWidth / W, 360 / H); frame.style.width = W + "px"; frame.style.height = H + "px"; stage.style.transform = `scale(${k})`; stage.style.width = W + "px"; stage.style.height = H + "px"; wrap.style.height = H * k + "px"; wrap.style.maxWidth = W * k + "px"; };
  const apply = (e) => {
    try {
      if (e.type === 2) page.full(e.data);
      else if (e.type === 4) { W = e.data.width || W; H = e.data.height || H; fit(); }
      else if (e.type === 3) {
        const d = e.data;
        if (d.source === 4) { W = d.width; H = d.height; fit(); }
        else if (d.source === 1 || d.source === 6) { const p = d.positions?.at(-1); if (p) dot.style.translate = `${p.x}px ${p.y}px`; }
        else if (d.source === 2) { if (d.x !== undefined) dot.style.translate = `${d.x}px ${d.y}px`; if (d.type === 2) { dot.classList.remove("hit"); void dot.offsetWidth; dot.classList.add("hit"); } }
        else page.change(d);
      }
    } catch { /* one broken change must not end the recording */ }
  };
  const seek = (t) => {
    if (!frame.contentDocument) return;
    t = Math.min(end, Math.max(0, t));
    if (t < at || !page) { let s = first; for (let k = first; k < l.length && l[k].timestamp - from <= t; k++) if (l[k].type === 2) s = k; page = new Page(frame); i = s; }
    while (i < l.length && l[i].timestamp - from <= t) apply(l[i++]);
    at = t; bar.value = String(Math.round((1000 * t) / end)); time.textContent = `${clock(at)} / ${clock(end)}`;
    for (const b of list.children) b.setAttribute("aria-current", String(Math.abs(b.dataset.at - at) < 400));
  };
  const tick = (now) => {
    if (!on || !wrap.isConnected) { on = false; return; }
    let t = at + (now - last) * fast; last = now;
    const next = l[i]?.timestamp - from;
    if (next - t > 3000) t = next - 500; // nobody did anything here
    seek(t);
    if (at >= end) { play.textContent = verb[0]; on = false; } else raf = requestAnimationFrame(tick);
  };
  const verb = lang === "pl" ? ["Odtwórz", "Zatrzymaj"] : ["Play", "Pause"];
  const play = h("button.btn.pri", { onclick: () => { on = !on; play.textContent = verb[on ? 1 : 0]; if (on) { if (at >= end) seek(0); last = performance.now(); raf = requestAnimationFrame(tick); } } });
  play.textContent = verb[0];
  const bar = h("input.vbar", { type: "range", min: "0", max: "1000", value: "0", "aria-label": "Place in the recording", oninput: () => seek((end * bar.value) / 1000) }), time = h("span.faint.mono");
  const speed = h("button.btn.lnk", { "aria-label": "Speed", onclick: () => { fast = fast === 1 ? 2 : fast === 2 ? 4 : 1; speed.textContent = fast + "×"; } }); speed.textContent = "1×";
  const what = steps(l, from), list = h("div.vsteps", what.map(([t, w, x, c]) => h("button.vstep", { "data-at": String(Math.max(0, t)), onclick: () => seek(Math.max(0, t)) }, h("span.faint.mono", clock(Math.max(0, t))), h("span" + (c ? "." + c : ""), w), h("span.mono.ell", verbatim(() => h("span", x))))));
  const el = h("div.visit", wrap, h("div.vctl", play, bar, time, speed), what.length ? [h("h3", "What happened"), list] : null);
  frame.onload = () => { page = null; fit(); seek(at); };
  new ResizeObserver(fit).observe(el);
  return el;
}
