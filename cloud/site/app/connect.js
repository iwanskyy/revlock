// The page that lets a chat in. In a browser that is already connected to the person's computer one press is enough:
// the computer makes the code itself and it is filled in here. Without that, the code is typed as before.
import { te, saved, open } from "./line.js";

const box = document.querySelector("#one"), form = document.querySelector("form");
const el = (tag, props, ...kids) => { const e = document.createElement(tag); for (const [k, v] of Object.entries(props ?? {})) k.startsWith("on") ? (e[k] = v) : e.setAttribute(k, v); e.append(...kids.filter((x) => x != null)); return e; };
const me = box && (await saved());
if (me) start();

function start() {
  const byHand = el("details", null, el("summary", null, "Type a code instead"));
  const say = el("p", { class: "f", role: "status" }, "Looking for your computer…");
  byHand.append(form);
  box.append(say, byHand);
  box.hidden = false;
  document.querySelector("#how").hidden = true;
  const fail = (t) => { say.textContent = t; byHand.open = true; document.querySelector("#how").hidden = false; };
  let line, shown = false;
  const call = (path, data) => line.call(data ? "POST" : "GET", "/api" + path, "application/json", data ? te.encode(JSON.stringify(data)) : null);
  open(me.key, {
    async hi(h) {
      if (shown) return;
      shown = true;
      try {
        const [b, c] = await Promise.all([call("/bootstrap"), call("/add/chat")]);
        const picks = b.repos.filter((r) => !c.open.includes(r.id)).map((r) => ({ id: r.id, box: el("input", { type: "checkbox" }), name: r.name }));
        const go = el("button", { type: "button", class: "go", onclick: async () => {
          go.disabled = true;
          go.textContent = "Connecting…";
          try {
            for (const p of picks) if (p.box.checked) await call("/chat/allow", { id: p.id, on: true });
            form.querySelector("#pair").value = (await call("/chat/code", {})).code;
            form.requestSubmit();
          } catch (e) {
            go.disabled = false;
            go.textContent = "Connect";
            fail(e.message);
          }
        } }, "Connect");
        say.textContent = `Your computer: ${h.host}. Press only if you added Revlock in ${box.dataset.name} just now.`;
        byHand.before(...(picks.length ? [el("fieldset", null, el("legend", null, "May it also read a project? You can change this later."), ...picks.map((p) => el("label", { class: "p" }, p.box, p.name)))] : []), go);
        go.focus();
      } catch (e) {
        fail(e.message);
      }
    },
    event() {},
    pair() {},
    away: () => shown || fail(`${me.host} is off or without internet. Turn it on and reload this page.`),
    end: () => shown || fail("This browser could not reach your computer."),
  }).then((l) => (line = l), () => fail("This browser could not reach your computer."));
}
