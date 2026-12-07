import assert from "node:assert/strict";
import { test } from "node:test";
import { emptyHome, homeAddress, homeQuery, isFiltered, listPath, readHome } from "./homestate";

test("readHome takes the search text and the four filters", () => {
  assert.deepEqual(readHome("?q=lamp&owner=Ada&category=Kitchen&location=Garage&tag=fragile&x=1"), {
    q: "lamp",
    owner: "Ada",
    category: "Kitchen",
    location: "Garage",
    tag: "fragile",
  });
  assert.deepEqual(readHome(""), emptyHome());
  assert.deepEqual(readHome("?q=%C3%A7ay+bardak"), { ...emptyHome(), q: "çay bardak" });
});

test("homeQuery is one canonical string: fixed order, empty values left out", () => {
  assert.equal(homeQuery(emptyHome()), "");
  assert.equal(homeQuery({ ...emptyHome(), tag: "a&b", q: "çay bardak" }), "q=%C3%A7ay+bardak&tag=a%26b");
  assert.equal(homeQuery(readHome("?tag=x&owner=Ada&q=lamp")), "q=lamp&owner=Ada&tag=x");
});

test("homeAddress and readHome round-trip", () => {
  const s = { q: "kış lastiği", owner: "Ada", category: "", location: "Bodrum #2", tag: "?" };
  const a = homeAddress(s);
  assert.equal(a, "/?q=k%C4%B1%C5%9F+lasti%C4%9Fi&owner=Ada&location=Bodrum+%232&tag=%3F");
  assert.deepEqual(readHome(a.slice(1)), s);
  assert.equal(homeAddress(emptyHome()), "/");
});

test("listPath adds the cursor", () => {
  assert.equal(listPath("", null), "/api/items");
  assert.equal(listPath("", "42"), "/api/items?after=42");
  assert.equal(listPath("q=lamp", "a+b"), "/api/items?q=lamp&after=a%2Bb");
});

test("isFiltered is false only without text and filters", () => {
  assert.equal(isFiltered(emptyHome()), false);
  assert.equal(isFiltered({ ...emptyHome(), q: " " }), true);
  assert.equal(isFiltered({ ...emptyHome(), tag: "x" }), true);
});
