// No npm dependencies. Run: node --test internal/daemon/testdata/ui_project_switch.cjs
// Evaluate the complete shipped app (not copied function bodies). Only its imported
// drawings and DOM are doubled; requests, navigation, panes and controls are real.
const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const source = fs.readFileSync(path.join(__dirname, "../ui/app.js"), "utf8");
const deferred = () => {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
};
class Node {
  constructor(tag = "div") {
    this.tagName = tag.toUpperCase(); this.nodeType = 1; this.children = [];
    this.events = {}; this.dataset = {}; this.classList = { add() {}, remove() {}, toggle() {}, contains() { return false; } };
    this.style = { setProperty() {} }; this.scrollTop = 0; this.isConnected = true;
  }
  setAttribute(k, v) { this[k] = v; }
  removeAttribute(k) { delete this[k]; }
  addEventListener(k, v) { (this.events[k] ??= []).push(v); }
  append(...kids) { this.children.push(...kids); }
  replaceChildren(...kids) { this.children = kids; }
  querySelector() { return null; }
  querySelectorAll() { return []; }
  focus() {}
  remove() { this.removed = true; }
  close() { this.closed = true; for (const f of this.events.close ?? []) f(); }
  get textContent() { return this.children.map((x) => x?.textContent ?? x).join(""); }
  set textContent(s) { this.children = [s]; }
  fire(k = "click") { return Promise.all((this.events[k] ?? []).map((f) => f({ currentTarget: this, target: this, preventDefault() {}, detail: 0 }))); }
}
function harness(view = "issues") {
  const left = new Node(), right = new Node(), main = new Node(), palette = new Node(), toast = new Node();
  const requests = [], dialogs = [], timers = new Map();
  let timer = 0;
  const sandbox = {
    console, URL, TextEncoder, TextDecoder, performance,
    document: {
      body: new Node(), activeElement: null, title: "Revlock",
      createElement: (tag) => new Node(tag), addEventListener() {},
      querySelector: (s) => ({ ".main>.left": left, ".main>.right": right, ".main": main, "#palette": palette, "#toast": toast })[s] ?? null,
      querySelectorAll: (s) => s === "dialog[open]" ? dialogs : [],
    },
    localStorage: { getItem() { return null; }, setItem() {} },
    location: { pathname: "/" }, history: { replaceState() {} }, navigator: {},
    addEventListener() {}, setTimeout: (f) => { timers.set(++timer, f); return timer; }, clearTimeout: (id) => timers.delete(id),
    backend: async () => ({}),
  };
  for (const match of source.matchAll(/^import \{ (.+) \} from .+;$/gm)) {
    for (const name of match[1].split(", ")) sandbox[name.split(" as ").at(-1)] = () => null;
  }
  Object.assign(sandbox, { t: (x) => x, keep: (x) => x, planProps: () => [], tied: () => [], langs: [["en", "English"]], lang: "en", base: "/" });
  sandbox.window = { REVLOCK_DEMO: { api: async (p, d) => { requests.push({ path: p, data: d }); return sandbox.backend(p, d); } } };
  vm.createContext(sandbox);
  const app = source.slice(0, source.lastIndexOf("\nshell();"))
    .replace(/^import .*;\n/gm, "").replace(/^export \{.*\};\n/gm, "").replace(/\bexport /g, "");
  vm.runInContext(app + `
    shell = () => {}; renderList = () => {}; openSelected = () => {};
    const A = {id:"A",name:"First"}, B = {id:"B",name:"Second"};
    Object.assign(S, {repo:A,repos:[A,B],view:${JSON.stringify(view)},status:{},data:{}});
    for (const v of Object.keys(loaders)) loaders[v] = async () => [];
  `, sandbox);
  return { sandbox, requests, left, right, dialogs, timers, run: (s) => vm.runInContext(s, sandbox) };
}
const find = (n, label) => n instanceof Node ? (n.textContent === label && n.tagName === "BUTTON" ? n : n.children.map((c) => find(c, label)).find(Boolean)) : null;
function panel(h, file, expose) {
  const source = fs.readFileSync(path.join(__dirname, "../ui", file), "utf8");
  for (const match of source.matchAll(/^import \{ (.+) \} from .+;$/gm)) {
    for (const binding of match[1].split(", ")) {
      const name = binding.split(" as ").at(-1);
      if (h.run(`typeof ${name}`) === "undefined") h.sandbox[name] = () => null;
    }
  }
  const code = source.replace(/^import .*;\n/gm, "").replace(/\bexport /g, "");
  return h.run(`(() => { ${code}\nreturn {${expose}}; })()`);
}

