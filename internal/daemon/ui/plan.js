// Planning in cycles, and numbers about finished work. A cycle is a stretch of one to four weeks that everybody shares.
import { h, S, rp, isOpen, attempt, load, verbatim } from "./app.js";
import { plural } from "./choose.js";
import { lang } from "./lang.js";

const DAY = 864e5, who = (s) => (s || "").split("@")[0], first = Date.UTC(2024, 0, 1); // a Monday
const iso = (t) => new Date(t).toISOString().slice(0, 10), utc = (s) => Date.parse(s.slice(0, 10) + "T00:00Z");
const here = () => { const d = new Date(); return Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()); };
const day = (t) => new Date(t).toLocaleDateString(lang, { day: "numeric", month: "short", timeZone: "UTC" });
/** The cycle n steps from now. weeks says how long one is. */
export const cycleAt = (weeks, n = 0) => { const len = weeks * 7 * DAY, from = first + (Math.floor((here() - first) / len) + n) * len; return { from, to: from + len - DAY, key: iso(from) }; };
const inside = (o, c) => o.cycle && utc(o.cycle) >= c.from && utc(o.cycle) <= c.to;
const doneAt = (o) => (isOpen(o) ? 0 : Date.parse(o.done_at || o.updated_at));
const size = (o) => +o.estimate || 1;
const sum = (l) => l.reduce((a, o) => a + size(o), 0);

export const dueWord = (o) => { if (!o.due || !isOpen(o)) return null; const n = Math.round((utc(o.due) - here()) / DAY); return n < 0 ? h("span.bad", `late by ${plural(-n, "day")}`) : n === 0 ? h("span.warn", "due today") : n <= 7 ? h("span.warn", `due in ${plural(n, "day")}`) : h("span.faint", `due ${day(utc(o.due))}`); };

/** Columns for the board: what is late, this cycle, the next one, and what nobody planned yet. */
export function planBoard(d, col, card, set, rank) {
  const w = d.team.weeks || 1, now = cycleAt(w), next = cycleAt(w, 1), open = d.issues.filter(isOpen), late = open.filter((o) => o.due && utc(o.due) < here());
  const mine = open.filter((o) => !late.includes(o) && o.cycle && utc(o.cycle) <= now.to), done = d.issues.filter((o) => !isOpen(o) && (inside(o, now) || !o.cycle && doneAt(o) >= now.from));
  const total = sum(done) + sum(mine) + sum(late.filter((o) => o.cycle && utc(o.cycle) <= now.to)), left = Math.round((now.to - here()) / DAY) + 1;
  const c = (o) => card(o, d, [dueWord(o), utc(o.cycle || iso(now.from)) < now.from && h("span.faint", " from an earlier cycle")]);
  const bar = h("i.got"); bar.style.width = (total ? (100 * sum(done)) / total : 0) + "%";
  return [
    late.length ? col("Late", String(late.length), null, rank(late).map(c)) : null,
    col("This cycle", `${day(now.from)} – ${day(now.to)}`, (id) => set(id, { cycle: now.key }), h("div.cyc", h("div.hbt", bar), h("p.dim", `${sum(done)} of ${total} done, ${plural(left, "day")} left`)), rank(mine).map(c), done.length ? h("div.part", h("h3", "Done"), done.slice(0, 8).map((o) => card(o, d))) : null, !mine.length && !done.length && h("p.dim", "Drag here what should be ready by the end of it.")),
    col("Next cycle", `${day(next.from)} – ${day(next.to)}`, (id) => set(id, { cycle: next.key }), rank(open.filter((o) => !late.includes(o) && inside(o, next))).map(c)),
    col("Not planned", String(open.filter((o) => !o.cycle && !late.includes(o)).length), (id) => set(id, { cycle: "" }), rank(open.filter((o) => !o.cycle && !late.includes(o))).slice(0, 40).map(c), rank(open.filter((o) => o.cycle && utc(o.cycle) > next.to)).map(c))];
}

export const cycleLength = (d) => { const s = h("select.in", { "aria-label": "How long a cycle is", title: "Everybody in the team gets the same length. It is written into revlock.toml.", onchange: () => attempt(async () => { await rp("/cycle", { weeks: +s.value }); await load(true); }) }, [1, 2, 3, 4].map((n) => h("option", { value: String(n), selected: n === (d.team.weeks || 1) }, plural(n, "week")))); return s; };

