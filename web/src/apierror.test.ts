import assert from "node:assert/strict";
import { test } from "node:test";
import { parseError } from "./apierror";

test("an error answer keeps its code and fields", () => {
  const e = parseError(400, '{"code":"invalid","message":"contents is too long","field":"contents","reason":"is too long"}');
  assert.deepEqual([e.status, e.code, e.message, e.field, e.reason, e.id, e.item], [400, "invalid", "contents is too long", "contents", "is too long", undefined, undefined]);
  const taken = parseError(409, '{"code":"number_taken","message":"number 42 is taken","field":"number","id":7}');
  assert.deepEqual([taken.code, taken.field, taken.id], ["number_taken", "number", 7]);
  const conflict = parseError(409, '{"code":"version_conflict","message":"changed","item":{"id":3,"version":5}}');
  assert.deepEqual([conflict.code, conflict.item], ["version_conflict", { id: 3, version: 5 }]);
});

test("an answer that isn't the server's JSON is unknown", () => {
  for (const body of ["", "<html>bad gateway</html>", "[]", '{"message":"x"}', "null"]) {
    const e = parseError(502, body);
    assert.deepEqual([e.status, e.code, e.message], [502, "unknown", "request failed (502)"], body);
  }
});
