import assert from "node:assert/strict";
import { test } from "node:test";
import { adoptVersion, createBody, normalizeContents, normalized, patchBody, type Values, valuesOf } from "./values";

const base: Values = { number: 42, contents: "lamps", category: "Lights", location: "Attic", owners: ["Ada"], tags: ["xmas"] };

test("valuesOf turns null text into empty text and copies the lists", () => {
  const it = { number: null, contents: "c", category: null, location: null, owners: ["A"], tags: [] };
  const v = valuesOf(it);
  assert.deepEqual(v, { number: null, contents: "c", category: "", location: "", owners: ["A"], tags: [] });
  v.owners.push("B");
  assert.deepEqual(it.owners, ["A"]);
});

test("patchBody holds only the changed fields", () => {
  assert.deepEqual(patchBody(base, { ...base }), {});
  assert.deepEqual(patchBody(base, { ...base, number: 7 }), { number: 7 });
  assert.deepEqual(patchBody(base, { ...base, contents: "lamps and cables" }), { contents: "lamps and cables" });
  assert.deepEqual(patchBody(base, { ...base, category: "Tools" }), { category: "Tools" });
  assert.deepEqual(patchBody(base, { ...base, location: "Garage" }), { location: "Garage" });
  assert.deepEqual(patchBody(base, { ...base, owners: ["Ada", "Bora"] }), { owners: ["Ada", "Bora"] });
  assert.deepEqual(patchBody(base, { ...base, tags: [] }), { tags: [] });
});

test("box 0 and no number are different", () => {
  assert.deepEqual(patchBody({ ...base, number: null }, { ...base, number: 0 }), { number: 0 });
  assert.deepEqual(patchBody({ ...base, number: 0 }, { ...base, number: null }), { number: null });
  assert.deepEqual(patchBody({ ...base, number: 0 }, { ...base, number: 0 }), {});
});

test("clearing a number, category or location sends null", () => {
  assert.deepEqual(patchBody(base, { ...base, number: null, category: "", location: "  " }), { number: null, category: null, location: null });
});

test("changes the server would undo are no changes", () => {
  assert.deepEqual(patchBody(base, { ...base, contents: "lamps  \n\n", category: " Lights ", owners: ["Ada", "ada", " "] }), {});
  assert.deepEqual(patchBody(base, { ...base, tags: ["xmas", "XMAS", "new  tag"] }), { tags: ["new tag", "xmas"] });
});

test("normalizeContents keeps inner whitespace and line breaks", () => {
  assert.equal(normalizeContents("a\r\nb\rc  \n d \t\n"), "a\nb\nc  \n d");
  assert.equal(normalizeContents("çocuk"), "çocuk");
  assert.equal(normalizeContents("çocuk"), "çocuk"); // NFC
});

test("the form adopts a photo change's version only when it is one more than its own", () => {
  assert.equal(adoptVersion(3, 4), 4);
  assert.equal(adoptVersion(3, 5), 3);
  assert.equal(adoptVersion(3, 3), 3);
});

test("createBody sends the filled fields, normalized, and the number even when it is the suggestion", () => {
  const v = { number: 42, contents: "lamp \n", category: " Kitchen ", location: "", owners: ["Ada", " ada "], tags: [] };
  assert.deepEqual(createBody(v), { number: 42, contents: "lamp", category: "Kitchen", owners: ["Ada"] });
  assert.deepEqual(createBody({ ...v, number: 0 }).number, 0);
  assert.deepEqual(createBody({ number: null, contents: "", category: "", location: "", owners: [], tags: [] }), {});
});

test("owners and tags compare as the server stores them: sorted by key", () => {
  const b = { ...base, owners: ["Ada", "Bora"], tags: ["xmas", "Çay", "cam"] };
  assert.deepEqual(patchBody(b, { ...b, owners: ["Bora", "Ada"], tags: ["cam", "xmas", "Çay"] }), {});
  // Keys sort in the server's byte order: "ç" sorts after "x".
  assert.deepEqual(normalized(b).tags, ["cam", "xmas", "Çay"]);
  // A character above U+FFFF sorts after U+FF41 in byte order, though its
  // first UTF-16 code unit (U+D83D) is smaller.
  assert.deepEqual(normalized({ ...b, tags: ["\u{1F600}", "\uFF41"] }).tags, ["\uFF41", "\u{1F600}"]);
  // Another spelling of a value is a change.
  assert.deepEqual(patchBody(b, { ...b, tags: ["xmas", "çay", "cam"] }), { tags: ["cam", "xmas", "çay"] });
  assert.deepEqual(patchBody(b, { ...b, owners: ["Bora", "Cem", "ada"] }), { owners: ["ada", "Bora", "Cem"] });
});
