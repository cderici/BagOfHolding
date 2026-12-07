import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { compareCodePoints, enterValue, moveHighlight, normalizeValue, suggestions, valueKey } from "./keys";

test("valueKey matches the server on the shared table", () => {
  // The same file pins the server's key (internal/fold).
  const table = JSON.parse(readFileSync("internal/fold/testdata/keys.json", "utf8")) as [string, string][];
  assert.ok(table.length >= 10);
  for (const [value, key] of table) assert.equal(valueKey(value), key, value);
});

test("a decomposed letter has the key of the composed one", () => {
  assert.equal(valueKey("c\u0327ocuk"), valueKey("çocuk"));
  assert.equal(valueKey("C\u0327OCUK"), "çocuk");
});

test("normalizeValue applies NFC, trims and collapses whitespace", () => {
  assert.equal(normalizeValue("  Kids \t  room  "), "Kids room");
  assert.equal(normalizeValue(" c\u0327ocuk "), "çocuk");
  assert.equal(normalizeValue("   "), "");
  assert.equal(normalizeValue("Garaj"), "Garaj");
});

const values = [
  { value: "Garage", count: 3 },
  { value: "Garden shed", count: 7 },
  { value: "Attic", count: 9 },
  { value: "Iğdır", count: 1 },
  { value: "garaj", count: 3 },
];

test("suggestions start with the value of the same key, then by count, then by key", () => {
  assert.deepEqual(suggestions("gar", values), ["Garden shed", "Garage", "garaj"]);
  assert.deepEqual(suggestions("garage", values), ["Garage"]);
  // The typed spelling differs; the existing spelling is offered first.
  assert.deepEqual(suggestions("GARAJ", values), ["garaj"]);
  assert.deepEqual(suggestions("ığd", values), ["Iğdır"]);
  assert.deepEqual(suggestions("IĞDIR", values), ["Iğdır"]);
});

test("a same-key value comes first even with a lower count", () => {
  const vs = [{ value: "Garage", count: 1 }, { value: "Garages", count: 50 }];
  assert.deepEqual(suggestions("garage", vs), ["Garage", "Garages"]);
});

test("suggestions skip values already chosen, and stop at the limit", () => {
  assert.deepEqual(suggestions("g", values, ["GARAGE"]), ["Garden shed", "garaj"]);
  assert.deepEqual(suggestions("g", values, [], 1), ["Garden shed"]);
});

test("an empty text suggests the most used values", () => {
  assert.deepEqual(suggestions("  ", values, [], 2), ["Attic", "Garden shed"]);
  assert.deepEqual(suggestions("zz", values), []);
});

test("Enter takes the existing spelling of the same key, and nothing longer", () => {
  const vs = [{ value: "Kışlık", count: 4 }, { value: "Garage", count: 1 }];
  assert.equal(enterValue("kış", vs), "kış");
  assert.equal(enterValue(" KIŞLIK ", vs), "Kışlık");
  assert.equal(enterValue("garage", vs), "Garage");
  assert.equal(enterValue("  new   place ", vs), "new place");
});

test("the arrow keys move the highlight through the suggestions and back to none", () => {
  assert.equal(moveHighlight(-1, 3, "ArrowDown"), 0);
  assert.equal(moveHighlight(0, 3, "ArrowDown"), 1);
  assert.equal(moveHighlight(2, 3, "ArrowDown"), 2);
  assert.equal(moveHighlight(1, 3, "ArrowUp"), 0);
  assert.equal(moveHighlight(0, 3, "ArrowUp"), -1);
  assert.equal(moveHighlight(-1, 3, "ArrowUp"), -1);
  assert.equal(moveHighlight(-1, 0, "ArrowDown"), -1);
  // A highlight beyond the list counts as its last suggestion.
  assert.equal(moveHighlight(5, 2, "ArrowUp"), 0);
  assert.equal(moveHighlight(5, 2, "ArrowDown"), 1);
});

test("compareCodePoints orders strings as their UTF-8 bytes do", () => {
  const chars = ["", "a", "b", "z", "\u00e7", "\u0131", "\u07ff", "\u0800", "\ud7ff", "\ue000", "\uff41", "\uffff", "\u{10000}", "\u{1F600}", "\u{10FFFF}"];
  const strings = chars.flatMap((x) => chars.map((y) => x + y));
  const sign = (n: number) => Math.sign(n);
  for (const a of strings) {
    for (const b of strings) {
      const want = sign(Buffer.compare(Buffer.from(a, "utf8"), Buffer.from(b, "utf8")));
      if (sign(compareCodePoints(a, b)) !== want) assert.fail(`${JSON.stringify(a)} vs ${JSON.stringify(b)}: want ${want}`);
    }
  }
});
