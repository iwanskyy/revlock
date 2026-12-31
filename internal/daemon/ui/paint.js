// Colours code in changes. It reads line by line, remembers what a line left open (a long comment or text), and knows
// just enough of each language to not take a colour in CSS for a comment.
const words = (s) => new Set(s.split(" "));
const C = words("as async await break case catch class const continue default defer delete do else enum export extends extern false final finally fn for from func function go goto if impl implements import in instanceof interface is let loop map match mod mut namespace new nil null of override package private protected pub public range return select self static struct super switch this throw throws trait true try type typeof undefined unsafe use using var void where while yield bool byte char chan double error float int long string number boolean unsigned guard protocol extension inout init some any val when object data sealed companion lateinit");
const PY = words("and as assert async await break case class continue def del elif else except False finally for from global if import in is lambda match None nonlocal not or pass raise return self True try while with yield begin do end ensure module nil require rescue then unless until when true false puts attr_accessor");
const SH = words("if then else elif fi for while until do done case esac in function return local export readonly set unset source echo exit cd test true false FROM RUN COPY ADD ENV ARG WORKDIR CMD ENTRYPOINT EXPOSE USER");
const SQL = words("select from where insert into values update set delete create table index view drop alter add column primary key foreign references not null default unique and or in is like between join left right inner outer full on group by order having limit offset as distinct union all exists case when then else end begin commit rollback pragma if integer text blob real varchar boolean timestamp with returning conflict do nothing");
const DATA = words("true false null yes no on off");
const str = String.raw`"(?:\\.|[^"\\])*"?|'(?:\\.|[^'\\])*'?`, num = String.raw`\b(?:0x[\da-fA-F_]+|\d[\d_.]*(?:e[+-]?\d+)?)\w*`, word = String.raw`[A-Za-z_$][\w$]*`;
const re = (com, s = str) => new RegExp(`(${com})|(${s})|(${num})|(${word})`, "g");
const lang = {
  c: { re: re(String.raw`\/\/.*|\/\*`, str + "|`"), kw: C, open: { "/*": "*/", "`": "`" } },
  rs: { re: re(String.raw`\/\/.*|\/\*`, String.raw`"(?:\\.|[^"\\])*"?|'(?:\\.|[^'\\])'`), kw: C, open: { "/*": "*/" } }, // 'a is a lifetime there
  py: { re: re("#.*", String.raw`"""|'''|` + str), kw: PY, open: { '"""': '"""', "'''": "'''" } },
  sh: { re: re(String.raw`(?<![\w$&{])#.*`), kw: SH, open: {} },
  sql: { re: re(String.raw`--.*|\/\*`), kw: SQL, low: true, open: { "/*": "*/" } },
  css: { re: new RegExp(String.raw`(\/\*)|(${str})|(#[\da-fA-F]{3,8}\b|-?\d[\d.]*(?:[a-z]+|%)?)|(@[\w-]+|--[\w-]+|[\w-]+(?=\s*:))`, "g"), kw: null, open: { "/*": "*/" } },
  html: { re: new RegExp(String.raw`(<!--)|(${str})|(&\w+;)|(<\/?[A-Za-z][\w.:-]*|\/?>)`, "g"), kw: null, open: { "<!--": "-->" } },
  data: { re: re(String.raw`(?<!\S)#.*`), kw: DATA, open: {}, keys: /^(\s*-?\s*)("?[\w.@/ -]+"?)(?=\s*[:=])/ },
};
const ends = { c: "js mjs cjs jsx ts mts cts tsx go java kt kts swift c h cc cpp hpp m mm cs php dart scala zig proto jsonc", rs: "rs", py: "py rb pyi", sh: "sh bash zsh fish dockerfile makefile mk", sql: "sql", css: "css scss less", html: "html htm xml svg vue svelte astro", data: "json yaml yml toml ini env lock conf properties" };
const byEnd = Object.fromEntries(Object.entries(ends).flatMap(([k, l]) => l.split(" ").map((e) => [e, lang[k]])));

/** Returns a function that turns one line after another into text and [class, text] pairs. Call it with null at a gap. */
export function painter(path) {
  const l = byEnd[path.toLowerCase().split(/[./]/).pop()];
  let until = "", cls = "";
  return (s) => {
    if (s === null) return void (until = "");
    if (!l || s.length > 1000) return [s];
    const out = [], put = (c, t) => t && out.push(c ? [c, t] : t);
    let i = 0, m;
    const close = (from) => { const e = s.indexOf(until, from), end = e < 0 ? s.length : e + until.length; put(cls, s.slice(i, end)); i = end; if (e >= 0) until = ""; };
    if (until) close(0);
    const k = !until && !i && l.keys?.exec(s);
    if (k) put("", k[1]), put("k1", k[2]), (i = k[0].length);
    l.re.lastIndex = i;
    while (!until && (m = l.re.exec(s))) {
      const t = m[0], opens = l.open[t];
      let c = m[1] ? "k3" : m[2] ? "k2" : m[3] ? "k4" : !l.kw || l.kw.has(l.low ? t.toLowerCase() : t) ? "k1" : s[m.index + t.length] === "(" ? "k5" : /^[A-Z]\w*[a-z]/.test(t) ? "k6" : "";
      if (!c) continue;
      put("", s.slice(i, m.index));
      i = m.index;
      if (opens) { until = opens; cls = c; close(i + t.length); l.re.lastIndex = i; }
      else put(c, t), (i += t.length);
    }
    put("", s.slice(i));
    return out;
  };
}
