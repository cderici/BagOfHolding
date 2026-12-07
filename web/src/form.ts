// The add and edit form's state and its answers to the server, apart from
// the page.

import { ApiError } from "./apierror";
import { type Choice, merge } from "./merge";
import { deletedMeanwhile, formMessage, type Message } from "./messages";
import { deleteQuestion } from "./text";
import { adoptVersion, type ItemFields, normalized, type Patch, patchBody, type Values, valuesOf } from "./values";

/** An item as the server sends it, as far as the form uses it. */
export interface FormItem extends ItemFields {
  id: number;
  version: number;
  updated_by: string | null;
  photos: Photo[];
}

export interface Photo {
  id: number;
  width: number;
  height: number;
}

/** What a delete sends and asks about. */
interface DeleteTarget {
  version: number;
  number: number | null;
  photos: number;
}

export class FormModel {
  /** The values the form loaded, or the current values of the last merge. */
  base: Values;
  /** The values in the form's inputs. */
  values: Values;
  version: number;
  photos: Photo[];
  /** Fields that both sides changed after a conflicting save. */
  choices: Choice[] = [];
  message: Message | null = null;
  /** The person who changed the item meanwhile, after a merge. */
  changedBy = "";
  /** The current item after a conflicting delete; the form's own values stay. */
  private deleteTarget: DeleteTarget | null = null;

  /** A form for an existing item, or for a new one when item is null. */
  constructor(item: FormItem | null, nextNumber: number | null = null) {
    this.base = item ? valuesOf(item) : { number: nextNumber, contents: "", category: "", location: "", owners: [], tags: [] };
    this.values = structuredClone(this.base);
    this.version = item?.version ?? 0;
    this.photos = item ? [...item.photos] : [];
  }

  /** The fields to send: the user's changes against base. */
  patch(): Patch {
    return patchBody(this.base, this.values);
  }

  /** Whether leaving the form would lose typed changes. */
  dirty(): boolean {
    return Object.keys(this.patch()).length > 0;
  }

  /** A save request is under way. */
  saving = false;
  /** Photos are uploading. */
  uploading = false;
  /** The number of picked photos the browser is still shrinking. */
  preparing = 0;
  /** The session ended while the form had unsaved changes; a sign-in in the form clears it. */
  signedOut = false;

  /**
   * Whether Save may be pressed: every number, category and location
   * choice is made, no save, upload or photo preparation is under way (a
   * save in the middle would leave the photos still being prepared
   * behind), and the session hasn't ended.
   */
  canSave(): boolean {
    return this.choices.every((c) => c.field === "contents") && !this.saving && !this.uploading && this.preparing === 0 && !this.signedOut;
  }

  /**
   * Whether photos may be picked: not while a save request runs, because a
   * successful save leaves the form before new photos could be queued, and
   * not after the session ended.
   */
  canAddPhotos(): boolean {
    return !this.saving && !this.signedOut;
  }

  /**
   * Records the item's version and photos after the form added or deleted
   * a photo. The version counts only when it is one more than the form's.
   */
  photoChanged(returned: number, photos: Photo[]): void {
    this.version = adoptVersion(this.version, returned);
    this.photos = photos;
    this.deleteTarget = null;
  }

  /**
   * Handles a photo delete answered with 404, after the form reloaded the
   * item: null when the item is gone too, which sets the message;
   * otherwise the strip takes the item's photos, and the version stays.
   */
  photoGone(item: FormItem | null): void {
    if (item === null) {
      this.message = { text: deletedMeanwhile };
      return;
    }
    this.photos = [...item.photos];
    this.deleteTarget = null;
  }

  /** Takes one side of a choice. */
  choose(field: "number" | "category" | "location", side: "mine" | "theirs"): void {
    const c = this.choices.find((x) => x.field === field);
    if (!c) return;
    if (c.field === "number") this.values.number = c[side];
    else if (c.field === "category" || c.field === "location") this.values[c.field] = c[side];
    this.choices = this.choices.filter((x) => x !== c);
  }

  /**
   * Handles a failed save. A version conflict merges the user's values
   * with the current item, which becomes the new base: "save" means no
   * field needs a choice and the merged values should be saved at once;
   * "choose" means the user must look at the choices first. Any other
   * failure keeps the typed values: "show". A 401 marks the form signed
   * out (see signedOut); others set the message.
   */
  saveFailed(err: unknown): "save" | "choose" | "show" {
    if (err instanceof ApiError && err.code === "version_conflict" && err.item) {
      const theirs = err.item as FormItem;
      const m = merge(normalized(this.base), normalized(this.values), valuesOf(theirs));
      this.base = valuesOf(theirs);
      this.values = m.values;
      this.version = theirs.version;
      this.photos = [...theirs.photos];
      this.choices = m.choices;
      this.changedBy = theirs.updated_by ?? "someone";
      this.message = null;
      this.deleteTarget = null;
      return m.choices.length === 0 ? "save" : "choose";
    }
    this.showFailure(err);
    return "show";
  }

  /** Sets the message for a failed request; a 401 marks the form signed out instead. */
  showFailure(err: unknown): void {
    if (err instanceof ApiError && err.status === 401) {
      this.signedOut = true;
      this.message = null;
    } else {
      this.message = formMessage(err, this.values.number);
    }
  }

  /** The message above the form while a merge has choices. */
  choiceMessage(): string {
    return `This item had changed meanwhile (by ${this.changedBy}). Pick a value where you both made a change.`;
  }

  /** The message after a merged save that needed no choice. */
  mergedMessage(): string {
    return `Saved. This item had changed meanwhile (by ${this.changedBy}); both changes are kept.`;
  }

  private target(): DeleteTarget {
    return this.deleteTarget ?? { version: this.version, number: this.base.number, photos: this.photos.length };
  }

  /** The question before deleting the item, about its stored number and photos. */
  deleteQuestion(): string {
    const t = this.target();
    return deleteQuestion(t.number, t.photos);
  }

  /** The version a delete sends. */
  deleteVersion(): number {
    return this.target().version;
  }

  /**
   * Handles a failed delete. A version conflict keeps the current item as
   * the delete's target, so the next question matches what gets deleted:
   * "ask". The form's base, values and version stay, so a later save still
   * conflicts and merges. Any other failure is handled like a failed
   * save's: "show".
   */
  deleteFailed(err: unknown): "ask" | "show" {
    if (err instanceof ApiError && err.code === "version_conflict" && err.item) {
      const theirs = err.item as FormItem;
      this.deleteTarget = { version: theirs.version, number: theirs.number, photos: theirs.photos.length };
      return "ask";
    }
    this.showFailure(err);
    return "show";
  }
}
