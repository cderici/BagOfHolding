import assert from "node:assert/strict";
import { test } from "node:test";
import { b64urlToBuffer, bufferToB64url, creationOptions, requestOptions } from "./webauthn";

test("base64url round trip, including padding lengths and URL characters", () => {
  for (let n = 0; n < 40; n++) {
    const bytes = new Uint8Array(n).map((_, i) => (i * 37 + n) & 0xff);
    const s = bufferToB64url(bytes.buffer);
    assert.doesNotMatch(s, /[+/=]/);
    assert.deepEqual(new Uint8Array(b64urlToBuffer(s)), bytes);
  }
  assert.equal(bufferToB64url(new Uint8Array([0xfb, 0xff]).buffer), "-_8");
  assert.equal(bufferToB64url(new Uint8Array([1, 2, 3]).subarray(1)), "AgM");
});

test("creation options decode the binary fields", () => {
  const opts = creationOptions({
    publicKey: {
      challenge: "AQID",
      rp: { id: "depot.example.com", name: "Depot" },
      user: { id: "BAUG", name: "Ada", displayName: "Ada" },
      excludeCredentials: [{ id: "BwgJ", type: "public-key", transports: ["internal"] }],
      authenticatorSelection: { residentKey: "required", userVerification: "required" },
    },
  });
  const pk = opts.publicKey!;
  assert.deepEqual(new Uint8Array(pk.challenge as ArrayBuffer), new Uint8Array([1, 2, 3]));
  assert.deepEqual(new Uint8Array(pk.user.id as ArrayBuffer), new Uint8Array([4, 5, 6]));
  assert.deepEqual(new Uint8Array(pk.excludeCredentials![0]!.id as ArrayBuffer), new Uint8Array([7, 8, 9]));
  assert.equal(pk.rp.id, "depot.example.com");
  assert.equal(pk.authenticatorSelection?.userVerification, "required");
});

test("request options decode the challenge and leave an absent allow list absent", () => {
  const opts = requestOptions({ publicKey: { challenge: "AQID", userVerification: "required" } });
  assert.deepEqual(new Uint8Array(opts.publicKey!.challenge as ArrayBuffer), new Uint8Array([1, 2, 3]));
  assert.equal(opts.publicKey!.allowCredentials, undefined);
});
