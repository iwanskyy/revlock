// Three more ways to keep knowledge: a table, a free sheet with cards and arrows, and a picture of how all notes hang together.
// A table is kept as a Markdown table and a sheet in the open JSON Canvas format, so every other program can read them too.
import { h, S, act, toast, verbatim, jump, go } from "./app.js";
import { lang } from "./lang.js";

const cellsOf = (l) => l.trim().replace(/^\||\|$/g, "").replace(/\\\|/g, "\u0001").split("|").map((c) => c.trim().replace(/\u0001/g, "|"));
export const readTable = (s) => { const l = s.split("\n").filter((x) => x.trim().startsWith("|")).map(cellsOf), names = l.shift() ?? [""]; if (l[0]?.every((c) => /^:?-+:?$/.test(c))) l.shift(); return { names, rows: l.map((r) => names.map((_, i) => r[i] ?? "")) }; };
const writeTable = ({ names, rows }) => { const line = (r) => "| " + r.map((c) => String(c).replace(/\|/g, "\\|").replace(/\n/g, " ").trim()).join(" | ") + " |"; return [line(names), "|" + " --- |".repeat(names.length), ...rows.map(line)].join("\n"); };
const value = (s) => { const n = Number(s.replace(/\s/g, "").replace(",", ".").replace(/[^\d.+-]/g, "")); return /\d/.test(s) && !/[a-z]{4}/i.test(s) && !Number.isNaN(n) ? n : null; };
const order = (a, b) => { const x = value(a), y = value(b); return x != null && y != null && !/^\d{4}-\d\d/.test(a) ? x - y : a.localeCompare(b, lang); };

/** A table to look at: press a name to sort, type to filter. */
export function tableView(t, small) {
  let by = -1, up = 1, q = "";
  const body = h("tbody"), foot = h("tfoot"), heads = t.names.map((n, i) => h("th", h("button", { onclick: () => { up = by === i ? -up : 1; by = i; draw(); } }, verbatim(() => h("span", n)), h("i"))));
  const draw = () => {
    let l = t.rows.filter((r) => !q || r.join(" ").toLowerCase().includes(q));
    if (by >= 0) l = [...l].sort((a, b) => up * order(a[by], b[by]));
    body.replaceChildren(...l.slice(0, 500).map((r) => h("tr", r.map((c) => h("td", verbatim(() => h("span", c)))))));
    heads.forEach((e, i) => e.setAttribute("aria-sort", i === by ? (up > 0 ? "ascending" : "descending") : "none"));
    const sums = t.names.map((_, i) => { const v = l.map((r) => value(r[i])).filter((x) => x != null); return l.length > 1 && v.length === l.length && !/^\d{4}(-|$)/.test(l[0][i]) ? v.reduce((a, b) => a + b, 0) : null; });
    foot.replaceChildren(...(sums.some((x) => x != null) ? [h("tr", sums.map((x, i) => h("td.dim", x != null ? "Σ " + x.toLocaleString(lang, { maximumFractionDigits: 2 }) : i ? "" : `${l.length}`)))] : []));
  };
  draw();
  return [!small && t.rows.length > 5 && h("input.in", { type: "search", placeholder: "Show only rows with…", "aria-label": "Show only rows with…", oninput: (e) => { q = e.target.value.trim().toLowerCase(); draw(); } }), h("div.grid1", h("table", h("thead", h("tr", heads)), body, foot))];
}

