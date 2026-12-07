import assert from "node:assert/strict";
import { test } from "node:test";
import { ApiError } from "./apierror";
import { busy, deletedMeanwhile, formMessage, listMessage, passkeyFailed, signInMessage, somethingWrong, unreachable } from "./messages";

const api = (status: number, code: string, field?: string, reason?: string, id?: number) =>
  new ApiError(status, code, field && reason ? `${field} ${reason}` : code, field, reason, id);

test("form failures", () => {
  assert.deepEqual(formMessage(api(404, "not_found"), 42), { text: deletedMeanwhile });
  assert.deepEqual(formMessage(api(409, "number_taken", "number", "is taken", 9), 42), { field: "number", text: "Box 42 already exists.", itemId: 9 });
  assert.deepEqual(formMessage(api(409, "number_taken", "number", "is taken", 9), 0), { field: "number", text: "Box 0 already exists.", itemId: 9 });
  assert.deepEqual(formMessage(api(400, "invalid", "contents", "is required for an item without a number"), null),
    { field: "contents", text: "contents is required for an item without a number" });
  assert.deepEqual(formMessage(new ApiError(400, "invalid", "the body is not JSON"), 1), { text: "the body is not JSON" });
  assert.deepEqual(formMessage(api(503, "busy"), 1), { text: busy });
  assert.deepEqual(formMessage(api(413, "too_large"), 1), { text: "This is too large to send." });
  assert.deepEqual(formMessage(api(429, "rate_limited"), 1), { text: "Too many tries. Wait a moment and try again." });
  assert.deepEqual(formMessage(api(403, "forbidden"), 1), { text: "The request was refused. Reload the page and try again." });
  assert.deepEqual(formMessage(api(401, "unauthorized"), 1), { text: "You are signed out. Sign in again." });
  assert.deepEqual(formMessage(api(500, "internal"), 1), { text: somethingWrong });
  assert.deepEqual(formMessage(api(502, "unknown"), 1), { text: somethingWrong });
  assert.deepEqual(formMessage(new TypeError("Failed to fetch"), 1), { text: unreachable });
});

test("sign-in and enrollment failures", () => {
  assert.equal(signInMessage(new DOMException("cancelled", "NotAllowedError")), "No passkey was used. Try again.");
  assert.equal(signInMessage(api(400, "invalid", "token", "is invalid, used or expired")), "This link is used or expired. Ask for a new one.");
  assert.equal(signInMessage(api(400, "invalid", "label", "must be 1 to 64 characters")), "The device name must be 1 to 64 characters.");
  assert.equal(signInMessage(api(400, "invalid", "ceremony", "is unknown or expired; start again")), "That took too long. Try again.");
  assert.equal(signInMessage(api(409, "passkey_exists")), "This passkey is already registered. Sign in instead.");
  assert.equal(signInMessage(api(401, "unauthorized")), "The passkey could not be verified. Try again.");
  assert.equal(signInMessage(api(503, "busy")), "Too many sign-ins at once. Try again in a moment.");
  assert.equal(signInMessage(api(429, "rate_limited")), "Too many tries. Wait a moment and try again.");
  assert.equal(signInMessage(new TypeError("Failed to fetch")), unreachable);
  assert.equal(signInMessage(api(500, "internal")), somethingWrong);
});

test("a refused search says why", () => {
  assert.equal(listMessage(api(400, "invalid", "q", "the search has no letters or digits")), "The search has no letters or digits.");
  assert.equal(listMessage(api(400, "invalid", "owner", "is too long")), somethingWrong);
  assert.equal(listMessage(api(500, "internal")), somethingWrong);
  assert.equal(listMessage(new TypeError("Failed to fetch")), unreachable);
});

test("a passkey step the browser refuses blames the browser, not the connection", () => {
  assert.equal(signInMessage(new DOMException("excluded", "InvalidStateError")), "This device already has a passkey here. Sign in instead.");
  for (const name of ["SecurityError", "NotSupportedError", "AbortError", "UnknownError", "ConstraintError"]) {
    assert.equal(signInMessage(new DOMException("refused", name)), passkeyFailed, name);
  }
  assert.equal(signInMessage(new TypeError("Failed to fetch")), unreachable);
});
