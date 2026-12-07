import assert from "node:assert/strict";
import { test } from "node:test";
import { merge } from "./merge";
import type { Values } from "./values";

const base: Values = { number: 42, contents: "lamps", category: "Lights", location: "Attic", owners: ["Ada"], tags: ["xmas"] };

test("a field only one side changed takes that side's value", () => {
  for (const [field, value] of [["number", 7], ["contents", "lamps and cables"], ["category", "Tools"], ["location", "Garage"]] as const) {
    const changed = { ...base, [field]: value };
    assert.deepEqual(merge(base, changed, base), { values: changed, choices: [] }, `mine ${field}`);
    assert.deepEqual(merge(base, base, changed), { values: changed, choices: [] }, `theirs ${field}`);
  }
});

test("both sides changing a field to the same value needs no choice", () => {
  const both = { ...base, number: 7, contents: "x", category: "Tools", location: "" };
  assert.deepEqual(merge(base, both, both), { values: both, choices: [] });
});

test("both sides changing a field to different values is a choice, holding mine", () => {
  const mine = { ...base, number: 7, contents: "mine", category: "Tools", location: "Garage" };
  const theirs = { ...base, number: 8, contents: "theirs", category: "", location: "Closet" };
  const m = merge(base, mine, theirs);
  assert.deepEqual(m.choices, [
    { field: "number", mine: 7, theirs: 8 },
    { field: "contents", mine: "mine", theirs: "theirs" },
    { field: "category", mine: "Tools", theirs: "" },
    { field: "location", mine: "Garage", theirs: "Closet" },
  ]);
  assert.deepEqual(m.values, { ...mine });
});

test("box 0 is a change from no number", () => {
  const b = { ...base, number: null };
  assert.deepEqual(merge(b, b, { ...b, number: 0 }), { values: { ...b, number: 0 }, choices: [] });
  assert.deepEqual(merge(b, { ...b, number: 0 }, b), { values: { ...b, number: 0 }, choices: [] });
});

test("a cleared number on one side and a new one on the other is a choice", () => {
  const m = merge(base, { ...base, number: null }, { ...base, number: 43 });
  assert.deepEqual(m.choices, [{ field: "number", mine: null, theirs: 43 }]);
});

test("sets take theirs, plus mine's additions, minus mine's removals, by key", () => {
  const b = { ...base, owners: ["Ada", "Bora"], tags: ["xmas", "fragile"] };
  const mine = { ...b, owners: ["Ada", "Cem"], tags: ["XMAS", "fragile", "lights"] };
  const theirs = { ...b, owners: ["Ada", "Bora", "Irmak"], tags: ["fragile"] };
  const m = merge(b, mine, theirs);
  // Owners: mine removed Bora and added Cem; theirs added Irmak.
  assert.deepEqual(m.values.owners, ["Ada", "Irmak", "Cem"]);
  // Tags: theirs removed xmas; mine kept it (respelled) and added lights.
  assert.deepEqual(m.values.tags, ["fragile", "lights"]);
  assert.deepEqual(m.choices, []);
});

test("a value both sides added appears once, in theirs' spelling", () => {
  const m = merge(base, { ...base, owners: ["Ada", "bora"] }, { ...base, owners: ["Ada", "Bora"] });
  assert.deepEqual(m.values.owners, ["Ada", "Bora"]);
});

test("a value both sides removed stays removed", () => {
  const m = merge(base, { ...base, tags: [] }, { ...base, tags: [] });
  assert.deepEqual(m.values.tags, []);
});

test("a second merge compares against what the first merge saw", () => {
  // First conflict: Bora changed the location.
  const mine1 = { ...base, contents: "lamps and cables" };
  const theirs1 = { ...base, location: "Garage" };
  const first = merge(base, mine1, theirs1);
  assert.deepEqual(first.choices, []);
  // The merged save conflicts again: Cem moved it back to the attic.
  // Theirs1 is the new base and the merged values are mine.
  const theirs2 = { ...theirs1, location: "Attic" };
  const second = merge(theirs1, first.values, theirs2);
  assert.deepEqual(second, { values: { ...base, contents: "lamps and cables", location: "Attic" }, choices: [] });
});
