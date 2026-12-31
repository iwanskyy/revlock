import assert from "node:assert/strict";
import { existsSync, readFileSync } from "node:fs";
import { test } from "node:test";
import { greeting } from "./script.js";

test("the greeting fits the time of day", () => {
  assert.equal(greeting(8), "Good morning");
  assert.equal(greeting(20), "Good evening");
});

test("every file the page asks for is there", () => {
  const page = readFileSync(new URL("index.html", import.meta.url), "utf8");
  for (const [, file] of page.matchAll(/(?:src|href)="(?!https?:|#|mailto:|data:)([^"]+)"/g)) {
    assert.ok(existsSync(new URL(file, import.meta.url)), file + " is missing");
  }
});