/** Two more lines for the details of an issue. */
export function planProps(o, up, weeks = 1) {
  const due = h("input.in", { type: "date", value: o.due ?? "", "aria-label": "Due", onchange: () => attempt(up({ due: due.value })) }), all = [0, 1, 2, 3].map((n) => [cycleAt(weeks, n), n]), is = all.find(([c]) => inside(o, c))?.[0].key ?? (o.cycle ? "old" : "");
  const pick = (label, l, now, f) => { const s = h("select.in", { "aria-label": label, onchange: () => attempt(f(s.value)) }, l.map(([v, n]) => h("option", { value: v, selected: v === now }, n))); return s; };
  return [["Due", due], ["Cycle", pick("Cycle", [["", "Not planned"], ...(is === "old" ? [["old", "An earlier one"]] : []), ...all.map(([c, n]) => [c.key, ["This cycle", "Next cycle"][n] ?? `${day(c.from)} – ${day(c.to)}`])], is, (v) => up(v === "old" ? { cycle: o.cycle } : { cycle: v }))],
    ["Size", pick("Size", [["", "Not said"], ["1", "Small"], ["2", "Medium"], ["3", "Large"], ["5", "Very large"]], o.estimate ?? "", (v) => up({ estimate: v }))]];
}

const mid = (l) => (l.length ? [...l].sort((a, b) => a - b)[Math.floor(l.length / 2)] : null);
const long = (t) => (t == null ? "…" : t < 36e5 ? plural(Math.max(1, Math.round(t / 6e4)), "minute") : t < 2 * DAY ? plural(Math.round(t / 36e5), "hour") : plural(Math.round(t / DAY), "day"));

/** Everything here is worked out from the issues themselves. */
export function numbers(d) {
  const w = d.team.weeks || 1, all = d.issues.filter((o) => !isOpen(o)), rows = [];
  for (let n = -11; n <= 0; n++) { const c = cycleAt(w, n), at = (t) => t >= c.from && t < c.to + DAY; rows.push({ ...c, done: all.filter((o) => at(doneAt(o))), made: d.issues.filter((o) => at(Date.parse(o.created_at))).length }); }
  const recent = rows.flatMap((r) => r.done), took = mid(recent.map((o) => doneAt(o) - Date.parse(o.created_at)).filter((x) => x >= 0)), most = Math.max(1, ...rows.map((r) => Math.max(r.done.length, r.made))), full = rows.slice(-4, -1), pace = full.reduce((a, r) => a + sum(r.done), 0) / 3, open = d.issues.filter(isOpen), rest = sum(open);
  const note = h("p.cnote", { "aria-live": "polite" }, "\u00a0"), people = {};
  for (const o of recent) (people[who(o.assignee) || who(o.author)] ??= []).push(o);
  const big = (n, words, sub) => h("div.tile", h("b", n), h("span", words), h("span.dim", sub)), hb = (name, n, max, end) => { const f = h("i.got"); f.style.width = (100 * n) / Math.max(1, max) + "%"; return h("div.hb", h("span.ell", verbatim(() => h("span", name))), h("div.hbt", f), h("b", end)); };
  const top = Object.entries(people).sort((a, b) => b[1].length - a[1].length).slice(0, 8);
  return h("div.nums", h("section.panel.goal.res", h("header", h("h2", "Finished work")), h("p.what", `The last twelve cycles of ${plural(w, "week")}. Counted from the issues of this project.`),
    h("div.tiles", big(String(recent.length), "issues finished", `${rows.reduce((a, r) => a + r.made, 0)} new ones came`), big(long(took), "from written to done", "Half were faster"), big(pace ? (rest / pace).toFixed(1).replace(".0", "") : "…", "cycles until all is done", pace ? `At the pace of the last three, ${Math.round(pace)} points each` : "Too little is finished to say"), big(String(open.filter((o) => o.due && utc(o.due) < here()).length), "late", `${open.filter((o) => o.due).length} have a date`)),
    h("div.chart", h("div.clegend", h("span", h("i.got"), "Finished"), h("span", h("i.fine"), "New")), h("div.cbars.two", { role: "img", "aria-label": "Finished and new issues in each cycle", onpointerleave: () => (note.textContent = "\u00a0") }, rows.map((r) => { const a = h("i.got"), b = h("i.fine"); a.style.height = (100 * r.done.length) / most + "%"; b.style.height = (100 * r.made) / most + "%"; return h("div.cb", { onpointerenter: () => { note.textContent = `${day(r.from)} – ${day(r.to)}: ${r.done.length} finished, ${r.made} new`; } }, a, b); })), h("div.cax", h("span", day(rows[0].from)), h("span", "Now")), note),
    top.length ? [h("h3", "Who finished what"), h("div.hbs", top.map(([n, l]) => hb(n, l.length, top[0][1].length, String(l.length))))] : null));
}
