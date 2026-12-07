// The texts the page shows for failures and empty lists.

import { ApiError } from "./apierror";
import { itemTitle } from "./text";

export const deletedMeanwhile = "This item was deleted meanwhile. Your changes were not saved.";
export const busy = "The server is busy. Try again in a moment.";
export const unreachable = "The server can't be reached. Check the connection and try again.";
export const somethingWrong = "Something went wrong. Try again.";
export const loadFailed = "The page can't load. Try again.";
export const noItems = "No items yet. Add the first one.";
export const nothingFound = "Nothing found.";
export const bestHundred = "Showing the best 100 matches. Add a word to narrow it down.";
export const itemMissing = "This item doesn't exist or was deleted.";
export const uploadFailed = "This photo didn't upload.";

/** A message for the user; field names the input it belongs to. */
export interface Message {
  text: string;
  field?: string;
  /** number_taken: the item that has the number. */
  itemId?: number;
}

/** The texts every kind of request shares. */
function common(err: unknown): string {
  if (!(err instanceof ApiError)) return unreachable;
  switch (err.code) {
    case "busy":
      return busy;
    case "too_large":
      return "This is too large to send.";
    case "rate_limited":
      return "Too many tries. Wait a moment and try again.";
    case "forbidden":
      return "The request was refused. Reload the page and try again.";
    case "unauthorized":
      return "You are signed out. Sign in again.";
    default:
      return somethingWrong;
  }
}

/** The message for a failed save, delete or photo change of the form. number is the typed number. */
export function formMessage(err: unknown, number: number | null): Message {
  if (err instanceof ApiError) {
    switch (err.code) {
      case "not_found":
        return { text: deletedMeanwhile };
      case "number_taken":
        return { field: "number", text: `${itemTitle(number)} already exists.`, ...(err.id === undefined ? {} : { itemId: err.id }) };
      case "invalid":
        return err.field ? { field: err.field, text: err.message } : { text: err.message };
    }
  }
  return { text: common(err) };
}

/** Shown when the browser refuses a passkey step for a reason of its own. */
export const passkeyFailed = "This browser couldn't use a passkey here. Try again, or try another browser.";

/** Shown in a form when the session ended while it had unsaved changes. */
export const signInToSave = "You are signed out. Sign in again to save your changes.";

/** The message for a failed sign-in or passkey creation. */
export function signInMessage(err: unknown): string {
  if (err instanceof Error && err.name === "NotAllowedError") return "No passkey was used. Try again.";
  // The browser refuses to create a second passkey for the same user on one device.
  if (err instanceof Error && err.name === "InvalidStateError") return "This device already has a passkey here. Sign in instead.";
  // Any other refusal from the browser's passkey API (a DOMException) is not a connection problem.
  if (err instanceof DOMException) return passkeyFailed;
  if (err instanceof ApiError) {
    if (err.code === "invalid" && err.field === "token") return "This link is used or expired. Ask for a new one.";
    if (err.code === "invalid" && err.field === "label") return "The device name must be 1 to 64 characters.";
    if (err.code === "invalid" && err.field === "ceremony") return "That took too long. Try again.";
    if (err.code === "passkey_exists") return "This passkey is already registered. Sign in instead.";
    if (err.code === "unauthorized") return "The passkey could not be verified. Try again.";
    if (err.code === "busy") return "Too many sign-ins at once. Try again in a moment.";
  }
  return common(err);
}

/** The message for a failed list request: a refused search shows why. */
export function listMessage(err: unknown): string {
  if (err instanceof ApiError && err.code === "invalid" && err.field === "q" && err.reason) {
    return err.reason.charAt(0).toUpperCase() + err.reason.slice(1) + ".";
  }
  return common(err);
}

/** Shown when photos arrive while a save request runs; the photo buttons are disabled then. */
export const waitForSave = "Wait until the item is saved, then add the photos.";