/** A table to change. x.body always holds the newest text. */
export function tableEdit(x) {
  const t = readTable(x.body || "| Name | |\n| --- | --- |\n| | |"), box = h("div.grid1.edit");
  const keep = () => (x.body = writeTable(t));
  const draw = (row, col) => {
    const cell = (v, set, r, c) => h("input", { value: v, "aria-label": t.names[c] || "Name of the column", "data-at": r + ":" + c, oninput: (e) => { set(e.target.value); keep(); }, onkeydown: (e) => { const to = { Enter: [r + 1, c], ArrowDown: [r + 1, c], ArrowUp: [r - 1, c] }[e.key]; if (!to) return; e.preventDefault(); if (e.key === "Enter" && r === t.rows.length - 1) t.rows.push(t.names.map(() => "")), keep(), draw(r + 1, 0); else box.querySelector(`[data-at="${to.join(":")}"]`)?.focus(); }, onpaste: (e) => {
      const s = e.clipboardData.getData("text"); if (r < 0 || !/[\t\n]/.test(s.trim())) return; e.preventDefault(); // cells copied from another table
      s.replace(/\r/g, "").replace(/\n$/, "").split("\n").slice(0, 2000).forEach((l, i) => { while (t.rows.length <= r + i) t.rows.push(t.names.map(() => "")); l.split("\t").forEach((v, j) => { while (t.names.length <= c + j && t.names.length < 40) t.names.push(""), t.rows.forEach((q) => q.push("")); if (c + j < t.names.length) t.rows[r + i][c + j] = v; }); }); keep(); draw(r, c);
    } });
    box.replaceChildren(h("table", h("thead", h("tr", t.names.map((n, c) => h("th", h("span.with", cell(n, (v) => (t.names[c] = v), -1, c), t.names.length > 1 && h("button.btn.lnk", { "aria-label": "Take the column away", onclick: () => { t.names.splice(c, 1); t.rows.forEach((r) => r.splice(c, 1)); keep(); draw(); } }, "×")))), h("th", h("button.btn.lnk", { onclick: () => { t.names.push(""); t.rows.forEach((r) => r.push("")); keep(); draw(-1, t.names.length - 1); } }, "Column")))),
      h("tbody", t.rows.map((r, i) => h("tr", r.map((v, c) => h("td", cell(v, (n) => (t.rows[i][c] = n), i, c))), h("td", h("button.btn.lnk", { "aria-label": "Take the row away", onclick: () => { t.rows.splice(i, 1); if (!t.rows.length) t.rows.push(t.names.map(() => "")); keep(); draw(); } }, "×")))))));
    if (row != null) box.querySelector(`[data-at="${row}:${col}"]`)?.focus();
  };
  keep(); draw();
  return [box, h("div.acts", h("button.btn", { onclick: () => { t.rows.push(t.names.map(() => "")); keep(); draw(t.rows.length - 1, 0); } }, "Add a row"))];
}

const NS = "http://www.w3.org/2000/svg", svg = (n, a) => { const e = document.createElementNS(NS, n); for (const [k, v] of Object.entries(a)) e.setAttribute(k, v); return e; };

