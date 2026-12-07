import assert from "node:assert/strict";
import { test } from "node:test";
import { ApiError } from "./apierror";
import { type FormItem, FormModel, type Photo } from "./form";
import { deletedMeanwhile, somethingWrong } from "./messages";

const p = (id: number): Photo => ({ id, width: 800, height: 600 });

function item(extra: Partial<FormItem> = {}): FormItem {
  return {
    id: 3, version: 5, number: 42, contents: "lamps", category: "Lights", location: "Attic",
    owners: ["Ada"], tags: ["xmas"], updated_by: "Ada", photos: [p(1), p(2)], ...extra,
  };
}

const conflict = (it: FormItem) => new ApiError(409, "version_conflict", "changed", undefined, undefined, undefined, it);
const notFound = new ApiError(404, "not_found", "not found");

test("a new form starts with the next free number and nothing else", () => {
  const f = new FormModel(null, 43);
  assert.deepEqual(f.values, { number: 43, contents: "", category: "", location: "", owners: [], tags: [] });
  assert.equal(f.dirty(), false);
  f.values.contents = "tires";
  assert.equal(f.dirty(), true);
  assert.equal(new FormModel(null, null).values.number, null);
  assert.equal(new FormModel(null, 0).values.number, 0);
});

test("a save answered with 404 says the item was deleted and keeps the typed values", () => {
  const f = new FormModel(item());
  f.values.contents = "lamps and cables";
  assert.equal(f.saveFailed(notFound), "show");
  assert.deepEqual(f.message, { text: deletedMeanwhile });
  assert.equal(f.values.contents, "lamps and cables");
  assert.equal(f.dirty(), true);
});

test("a conflict that needs no choice merges, takes the new version and photos, and saves at once", () => {
  const f = new FormModel(item());
  f.values.contents = "lamps and cables";
  const theirs = item({ version: 6, location: "Garage", updated_by: "Bora", photos: [p(2)] });
  assert.equal(f.saveFailed(conflict(theirs)), "save");
  assert.equal(f.version, 6);
  assert.equal(f.values.contents, "lamps and cables");
  assert.equal(f.values.location, "Garage");
  assert.equal(f.base.location, "Garage");
  assert.deepEqual(f.photos, [p(2)]);
  assert.deepEqual(f.patch(), { contents: "lamps and cables" });
  assert.equal(f.mergedMessage(), "Saved. This item had changed meanwhile (by Bora); both changes are kept.");
  assert.equal(f.choiceMessage(), "This item had changed meanwhile (by Bora). Pick a value where you both made a change.");
});

test("a conflict on one field blocks Save until the user picks", () => {
  const f = new FormModel(item());
  f.values.category = "Tools";
  f.values.contents = "mine";
  assert.equal(f.saveFailed(conflict(item({ version: 6, category: "Decor", contents: "theirs", updated_by: null }))), "choose");
  assert.deepEqual(f.choices.map((c) => c.field), ["contents", "category"]);
  assert.equal(f.canSave(), false);
  f.choose("category", "theirs");
  assert.equal(f.values.category, "Decor");
  // The contents stay a choice to look at, but don't stop the save.
  assert.equal(f.canSave(), true);
  assert.equal(f.values.contents, "mine");
  assert.equal(f.changedBy, "someone");
  assert.equal(f.choiceMessage(), "This item had changed meanwhile (by someone). Pick a value where you both made a change.");
});

test("the merge uses the values as the server would store them", () => {
  const f = new FormModel(item());
  f.values.category = " Lights "; // not a change
  assert.equal(f.saveFailed(conflict(item({ version: 6, category: "Decor" }))), "save");
  assert.equal(f.values.category, "Decor");
});

test("a photo change's version counts only when nothing else changed the item", () => {
  const f = new FormModel(item());
  f.photoChanged(6, [p(1), p(2), p(3)]);
  assert.deepEqual([f.version, f.photos.length], [6, 3]);
  f.photoChanged(8, [p(1), p(3)]);
  assert.deepEqual([f.version, f.photos.length], [6, 2]);
});

test("a photo delete answered with 404 shows the item's photos, or says the item is gone", () => {
  const f = new FormModel(item());
  f.values.contents = "typed";
  f.photoGone(item({ version: 9, photos: [p(1)] }));
  assert.deepEqual([f.version, f.photos], [5, [p(1)]]);
  assert.equal(f.message, null);
  f.photoGone(null);
  assert.deepEqual(f.message, { text: deletedMeanwhile });
  assert.equal(f.values.contents, "typed");
});

