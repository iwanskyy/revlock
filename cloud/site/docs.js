// What the pages of text need: the header, copy buttons, a search in the page, contents that fold on a phone, and a way back up.
const pl = document.documentElement.lang === "pl", t = (en, p) => (pl ? p : en), main = document.querySelector(".docs main"), nav = document.querySelector(".docs nav");
const el = (tag, props, ...kids) => { const e = Object.assign(document.createElement(tag), props); e.append(...kids); return e; };

const top = document.querySelector("header"), small = top.querySelector(".menu"), stuck = () => top.classList.toggle("stuck", scrollY > 8);
addEventListener("scroll", stuck, { passive: true });
stuck();
document.addEventListener("click", (e) => { if (!small.contains(e.target) || e.target.closest("nav a")) small.open = false; });
addEventListener("keydown", (e) => { if (e.key === "Escape" && small.open) { small.open = false; small.querySelector("summary").focus(); } });

if (main) long();
function long() {
for (const p of main.querySelectorAll("pre")) {
  const b = el("button", { type: "button", className: "copy", textContent: t("Copy", "Kopiuj") }), box = el("div", { className: "code" });
  p.replaceWith(box);
  box.append(p, b);
  b.onclick = async () => {
    // The gray remarks explain, they are not part of the command.
    const c = p.cloneNode(true);
    for (const x of c.querySelectorAll(".d,i")) x.remove();
    let ok = true;
    await navigator.clipboard.writeText(c.textContent.replace(/[ \t]+$/gm, "").trim()).catch(() => (ok = false));
    b.textContent = ok ? t("Copied", "Skopiowane") : t("Not copied", "Nie udało się");
    setTimeout(() => (b.textContent = t("Copy", "Kopiuj")), 1600);
  };
}

// Sections: a heading and everything until the next one.
const parts = [];
for (const e of main.children) e.tagName === "H2" ? parts.push([e]) : parts.at(-1)?.push(e);
const fold = (s) => s.toLowerCase().normalize("NFD").replace(/\p{M}/gu, "").replace(/ł/g, "l");
if (parts.length > 9) {
  const say = el("p", { className: "small", role: "status" }), i = el("input", { type: "search", placeholder: t("Search the docs", "Szukaj w dokumentacji"), className: "find" });
  i.setAttribute("aria-label", i.placeholder);
  main.querySelector("h1").after(i, say);
  const text = parts.map((l) => fold(l.map((e) => e.textContent).join(" ")));
  i.oninput = () => {
    const w = fold(i.value).split(/\s+/).filter(Boolean);
    let n = 0;
    parts.forEach((l, k) => {
      const on = w.every((x) => text[k].includes(x));
      n += on;
      for (const e of l) e.hidden = !on;
      const a = nav.querySelector(`a[href="#${CSS.escape(l[0].id)}"]`);
      if (a) a.hidden = !on;
    });
    say.textContent = !w.length ? "" : n ? t(`${n} of ${parts.length} sections`, `Części: ${n} z ${parts.length}`) : t("Nothing found. Try one shorter word.", "Nic nie znaleziono. Spróbuj krótszego słowa.");
  };
  // "/" is the usual key for it.
  addEventListener("keydown", (e) => { if (e.key === "/" && !/INPUT|TEXTAREA/.test(document.activeElement.tagName)) { e.preventDefault(); i.focus(); } else if (e.key === "Escape" && document.activeElement === i) { i.value = ""; i.oninput(); } });
}

const menu = el("button", { type: "button", className: "btn contents", textContent: t("Contents", "Spis treści"), onclick: () => menu.setAttribute("aria-expanded", String(nav.classList.toggle("open"))) });
menu.setAttribute("aria-expanded", "false");
nav.before(menu);
nav.onclick = (e) => { if (e.target.closest("a")) nav.classList.remove("open"), menu.setAttribute("aria-expanded", "false"); };

const links = new Map([...nav.querySelectorAll("a")].map((a) => [a.hash.slice(1), a]));
const where = () => {
  const h = parts.map(([x]) => x).filter((x) => !x.hidden && x.getBoundingClientRect().top < 140).at(-1);
  for (const [id, a] of links) id === h?.id ? a.setAttribute("aria-current", "true") : a.removeAttribute("aria-current");
};
where();
const up = el("a", { href: "#top", className: "up", textContent: t("Back to top", "Na górę") });
document.body.append(up);
addEventListener("scroll", () => (where(), up.classList.toggle("on", scrollY > innerHeight * 1.5)), { passive: true });
}
