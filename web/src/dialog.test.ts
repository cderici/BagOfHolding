import assert from "node:assert/strict";
import { test } from "node:test";
import { answered } from "./dialog";

/** A dialog that, like a browser's, sends "close" in a later task. */
class FakeDialog extends EventTarget {
  open = false;
  showModal(): void {
    this.open = true;
  }
  close(): void {
    if (!this.open) return;
    this.open = false;
    setTimeout(() => this.dispatchEvent(new Event("close")), 0);
  }
}

const tick = () => new Promise((r) => setTimeout(r, 5));

test("the answer comes from the control that gives it", async () => {
  const d = new FakeDialog();
  let answer: ((a: string) => void) | undefined;
  const p = answered(d, (done) => ((answer = done), () => {}), "none");
  assert.equal(d.open, true);
  answer!("yes");
  assert.equal(await p, "yes");
  assert.equal(d.open, false);
});

test("Escape answers the cancel value", async () => {
  const d = new FakeDialog();
  const p = answered(d, () => () => {}, "none");
  const e = new Event("cancel", { cancelable: true });
  d.dispatchEvent(e);
  assert.equal(await p, "none");
  assert.equal(e.defaultPrevented, true);
  assert.equal(d.open, false);
});

test("the late close event of a question doesn't answer the next one", async () => {
  const d = new FakeDialog();
  let first: ((a: boolean) => void) | undefined;
  let second: ((a: boolean) => void) | undefined;
  let disconnected = 0;
  const p1 = answered(d, (done) => ((first = done), () => disconnected++), false);
  first!(false);
  const p2 = answered(d, (done) => ((second = done), () => disconnected++), false);
  let settled = false;
  void p2.then(() => (settled = true));
  await tick(); // the first question's close event arrives now
  assert.equal(await p1, false);
  assert.equal(settled, false);
  assert.equal(d.open, true);
  assert.equal(disconnected, 1);
  second!(true);
  assert.equal(await p2, true);
  assert.equal(disconnected, 2);
});

test("a second answer after the first changes nothing", async () => {
  const d = new FakeDialog();
  let answer: ((a: number) => void) | undefined;
  let disconnected = 0;
  const p = answered(d, (done) => ((answer = done), () => disconnected++), 0);
  answer!(1);
  answer!(2);
  d.dispatchEvent(new Event("cancel", { cancelable: true }));
  assert.equal(await p, 1);
  assert.equal(disconnected, 1);
});