for (const view of ["issues", "code", "releases", "agents", "now", "home", "goals", "effects", "data", "brain", "routines", "results", "live", "team", "safety", "add"]) {
  test(`${view}: switch clears both old panels before B finishes loading`, async () => {
    const h = harness(view), wait = deferred();
    h.left.append("A list"); h.right.append("A detail");
    h.sandbox.wait = wait.promise;
    h.run(`loaders[S.view] = () => wait`);
    const switching = h.run(`pickRepo("B")`);
    assert.doesNotMatch(h.left.textContent + h.right.textContent, /A list|A detail/);
    wait.resolve([]); await switching;
  });
  test(`${view}: A's late list cannot overwrite B's data`, async () => {
    const h = harness(view), wait = deferred();
    h.sandbox.wait = wait.promise;
    h.run(`loaders[S.view] = () => S.repo.id === "A" ? wait : ["B data"]`);
    const loading = h.run(`load()`).catch((e) => e);
    await h.run(`pickRepo("B")`);
    wait.resolve(["A late data"]); await loading;
    assert.equal(h.run(`S.data[S.view][0]`), "B data");
  });
}
for (const view of ["issues", "code", "releases", "agents"]) {
  test(`${view}: late detail cannot render under B`, async () => {
    const h = harness(view), wait = deferred();
    h.sandbox.wait = wait.promise;
    h.run(`panes[S.view] = async () => { await wait; return h("div", "A late detail"); }`);
    const opening = h.run(`open({id:"same-id"})`);
    await h.run(`pickRepo("B")`);
    wait.resolve(); await opening;
    assert.doesNotMatch(h.right.textContent, /A late detail/);
  });
}
test("real issue response is discarded; current-project issue action still works", async () => {
  const h = harness(), wait = deferred();
  const issue = { id: "REV-1", title: "A issue", state: "todo", priority: "normal", author: "test@example.test", comments: [] };
  h.sandbox.backend = (p) => p.endsWith("/context") ? wait.promise : p.endsWith("/team") ? { people: [] } : {};
  const opening = h.run(`open({id:"REV-1"})`);
  await h.run(`pickRepo("B")`);
  wait.resolve({ issue }); await opening;
  assert.doesNotMatch(h.right.textContent, /A issue/);
  h.sandbox.backend = (p) => p.endsWith("/team") ? { people: [] } : { issue };
  const node = await h.run(`panes.issues({id:"REV-1"})`);
  await find(node, "Mark as done").fire();
  assert.equal(h.requests.at(-1).path, "/repos/B/issues/REV-1");
  assert.equal(h.requests.at(-1).data.state, "done");
});
for (const kind of ["issue", "merge", "close", "comment", "reviewer"]) {
  test(`old ${kind} control cannot send an action to B (even if retained)`, async () => {
    const h = harness(kind === "issue" ? "issues" : "code");
    h.sandbox.backend = (p) => p.endsWith("/context") ? { issue: { id: "same", title: "A issue", state: "todo", author: "x@y.test", comments: [] } }
      : p.includes("/prs/") ? { pr: { id: "same", title: "A change", state: "open", comments: [] }, diff: "" }
      : p.endsWith("/team") ? { people: [] } : [];
    h.sandbox.addToMain = (p) => h.run(`api(${JSON.stringify(p)}, {})`);
    const node = await h.run(kind === "issue" ? `panes.issues({id:"same"})` : `panes.code({id:"same"})`);
    let button = find(node, ({ issue: "Mark as done", merge: "Add to the main code", close: "Close", comment: "Comment" })[kind]);
    if (kind === "reviewer") {
      const select = (n) => n instanceof Node ? n.tagName === "SELECT" ? n : n.children.map(select).find(Boolean) : null;
      button = select(node); button.value = "person@example.test";
    }
    await h.run(`pickRepo("B")`);
    const before = h.requests.length;
    await button.fire(kind === "reviewer" ? "change" : "click");
    assert.equal(h.requests.length, before);
  });
}
test("A -> B -> A rejects first visit's answers and controls", async () => {
  const h = harness(), wait = deferred();
  h.sandbox.backend = (p) => p.endsWith("/context") ? wait.promise : {};
  const request = h.run(`api("/repos/A/issues/REV-1/context")`).catch((e) => e);
  const oldButton = h.run(`act("Old", () => rp("/issues/REV-1", {state:"done"}))`);
  await h.run(`pickRepo("B")`); await h.run(`pickRepo("A")`);
  wait.resolve({ old: true });
  assert.equal((await request).staleProject, true);
  const before = h.requests.length;
  await oldButton.fire();
  assert.equal(h.requests.length, before);
});
for (const error of [{ confirm: {} }, { wants: ["network"] }, { full: {} }, { anyway: true }]) {
  test(`late error ${Object.keys(error)[0]} cannot open a confirmation or retry`, async () => {
    const h = harness(), wait = deferred(); let confirmations = 0;
    let sent = false;
    h.sandbox.backend = (p) => { if (p.endsWith("/action") && !sent) { sent = true; return wait.promise; } return {}; };
    for (const name of ["prove", "allow", "makeRoom"]) h.sandbox[name] = () => { confirmations++; return true; };
    const request = h.run(`api("/repos/A/action", {})`).catch((e) => e);
    await h.run(`pickRepo("B")`);
    wait.reject(Object.assign(new Error("old failure"), error));
    assert.equal((await request).staleProject, true);
    assert.equal(confirmations, 0);
    assert.equal(h.requests.filter((x) => x.path.endsWith("/action")).length, 1);
  });
}
test("confirmation already in progress cannot retry after switching", async () => {
  const h = harness(), wait = deferred(), started = deferred();
  let sent = false;
  h.sandbox.backend = (p) => { if (p.endsWith("/action") && !sent) { sent = true; throw Object.assign(new Error("confirm"), { confirm: {} }); } return {}; };
  h.sandbox.prove = () => { started.resolve(); return wait.promise; };
  const request = h.run(`api("/repos/A/action", {})`).catch((e) => e);
  await started.promise; await h.run(`pickRepo("B")`); wait.resolve();
  assert.equal((await request).staleProject, true);
  assert.equal(h.requests.filter((x) => x.path.endsWith("/action")).length, 1);
});
test("switch closes dialogs and palette, settles sheet cleanup, cancels looked timer", async () => {
  const h = harness(), d = new Node("dialog");
  h.dialogs.push(d); h.run(`looked({id:"REV-1",title:"A issue"})`);
  await h.run(`pickRepo("B")`);
  assert.equal(d.closed, true); assert.equal(d.removed, true);
  assert.equal(h.run(`document.querySelector("#palette").hidden`), true);
  assert.equal(h.timers.size, 0);
});
test("draft ids and nested state are isolated per project and restored on return", async () => {
  const h = harness();
  h.run(`const draft = projectState(() => ({doc:null,of:{}})); draft.doc = {id:"A-doc"}; draft.of.same = "A";`);
  await h.run(`pickRepo("B")`);
  assert.equal(h.run(`draft.doc`), null);
  assert.equal(h.run(`draft.of.same`), undefined);
  h.run(`draft.doc = {id:"B-doc"}`);
  await h.run(`pickRepo("A")`);
  assert.equal(h.run(`draft.doc.id`), "A-doc");
  assert.equal(h.run(`draft.of.same`), "A");
});
test("late upload completion cannot update the new project", async () => {
  const h = harness(), wait = deferred();
  h.sandbox.backend = (p) => p === "/import" ? wait.promise : {};
  const uploading = h.run(`upload("/import", {name:"A.zip"})`).catch((e) => e);
  await h.run(`pickRepo("B")`); wait.resolve({ id: "A-import" });
  assert.equal((await uploading).staleProject, true);
});
test("Effects: same image name cannot reuse another project's cached screenshot", async () => {
  const h = harness("effects");
  h.sandbox.IntersectionObserver = class { observe() {} unobserve() {} };
  const effects = panel(h, "effects.js", "shot,pic");
  h.sandbox.backend = (p) => p.includes("/shots/") ? { png: h.run(`S.repo.id`) } : {};
  assert.equal(await effects.shot("same"), "data:image/png;base64,A");
  await h.run(`pickRepo("B")`);
  assert.equal(await effects.shot("same"), "data:image/png;base64,B");
});
test("Effects: delayed observer of a removed image cannot fetch from B", async () => {
  const h = harness("effects");
  h.sandbox.IntersectionObserver = class { observe() {} unobserve() {} };
  const image = panel(h, "effects.js", "pic").pic("A-shot", "Seed");
  await h.run(`pickRepo("B")`);
  const before = h.requests.length; await image.see();
  assert.equal(h.requests.length, before);
});
test("Brain: deferred search cannot run after A -> B -> A", async () => {
  const h = harness("brain"), brain = panel(h, "screens.js", "search,B");
  brain.B.tree = brain.B.files = { wake() {} };
  brain.search("seed");
  const search = [...h.timers.values()].at(-1);
  await h.run(`pickRepo("B")`); await h.run(`pickRepo("A")`);
  const before = h.requests.length; await search();
  assert.equal(h.requests.length, before);
});
test("Documents: queued native toggle cannot select or fetch A's document in B", async () => {
  const h = harness("brain"), docs = panel(h, "routines.js", "docsView");
  h.sandbox.backend = () => ({ kind: "text", body: "Seed", people: [] });
  const nodes = docs.docsView({ docs: [{ id: "A-doc", title: "A doc", kind: "text", size: 1, at: "2026-01-01" }], map: { notes: [] } });
  const all = nodes.flat(9), doc = all.find((n) => n instanceof Node && n.tagName === "DETAILS");
  doc.open = true;
  await h.run(`pickRepo("B")`);
  const before = h.requests.length; await doc.fire("toggle");
  assert.equal(h.requests.length, before);
  assert.equal(h.run(`S.sel.doc`), undefined);
});
test("Documents: file read started in A cannot continue with a request in B", async () => {
  const h = harness("brain"); let reader;
  h.sandbox.FileReader = class { constructor() { reader = this; } readAsDataURL() {} };
  const docs = panel(h, "routines.js", "b64");
  const reading = docs.b64({}).catch((e) => e);
  await h.run(`pickRepo("B")`);
  reader.result = "data:text/plain;base64,c2VlZA=="; reader.onload();
  assert.equal((await reading).staleProject, true);
});
test("Review: queued native diff toggle cannot read A's file from B", async () => {
  const h = harness("code"), review = panel(h, "review.js", "fileDiff");
  const diff = review.fileDiff({ path: "A.txt", rows: [], add: 0, del: 0, more: () => h.run(`rp("/diff?path=A.txt")`) }, { closed: true });
  diff.open = true;
  await h.run(`pickRepo("B")`);
  const before = h.requests.length; await diff.ontoggle();
  assert.equal(h.requests.length, before);
});
for (const route of [[], ["B"], ["B", "A"]]) {
  test(`Team: drag is valid only within its project visit (${["A", ...route].join(" -> ")})`, async () => {
    const h = harness("team"), team = panel(h, "screens.js", "card,drop"), moves = [];
    const values = {}, event = { preventDefault() {}, dataTransfer: { setData: (k, v) => { values[k] = v; }, getData: (k) => values[k] } };
    const card = team.card({ id: "same", title: "Seed", state: "todo", priority: "normal" }, {});
    card.ondragstart(event);
    for (const repo of route) await h.run(`pickRepo(${JSON.stringify(repo)})`);
    const target = team.drop(new Node(), (id) => moves.push(id));
    await target.ondrop(event);
    assert.equal(moves.length, route.length ? 0 : 1);
  });
}
test("Team: old column cannot accept a new project's drag", async () => {
  const h = harness("team"), team = panel(h, "screens.js", "card,drop"), moves = [];
  const oldTarget = team.drop(new Node(), (id) => moves.push(id));
  await h.run(`pickRepo("B")`);
  const values = {}, event = { preventDefault() {}, dataTransfer: { setData: (k, v) => { values[k] = v; }, getData: (k) => values[k] } };
  const card = team.card({ id: "B-id", title: "Seed", state: "todo", priority: "normal" }, {});
  card.ondragstart(event);
  await oldTarget.ondrop(event);
  assert.equal(moves.length, 0);
});
