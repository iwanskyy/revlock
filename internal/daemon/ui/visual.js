import { t as said } from "./lang.js";
// The three pictures: the river of work, the feature tree and the file map.
// All of them are drawn from data and stand still for people who asked for less motion.
export const still = matchMedia("(prefers-reduced-motion: reduce)");
const C = { bg: "#0f1011", s2: "#23252a", line: "#303338", t1: "#fff", t2: "#d0d6e0", t3: "#8a8f98", bad: "#f06a6a", ask: "#de9463", ok: "#3fb95c" };
const NS = "http://www.w3.org/2000/svg";
const svg = (n, a = {}) => { const e = document.createElementNS(NS, n); for (const [k, v] of Object.entries(a)) e.setAttribute(k, v); return e; };
const ease = (t) => 1 - Math.pow(1 - t, 3);
const lerp = (a, b, t) => a + (b - a) * t;
const clamp = (v, a, b) => Math.min(b, Math.max(a, v));

// --- the river: main runs left to right, every lane leaves it, passes the stages and comes back ---

const STAGE = { working: 0, failed: 0, conflict: 0, queued: 1, checking: 1, ready: 2 };
export class River {
  constructor(open) {
    this.open = open;
    this.el = document.createElement("div");
    this.el.className = "river";
    this.svg = svg("svg", { "aria-hidden": "true" });
    this.el.append(this.svg);
    this.lanes = new Map();
    this.first = true;
    new ResizeObserver(() => this.data && this.el.clientWidth !== this.w && this.layout(true)).observe(this.el);
  }
  set(data) { this.data = data; this.layout(); }
  layout(jump) {
    const { commits, lanes, live, main } = this.data, w = this.el.clientWidth;
    if (!w) return;
    const small = w < 620, top = 48, gap = small ? 52 : 40, at = (l) => commits.findIndex((c) => c.sha === l.base) >>> 0, active = lanes.filter((l) => l.active).sort((a, b) => at(a) - at(b)); // the newest start on top, so no line crosses another
    const H = top + Math.max(1, active.length) * gap + 26;
    this.w = w; this.top = top;
    this.x = small ? [w * 0.42, w * 0.66, w * 0.9] : [w * 0.56, w * 0.76, w * 0.93];
    this.svg.setAttribute("viewBox", `0 0 ${w} ${H}`);
    this.svg.style.height = this.el.style.height = H + "px";
    // the main branch
    const n = Math.min(commits.length, small ? 5 : 9), list = commits.slice(0, n).reverse(), tipX = small ? w * 0.3 : w * 0.4;
    const cx = (i) => (n < 2 ? tipX : lerp(14, tipX, i / (n - 1)));
    this.tip = tipX;
    this.at = new Map(list.map((c, i) => [c.sha, cx(i)]));
    this.fixed?.remove();
    const g = (this.fixed = svg("g"));
    g.append(svg("line", { x1: 4, x2: tipX, y1: top, y2: top, class: "rv-main" }), svg("line", { x1: tipX, x2: w - 4, y1: top, y2: top, class: "rv-next" }));
    list.forEach((c, i) => {
      const last = i === list.length - 1;
      g.append(svg("circle", { cx: cx(i), cy: top, r: last ? 6 : 4, class: "rv-c " + c.check + (last ? " tip" : "") }));
    });
    this.svg.prepend(g);
    this.el.querySelectorAll(".rv-pin,.rv-stage,.rv-none").forEach((e) => e.remove());
    const tag = (cls, x, y, ...t) => { const e = document.createElement("span"); e.className = cls; e.style.left = x + "px"; e.style.top = y + "px"; e.append(...t); this.el.append(e); return e; };
    const pins = new Map();
    for (const e of live) { const k = this.at.has(e.sha) ? e.sha : list[0]?.sha; if (k) pins.set(k, [...(pins.get(k) ?? []), e]); }
    for (const [k, l] of pins) { const p = tag("rv-pin", this.at.get(k), top - 12, l.map((e) => `${e.name} ${e.version}`).join(", ")); if (this.at.get(k) < 90) p.classList.add("l"); }
    if (w > 360) tag("rv-stage", tipX, 6, main).classList.add("m");
    ["Working", "Checking", "Ready"].forEach((s, i) => { const e = tag("rv-stage", this.x[i], 6, said(s)); if (i === 2) e.classList.add("r"); });
    if (!active.length) tag("rv-none", small ? 14 : tipX + 24, top + 26, "Nobody is working on anything right now.");
    // lanes
    const ids = new Set(active.map((l) => l.id));
    active.forEach((l, i) => {
      let o = this.lanes.get(l.id);
      if (!o) {
        o = { path: svg("path", { class: "rv-l" }), flow: svg("path", { class: "rv-f" }), head: svg("circle", { r: 5 }), x: null, y: null };
        o.label = document.createElement("button");
        o.label.onclick = () => this.open(o.l);
        this.svg.append(o.path, o.flow, o.head);
        this.el.append(o.label);
        this.lanes.set(l.id, o);
      }
      o.l = l;
      const from = this.at.get(l.base) ?? 14, to = { x: this.x[STAGE[l.state] ?? 0], y: top + gap * (i + 1), from };
      o.path.setAttribute("class", "rv-l " + l.state);
      o.flow.setAttribute("class", "rv-f" + (l.busy ? " on" : ""));
      o.head.setAttribute("class", `rv-h ${l.state}${l.busy ? " on" : ""}`);
      o.label.className = "rv-t " + l.state;
      o.label.replaceChildren(...["b", "span"].map((t, k) => { const e = document.createElement(t); e.textContent = k ? said(l.note) : l.title; return e; }));
      this.move(o, to, jump ? 0 : this.first ? 900 + i * 90 : 700, this.first || o.x == null);
    });
    for (const [id, o] of this.lanes) if (!ids.has(id)) {
      this.lanes.delete(id);
      o.label.remove();
      const gone = lanes.find((l) => l.id === id)?.state === "landed";
      this.move(o, gone ? { x: this.tip, y: top, from: o.from } : { x: o.x, y: o.y, from: o.from }, 700, false, () => { o.path.remove(); o.flow.remove(); o.head.remove(); if (gone) this.splash(); });
      if (!gone) for (const e of [o.path, o.flow, o.head]) e.style.opacity = 0;
    }
    this.clash(active);
    this.first = false;
  }
  curve(from, x, y) {
    const a = this.top, k = this.w < 620 ? 22 : 40, r = Math.min(from + k * 2, x);
    return `M${from} ${a}C${from + k} ${a} ${r - k} ${y} ${r} ${y}L${x} ${y}`;
  }
  put(o, x, y, from) {
    Object.assign(o, { x, y, from });
    const d = this.curve(from, x, y);
    o.path.setAttribute("d", d); o.flow.setAttribute("d", d);
    o.head.setAttribute("cx", x); o.head.setAttribute("cy", y);
    const left = this.tip + (this.w < 620 ? 46 : 84);
    o.label.style.left = left + "px"; o.label.style.top = y - 25 + "px";
    o.label.style.maxWidth = this.w - left - 8 + "px";
  }
  move(o, to, ms, grow, then) {
    cancelAnimationFrame(o.raf);
    if (still.matches || !ms || document.hidden) { this.put(o, to.x, to.y, to.from); then?.(); return; }
    const a = grow ? { x: to.from, y: to.y, from: to.from } : { x: o.x, y: o.y, from: o.from }, t0 = performance.now();
    const step = (t) => {
      const k = ease(clamp((t - t0) / ms, 0, 1));
      this.put(o, lerp(a.x, to.x, k), lerp(a.y, to.y, k), lerp(a.from, to.from, k));
      k < 1 ? (o.raf = requestAnimationFrame(step)) : then?.();
    };
    this.put(o, a.x, a.y, a.from);
    o.raf = requestAnimationFrame(step);
  }
  /** Two lanes that changed the same lines are tied together, so a clash is seen before anybody merges. */
  clash(active) {
    this.ties?.remove();
    this.ties = svg("g");
    if (this.w < 620) return; // no room beside the text, which says the same
    const y = new Map(active.map((l, i) => [l.id, [this.x[STAGE[l.state] ?? 0], this.top + (this.w < 620 ? 58 : 50) * (i + 1)]]));
    for (const l of active) for (const o of l.overlaps) if (o.kind === "conflict" && +o.lane > +l.id && y.has(o.lane)) {
      const [x1, y1] = y.get(l.id), [x2, y2] = y.get(o.lane), b = Math.max(x1, x2) + 26;
      this.ties.append(svg("path", { d: `M${x1 + 7} ${y1}C${b} ${y1} ${b} ${y2} ${x2 + 7} ${y2}`, class: "rv-x" }));
    }
    this.svg.append(this.ties);
  }
  splash() {
    const c = svg("circle", { cx: this.tip, cy: this.top, r: 6, class: "rv-s" });
    this.svg.append(c);
    c.addEventListener("animationend", () => c.remove());
    if (still.matches) c.remove();
  }
}

