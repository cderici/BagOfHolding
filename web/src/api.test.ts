import assert from "node:assert/strict";
import { test } from "node:test";
import { Api } from "./api";
import { ApiError } from "./apierror";

function answering(status: number, body: string, seen: { path: string; init: RequestInit }[] = []) {
  return (path: string, init: RequestInit) => {
    seen.push({ path, init });
    return Promise.resolve(new Response(status === 204 ? null : body, { status }));
  };
}

test("a 401 on an API request calls the sign-in handler and rejects with the server's error", async () => {
  const api = new Api(answering(401, '{"code":"unauthorized","message":"sign in"}'));
  let called = 0;
  api.onUnauthorized = () => called++;
  await assert.rejects(api.item(7), (e: unknown) => e instanceof ApiError && e.status === 401 && e.code === "unauthorized");
  assert.equal(called, 1);
});

test("a 401 on a sign-in request doesn't call the handler", async () => {
  const api = new Api(answering(401, '{"code":"unauthorized","message":"no"}'));
  let called = 0;
  api.onUnauthorized = () => called++;
  await assert.rejects(api.logout(), ApiError);
  assert.equal(called, 0);
});

test("other failures reject with the parsed error, without the handler", async () => {
  const api = new Api(answering(409, '{"code":"version_conflict","message":"changed","item":{"id":7}}'));
  let called = 0;
  api.onUnauthorized = () => called++;
  await assert.rejects(api.update(7, { contents: "x" }, 3), (e: unknown) => e instanceof ApiError && e.code === "version_conflict" && (e.item as { id: number }).id === 7);
  assert.equal(called, 0);
});

test("requests carry the method, the path and a JSON body with the version", async () => {
  const seen: { path: string; init: RequestInit }[] = [];
  const api = new Api(answering(200, '{"id":7}', seen));
  await api.update(7, { number: null, tags: ["a"] }, 3);
  await api.list("/api/items?q=lamp", new AbortController().signal);
  assert.equal(seen[0]!.path, "/api/items/7");
  assert.equal(seen[0]!.init.method, "PATCH");
  assert.deepEqual(JSON.parse(seen[0]!.init.body as string), { number: null, tags: ["a"], version: 3 });
  assert.equal((seen[0]!.init.headers as Record<string, string>)["Content-Type"], "application/json");
  assert.equal(seen[1]!.path, "/api/items?q=lamp");
  assert.equal(seen[1]!.init.method, "GET");
});

test("delete sends the version in the query and accepts 204", async () => {
  const seen: { path: string; init: RequestInit }[] = [];
  await new Api(answering(204, "", seen)).remove(7, 4);
  assert.equal(seen[0]!.path, "/api/items/7?version=4");
  assert.equal(seen[0]!.init.method, "DELETE");
});

test("nextNumber reads null and 0", async () => {
  assert.equal(await new Api(answering(200, '{"number":null}')).nextNumber(), null);
  assert.equal(await new Api(answering(200, '{"number":0}')).nextNumber(), 0);
});

test("a failed connection rejects with a plain error", async () => {
  const api = new Api(() => Promise.reject(new TypeError("Failed to fetch")));
  await assert.rejects(api.me(), (e: unknown) => e instanceof TypeError);
});

test("without passkey support, signIn and enroll reject at once and send nothing", async () => {
  const seen: { path: string; init: RequestInit }[] = [];
  const api = new Api(answering(200, "{}", seen));
  for (const call of [() => api.signIn(), () => api.enroll("token", "phone")]) {
    await assert.rejects(call(), (e: unknown) => e instanceof DOMException && e.name === "NotSupportedError");
  }
  assert.equal(seen.length, 0);
});
