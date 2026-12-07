import assert from "node:assert/strict";
import { test } from "node:test";
import { Searcher, debounceMs } from "./search";

// A fake clock: timers run when the test advances the time.
class Clock {
  now = 0;
  private timers = new Map<number, { at: number; f: () => void }>();
  private next = 1;
  set = (f: () => void, ms: number) => {
    const id = this.next++;
    this.timers.set(id, { at: this.now + ms, f });
    return id;
  };
  clear = (id: number) => {
    this.timers.delete(id);
  };
  advance(ms: number) {
    this.now += ms;
    for (const [id, t] of [...this.timers].sort((a, b) => a[1].at - b[1].at)) {
      if (t.at <= this.now) {
        this.timers.delete(id);
        t.f();
      }
    }
  }
}

// A fake server: each request waits until the test answers it.
interface Pending {
  query: string;
  after: string | null;
  signal: AbortSignal;
  answer: (r: string) => void;
  fail: (e: unknown) => void;
}

function setup() {
  const clock = new Clock();
  const requests: Pending[] = [];
  const shown: string[] = [];
  const errors: string[] = [];
  const s = new Searcher<string>(
    {
      fetch: (req, signal) =>
        new Promise<string>((answer, fail) => {
          requests.push({ query: req.query, after: req.after, signal, answer, fail });
        }),
      setTimer: clock.set,
      clearTimer: clock.clear,
    },
    (req, r) => shown.push(`${req.query}${req.after ? "@" + req.after : ""}=${r}`),
    (req, e) => errors.push(`${req.query}:${String(e)}`),
  );
  return { clock, requests, shown, errors, s };
}

const tick = () => new Promise((r) => setTimeout(r, 0));

test("typing sends one request, 180 ms after the last keystroke", async () => {
  const { clock, requests, shown, s } = setup();
  assert.equal(debounceMs, 180);
  s.input("l");
  clock.advance(100);
  s.input("la");
  clock.advance(100);
  s.input("lam");
  clock.advance(179);
  assert.equal(requests.length, 0);
  clock.advance(1);
  assert.deepEqual(requests.map((r) => r.query), ["lam"]);
  requests[0]!.answer("A");
  await tick();
  assert.deepEqual(shown, ["lam=A"]);
});

test("a new request cancels the one before it", async () => {
  const { clock, requests, shown, s } = setup();
  s.input("lam");
  clock.advance(180);
  s.input("lamp");
  clock.advance(180);
  assert.equal(requests.length, 2);
  assert.equal(requests[0]!.signal.aborted, true);
  assert.equal(requests[1]!.signal.aborted, false);
  requests[1]!.answer("B");
  await tick();
  assert.deepEqual(shown, ["lamp=B"]);
});

test("a late reply to an earlier request is dropped", async () => {
  const { clock, requests, shown, errors, s } = setup();
  s.input("lam");
  clock.advance(180);
  s.input("lamp");
  clock.advance(180);
  requests[1]!.answer("B");
  await tick();
  requests[0]!.answer("A"); // the fetch ignored its abort
  await tick();
  assert.deepEqual(shown, ["lamp=B"]);
  assert.deepEqual(errors, []);
});

test("a reply is dropped when the input changed after its request", async () => {
  const { clock, requests, shown, s } = setup();
  s.input("lam");
  clock.advance(180);
  s.input("lamp"); // its timer is still running
  requests[0]!.answer("A");
  await tick();
  assert.deepEqual(shown, []);
  clock.advance(180);
  requests[1]!.answer("B");
  await tick();
  assert.deepEqual(shown, ["lamp=B"]);
});

test("typing the same text again shows the reply that comes", async () => {
  const { clock, requests, shown, s } = setup();
  s.input("lamp");
  clock.advance(180);
  s.input("lam");
  s.input("lamp"); // back to the text of the request in flight
  requests[0]!.answer("A");
  await tick();
  assert.deepEqual(shown, []);
  clock.advance(180);
  requests[1]!.answer("A2");
  await tick();
  assert.deepEqual(shown, ["lamp=A2"]);
});

test("now() skips the wait, and an aborted request reports no error", async () => {
  const { clock, requests, shown, errors, s } = setup();
  s.input("lam");
  s.now("lam|owner=Ada");
  assert.deepEqual(requests.map((r) => r.query), ["lam|owner=Ada"]);
  clock.advance(500); // the typing timer was cleared
  assert.equal(requests.length, 1);
  s.now("");
  requests[0]!.fail(new DOMException("aborted", "AbortError"));
  requests[1]!.answer("all");
  await tick();
  assert.deepEqual(shown, ["=all"]);
  assert.deepEqual(errors, []);
});

test("a failed current request reports its error", async () => {
  const { requests, errors, s } = setup();
  s.now("!!!");
  requests[0]!.fail(new Error("no words"));
  await tick();
  assert.deepEqual(errors, ["!!!:Error: no words"]);
});

test("Show more asks for the next page of the current query", async () => {
  const { requests, shown, s } = setup();
  s.now("lamp");
  requests[0]!.answer("p1");
  await tick();
  s.more("42:7");
  assert.deepEqual(requests.map((r) => [r.query, r.after]), [["lamp", null], ["lamp", "42:7"]]);
  requests[1]!.answer("p2");
  await tick();
  assert.deepEqual(shown, ["lamp=p1", "lamp@42:7=p2"]);
});

test("a Show more reply that arrives after a keystroke is dropped", async () => {
  const { clock, requests, shown, s } = setup();
  s.now("");
  requests[0]!.answer("p1");
  await tick();
  s.more("9:3");
  s.input("lamp"); // the next page's reply belongs to the old list
  requests[1]!.answer("p2");
  await tick();
  assert.deepEqual(shown, ["=p1"]);
  clock.advance(180);
  assert.equal(requests[1]!.signal.aborted, true);
  requests[2]!.answer("found");
  await tick();
  assert.deepEqual(shown, ["=p1", "lamp=found"]);
});
