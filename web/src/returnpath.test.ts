import assert from "node:assert/strict";
import { test } from "node:test";
import { safeReturn } from "./returnpath";

const origin = "https://depot.example.org";

test("a page address keeps its path, query and fragment", () => {
  assert.equal(safeReturn("/items/42?from=qr#photo-2", origin), "/items/42?from=qr#photo-2");
  assert.equal(safeReturn("/", origin), "/");
  assert.equal(safeReturn("https://depot.example.org/items/7/edit", origin), "/items/7/edit");
});

test("an address that leaves Depot goes to the home page", () => {
  for (const bad of [
    "/\\evil.example/x",
    "/\t/evil.example/x",
    "//evil.example/x",
    "https://evil.example/",
    "http://depot.example.org/",
    "javascript:alert(1)",
    "data:text/html,hi",
  ]) {
    assert.equal(safeReturn(bad, origin), "/", JSON.stringify(bad));
  }
});

test("an empty or unparseable address goes to the home page", () => {
  assert.equal(safeReturn("", origin), "/");
  assert.equal(safeReturn("http://[", origin), "/");
});
