import assert from "node:assert/strict";
import { test } from "node:test";
import { relativeTime } from "./time";

// Local times, so the calendar rules don't depend on the machine's zone.
const now = new Date(2026, 11, 6, 15, 0, 0).getTime();
const ago = (ms: number) => new Date(now - ms).toISOString();
const min = 60_000;
const hour = 60 * min;
const day = 24 * hour;

test("times within the last hour count minutes", () => {
  assert.equal(relativeTime(ago(0), now), "just now");
  assert.equal(relativeTime(ago(59_999), now), "just now");
  assert.equal(relativeTime(ago(min), now), "1 minute ago");
  assert.equal(relativeTime(ago(59 * min + 59_000), now), "59 minutes ago");
});

test("times of today count hours", () => {
  assert.equal(relativeTime(ago(hour), now), "1 hour ago");
  assert.equal(relativeTime(ago(14 * hour), now), "14 hours ago");
});

test("earlier days count calendar days", () => {
  assert.equal(relativeTime(new Date(2026, 11, 5, 23, 0).toISOString(), now), "yesterday");
  assert.equal(relativeTime(new Date(2026, 11, 5, 0, 1).toISOString(), now), "yesterday");
  assert.equal(relativeTime(new Date(2026, 11, 3, 18, 0).toISOString(), now), "3 days ago");
  assert.equal(relativeTime(new Date(2026, 10, 7, 9, 0).toISOString(), now), "29 days ago");
});

test("after 29 days the date is shown in English", () => {
  assert.equal(relativeTime(new Date(2026, 10, 6, 9, 0).toISOString(), now), "Nov 6");
  assert.equal(relativeTime(new Date(2026, 0, 1, 9, 0).toISOString(), now), "Jan 1");
  assert.equal(relativeTime(new Date(2025, 11, 4, 9, 0).toISOString(), now), "Dec 4, 2025");
});

test("a time in the future is just now, and an unreadable one is empty", () => {
  assert.equal(relativeTime(ago(-5 * min), now), "just now");
  assert.equal(relativeTime("not a time", now), "");
});