/** A free sheet. With edit, cards can be moved, written on and tied together. */
export function sheetView(x, edit) {
  let c; try { c = JSON.parse(x.body); } catch { c = {}; }
  c.nodes ??= []; c.edges ??= [];
  let from = null;
  const lines = svg("svg", {}), room = h("div.cvr", lines), box = h("div.cv", { tabindex: "0", role: "group", "aria-label": "Sheet with cards" }, room), els = new Map(), keep = () => { if (edit) x.body = JSON.stringify(c, null, 1); };
  const id = () => crypto.randomUUID().replace(/-/g, "").slice(0, 16), off = () => { const l = c.nodes; return l.length ? [Math.min(...l.map((n) => n.x)) - 40, Math.min(...l.map((n) => n.y)) - 40] : [0, 0]; };
  let [ox, oy] = off();
  const tie = () => {
    const at = Object.fromEntries(c.nodes.map((n) => [n.id, n])), w = Math.max(900, ...c.nodes.map((n) => n.x + n.width - ox + 200)), hh = Math.max(460, ...c.nodes.map((n) => n.y + n.height - oy + 160));
    room.style.width = w + "px"; room.style.height = hh + "px"; lines.setAttribute("width", w); lines.setAttribute("height", hh);
    lines.replaceChildren(...c.edges.filter((e) => at[e.fromNode] && at[e.toNode]).flatMap((e) => {
      const a = at[e.fromNode], b = at[e.toNode], dx = b.x + b.width / 2 - a.x - a.width / 2, dy = b.y + b.height / 2 - a.y - a.height / 2, side = Math.abs(dx) * (a.height + b.height) > Math.abs(dy) * (a.width + b.width);
      const p = side ? [a.x + (dx > 0 ? a.width : 0), a.y + a.height / 2, b.x + (dx > 0 ? 0 : b.width), b.y + b.height / 2] : [a.x + a.width / 2, a.y + (dy > 0 ? a.height : 0), b.x + b.width / 2, b.y + (dy > 0 ? 0 : b.height)], [x1, y1, x2, y2] = [p[0] - ox, p[1] - oy, p[2] - ox, p[3] - oy], m = side ? [(x1 + x2) / 2, y1, (x1 + x2) / 2, y2] : [x1, (y1 + y2) / 2, x2, (y1 + y2) / 2], turn = side ? (dx > 0 ? 0 : 180) : dy > 0 ? 90 : 270;
      const path = svg("path", { d: `M${x1} ${y1}C${m[0]} ${m[1]} ${m[2]} ${m[3]} ${x2} ${y2}`, class: "tie" }), tip = svg("path", { d: "M-9-5 0 0-9 5", transform: `translate(${x2} ${y2}) rotate(${turn})`, class: "tie" });
      if (edit) path.addEventListener("dblclick", () => { c.edges.splice(c.edges.indexOf(e), 1); keep(); tie(); });
      return [path, tip];
    }));
  };
  const card = (n) => {
    const text = n.type === "file" ? "[[" + String(n.file).split("/").pop().replace(/\.md$/, "") + "]]" : n.text ?? n.label ?? n.url ?? "";
    const t = edit && n.type !== "file" ? h("textarea", { value: text, "aria-label": "Text on the card", placeholder: "Write here", oninput: () => { n[n.type === "group" ? "label" : n.type === "link" ? "url" : "text"] = t.value; keep(); } }) : verbatim(() => h("div.ct", text));
    if (t.tagName === "TEXTAREA") t.value = text;
    const el = h("div.cc" + (n.type === "group" ? ".group" : ""), { "data-c": /^[1-6]$/.test(n.color) ? n.color : null }, edit && h("div.ch", { tabindex: "0", role: "button", "aria-label": "Move the card with the arrow keys", onkeydown: (e) => { const d = { ArrowLeft: [-20, 0], ArrowRight: [20, 0], ArrowUp: [0, -20], ArrowDown: [0, 20] }[e.key]; if (!d) return; e.preventDefault(); e.stopPropagation(); n.x += d[0]; n.y += d[1]; place(); keep(); tie(); } },
      h("button.btn.lnk", { title: "Then press the arrow on the other card", "aria-label": "Tie to another card", onclick: () => { if (from && from !== n) { if (!c.edges.some((e) => e.fromNode === from.id && e.toNode === n.id)) c.edges.push({ id: id(), fromNode: from.id, toNode: n.id }); els.get(from.id)?.classList.remove("from"); from = null; keep(); tie(); } else if (from) el.classList.remove("from"), (from = null); else from = n, el.classList.add("from"); } }, "→"),
      h("button.btn.lnk", { "aria-label": "Colour", onclick: () => { n.color = String(((+n.color || 0) + 1) % 7 || ""); if (!n.color) delete n.color; el.dataset.c = n.color ?? ""; keep(); } }, "●"), h("button.btn.lnk", { "aria-label": "Take the card away", onclick: () => { c.nodes.splice(c.nodes.indexOf(n), 1); c.edges = c.edges.filter((e) => e.fromNode !== n.id && e.toNode !== n.id); el.remove(); els.delete(n.id); keep(); tie(); } }, "×")), t);
    const place = () => { el.style.left = n.x - ox + "px"; el.style.top = n.y - oy + "px"; el.style.width = n.width + "px"; el.style.height = n.height + "px"; };
    place();
    if (edit) {
      const grip = el.firstChild; let s;
      grip.addEventListener("pointerdown", (e) => { if (e.target.closest("button")) return; grip.setPointerCapture(e.pointerId); s = [e.clientX - n.x, e.clientY - n.y]; e.preventDefault(); grip.focus({ preventScroll: true }); });
      grip.addEventListener("pointermove", (e) => { if (!s) return; n.x = Math.max(ox, Math.round((e.clientX - s[0]) / 10) * 10); n.y = Math.max(oy, Math.round((e.clientY - s[1]) / 10) * 10); place(); tie(); });
      const up = () => { if (s) s = null, keep(); };
      grip.addEventListener("pointerup", up); grip.addEventListener("pointercancel", up);
      if (t.tagName === "TEXTAREA") t.addEventListener("pointerup", () => { const w = t.offsetWidth + 2, g = t.offsetHeight + grip.offsetHeight + 2; if (Math.abs(w - n.width) > 3 || Math.abs(g - n.height) > 3) n.width = Math.max(120, w), n.height = Math.max(70, g), t.style.width = t.style.height = "", place(), keep(), tie(); });
    }
    els.set(n.id, el);
    return el;
  };
  room.append(...c.nodes.filter((n) => [n.x, n.y, n.width, n.height].every(Number.isFinite)).slice(0, 1000).map(card));
  keep(); tie();
  const add = (px, py) => { const n = { id: id(), type: "text", text: "", x: Math.round(px / 10) * 10 + ox, y: Math.round(py / 10) * 10 + oy, width: 220, height: 120 }; c.nodes.push(n); const el = card(n); room.append(el); keep(); tie(); el.querySelector("textarea").focus(); };
  if (edit) room.addEventListener("dblclick", (e) => { if (e.target === room || e.target === lines) { const r = room.getBoundingClientRect(); add(e.clientX - r.left - 110, e.clientY - r.top - 20); } });
  return [edit && h("div.acts", h("button.btn", { onclick: () => add(box.scrollLeft + 60 + (c.nodes.length % 5) * 30, box.scrollTop + 60 + (c.nodes.length % 5) * 30) }, "Add a card"), h("span.dim", "Drag a card by its bar. Press → on two cards to tie them. Press a line twice to cut it.")), box];
}