test("a conflicting delete asks again about the current item and leaves the form's version", () => {
  const f = new FormModel(item());
  f.values.number = 50; // typed, not saved: the question names the stored number
  assert.equal(f.deleteQuestion(), "Delete box 42 and its 2 photos?");
  assert.equal(f.deleteVersion(), 5);
  assert.equal(f.deleteFailed(conflict(item({ version: 7, number: 43, category: "Attic", photos: [p(1), p(2), p(3)] }))), "ask");
  assert.equal(f.deleteQuestion(), "Delete box 43 and its 3 photos?");
  assert.equal(f.deleteVersion(), 7);
  // The user keeps the item and saves: the save still carries version 5,
  // so it conflicts and merges instead of overwriting the category.
  assert.equal(f.version, 5);
  assert.equal(f.base.category, "Lights");
  assert.deepEqual(f.patch(), { number: 50 });
  assert.equal(f.saveFailed(conflict(item({ version: 7, number: 43, category: "Attic", photos: [p(1), p(2), p(3)] }))), "choose");
  assert.equal(f.values.category, "Attic");
  assert.deepEqual(f.choices, [{ field: "number", mine: 50, theirs: 43 }]);
});

test("a photo change after a conflicting delete makes the delete use the form's version", () => {
  const f = new FormModel(item());
  f.deleteFailed(conflict(item({ version: 7, photos: [p(1), p(2), p(3)] })));
  f.photoChanged(6, [p(1)]);
  assert.deepEqual([f.deleteVersion(), f.deleteQuestion()], [6, "Delete box 42 and its photo?"]);
});

test("a delete answered with 404 says the item was deleted", () => {
  const f = new FormModel(item());
  assert.equal(f.deleteFailed(notFound), "show");
  assert.deepEqual(f.message, { text: deletedMeanwhile });
});

test("Save waits while the form saves, uploads or prepares photos", () => {
  const f = new FormModel(item());
  assert.equal(f.canSave(), true);
  f.saving = true;
  assert.equal(f.canSave(), false);
  f.saving = false;
  f.uploading = true;
  assert.equal(f.canSave(), false);
  f.uploading = false;
  f.preparing = 2;
  assert.equal(f.canSave(), false);
  f.preparing = 0;
  assert.equal(f.canSave(), true);
});

test("a list in another order is no change", () => {
  const f = new FormModel(item({ owners: ["Ada", "Bora"] }));
  f.values.owners = ["Bora", "Ada"];
  assert.equal(f.dirty(), false);
  f.values.owners = ["Bora"];
  f.values.owners.push("Ada");
  assert.equal(f.dirty(), false);
});

test("photos may be added except while a save request runs", () => {
  const f = new FormModel(item());
  assert.equal(f.canAddPhotos(), true);
  f.uploading = true;
  f.preparing = 1;
  assert.equal(f.canAddPhotos(), true);
  f.saving = true;
  assert.equal(f.canAddPhotos(), false);
});

test("a form whose session ended keeps its values and waits for a sign-in to save or add photos", () => {
  const f = new FormModel(item());
  f.values.contents = "typed";
  assert.equal(f.saveFailed(new ApiError(401, "unauthorized", "unauthorized")), "show");
  assert.equal(f.signedOut, true);
  assert.equal(f.message, null);
  assert.equal(f.values.contents, "typed");
  assert.equal(f.canSave(), false);
  assert.equal(f.canAddPhotos(), false);
  f.signedOut = false;
  assert.equal(f.canSave(), true);
  assert.equal(f.canAddPhotos(), true);
  assert.equal(f.deleteFailed(new ApiError(401, "unauthorized", "unauthorized")), "show");
  assert.equal(f.signedOut, true);
  assert.equal(f.message, null);
});

test("showFailure marks a 401 as signed out, and shows any other failure", () => {
  const f = new FormModel(item());
  f.showFailure(new ApiError(500, "internal", "internal"));
  assert.deepEqual(f.message, { text: somethingWrong });
  assert.equal(f.signedOut, false);
  f.showFailure(new ApiError(401, "unauthorized", "unauthorized"));
  assert.equal(f.message, null);
  assert.equal(f.signedOut, true);
});
