// The words of the app in the person's language. English is what the code says, and every other language is a table:
// whole sentences, and sentences with places for numbers and names. What is not in the table stays as it is.
import { pl } from "./pl.js";

const tables = { pl };
const get = () => { try { return localStorage.getItem("lang"); } catch { return null; } };
export const langs = [["en", "English"], ["pl", "Polski"]];
// English until the person picks another one.
export const lang = get() ?? "en";
export function setLang(l) { try { localStorage.setItem("lang", l); } catch {} location.reload(); }
document.documentElement.lang = lang;

const table = tables[lang], memo = new Map(), missing = (window.__miss = new Set());
/** Polish has three forms: 1 plik, 2 pliki, 5 plików. */
const form = (n, f) => { n = Math.abs(+n); const a = n % 10, b = n % 100; return n === 1 ? f[0] : Number.isInteger(n) && a > 1 && a < 5 && (b < 12 || b > 14) ? f[1] : f[2]; };
// "{} of {n} tasks" in the table: {n} takes a number, {} takes anything. In the translation {1} is the first of them,
// {1t} the first one translated too, and {1:plik|pliki|plików} the word that fits its number.
const rules = table ? Object.entries(table).filter(([k]) => k.includes("{")).map(([k, v]) => {
  const re = new RegExp("^" + k.split(/(\{n?\})/).map((p) => (p === "{n}" ? "([\\d.,]+)" : p === "{}" ? "(.+?)" : p.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"))).join("") + "$", "s");
  return { re, v, open: k.endsWith("{}"), len: k.replace(/\{n?\}/g, "").length, start: k.split("{")[0] };
}).sort((a, b) => b.len - a.len) : [];

function find(s) {
  if (table[s] != null) return table[s];
  for (const r of rules) {
    if (!s.startsWith(r.start)) continue;
    const m = r.re.exec(s);
    // A gap never swallows the end of a sentence, unless it is the last thing in the pattern.
    if (m && !m.slice(1, r.open ? -1 : undefined).some((x) => /[.!?] /.test(x))) return r.v.replace(/\{(\d)(t?)(?::([^}]*))?\}/g, (_, i, t_, forms) => (forms ? form(m[i].replace(/,/g, ""), forms.split("|")) : t_ ? t(m[i]) : m[i]));
  }
  // Longer texts are put together from sentences, and some of those from parts. Only when every piece is known.
  for (const cut of [/(?<=[.!?:]) +/, /, /, / · /]) {
    const l = s.split(cut);
    if (l.length < 2 || l.length > 8) continue;
    const o = l.map((x) => (/[A-Za-z]{2}/.test(x) ? find(x) ?? (x.endsWith(".") && find(x.slice(0, -1)) ? find(x.slice(0, -1)) + "." : null) : x));
    if (o.every((x) => x != null)) return o.join(cut.source.startsWith("(") ? " " : cut.source);
  }
  return null;
}
// What people and AI tools wrote themselves is never put through the patterns: a task called "Open the shop" stays so.
const theirs = new Set(), made = new Set(["approval", "main", "diverged", "morning", "tidy", "twice", "unused", "long", "lanes", "branches", "issues"]);
export function keep(d) {
  if (!table || !d || typeof d !== "object") return d;
  if (theirs.size > 20000) theirs.clear();
  if (Array.isArray(d)) d.forEach(keep);
  else for (const [k, v] of Object.entries(d)) typeof v === "object" ? keep(v) : typeof v === "string" && /^(title|subject|body|was|goal|q|question)$/.test(k) && v.length < 600 && !made.has(d.kind) && theirs.add(v.trim());
  return d;
}
/** The text in the person's language. Spaces around it stay. */
export function t(s) {
  if (!table || typeof s !== "string" || s.length > 600 || !/[A-Za-z]{2}/.test(s)) return s;
  if (theirs.has(s.trim())) return table[s.trim()] ?? s;
  let v = memo.get(s);
  if (v !== undefined) return v;
  const [, a, x, b] = /^(\s*)([\s\S]*?)(\s*)$/.exec(s), f = find(x);
  if (f == null) missing.add(x);
  v = f == null ? s : a + f + b;
  if (memo.size > 20000) memo.clear();
  memo.set(s, v);
  return v;
}