/** All notes, documents and what they name, drawn as points and lines. Those that belong together end up close to each other. */
export function notesGraph(d, open) {
  const nodes = new Map(), put = (key, name, kind) => { if (!nodes.has(key)) nodes.set(key, { key, name, kind, n: 0 }); return nodes.get(key); }, links = [];
  for (const x of d.docs ?? []) put("doc:" + x.id, x.title, "doc");
  for (const x of d.map.notes) put("note:" + x.id, x.title, "note");
  for (const [k, l] of Object.entries(d.ties.to ?? {})) for (const t of l) { if (!t.kind || !nodes.has(k)) continue; const a = nodes.get(k), b = put(t.kind + ":" + t.id, t.name, t.kind); links.push([a, b]); a.n++; b.n++; }
  const l = [...nodes.values()].sort((a, b) => b.n - a.n).slice(0, 300), W = 900, H = 520;
  if (!l.length) return h("p.none", "There is no note yet.");
  l.forEach((n, i) => { const a = i * 2.4, r = 14 * Math.sqrt(i); n.x = W / 2 + r * Math.cos(a); n.y = H / 2 + r * Math.sin(a); n.vx = n.vy = 0; });
  const on = links.filter(([a, b]) => l.includes(a) && l.includes(b)), rounds = l.length > 150 ? 120 : 260;
  for (let k = 0; k < rounds; k++) {
    const heat = 1 - k / rounds;
    for (let i = 0; i < l.length; i++) for (let j = i + 1; j < l.length; j++) { const a = l[i], b = l[j], dx = a.x - b.x || 0.1, dy = a.y - b.y || 0.1, q = Math.min(4, 1500 / (dx * dx + dy * dy)); a.vx += dx * q * 0.06; a.vy += dy * q * 0.06; b.vx -= dx * q * 0.06; b.vy -= dy * q * 0.06; }
    for (const [a, b] of on) { const dx = b.x - a.x, dy = b.y - a.y, g = Math.hypot(dx, dy) || 1, f = ((g - 80) / g) * 0.05; a.vx += dx * f; a.vy += dy * f; b.vx -= dx * f; b.vy -= dy * f; }
    for (const n of l) { n.vx += (W / 2 - n.x) * 0.004; n.vy += (H / 2 - n.y) * 0.008; const v = Math.hypot(n.vx, n.vy), c = Math.min(1, (14 * heat + 1) / (v || 1)); n.x += n.vx * c; n.y += n.vy * c; n.vx *= 0.6; n.vy *= 0.6; }
  }
  const x0 = Math.min(...l.map((n) => n.x)) - 60, y0 = Math.min(...l.map((n) => n.y)) - 30, x1 = Math.max(...l.map((n) => n.x)) + 60, y1 = Math.max(...l.map((n) => n.y)) + 30, s = svg("svg", { viewBox: `${x0} ${y0} ${Math.max(300, x1 - x0)} ${Math.max(180, y1 - y0)}`, role: "group", "aria-label": "How the notes hang together" });
  const seg = on.map(([a, b]) => { const e = svg("line", { x1: a.x, y1: a.y, x2: b.x, y2: b.y }); e.ends = [a, b]; s.append(e); return e; });
  const dots = l.map((n) => {
    const g = svg("g", { tabindex: "0", role: "button", "aria-label": n.name, class: n.kind, transform: `translate(${n.x} ${n.y})` }), t = svg("text", { y: 17, "text-anchor": "middle" });
    t.textContent = n.name.length > 26 ? n.name.slice(0, 25) + "…" : n.name;
    g.append(svg("circle", { r: 4 + Math.min(7, Math.sqrt(n.n) * 2) }), t);
    const near = new Set([n, ...on.filter((e) => e.includes(n)).flat()]), show = (yes) => { s.classList.toggle("pick", yes); dots.forEach((o, i) => o.classList.toggle("near", yes && near.has(l[i]))); seg.forEach((e) => e.classList.toggle("near", yes && e.ends.includes(n))); };
    g.onpointerenter = g.onfocus = () => show(true); g.onpointerleave = g.onblur = () => show(false);
    g.onclick = () => open(n); g.onkeydown = (e) => { if (e.key === "Enter" || e.key === " ") e.preventDefault(), open(n); };
    if (l.length > 60 && n.n < 2) g.classList.add("quiet");
    return g;
  });
  s.append(...dots);
  return h("div.ng", s);
}
