import assert from "node:assert/strict";
import { test } from "node:test";
import { parseRoute } from "./route";

test("each page address has its view", () => {
  assert.deepEqual(parseRoute("/"), { view: "home" });
  assert.deepEqual(parseRoute("/items/new"), { view: "new" });
  assert.deepEqual(parseRoute("/items/42"), { view: "item", id: 42 });
  assert.deepEqual(parseRoute("/items/42/edit"), { view: "edit", id: 42 });
  assert.deepEqual(parseRoute("/enroll"), { view: "enroll" });
});

test("an id must be written the canonical way", () => {
  for (const p of ["/items/042", "/items/0", "/items/-1", "/items/4.2", "/items/abc", "/items/99999999999999999999", "/items/42/", "/items/042/edit"]) {
    assert.deepEqual(parseRoute(p), { view: "missing" }, p);
  }
  assert.deepEqual(parseRoute("/items/9007199254740991"), { view: "item", id: 9007199254740991 });
  assert.deepEqual(parseRoute("/items/9007199254740992"), { view: "missing" });
});

test("any other path has no view", () => {
  for (const p of ["/items", "/items/", "/enroll/x", "/nothing", ""]) {
    assert.deepEqual(parseRoute(p), { view: "missing" }, p);
  }
});
