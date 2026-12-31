import assert from "node:assert/strict";
import { once } from "node:events";
import { after, before, test } from "node:test";
import { app } from "./server.js";

const server = app();
let at;
before(async () => { server.listen(0); await once(server, "listening"); at = `http://localhost:${server.address().port}`; });
after(() => server.close());
const add = (text) => fetch(at + "/api/notes", { method: "POST", body: JSON.stringify({ text }) });

test("the page opens", async () => {
  const r = await fetch(at);
  assert.equal(r.status, 200);
  assert.match(await r.text(), /<h1>/);
});

test("a note is kept", async () => {
  assert.equal((await add("Buy tea")).status, 201);
  assert.deepEqual(await (await fetch(at + "/api/notes")).json(), [{ id: 1, text: "Buy tea" }]);
});

test("an empty note is refused", async () => {
  assert.equal((await add("  ")).status, 400);
});
