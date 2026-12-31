// "Point at it": a bookmark the person drags to their bookmarks bar. On their own page they press it, then press the
// thing that is wrong, and a description of it is on the clipboard, ready to paste into a task for an agent.

/** Runs inside the person's page, so it must stand on its own: nothing from outside this function. */
export function pointAt() {
  if (window.__revlockPoint) return window.__revlockPoint();
  const box = document.createElement("div");
  box.style.cssText = "position:fixed;pointer-events:none;z-index:2147483647;outline:2px solid #6ea8fe;background:rgba(110,168,254,.18)";
  document.documentElement.append(box);
  const over = (e) => {
    const r = e.target.getBoundingClientRect();
    Object.assign(box.style, { left: r.left + "px", top: r.top + "px", width: r.width + "px", height: r.height + "px" });
  };
  const stop = () => {
    removeEventListener("mouseover", over, true);
    removeEventListener("click", pick, true);
    removeEventListener("keydown", key, true);
    box.remove();
    delete window.__revlockPoint;
  };
  const key = (e) => e.key === "Escape" && stop();
  const pick = (e) => {
    e.preventDefault();
    e.stopImmediatePropagation();
    const el = e.target, path = [];
    stop();
    for (let n = el; n && n.nodeType === 1 && n !== document.body; n = n.parentElement) {
      if (n.id) { path.unshift("#" + CSS.escape(n.id)); break; }
      const same = [...(n.parentElement?.children ?? [])].filter((x) => x.tagName === n.tagName);
      path.unshift(n.tagName.toLowerCase() + (same.length > 1 ? `:nth-of-type(${same.indexOf(n) + 1})` : ""));
    }
    const copy = el.cloneNode(true);
    for (const n of [copy, ...copy.querySelectorAll("*")]) {
      for (const a of [...n.attributes]) if (a.name === "value" || a.name === "srcdoc" || a.name.startsWith("data-")) n.removeAttribute(a.name);
      if (["SCRIPT", "STYLE", "TEXTAREA"].includes(n.tagName)) n.textContent = "";
    }
    const c = getComputedStyle(el), r = el.getBoundingClientRect();
    const text = [
      "On the page " + location.origin + location.pathname,
      "Element: " + (path.join(" > ") || el.tagName.toLowerCase()),
      "Size: " + Math.round(r.width) + " x " + Math.round(r.height) + " in a window " + innerWidth + " wide",
      "Looks: color " + c.color + ", background " + c.backgroundColor + ", font " + c.fontSize + " " + c.fontFamily + ", padding " + c.padding + ", margin " + c.margin,
      "HTML: " + copy.outerHTML.replace(/\s+/g, " ").slice(0, 600),
    ].join("\n");
    const by = () => prompt("Copy this and paste it into the task:", text);
    navigator.clipboard ? navigator.clipboard.writeText(text).then(() => alert("Copied. Paste it into the task in Revlock."), by) : by();
  };
  addEventListener("mouseover", over, true);
  addEventListener("click", pick, true);
  addEventListener("keydown", key, true);
  window.__revlockPoint = stop;
}

export const bookmark = () => "javascript:" + encodeURIComponent(`(${pointAt})()`);
