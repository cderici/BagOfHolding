import assert from "node:assert/strict";
import { test } from "node:test";
import { scaledSize } from "./photo";

test("the longer side shrinks to the limit and the shape stays", () => {
  assert.deepEqual(scaledSize(4032, 3024, 2048), { width: 2048, height: 1536 });
  assert.deepEqual(scaledSize(3024, 4032, 2048), { width: 1536, height: 2048 });
  assert.deepEqual(scaledSize(4000, 4000, 2048), { width: 2048, height: 2048 });
  assert.deepEqual(scaledSize(3000, 2001, 2048), { width: 2048, height: 1366 });
});

test("a photo at or under the limit keeps its size", () => {
  assert.deepEqual(scaledSize(2048, 1000, 2048), { width: 2048, height: 1000 });
  assert.deepEqual(scaledSize(640, 480, 2048), { width: 640, height: 480 });
  assert.deepEqual(scaledSize(1, 1, 2048), { width: 1, height: 1 });
});

test("a very thin photo keeps at least one pixel on its short side", () => {
  assert.deepEqual(scaledSize(10000, 1, 2048), { width: 2048, height: 1 });
  assert.deepEqual(scaledSize(1, 10000, 2048), { width: 1, height: 2048 });
});

test("every result fits the limit and never grows", () => {
  for (let w = 1; w <= 6000; w += 137) {
    for (let h = 1; h <= 6000; h += 251) {
      const s = scaledSize(w, h, 2048);
      assert.ok(Math.max(s.width, s.height) <= 2048 && s.width >= 1 && s.height >= 1, `${w}x${h}`);
      assert.ok(s.width <= w && s.height <= h, `${w}x${h}`);
      if (Math.max(w, h) > 2048) assert.equal(Math.max(s.width, s.height), 2048, `${w}x${h}`);
    }
  }
});
