// Texts that depend on an item.

import type { Choice } from "./merge";
import { relativeTime } from "./time";

/** The text of a number input: "" for no number, so box 0 shows "0". */
export function numberText(number: number | null): string {
  return number === null ? "" : String(number);
}

/** "Box 42", or "No number" for a free-standing thing. */
export function itemTitle(number: number | null): string {
  return number === null ? "No number" : `Box ${number}`;
}

/** The question before deleting an item: "Delete box 42 and its 3 photos?" */
export function deleteQuestion(number: number | null, photos: number): string {
  const what = number === null ? "this item" : `box ${number}`;
  if (photos === 0) return `Delete ${what}?`;
  if (photos === 1) return `Delete ${what} and its photo?`;
  return `Delete ${what} and its ${photos} photos?`;
}

/** "Changed by Ada, 3 days ago", or "Imported, 3 days ago" for an item no one changed since the import. */
export function changedLine(updatedBy: string | null, updatedAt: string, nowMs: number): string {
  const when = relativeTime(updatedAt, nowMs);
  return updatedBy === null ? `Imported, ${when}` : `Changed by ${updatedBy}, ${when}`;
}

/** The text of a merge choice's button: "Yours: Garage", "Theirs: Box 43", "Yours: none", "Theirs: no number". */
export function choiceText(c: Choice, side: "mine" | "theirs"): string {
  const who = side === "mine" ? "Yours" : "Theirs";
  if (c.field === "number") {
    const n = c[side];
    return `${who}: ${n === null ? "no number" : itemTitle(n)}`;
  }
  const v = c[side];
  return `${who}: ${v === "" ? "none" : v}`;
}

/** The text above a new device's link: "… It works once, until 14:05." in the device's time zone. */
export function deviceLinkText(expiresAt: string): string {
  const time = new Date(expiresAt).toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit", hour12: false });
  return `Open this link on the new device. It works once, until ${time}.`;
}