// --- shared canvas: pan, zoom, hover, and a loop that only runs while there is something to show ---

class Scene {
  constructor(pick) {
    this.pick = pick;
    this.el = document.createElement("canvas");
    this.el.className = "scene";
    this.g = this.el.getContext("2d");
    this.v = { x: 0, y: 0, k: 1 }; this.goal = { x: 0, y: 0, k: 1 };
    this.hover = null; this.sel = null; this.hit = null; this.t0 = performance.now();
    const at = (e) => { const b = this.el.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
    const world = ([x, y]) => [(x - this.w / 2 - this.v.x) / this.v.k, (y - this.h / 2 - this.v.y) / this.v.k];
    let drag = null;
    this.el.onpointerdown = (e) => { drag = { p: at(e), x: this.goal.x, y: this.goal.y, far: 0 }; this.el.setPointerCapture(e.pointerId); };
    this.el.onpointermove = (e) => {
      const p = at(e);
      if (drag) {
        const dx = p[0] - drag.p[0], dy = p[1] - drag.p[1];
        drag.far = Math.max(drag.far, Math.hypot(dx, dy));
        if (drag.far > 4) { this.goal.x = this.v.x = drag.x + dx; this.goal.y = this.v.y = drag.y + dy; this.wake(); }
        return;
      }
      const h = this.find(...world(p));
      if (h !== this.hover) { this.hover = h; this.el.style.cursor = h ? "pointer" : "grab"; this.wake(); }
    };
    this.el.onpointerup = (e) => { if (drag && drag.far <= 4) { const h = this.find(...world(at(e))); this.sel = h; this.pick(h); this.wake(); } drag = null; };
    this.el.onpointercancel = () => (drag = null);
    this.el.onpointerleave = () => { if (this.hover) { this.hover = null; this.wake(); } };
    this.el.addEventListener("wheel", (e) => {
      if (!e.ctrlKey && !e.metaKey) return; // plain scrolling still scrolls the page
      e.preventDefault();
      this.zoom(Math.exp(-e.deltaY * 0.01), at(e));
    }, { passive: false });
    new ResizeObserver(() => this.size()).observe(this.el);
    document.addEventListener("visibilitychange", () => this.wake());
  }
  zoom(f, [px, py] = [this.w / 2, this.h / 2]) {
    const g = this.goal, k = clamp(g.k * f, 0.3, 5), r = k / g.k, x = px - this.w / 2, y = py - this.h / 2;
    Object.assign(g, { x: x - (x - g.x) * r, y: y - (y - g.y) * r, k });
    this.wake();
  }
  size() {
    const w = this.el.clientWidth, h = this.el.clientHeight, d = Math.min(2, devicePixelRatio || 1);
    if (!w || !h) return;
    this.w = w; this.h = h;
    this.el.width = w * d; this.el.height = h * d;
    this.d = d;
    this.fit(true);
  }
  fit(now) {
    if (!this.box || !this.w) return;
    const [a, b, c, d] = this.box, k = clamp(Math.min(this.w / (c - a + 40), this.h / (d - b + 40)), 0.25, 1.6);
    this.goal = { k, x: (-(a + c) / 2) * k, y: (-(b + d) / 2) * k };
    if (now) this.v = { ...this.goal };
    this.wake();
  }
  wake() { if (!this.raf) this.raf = requestAnimationFrame((t) => this.tick(t)); }
  tick(t) {
    this.raf = 0;
    if (!this.el.isConnected || !this.w || document.hidden) return;
    let move = false;
    for (const k of ["x", "y", "k"]) { const d = this.goal[k] - this.v[k]; if (Math.abs(d) > 0.002) { this.v[k] += still.matches ? d : d * 0.18; move = true; } }
    const g = this.g;
    g.setTransform(this.d, 0, 0, this.d, 0, 0);
    g.clearRect(0, 0, this.w, this.h);
    g.setTransform(this.d * this.v.k, 0, 0, this.d * this.v.k, this.d * (this.w / 2 + this.v.x), this.d * (this.h / 2 + this.v.y));
    if (this.draw(g, t) || move) this.wake();
  }
}
const text = (g, s, x, y, size, color, align = "center") => { g.font = `${size}px Manrope, system-ui, sans-serif`; g.textAlign = align; g.textBaseline = "middle"; g.lineWidth = 6; g.strokeStyle = C.bg; g.lineJoin = "round"; g.strokeText(s, x, y); g.fillStyle = color; g.fillText(s, x, y); };

const widths = new Map();
const wide = (g, s, size) => { let w = widths.get(s); if (w == null) { if (widths.size > 5000) widths.clear(); g.font = "100px Manrope, system-ui, sans-serif"; w = g.measureText(s).width / 100; if (!document.fonts || document.fonts.check("12px Manrope")) widths.set(s, w); } return w * size; };
/** A long name goes on two lines. */
function lines(s) {
  let cut = s.length > 22 ? s.lastIndexOf(" ", 22) : -1;
  if (cut < 0) return [s.length > 26 ? s.slice(0, 25) + "…" : s];
  const rest = s.slice(cut + 1);
  return [s.slice(0, cut), rest.length > 22 ? rest.slice(0, 21) + "…" : rest];
}
/** Keeps names on a drawing apart: a name is drawn only where nothing else is. */
class Room {
  boxes = [];
  free(x, y, w, h, but) { return this.boxes.every((b) => b[4] === but || b[0] >= x + w || b[0] + b[2] <= x || b[1] >= y + h || b[1] + b[3] <= y); }
  take(x, y, w, h, who = null) { this.boxes.push([x, y, w, h, who]); }
  /** Finds a place under, over or beside a circle. Returns the middle of the first line and how it is aligned. */
  around(who, x, y, r, w, h, size) {
    for (const [bx, by, align] of [[x - w / 2, y + r + 5, "center"], [x - w / 2, y - r - 5 - h, "center"], [x + r + 7, y - h / 2, "left"], [x - r - 7 - w, y - h / 2, "right"]]) {
      if (this.free(bx, by, w, h, who)) { this.take(bx, by, w, h, null); return [align === "center" ? x : align === "left" ? bx : bx + w, by + size / 2, align]; }
    }
  }
}

// --- the feature tree: the core in the middle, what matters most closest to it ---

const RING = { key: 150, support: 215, side: 275, "": 200 };
export class Tree extends Scene {
  set(tree) {
    this.fx = this.el.clientWidth && this.el.clientWidth < this.el.clientHeight * 1.1 ? 0.8 : 1.25; // tall on a phone, wide on a desk
    const old = new Map((this.nodes ?? []).map((n) => [n.f.id, n]));
    this.nodes = tree.features.map((f) => ({ f, kids: [], grow: old.get(f.id)?.grow ?? 0, x: 0, y: 0, was: old.get(f.id)?.now }));
    this.by = new Map(this.nodes.map((n) => [n.f.id, n]));
    this.roots = [];
    for (const n of this.nodes) { const p = this.by.get(n.f.parent); n.up = p; (p ? p.kids : this.roots).push(n); }
    const leaves = (n) => (n.w = n.kids.reduce((s, k) => s + leaves(k), 0) || 1);
    // One root sits in the middle. Without a core there is nothing to put there, so all branches start from an empty centre.
    const hub = this.roots.length === 1 ? this.roots[0] : { f: { id: "", title: "", lines: 0, role: "" }, kids: this.roots, x: 0, y: 0, empty: true };
    leaves(hub);
    const place = (n, a, b, r0) => {
      let at = a;
      // Big and small branches take turns, so labels of neighbours do not run into each other.
      const kids = [...n.kids].sort((p, q) => q.w - p.w), mixed = [];
      while (kids.length) { mixed.push(kids.shift()); if (kids.length) mixed.push(kids.pop()); }
      for (const k of mixed) {
        const span = ((b - a) * k.w) / n.w, mid = at + span / 2, r = Math.max(RING[k.f.role] ?? 200, n === hub ? 0 : r0 + 60); // the ring always tells how important it is
        k.a = mid; k.r = r; k.x = Math.cos(mid) * r * this.fx; k.y = Math.sin(mid) * r;
        place(k, at, at + span, r);
        at += span;
      }
    };
    hub.x = hub.y = 0;
    place(hub, -Math.PI / 2, Math.PI * 1.5, 0);
    for (const n of this.nodes) n.size = n === hub ? 34 : clamp(6 + Math.sqrt(n.f.lines) / 5, 8, 24) * (n.f.role === "side" ? 0.8 : 1);
    const xs = this.nodes.map((n) => n.x), ys = this.nodes.map((n) => n.y);
    this.box = [Math.min(...xs, 0) - 90, Math.min(...ys, 0) - 50, Math.max(...xs, 0) + 90, Math.max(...ys, 0) + 60];
    this.hub = hub;
    const as = this.nodes.filter((n) => n.a != null).map((n) => ((n.a % 6.2832) + 6.2832) % 6.2832).sort((a, b) => a - b); // ring names go into the widest gap
    let gap = 0; this.free = 1.6;
    as.forEach((a, i) => { const b = as[i + 1] ?? as[0] + 6.2832; if (b - a > gap) (gap = b - a), (this.free = (a + b) / 2); });
    const born = this.nodes.map((n) => n.f.born).filter(Boolean);
    this.from = Math.min(...born, Date.now() / 1000); this.to = Date.now() / 1000;
    this.time ??= Infinity;
    this.sel = this.by.get(this.sel?.f.id) ?? null;
    this.fit(!old.size);
  }
  find(x, y) {
    let best = null, d = 1e9;
    for (const n of this.nodes ?? []) { const q = Math.hypot(n.x - x, n.y - y); if (q < n.size + 12 && q < d && n.grow > 0.5) (best = n), (d = q); }
    return best;
  }
  focus(id) { this.sel = this.by?.get(id) ?? null; this.wake(); }
  /** Replays how the product grew, from the first feature to today. */
  play(tick, done) {
    if (still.matches) { this.time = Infinity; done(); return; }
    this.time = this.from - 1;
    for (const n of this.nodes) n.grow = 0;
    const t0 = performance.now(), ms = 7000;
    const step = (t) => {
      const k = clamp((t - t0) / ms, 0, 1);
      this.time = lerp(this.from, this.to, k); tick(k, this.time); this.wake();
      if (k < 1 && this.el.isConnected) this.playing = requestAnimationFrame(step); else { this.time = Infinity; this.playing = 0; done(); }
    };
    cancelAnimationFrame(this.playing);
    this.playing = requestAnimationFrame(step);
  }
  draw(g, t) {
    const calm = still.matches, s = t / 1000, on = this.hover ?? this.sel;
    let busy = false;
    const lit = new Set();
    if (on) { lit.add(on.f.id); for (const i of [...on.f.builds_on, ...on.f.carries]) lit.add(i); for (let p = on.up; p; p = p.up) lit.add(p.f.id); for (const k of on.kids) lit.add(k.f.id); }
    const dim = (n) => (this.match ? (this.match.has(n.f.id) ? 1 : 0.18) : on ? (lit.has(n.f.id) ? 1 : 0.28) : 1);
    const pos = (n) => { // a feature that became more important glides towards the core
      n.now = calm || !n.was ? [n.x, n.y] : [lerp(n.was[0], n.x, 0.07), lerp(n.was[1], n.y, 0.07)];
      if (n.was) n.was = Math.hypot(n.now[0] - n.x, n.now[1] - n.y) < 0.3 ? null : n.now;
      return calm || n === this.hub ? n.now : [n.now[0] + Math.sin(s * 0.5 + n.a * 5) * 2.5, n.now[1] + Math.cos(s * 0.43 + n.a * 3) * 2.5];
    };
    for (const n of this.nodes) {
      const want = (!n.f.born || n.f.born <= this.time) && (!n.up || n.up.grow > 0.4 || n.up === this.hub) ? 1 : 0;
      if (Math.abs(want - n.grow) > 0.005) { n.grow = calm ? want : n.grow + (want - n.grow) * 0.09; busy = true; } else n.grow = want;
      n.p = pos(n);
    }
    // rings: how far from the core
    if (!this.nodes.some((n) => n.f.role)) { /* folders only, no roles to show */ } else for (const [r, l] of [[RING.key, "key"], [RING.support, "supporting"], [RING.side, "side"]]) {
      g.beginPath(); g.ellipse(0, 0, r * this.fx, r, 0, 0, 7); g.strokeStyle = "#1a1c20"; g.lineWidth = 1; g.stroke();
    }
    for (const n of this.nodes) {
      const p = n.up ?? (n === this.hub ? null : this.hub);
      if (!p || n.grow < 0.01) continue;
      const [x1, y1] = p.p ?? [0, 0], [x2, y2] = n.p, q = 0.45, c1 = [lerp(x1, x2, q) - (y2 - y1) * 0.09, lerp(y1, y2, q) + (x2 - x1) * 0.09];
      const e = ease(n.grow), ex = (1 - e) ** 2 * x1 + 2 * (1 - e) * e * c1[0] + e * e * x2, ey = (1 - e) ** 2 * y1 + 2 * (1 - e) * e * c1[1] + e * e * y2;
      g.globalAlpha = dim(n);
      g.beginPath(); g.moveTo(x1, y1); g.quadraticCurveTo(lerp(x1, c1[0], e), lerp(y1, c1[1], e), ex, ey);
      g.setLineDash(n.f.state === "planned" ? [3, 5] : []);
      g.strokeStyle = { key: "#7d828c", support: "#4a4e57" }[n.f.role] ?? "#363a42"; g.lineWidth = { key: 3.2, support: 2 }[n.f.role] ?? 1.3; g.lineCap = "round"; g.stroke(); g.setLineDash([]);
      if (n.f.lanes.length && !calm && n.grow > 0.95) { // work flows out along the branch
        const k = (s * 0.35 + n.a) % 1, bx = (1 - k) ** 2 * x1 + 2 * (1 - k) * k * c1[0] + k * k * x2, by = (1 - k) ** 2 * y1 + 2 * (1 - k) * k * c1[1] + k * k * y2;
        g.beginPath(); g.arc(bx, by, 2.4, 0, 7); g.fillStyle = C.t1; g.fill();
      }
    }
    g.globalAlpha = 1;
    if (on) for (const [l, back] of [[on.f.builds_on, 0], [on.f.carries, 1]]) for (const i of l) { // what rests on what
      const o = this.by.get(i);
      if (!o || o.grow < 0.5) continue;
      const [a, b] = back ? [o.p, on.p] : [on.p, o.p], m = [(a[0] + b[0]) / 2 * 0.55, (a[1] + b[1]) / 2 * 0.55];
      g.beginPath(); g.moveTo(...a); g.quadraticCurveTo(...m, ...b); g.strokeStyle = "rgba(208,214,224,.55)"; g.lineWidth = 1; g.setLineDash([2, 5]); g.lineDashOffset = calm ? 0 : -s * 14; g.stroke(); g.setLineDash([]);
    }
    for (const n of this.nodes) {
      const f = n.f, [x, y] = n.p, r = n.size * ease(n.grow);
      if (r < 0.5) continue;
      g.globalAlpha = dim(n);
      if (f.lanes.length && !calm) { const k = (s * 0.6) % 1; g.beginPath(); g.arc(x, y, r + 3 + k * 16, 0, 7); g.strokeStyle = `rgba(255,255,255,${0.35 * (1 - k)})`; g.lineWidth = 1.2; g.stroke(); }
      g.beginPath(); g.arc(x, y, r, 0, 7);
      g.fillStyle = f.role === "core" ? "#e5e5e6" : f.role === "key" ? "#3a3e47" : f.role === "support" ? "#23252a" : "#161718"; g.fill();
      g.strokeStyle = this.sel === n ? C.t1 : f.role === "core" ? "#e5e5e6" : "#4a4e57"; g.lineWidth = this.sel === n ? 2 : 1; g.setLineDash(f.state === "planned" ? [3, 3] : []); g.stroke(); g.setLineDash([]);
      if (f.tested > 0 && n !== this.hub) { g.beginPath(); g.arc(x, y, r + 3.5, -Math.PI / 2, -Math.PI / 2 + (Math.PI * 2 * f.tested) / 100); g.strokeStyle = "#8a8f98"; g.lineWidth = 1.5; g.stroke(); }
      if (f.crashes) { g.beginPath(); g.arc(x + r * 0.75, y - r * 0.75, 4.5, 0, 7); g.fillStyle = C.bad; g.fill(); g.strokeStyle = C.bg; g.lineWidth = 2; g.stroke(); }
      if (f.doubt) { g.beginPath(); g.arc(x - r * 0.75, y - r * 0.75, 4, 0, 7); g.fillStyle = C.ask; g.fill(); g.strokeStyle = C.bg; g.lineWidth = 2; g.stroke(); }
      g.globalAlpha = 1;
    }
    // Names come last, the important ones first. Each looks for a free spot around its circle, measured where the circle rests, so nothing jumps.
    const room = new Room(), z = 1 / Math.min(1, Math.max(0.72, this.v.k)), rank = { core: 0, key: 1, support: 2 };
    for (const n of this.nodes) if (n.grow > 0.6) room.take(n.now[0] - n.size - 2, n.now[1] - n.size - 2, n.size * 2 + 4, n.size * 2 + 4, n);
    for (const n of [...this.nodes].sort((a, b) => lit.has(b.f.id) - lit.has(a.f.id) || (b === this.hub) - (a === this.hub) || (rank[a.f.role] ?? 3) - (rank[b.f.role] ?? 3))) {
      if (n.grow <= 0.6) continue;
      const f = n.f, l = lines(f.title), size = (f.role === "core" || n === this.hub ? 15 : f.role === "key" ? 13 : 12) * z;
      const at = room.around(n, ...n.now, n.size, Math.max(...l.map((s) => wide(g, s, size))) + 6, l.length * size * 1.2 + 4, size);
      if (!at) continue;
      g.globalAlpha = dim(n);
      l.forEach((s, i) => text(g, s, at[0] + n.p[0] - n.now[0], at[1] + n.p[1] - n.now[1] + i * size * 1.2, size, f.role === "side" ? C.t3 : f.role === "core" || lit.has(f.id) ? C.t1 : C.t2, at[2]));
    }
    g.globalAlpha = 1;
    if (this.nodes.some((n) => n.f.role)) for (const [r, l] of [[RING.key, "key"], [RING.support, "supporting"], [RING.side, "side"]]) {
      const w = wide(g, l, 11 * z) + 8;
      for (let i = 0; i < 24; i++) { // starts in the widest gap and walks along the ring until it finds an empty place
        const a = this.free + (i % 2 ? 1 : -1) * Math.ceil(i / 2) * 0.26, x = Math.cos(a) * r * this.fx, y = Math.sin(a) * r;
        if (!room.free(x - w / 2, y - 8 * z, w, 16 * z)) continue;
        room.take(x - w / 2, y - 8 * z, w, 16 * z);
        text(g, l, x, y, 11 * z, "#7b8089");
        break;
      }
    }
    return busy || (!calm && this.nodes.length > 0);
  }
}

// --- the file map: every file has a fixed place, next to the files it belongs with ---

export class Files extends Scene {
  set(map, tree) {
    const files = map.files, owner = new Map();
    if (tree && !tree.guessed) for (const f of tree.features) for (const p of f.files) owner.set(p, f);
    const groups = new Map();
    this.nodes = files.map((f, i) => { const o = owner.get(f.path), k = o ? o.title : f.area, n = { f, i, out: [], in: [], k }; (groups.get(k) ?? groups.set(k, []).get(k)).push(n); return n; });
    for (const [a, b] of map.links) this.nodes[a].out.push(b), this.nodes[b].in.push(a);
    [...this.nodes].sort((a, b) => a.f.last - b.f.last).forEach((n, i, l) => (n.hot = i / Math.max(1, l.length - 1))); // compared with the rest, so a young project has contrast too
    this.links = map.links; this.together = map.together; this.named = map.named;
    this.by = new Map(this.nodes.map((n) => [n.f.path, n]));
    const golden = Math.PI * (3 - Math.sqrt(5));
    this.groups = [...groups].map(([name, l]) => {
      l.sort((a, b) => b.in.length - a.in.length || (a.f.path < b.f.path ? -1 : 1)); // what others lean on sits in the middle
      l.forEach((n, i) => { n.size = clamp(2.2 + Math.sqrt(n.in.length) * 1.5, 2.4, 10); n.dx = Math.cos(i * golden) * 13 * Math.sqrt(i); n.dy = Math.sin(i * golden) * 13 * Math.sqrt(i); });
      return { name, l, r: 18 + 13 * Math.sqrt(l.length) };
    }).sort((a, b) => b.r - a.r || (a.name < b.name ? -1 : 1));
    // Circles are packed around the largest one, always in the same order, so the map looks the same tomorrow.
    const put = [];
    for (const g of this.groups) {
      let ok = !put.length; g.x = g.y = 0;
      for (let d = 6; !ok && d < 6000; d += 7) for (let a = 0; a < 6.28 && !ok; a += Math.max(0.05, 9 / d)) {
        g.x = Math.cos(a) * d * 1.45; g.y = Math.sin(a) * d;
        ok = put.every((o) => Math.hypot(o.x - g.x, o.y - g.y) > o.r + g.r + 20);
      }
      put.push(g);
      for (const n of g.l) (n.x = g.x + n.dx), (n.y = g.y + n.dy);
    }
    this.box = put.reduce(([a, b, c, d], g) => [Math.min(a, g.x - g.r), Math.min(b, g.y - g.r - 16), Math.max(c, g.x + g.r), Math.max(d, g.y + g.r)], [0, 0, 0, 0]);
    this.sel = this.by.get(this.sel?.f.path) ?? null;
    this.born ??= performance.now();
    this.fit(true);
  }
  focus(p) { this.sel = this.by?.get(p) ?? null; this.wake(); }
  find(x, y) {
    let best = null, d = 12 / this.v.k + 4;
    for (const n of this.nodes ?? []) { const q = Math.hypot(n.x - x, n.y - y) - n.size; if (q < d) (best = n), (d = q); }
    return best;
  }
  draw(g, t) {
    const on = this.hover ?? this.sel, k = this.v.k, age = still.matches ? 9 : (t - this.born) / 700, near = new Set();
    if (on) for (const i of [...on.out, ...on.in]) near.add(i);
    for (const c of this.groups) {
      g.beginPath(); g.arc(c.x, c.y, c.r, 0, 7); g.strokeStyle = "#1c1e22"; g.lineWidth = 1 / k; g.stroke();
    }
    const line = (a, b, col, w) => { const m = [(a.x + b.x) / 2 + (b.y - a.y) * 0.12, (a.y + b.y) / 2 - (b.x - a.x) * 0.12]; g.beginPath(); g.moveTo(a.x, a.y); g.quadraticCurveTo(...m, b.x, b.y); g.strokeStyle = col; g.lineWidth = w / k; g.stroke(); };
    if (!on && this.links.length < 1500) for (const [a, b] of this.links) line(this.nodes[a], this.nodes[b], this.match ? "rgba(138,143,152,.05)" : `rgba(138,143,152,${clamp(26 / this.links.length, 0.07, 0.22)})`, 0.8);
    if (on) {
      for (const i of on.out) line(on, this.nodes[i], "rgba(255,255,255,.55)", 1.1);
      for (const i of on.in) line(this.nodes[i], on, "rgba(208,214,224,.28)", 1);
      g.setLineDash([3 / k, 4 / k]);
      for (const [a, b] of this.together) if (a === on.i || b === on.i) near.add(a), near.add(b), line(this.nodes[a], this.nodes[b], "rgba(222,148,99,.7)", 1.1);
      g.setLineDash([]);
    }
    let busy = false;
    for (const n of this.nodes) {
      const e = ease(clamp(age - (n.i % 40) / 60, 0, 1)), hot = n.hot;
      if (e < 1) busy = true;
      const lit = !on || n === on || near.has(n.i), hit = !this.match || this.match.has(n.f.path);
      g.globalAlpha = hit ? (lit ? 1 : 0.22) : 0.12;
      g.beginPath(); g.arc(n.x, n.y, n.size * e, 0, 7);
      const c = Math.round(lerp(70, 235, hot * hot));
      g.fillStyle = this.live?.has(n.f.path) ? C.t1 : this.named[n.f.path] ? C.bad : `rgb(${c},${c + 3},${c + 9})`; g.fill();
      if (this.live?.has(n.f.path)) { const q = still.matches ? 0.3 : (t / 1400 + n.i) % 1; g.beginPath(); g.arc(n.x, n.y, n.size + 2 + q * 9, 0, 7); g.strokeStyle = `rgba(255,255,255,${0.6 * (1 - q)})`; g.lineWidth = 1 / k; g.stroke(); busy = !still.matches; }
      if (n === this.sel) { g.beginPath(); g.arc(n.x, n.y, n.size + 3 / k, 0, 7); g.strokeStyle = C.t1; g.lineWidth = 1.4 / k; g.stroke(); }
    }
    g.globalAlpha = 1;
    const room = new Room(), named = on ? [on, ...[...near].slice(0, 14).map((i) => this.nodes[i])] : k > 1.7 ? this.nodes.filter((n) => n.in.length > 1) : [];
    for (const n of named) {
      const s = n.f.path.split("/").pop(), at = room.around(n, n.x, n.y, n.size, wide(g, s, 11 / k) + 4 / k, 14 / k, 14 / k);
      if (at) text(g, s, at[0], at[1], 11 / k, n === on ? C.t1 : C.t2, at[2]);
    }
    for (const c of this.groups) {
      if (c.r * k <= 14) continue;
      let s = c.name.length > 26 ? (c.name.includes("/") ? "…" + c.name.slice(-25) : c.name.slice(0, 25) + "…") : c.name;
      const w = wide(g, s, 11.5 / k) + 6 / k, h = 15 / k;
      for (const y of [c.y - c.r - 9 / k, c.y + c.r + 10 / k]) if (room.free(c.x - w / 2, y - h / 2, w, h)) { room.take(c.x - w / 2, y - h / 2, w, h); text(g, s, c.x, y, 11.5 / k, C.t3); break; }
    }
    return busy;
  }
}
