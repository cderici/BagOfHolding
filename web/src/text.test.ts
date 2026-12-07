import assert from "node:assert/strict";
import { test } from "node:test";
import { changedLine, choiceText, deleteQuestion, deviceLinkText, itemTitle, numberText } from "./text";

test("an item's title is its box number", () => {
  assert.equal(itemTitle(42), "Box 42");
  assert.equal(itemTitle(0), "Box 0");
  assert.equal(itemTitle(null), "No number");
});

test("the delete question names the box and counts its photos", () => {
  assert.equal(deleteQuestion(42, 3), "Delete box 42 and its 3 photos?");
  assert.equal(deleteQuestion(42, 1), "Delete box 42 and its photo?");
  assert.equal(deleteQuestion(42, 0), "Delete box 42?");
  assert.equal(deleteQuestion(null, 3), "Delete this item and its 3 photos?");
  assert.equal(deleteQuestion(null, 0), "Delete this item?");
  assert.equal(deleteQuestion(0, 3), "Delete box 0 and its 3 photos?");
});

test("box 0 is a number in an input", () => {
  assert.equal(numberText(0), "0");
  assert.equal(numberText(999999), "999999");
  assert.equal(numberText(null), "");
});

test("the changed line names the person, or says imported", () => {
  const now = Date.parse("2026-12-06T15:00:00Z");
  assert.equal(changedLine("Ada", "2026-12-06T12:00:00Z", now), "Changed by Ada, 3 hours ago");
  assert.equal(changedLine(null, "2026-12-06T14:59:30Z", now), "Imported, just now");
});

test("a merge choice's buttons name both values, and an empty one", () => {
  assert.equal(choiceText({ field: "location", mine: "Garage", theirs: "" }, "mine"), "Yours: Garage");
  assert.equal(choiceText({ field: "location", mine: "Garage", theirs: "" }, "theirs"), "Theirs: none");
  assert.equal(choiceText({ field: "category", mine: "", theirs: "Decor" }, "mine"), "Yours: none");
  assert.equal(choiceText({ field: "number", mine: null, theirs: 43 }, "theirs"), "Theirs: Box 43");
  assert.equal(choiceText({ field: "number", mine: null, theirs: 43 }, "mine"), "Yours: no number");
  assert.equal(choiceText({ field: "number", mine: 0, theirs: 43 }, "mine"), "Yours: Box 0");
});

test("deviceLinkText names the local time the link stops working", () => {
  const at = new Date(2026, 11, 6, 14, 5, 59).toISOString();
  assert.equal(deviceLinkText(at), "Open this link on the new device. It works once, until 14:05.");
  assert.equal(deviceLinkText(new Date(2026, 11, 6, 0, 7).toISOString()), "Open this link on the new device. It works once, until 00:07.");
});
