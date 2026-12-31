// Sample data for the public demo. The interface itself is the same app.js that ships in the binary.
(() => {
  const now = Math.floor(Date.now() / 1000), iso = (s) => new Date((now - s) * 1000).toISOString();
  const sha = (n) => (n + "9c41e7d05ab38f62e1d47a90cb58f3").repeat(2).slice(0, 40);
  const C = { head: sha("8d02faa"), v14: sha("1cacf20"), v13: sha("9b03538"), a: sha("33aba2d"), b: sha("2e97566") };
  let emit = () => {};
  const wait = (ms) => new Promise((r) => setTimeout(r, ms));

  const fix = `diff --git a/src/pricing/total.ts b/src/pricing/total.ts
--- a/src/pricing/total.ts
+++ b/src/pricing/total.ts
@@ -8,9 +8,11 @@ import type { Cart, Coupon } from "./types";
 
 /** Returns the amount to charge, in cents. */
 export function total(cart: Cart, coupon?: Coupon): number {
-  const sum = cart.items.reduce((s, i) => s + i.price * i.qty, 0);
+  // Guests who return through an old link have a cart without items.
+  const sum = (cart.items ?? []).reduce((s, i) => s + i.price * i.qty, 0);
   if (!coupon) return sum;
-  return sum - coupon.amount;
+  // A coupon can be worth more than the cart.
+  return Math.max(0, sum - coupon.amount);
 }
 
 export function format(cents: number): string {
diff --git a/src/pricing/total.test.ts b/src/pricing/total.test.ts
--- a/src/pricing/total.test.ts
+++ b/src/pricing/total.test.ts
@@ -14,3 +14,11 @@ test("applies a coupon", () => {
   expect(total(cart(1200), { amount: 200 })).toBe(1000);
 });
+
+test("treats a cart without items as empty", () => {
+  expect(total({ id: "c_1" } as Cart)).toBe(0);
+});
+
+test("never charges a negative amount", () => {
+  expect(total(cart(500), { amount: 900 })).toBe(0);
+});
`;
  const work = `diff --git a/src/cart/CartBadge.tsx b/src/cart/CartBadge.tsx
--- a/src/cart/CartBadge.tsx
+++ b/src/cart/CartBadge.tsx
@@ -3,8 +3,9 @@ import { useCart } from "./useCart";
 
 export function CartBadge() {
   const cart = useCart();
-  if (!cart) return null;
-  return <span className="badge">{cart.items.length}</span>;
+  const count = cart?.items?.reduce((n, i) => n + i.qty, 0) ?? 0;
+  if (count === 0) return null;
+  return <span className="badge" aria-label={count + " items in cart"}>{count}</span>;
 }
`;
  const broke = `diff --git a/src/pricing/total.ts b/src/pricing/total.ts
--- a/src/pricing/total.ts
+++ b/src/pricing/total.ts
@@ -8,7 +8,7 @@
 
 /** Returns the amount to charge, in cents. */
 export function total(cart: Cart, coupon?: Coupon): number {
-  const sum = (cart.items || []).reduce((s, i) => s + i.price * i.qty, 0);
+  const sum = cart.items.reduce((s, i) => s + i.price * i.qty, 0);
   if (!coupon) return sum;
   return sum - coupon.amount;
 }
`;
  const st = { repo: "storefront", repo_id: "d", branch: "main", commit: C.head, subject: "Handle carts without items", dirty: false, changes: [], check: "PASS", remote: "revlock://", unpushed: 0, behind: 0, configured: true, environments: ["prod", "staging"] };
  const prs = [{ id: "14", author: "ana@macbook", reviewer: "sam", title: "Handle carts without items", summary: "Fixes the crash from v1.4.0 and stops a large coupon from producing a negative charge.", source: "fix/sto-31-empty-cart", target: "main", state: "open", issue: "STO-31", updated_at: iso(420), comments: [{ id: "1", author: "ana", created_at: iso(300), body: "Good. Does the refund path use the same function?", file: "src/pricing/total.ts", line: 12 }, { id: "2", author: "claude-code", created_at: iso(240), body: "Yes, refund.ts calls total(). Its tests pass with this change.", file: "src/pricing/total.ts", line: 12 }] }];
  const issues = [
    { id: "STO-31", title: "TypeError: Cannot read properties of undefined (reading 'reduce')", state: "in_review", priority: "urgent", source: "crash", occurrences: "38", introduced_in_release: "v1.4.0", branch: "fix/sto-31-empty-cart", comments: [{ id: "1", author: "revlock", created_at: iso(3300), body: "Crash guard rolled prod back from v1.4.0 to v1.3.2 (10 new crashes within 180s)." }] },
    { id: "STO-32", title: "Show item count instead of line count in the cart badge", state: "in_progress", priority: "normal", source: "person", assignee: "sam", branch: "sto-32-cart-badge", comments: [] },
    { id: "STO-30", assignee: "ana", title: "Payment page takes four seconds to open on slow phones", state: "todo", priority: "high", source: "person", body: "The card form loads before anything is drawn. Draw the summary first.", comments: [] },
    { id: "STO-28", assignee: "marek", title: "Let people edit the delivery address after paying", state: "triage", priority: "low", source: "person", comments: [] },
    { id: "STO-27", title: "RangeError: Invalid time value", state: "done", priority: "high", source: "crash", occurrences: "4", introduced_in_release: "v1.3.0", fixed_in_release: "v1.3.2", comments: [] },
  ];
  const steps = (s, ms) => ["install", "lint", "test", "build"].map((n, i) => ({ name: n, status: s[i] ?? "passed", duration_ms: ms?.[i] ?? [2100, 1400, 6200, 3900][i] }));
  const runs = [
    { id: "r5", commit_sha: C.head, branch: "main", dirty: 0, status: "passed", image: "node:24-slim", duration_ms: 14100, started_at: now - 360, attestation_id: "a", steps: steps([]) },
    { id: "r4", commit_sha: C.a, branch: "fix/sto-31-empty-cart", dirty: 1, status: "failed", image: "node:24-slim", duration_ms: 9700, started_at: now - 900, steps: steps(["passed", "passed", "failed", "skipped"], [2000, 1400, 6100, 0]) },
    { id: "r3", commit_sha: C.v14, branch: "main", dirty: 0, status: "passed", image: "node:24-slim", duration_ms: 13800, started_at: now - 4200, attestation_id: "a", steps: steps([]) },
  ];
  const text = {
    install: "added 214 packages in 2s\n", lint: "Checked 86 files. No problems found.\n",
    test: " ✓ src/pricing/total.test.ts (6 tests)\n ✓ src/payment/refund.test.ts (4 tests)\n ✓ src/cart/useCart.test.ts (5 tests)\n\n Tests  15 passed (15)\n", build: "dist/index.html     0.9 kB\ndist/assets/app.js  142.6 kB\nbuilt in 3.4s\n",
  };
  const failLog = " ✗ src/pricing/total.test.ts > never charges a negative amount\n   AssertionError: expected -400 to be 0\n   at src/pricing/total.test.ts:22:46\n\n Tests  1 failed | 14 passed (15)\n";
  const art = [{ name: "dist/index.html", sha256: "5b1f0c9e27ad84413c" }, { name: "dist/assets/app.js", sha256: "e07c44a1902bd6f85a" }];
  const log = (v) => `$ wrangler deploy\nUploaded storefront\nhealthcheck https://shop.example/health\nhealthy (HTTP 200)\n`;
  const rel = {
    targets: ["prod", "staging"],
    environments: [{ name: "prod", active: "v1.3.2", previous: "v1.3.1", deployed_at: iso(3310), watch_until: 0 }, { name: "staging", active: "v1.4.0", previous: "v1.3.2", deployed_at: iso(4100), watch_until: 0 }],
    versions: [{ version: "v1.4.0", commit_sha: C.v14, artifacts: art }, { version: "v1.3.2", commit_sha: C.v13, artifacts: art }],
    releases: [
      { id: "s4", action: "rollback", version: "v1.3.2", env: "prod", status: "healthy", commit_sha: C.v13, healthcheck_code: 200, started_at: now - 3312, finished_at: now - 3306, notes: "Crash guard: 10 new crashes within 180s", log: log() },
      { id: "s3", action: "ship", version: "v1.4.0", env: "prod", status: "rolled_back", commit_sha: C.v14, healthcheck_code: 200, started_at: now - 3700, finished_at: now - 3691, notes: "New checkout", log: log() },
      { id: "s2", action: "ship", version: "v1.4.0", env: "staging", status: "healthy", commit_sha: C.v14, healthcheck_code: 200, started_at: now - 4100, finished_at: now - 4092, log: log() },
    ],
  };
  const calls = [
    { id: "c3", client: "claude-code", tool: "pr_create", approval: "auto", requested_at: now - 420, duration_ms: 180, arguments: '{"title":"Handle carts without items","issue_id":"STO-31"}', result: "Opened #14" },
    { id: "c2", client: "claude-code", tool: "ci_run", approval: "auto", requested_at: now - 900, duration_ms: 9700, is_error: 1, arguments: "{}", result: failLog },
    { id: "c1", client: "claude-code", tool: "issue_context", approval: "auto", requested_at: now - 1500, duration_ms: 90, arguments: '{"issue_id":"STO-31"}', result: "TypeError: Cannot read properties of undefined (reading 'reduce')" },
  ];
  const ask = { id: "p1", repo_id: "d", client: "claude-code", tool: "release_ship", approval: "pending", requested_at: now, expires_at: now + 300, arguments: '{"version":"v1.4.1","target":"prod"}', impact: "Ship v1.4.1 to prod, replacing v1.3.2\n\n8d02faa Handle carts without items\nCheck: PASS, signed on this computer\nRuns: wrangler deploy\n\n src/pricing/total.ts      | 6 ++++--\n src/pricing/total.test.ts | 8 ++++++++\n 2 files changed, 12 insertions(+), 2 deletions(-)" };
  let pending = [ask];
  calls.unshift(ask);

  async function ship(version, env, action) {
    const e = rel.environments.find((x) => x.name === env), r = { id: "s" + Math.random(), action, version, env, status: "deploying", commit_sha: action === "ship" ? C.head : C.v13, started_at: Date.now() / 1000, log: "" };
    rel.releases.unshift(r);
    emit("release.status", { release_id: r.id });
    for (const l of log().trim().split("\n")) { await wait(450); r.log += l + "\n"; emit("release.status", { release_id: r.id, line: l }); }
    Object.assign(r, { status: "healthy", healthcheck_code: 200, finished_at: Date.now() / 1000 });
    if (e.active !== version) e.previous = e.active;
    Object.assign(e, { active: version, deployed_at: new Date().toISOString(), watch_until: Date.now() / 1000 + 900 });
    if (action === "ship" && !rel.versions.some((v) => v.version === version)) rel.versions.unshift({ version, commit_sha: C.head, artifacts: art });
    emit("release.status", { release_id: r.id });
    return { ...r, version, env };
  }
  async function check() {
    const r = { id: "r" + Math.random(), commit_sha: C.head, branch: "main", dirty: 0, status: "running", image: "node:24-slim", started_at: Date.now() / 1000, steps: steps(["pending", "pending", "pending", "pending"], [null, null, null, null]), out: {} };
    runs.unshift(r);
    (async () => {
      await wait(500);
      for (const [i, s] of r.steps.entries()) {
        s.status = "running"; r.out[s.name] = "";
        for (const l of text[s.name].trimEnd().split("\n")) { await wait(280); r.out[s.name] += l + "\n"; emit("ci.log", { run_id: r.id, step: s.name, line: l }); }
        s.status = "passed"; s.duration_ms = [2100, 1400, 6200, 3900][i];
        emit("ci.step", {});
      }
      Object.assign(r, { status: "passed", duration_ms: 13600, attestation_id: "a" });
      emit("ci.status", { run_id: r.id, status: "passed" });
    })();
    return { run_id: r.id };
  }

  // --- the product as a tree, its files, and who works on what ---
  const day = 86400, F = (id, title, role, parent, born, files, about, x = {}) => ({ id, title, role, parent, state: "live", by: "sam@studio", fixed: role === "core", about, born: now - born * day, last: now - (x.last ?? 9) * day, paths: files.map((f) => f.split("/").slice(0, -1).join("/")).filter((v, i, a) => a.indexOf(v) === i), files, tested: 70, work: 0, issues: [], crashes: 0, lanes: [], builds_on: [], carries: [], ...x, last: now - (x.last ?? 9) * day });
  const src = (d, l) => l.split(" ").map((n) => `src/${d}/${n}`);
  const features = [
    F("1", "Buy something", "core", "", 340, src("checkout", "Checkout.tsx Summary.tsx place-order.ts receipt.ts checkout.test.ts"), "A guest picks things, pays and gets them. Everything else serves this.", { tested: 86, work: 7, last: 0.1, builds_on: ["2", "3", "5"] }),
    F("2", "Cart", "key", "1", 320, src("cart", "Cart.tsx CartBadge.tsx useCart.ts store.ts merge.ts useCart.test.ts"), "Remembers what a guest wants, also when they come back a week later.", { tested: 74, work: 5, last: 0.01, issues: ["STO-32"], lanes: ["41"], builds_on: ["5"], carries: ["1", "8"] }),
    F("3", "Payment", "key", "1", 300, src("payment", "CardForm.tsx provider.ts refund.ts webhook.ts refund.test.ts"), "Takes the money, and gives it back when something goes wrong.", { tested: 61, work: 6, last: 0.02, issues: ["STO-30"], lanes: ["42"], builds_on: ["5"], carries: ["1"] }),
    F("4", "Product pages", "key", "1", 335, src("catalog", "Product.tsx Gallery.tsx Search.tsx search-index.ts Category.tsx catalog.test.ts"), "Shows what there is to buy.", { tested: 55, work: 2, last: 4, builds_on: ["6"], carries: ["7", "8"] }),
    F("5", "Prices and discounts", "side", "2", 210, src("pricing", "total.ts coupon.ts tax.ts total.test.ts"), "Adds up a cart, with coupons and tax.", { tested: 48, work: 4, last: 0.1, issues: ["STO-31"], crashes: 1, lanes: ["43"], carries: ["1", "2", "3"], doubt: "Marked as a side feature, yet Buy something, Cart and Payment build on it." }),
    F("6", "Images", "support", "4", 250, src("media", "Image.tsx resize.ts cdn.ts"), "Serves every picture in the right size.", { tested: 33, last: 40, carries: ["4", "7"] }),
    F("7", "Reviews", "side", "4", 150, src("reviews", "Reviews.tsx rate.ts moderate.ts"), "Guests rate what they bought.", { tested: 30, last: 22, builds_on: ["4", "6"] }),
    F("8", "Wish list", "side", "2", 90, src("wishlist", "Wishlist.tsx share.ts"), "Keeps things for later and shares them.", { tested: 0, work: 3, last: 2, builds_on: ["2", "4"], lanes: ["44"] }),
    F("9", "Order tracking", "support", "1", 180, src("orders", "Track.tsx carrier.ts mail.ts carrier.test.ts"), "Tells people where their parcel is.", { tested: 66, work: 1, last: 6 }),
    F("10", "Change the address after paying", "side", "9", 3, [], "Asked for by support every week.", { state: "planned", issues: ["STO-28"], tested: -1 }),
    F("11", "Gift notes", "side", "1", 60, src("gifts", "GiftNote.tsx print.ts"), "A few words on a card in the parcel.", { tested: 0, last: 31 }),
  ];
  const paths = [...features.flatMap((f) => f.files), ...src("ui", "Button.tsx Field.tsx Dialog.tsx theme.ts"), ...src("lib", "fetch.ts money.ts dates.ts log.ts"), "src/main.tsx", "src/routes.ts", "vite.config.ts", "README.md"].sort();
  const at = Object.fromEntries(paths.map((x, i) => [x, i])), fOf = (x) => features.find((f) => f.files.includes(x)), num = (x) => [...x].reduce((a, c) => (a * 31 + c.charCodeAt(0)) >>> 0, 7);
  const links = [], link = (a, b) => a !== b && at[a] != null && at[b] != null && !links.some((l) => l[0] === at[a] && l[1] === at[b]) && links.push([at[a], at[b]]);
  for (const f of features) { f.lines = f.files.length * 118; f.files.forEach((x, i) => { if (i) link(f.files[0], x); if (/test/.test(x)) link(x, f.files[1]); if (/tsx$/.test(x)) link(x, "src/ui/Button.tsx"), num(x) % 2 && link(x, "src/ui/theme.ts"); else num(x) % 2 && link(x, "src/lib/fetch.ts"); }); for (const b of f.builds_on) link(f.files[1], features.find((g) => g.id === b).files[0]), link(f.files[0], features.find((g) => g.id === b).files[2] ?? f.files[0]); if (f.files[0]) link("src/routes.ts", f.files[0]); }
  link("src/main.tsx", "src/routes.ts"); link("src/pricing/total.ts", "src/lib/money.ts"); link("src/pricing/tax.ts", "src/lib/money.ts"); link("src/payment/refund.ts", "src/pricing/total.ts"); link("src/cart/useCart.ts", "src/pricing/total.ts");
  const notes = [
    { id: "n1", kind: "tried", title: "Do not cache the cart in localStorage", body: "Two tabs overwrote each other and guests lost items.", author: "claude-code", created_at: iso(9 * day), files: "src/cart/store.ts" },
    { id: "n2", kind: "decision", title: "Money is always whole cents", body: "Rounding happens once, in total.ts.", author: "ana@macbook", created_at: iso(40 * day), files: "src/pricing/total.ts" },
  ];
  const map = { files: paths.map((x) => { const f = fOf(x); return { path: x, area: x.split("/").slice(0, -1).join("/") || "root", lines: 40 + (num(x) % 220), test: /test/.test(x), changes: 2 + (num(x) % 23), recent: 0, last: f ? f.last - (num(x) % 40) * day * (f.work ? 0.3 : 1) : now - (num(x) % 200) * day }; }), links, together: [[at["src/cart/CartBadge.tsx"], at["src/cart/useCart.ts"], 6], [at["src/pricing/coupon.ts"], at["src/checkout/Summary.tsx"], 5]], notes, named: { "src/pricing/total.ts": ["STO-31"] } };
  let away = [];
  const shown = () => {
    const keep = map.files.map((f) => !away.some((a) => f.path === a || f.path.startsWith(a + "/"))), to = []; let n = 0;
    keep.forEach((k, i) => (to[i] = k ? n++ : -1));
    const both = (l) => l.filter((x) => keep[x[0]] && keep[x[1]]).map((x) => [to[x[0]], to[x[1]], ...x.slice(2)]);
    return { ...map, files: map.files.filter((_, i) => keep[i]), links: both(map.links), together: both(map.together) };
  };
  const lane = (id, title, agent, owner, state, base, x) => ({ id, title, agent, owner, state, base, branch: "work/" + title.toLowerCase().replace(/[^a-z]+/g, "-"), areas: [], files: [], comments: [], overlaps: [], created_at: iso(2400), updated_at: iso(60), seen_at: now, local: owner.startsWith("sam"), dirty: 0, ahead: 1, behind: 0, path: owner.startsWith("sam") ? "~/.revlock/lanes/storefront/" + id : "", ...x });
  const lanes = [
    lane("41", "Show the item count in the cart badge", "claude-code", "sam@studio", "working", C.head, { issue: "STO-32", files: ["src/cart/CartBadge.tsx", "src/cart/useCart.ts"], dirty: 2, overlaps: [{ lane: "44", who: "cursor", kind: "conflict", files: ["src/cart/useCart.ts"] }] }),
    lane("42", "Draw the summary before the card form", "codex", "ana@macbook", "checking", C.v14, { issue: "STO-30", files: ["src/payment/CardForm.tsx"], behind: 1 }),
    lane("43", "Test coupons worth more than the cart", "claude-code", "sam@studio", "ready", C.head, { files: ["src/pricing/coupon.ts", "src/pricing/total.test.ts"] }),
    lane("44", "Move things from the wish list to the cart", "cursor", "marek@thinkpad", "working", C.a, { files: ["src/wishlist/Wishlist.tsx", "src/cart/useCart.ts"], behind: 3, overlaps: [{ lane: "41", who: "claude-code", kind: "conflict", files: ["src/cart/useCart.ts"] }], comments: [{ id: "1", author: "claude-code", created_at: iso(200), body: "I renamed items to lines in useCart.ts. Use the new name and we do not clash." }] }),
    lane("40", "Handle carts without items", "claude-code", "sam@studio", "landed", C.v14, { updated_at: iso(500), files: ["src/pricing/total.ts"] }),
  ];
  const team = { people: [{ name: "sam", machines: ["sam@studio"], you: true }, { name: "ana", machines: ["ana@macbook"] }, { name: "marek", machines: ["marek@thinkpad"] }], prefs: { autoland: false, live: true }, remote: true };
  const commits = [[C.head, "Handle carts without items", "PASS", 380], [C.v14, "New checkout", "PASS", 4300], [C.a, "Move totals to their own file", "NONE", 5200], [C.v13, "Fix dates before 1970", "PASS", 90000], [C.b, "Add coupons", "PASS", 180000], [sha("5d10aa7"), "Print gift notes", "PASS", 260000], [sha("6e20bb8"), "Faster product search", "PASS", 350000]].map(([sha, subject, check, t]) => ({ sha, subject, check, author: "ana", time: now - t }));
  const projects = () => {
    const n = [], add = (kind, id, title, text) => n.push({ repo: "d", name: "storefront", kind, id, title, text, at: now });
    if (pending.length) add("approval", "p1", "Ship v1.4.1 to prod, replacing v1.3.2", "claude-code is waiting for your answer.");
    for (const l of lanes) if (l.state === "ready" && l.local) add("land", l.id, l.title, l.agent + " finished this. It passed together with the newest main.");
    if (prs[0].state === "open") add("review", "14", prs[0].title, "ana asks for a review.");
    const e = rel.environments[0];
    return [{ id: "d", name: "storefront", branch: "main", check: "PASS", good: C.head, since_good: 0, live: [{ name: "prod", version: e.active, at: e.deployed_at, watched: e.watch_until > Date.now() / 1000 }], issues: 4, working: lanes.filter((l) => !/landed|dropped/.test(l.state)).length, last: now - 380, needs: n, activity: [2, 0, 3, 5, 1, 0, 0, 4, 6, 3, 2, 7, 5, 8] },
      { id: "m", name: "mobile-app", branch: "main", check: "PASS", good: C.b, since_good: 0, live: [{ name: "stores", version: "v3.2.0", at: iso(5 * day) }], issues: 0, working: 0, last: now - 9000, needs: [], activity: [0, 1, 0, 2, 2, 0, 0, 1, 0, 3, 1, 0, 2, 1] },
      { id: "w", name: "help-pages", branch: "main", check: "PASS", good: C.b, since_good: 0, live: [{ name: "prod", version: "v0.9.4", at: iso(12 * day) }], issues: 0, working: 0, last: now - 3 * day, needs: [], activity: [0, 0, 1, 0, 0, 0, 0, 0, 2, 0, 1, 0, 0, 0] },
      ...extra.map((x) => ({ id: x.id, name: x.name, branch: "main", check: "PASS", good: C.b, since_good: 0, live: [], issues: 0, working: 0, last: now, needs: [], activity: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 4] }))];
  };
  /** The other two projects are quiet on purpose: they show how little a healthy one asks for. */
  function quiet(id, s) {
    const p = projects().find((x) => x.id === id), l = commits.slice(3).map((c, i) => ({ ...c, subject: ["Update dependencies", "Clearer empty screens", "Fix a typo", "First version"][i] }));
    return { status: { ...st, repo: p.name, repo_id: id, commit: C.v13, environments: p.live.map((x) => x.name), remote: "revlock://" }, commits: l, diff: { diff: "" }, prs: [], issues: [], runs: [], mcp: [], lanes: [], team: { ...team, people: team.people.slice(0, 1) },
      releases: { targets: p.live.map((x) => x.name), environments: p.live.map((x) => ({ name: x.name, active: x.version, previous: "", deployed_at: x.at, watch_until: 0 })), versions: [], releases: [] },
      tree: { features: [{ ...features[0], id: "root", role: "", title: p.name, builds_on: [], files: [], lines: 0, tested: -1, work: 0, fixed: false, about: "" }, ...["screens", "components", "lib"].map((n, i) => ({ ...features[5], id: n, role: "", title: "src/" + n, parent: "root", files: [], carries: [], builds_on: [], about: "", lines: 900 - i * 300, tested: -1 }))], guessed: true, unplaced: [], focus: {}, advice: [], prompt: "Set up the feature tree of this project with the Revlock MCP tools." }, brain: { files: [], links: [], together: [], notes: [], named: {} } }[s] ?? {};
  }
  // Work goes on while somebody looks at the demo.
  (async () => {
    const f = ["src/cart/Cart.tsx", "src/cart/merge.ts", "src/cart/store.ts"], change = (l, x) => (Object.assign(lanes.find((o) => o.id === l), x), emit("lane.changed", { repo_id: "d" }));
    await wait(9000); change("42", { state: "ready", behind: 0 });
    await wait(7000); change("41", { files: [...lanes[0].files, f[0]], dirty: 3 });
    await wait(9000); if (lanes[1].state === "ready") change("42", { state: "landed", updated_at: new Date().toISOString() });
    await wait(9000); lanes[0].overlaps = []; change("44", { overlaps: [], state: "queued" });
    await wait(5000); if (lanes[3].state === "queued") change("44", { state: "checking" });
    await wait(9000); if (lanes[3].state === "checking") change("44", { state: "landed", updated_at: new Date().toISOString() });
  })();

  // Projects and AI tools that are not in Revlock yet.
  const home = "/Users/sam", extra = [];
  const found = [["invoices", "Developer/invoices", "Claude Code", 1, "sam-studio/invoices"], ["habit-tracker", "Developer/habit-tracker", "Codex", 5], ["photo-sorter", "Desktop/photo-sorter", "Cursor", 20], ["landing-v2", "Developer/landing-v2", "Grok Build", 49], ["recipes-app", "Documents/recipes-app", "Gemini CLI", 170]]
    .map(([name, path, by, h, github]) => ({ name, path: `${home}/${path}`, by: [by], last: now - h * 3600, git: true, github }));
  const ghRepos = [["sam-studio/invoices", true, 3], ["sam-studio/storefront", true, 5, "d"], ["sam-studio/newsletter", true, 60], ["sam/dotfiles", false, 900], ["sam/tiny-charts", false, 2400]].map(([full_name, priv, h, repo]) => ({ full_name, private: priv, pushed_at: new Date(Date.now() - h * 36e5).toISOString(), repo: repo ?? "" }));
  const tools = [["claude", "Claude Code", 1, 1], ["codex", "Codex", 1, 1], ["cursor", "Cursor", 1, 0, true], ["grok", "Grok Build", 1, 0], ["claude-desktop", "Claude Desktop", 0, 0], ["gemini", "Gemini CLI", 0, 0], ["vscode", "VS Code", 0, 0], ["windsurf", "Windsurf", 0, 0], ["opencode", "OpenCode", 0, 0]].map(([id, name, installed, connected, restart]) => ({ id, name, installed: !!installed, connected: !!connected, stale: false, restart: !!restart }));
  const chat = { on: false, online: false, url: "https://revlock.app/mcp", grants: [], open: [] };
  async function bring(src, issues) {
    const name = src.replace(/\/+$/, "").split("/").pop().replace(/\.(git|zip)$/, "") || "project", id = "x" + extra.length;
    for (const s of issues ? ["Copying the code with its whole history", "Bringing over issues and pull requests", "Bringing over comments", "Working out how to test it"] : ["Reading its history", "Working out how to test it"]) emit("import.step", { text: s }), await wait(700);
    extra.push({ id, name, at: src });
    return { id, name, path: src, known: false, wrote: true, checks: true, commits: 214, issues: issues ? 38 : 0, prs: issues ? 12 : 0, left_out: [], notes: [] };
  }
  // What a project holds, before anything is added.
  const I = (path, dir, files, bytes, what, inside) => ({ path, dir: !!dir, files, bytes, what, inside });
  const inside = () => [
    I("docs", 1, 21, 96e3, "Documentation", [I("docs/en", 1, 7, 31e3, "Texts"), I("docs/es", 1, 7, 33e3, "Texts"), I("docs/fr", 1, 7, 32e3, "Texts")]),
    I("old-version", 1, 64, 11.2e6, "Pictures, TypeScript code", [I("old-version/img", 1, 40, 11e6, "Pictures"), I("old-version/src", 1, 24, 2e5, "TypeScript code")]),
    I("public", 1, 18, 2.4e6, "Pictures", [I("public/fonts", 1, 4, 3e5, "Fonts"), I("public/img", 1, 14, 2.1e6, "Pictures")]),
    I("src", 1, 86, 412e3, "TypeScript code", [I("src/api", 1, 22, 98e3, "TypeScript code"), I("src/screens", 1, 41, 214e3, "TypeScript code"), I("src/styles", 1, 9, 24e3, "Web pages and styles"), I("src/main.tsx", 0, 1, 900, "TypeScript code")]),
    I("tests", 1, 12, 38e3, "Tests"), I(".gitignore", 0, 1, 210, "What git leaves out"), I("package.json", 0, 1, 1200, "Packages and commands"), I("README.md", 0, 1, 3100, "Introduction to the project")];
  async function look(src) {
    await wait(500);
    const g = ghRepos.find((r) => r.full_name === src), f = found.find((x) => x.path === src), name = src.replace(/\/+$/, "").split("/").pop().replace(/\.(git|zip)$/, "") || "project", kind = /\.zip$/.test(src) ? "zip" : f ? "git" : g || /github\.com|^[\w.-]+\/[\w.-]+$/.test(src) ? "github" : src.startsWith("/") ? "folder" : "link", items = inside(), first = kind === "folder" || kind === "zip";
    if (kind === "github" || kind === "link") for (const t of items) for (const x of [t, ...(t.inside ?? [])]) x.bytes = -1;
    return { source: src, kind, name, path: src.startsWith("/") ? src : "", repo: g?.repo || extra.find((x) => x.at === src)?.id || "", github: kind === "github" ? src : f?.github ?? "", about: "", first, toml: false, commits: first ? 0 : kind === "git" ? 214 : -1, changed: kind === "git" ? 3 : 0, open: kind === "github" ? 17 : -1,
      files: items.reduce((n, x) => n + x.files, 0), bytes: items.some((x) => x.bytes < 0) ? -1 : items.reduce((n, x) => n + x.bytes, 0), items, out: first ? [{ path: ".env", why: "may hold passwords" }, { path: "node_modules/", why: "installed packages, can be fetched again" }] : [], notes: [], runner: true };
  }
  async function adding(path, d) {
    const [, a, b, c] = path.split("?")[0].split("/");
    if (a === "look") return look(b ? d : d.source);
    if (a === "remove") { const i = extra.findIndex((x) => x.id === d.repo); if (i < 0) throw new Error("The sample projects stay in the demo."); extra.splice(i, 1); return {}; }
    if (a === "import") return bring(d.source, !d.code_only && !d.source.startsWith("/"));
    if (a === "update") { emit("import.step", { text: "Fetching new commits" }); await wait(900); return { id: d.repo, issues: 3, prs: 1, commits: 0, notes: [], left_out: [] }; }
    if (a === "pick") throw new Error("The demo cannot open folders. The app can.");
    if (a === "agents") return Object.assign(tools.find((t) => t.id === b), { connected: c === "on" });
    if (a === "chat") {
      if (b === "code") return Object.assign(chat, { on: true, online: true }), { code: "K7QM-2XWD", expires_in: 600, url: chat.url };
      if (b === "off") Object.assign(chat, { on: false, online: false, grants: [], open: [] });
      if (b === "allow") chat.open = d.on ? [...chat.open, d.id] : chat.open.filter((x) => x !== d.id);
      return chat;
    }
    if (b === "github") return { signed: true, repos: ghRepos.map((r) => ({ ...r, repo: r.repo || extra.find((x) => r.full_name.endsWith("/" + x.name))?.id || "" })) };
    if (b === "found") return found.map((f) => ({ ...f, repo: extra.find((x) => x.name === f.name)?.id ?? "" }));
    if (b === "chat") return chat;
    return { dir: home + "/Revlock", agents: tools };
  }

  async function api(path, d) {
    await wait(40);
    if (/^\/(add|look|remove|import|update|pick|agents|chat)\b/.test(path)) return adding(path, d);
    if (path === "/projects") return projects();
    const other = path.match(/^\/repos\/(m|w|x\d+)\/(\w+)/);
    if (other) return quiet(other[1], other[2]);
    if (path === "/bootstrap") return { repos: projects().map(({ id, name }) => ({ id, name })), pending: [...pending] };
    const m = path.match(/^\/mcp\/approvals\/(.+)/);
    if (m) {
      pending = [];
      Object.assign(ask, { approval: d.approved ? "approved" : "rejected", note: d.note, duration_ms: 4200, result: d.approved ? "v1.4.1 is live on prod" : "Rejected by a person" + (d.note ? ": " + d.note : ""), is_error: d.approved ? 0 : 1 });
      emit("mcp.approval_resolved", { id: ask.id });
      if (d.approved) ship("v1.4.1", "prod", "ship");
      return {};
    }
    const [p, qs] = path.replace(/^\/repos\/d/, "").split("?"), q = new URLSearchParams(qs), s = p.split("/").slice(1);
    const find = () => issues.find((i) => i.id === s[1]);
    const say = (o) => d?.body && o.comments.push({ id: Math.random(), author: "you", created_at: new Date().toISOString(), body: d.body, file: d.file, line: d.line });
    switch (s[0]) {
      case "status": return { ...st };
      case "commits": return commits;
      case "tree": return { features, guessed: false, unplaced: ["src/lib/dates.ts", "src/lib/fetch.ts", "src/lib/log.ts", "src/lib/money.ts"], focus: { core: 25, key: 46, support: 4, side: 25 }, advice: [], prompt: "Set up the feature tree of this project with the Revlock MCP tools." };
      case "features": {
        const o = features.find((f) => f.id === d.feature_id), v = { title: d.title, about: d.about, role: d.role, state: d.state, paths: d.files };
        for (const k in v) if (v[k] == null) delete v[k];
        if (!o && !d.title?.trim()) throw new Error("title is required");
        if (d.state === "dropped") { features.splice(features.indexOf(o), 1); return o; }
        const n = o ?? F(String(features.length + 20), "", "side", "1", 0, [], "", { tested: -1, lines: 0 });
        Object.assign(n, v, { fixed: true }, d.parent ? { parent: d.parent } : {});
        if (n.doubt && n.role !== "side") delete n.doubt;
        if (!o) features.push(n);
        return n;
      }
      case "brain": {
        if (!s[1]) return shown();
        if (s[1] === "ask") {
          const w = q.get("q").toLowerCase().split(/\s+/), hit = (t) => w.some((x) => x.length > 1 && t.toLowerCase().includes(x));
          return { files: paths.filter(hit).map((path) => ({ path, symbols: [] })), notes: notes.filter((n) => hit(n.title + n.body)), issues: issues.filter((i) => hit(i.title)), changes: [], commits: commits.filter((c) => hit(c.subject)) };
        }
        const x = q.get("path"), i = at[x], uses = links.filter((l) => l[0] === i).map((l) => paths[l[1]]), used = links.filter((l) => l[1] === i).map((l) => paths[l[0]]), seen = new Set(used);
        for (const u of seen) for (const l of links) if (paths[l[1]] === u) seen.add(paths[l[0]]);
        return { ...map.files[i], uses, used_by: used, reaches: seen.size, tests: [...seen].filter((p) => /test/.test(p)), together: map.together.filter((t) => t[0] === i || t[1] === i).map((t) => ({ path: paths[t[0] === i ? t[1] : t[0]], times: t[2] })), symbols: [], remarks: [], knows: [{ name: "ana", times: 9 }, { name: "sam", times: 4 }], commits: commits.slice(0, 3), notes: notes.filter((n) => n.files === x), issues: issues.filter((o) => map.named[x]?.includes(o.id)), lanes: lanes.filter((l) => l.files.includes(x) && !/landed|dropped/.test(l.state)), feature: fOf(x) };
      }
      case "notes":
        if (s[2]) notes.splice(notes.findIndex((n) => n.id === s[1]), 1);
        else { if (!d.title?.trim()) throw new Error("title is required"); notes.unshift({ id: "n" + Math.random(), kind: d.kind, title: d.title, body: "", author: "sam", created_at: new Date().toISOString() }); }
        return {};
      case "lanes": {
        if (!s[1] && d) { if (!d.title?.trim()) throw new Error("title is required"); const l = lane(String(50 + lanes.length), d.title, "", "sam@studio", "working", C.head, { created_at: new Date().toISOString() }); lanes.unshift(l); return { lane: l, hints: "" }; }
        const l = lanes.find((x) => x.id === s[1]);
        if (!l) return lanes;
        if (s[2] === "say") l.comments.push({ id: Math.random(), author: "sam", created_at: new Date().toISOString(), body: d.body });
        if (s[2] === "land" || s[2] === "drop") l.state = s[2] === "land" ? "landed" : "dropped", l.updated_at = new Date().toISOString();
        if (s[2] === "finish") { l.state = "checking"; setTimeout(() => { l.state = "ready"; emit("lane.changed", { repo_id: "d" }); }, 5000); }
        return l;
      }
      case "folders": return [...new Set(paths.map((x) => x.split("/")[0]))].map((t) => {
        const l = paths.filter((x) => x === t || x.startsWith(t + "/")), dir = l[0] !== t, sub = [...new Set(l.map((x) => x.split("/").slice(0, 2).join("/")))], hid = (x) => away.some((a) => x === a || x.startsWith(a + "/"));
        return { path: t, dir, files: l.length, bytes: l.length * 4100, what: dir ? "TypeScript code" : "Data and settings", hidden: hid(t), inside: dir ? sub.map((x) => ({ path: x, dir: !paths.includes(x), files: l.filter((y) => y === x || y.startsWith(x + "/")).length, bytes: 4100, what: "TypeScript code", hidden: hid(x) })) : undefined };
      });
      case "hide": away = d.paths; return {};
      case "team": return team;
      case "prefs": return Object.assign(team.prefs, d);
      case "invite": return { invite: "This is a demo, so there is no invitation." };
      case "diff": return { diff: q.get("target") ? (q.get("target") === C.v14 ? broke : fix) : work };
      case "prs":
        if (!s[1]) return prs;
        if (s[2] === "comment") return say(prs[0]), {};
        if (s[2] === "reviewer") return (prs[0].reviewer = d.reviewer), prs[0];
        if (s[2]) return (prs[0].state = s[2] === "merge" ? "merged" : "closed"), {};
        return { pr: prs[0], diff: fix, check: "PASS", reads: ["src/pricing/total.ts", "src/pricing/total.test.ts"], reach: 9, bare: [], knows: [{ name: "ana", times: 9 }, { name: "sam", times: 4 }] };
      case "issues": {
        if (!s[1] && d) { if (!d.title?.trim()) throw new Error("a title is required"); const o = { id: "STO-" + (33 + issues.length - 5), title: d.title, state: "todo", priority: d.priority, source: "person", comments: [] }; issues.unshift(o); return o; }
        if (!s[1]) { const t = (q.get("q") ?? "").toLowerCase(); return issues.filter((i) => (i.id + i.title).toLowerCase().includes(t)); }
        const o = find();
        if (s[2] === "start") return Object.assign(o, { branch: o.id.toLowerCase(), state: "in_progress" }), { issue: o, switched: true };
        if (d) { say(o); if (d.state) o.state = d.state; if (d.priority) o.priority = d.priority; if (d.assignee != null) o.assignee = d.assignee; o.updated_at = new Date().toISOString(); return o; }
        const c = { issue: o, prompt: `Fix ${o.id} (${o.title}) in this repository using the Revlock MCP tools.` };
        if (o.id === "STO-31") Object.assign(c, { occurrences: 38, error: o.title, diff_range: "v1.3.2..v1.4.0", diff: broke, breadcrumbs: ["navigation  /cart?ref=mail", "fetch       GET /api/cart 200", "ui.click    button.checkout"],
          stack: [{ file: "src/pricing/total.ts", line: 11, function: "total", in_app: true, source: "const sum = cart.items.reduce((s, i) => s + i.price * i.qty, 0);" }, { file: "src/checkout/Summary.tsx", line: 24, function: "Summary", in_app: true, source: "const due = total(cart, coupon);" }, { file: "node_modules/react-dom/client.js", line: 4210, function: "renderWithHooks", in_app: false }] });
        return c;
      }
      case "runs": {
        if (!s[1]) return runs;
        const r = runs.find((x) => x.id === s[1]), bad = r.status === "failed", only = q.get("only_errors") === "true";
        if (r.out) return only ? [] : Object.entries(r.out).map(([name, content]) => ({ name, content }));
        return r.steps.filter((x) => x.status !== "skipped" && (!only || x.status === "failed")).map((x) => ({ name: x.name, content: bad && x.name === "test" ? failLog : text[x.name] }));
      }
      case "ci": return check();
      case "releases":
        if (s[1] === "plan") return { version: d.version, env: d.target, previous: rel.environments.find((x) => x.name === d.target).active, subject: st.subject, command: "wrangler deploy", diff_stat: " src/pricing/total.ts      | 6 ++++--\n src/pricing/total.test.ts | 8 ++++++++" };
        if (s[1]) return ship(s[1] === "ship" ? d.version : d.to_version, d.target, s[1]);
        return rel;
      case "sync": return { diverged: [] };
      case "mcp": return calls;
    }
    throw new Error("Not part of the demo");
  }
  window.REVLOCK_DEMO = { api: async (p, d) => structuredClone(await api(p, d)), connect: (f) => (emit = f) };
})();
