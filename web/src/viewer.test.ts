import assert from "node:assert/strict";
import { test } from "node:test";
import { swipeTarget } from "./viewer";

test("a swipe to the left shows the next photo, to the right the previous one", () => {
  assert.equal(swipeTarget(1, 3, -51), 2);
  assert.equal(swipeTarget(1, 3, 51), 0);
});

test("a move of at most 50 px keeps the photo", () => {
  assert.equal(swipeTarget(1, 3, -50), 1);
  assert.equal(swipeTarget(1, 3, 50), 1);
  assert.equal(swipeTarget(1, 3, 0), 1);
});

test("the first and the last photo stay at the ends", () => {
  assert.equal(swipeTarget(0, 3, 80), 0);
  assert.equal(swipeTarget(2, 3, -80), 2);
  assert.equal(swipeTarget(0, 1, -80), 0);
});
