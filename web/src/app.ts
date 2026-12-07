// The state every view shares: the API client, the sign-in state,
// in-app navigation with the unsaved-changes guard, and the dialogs.

import { Api } from "./api";
import { answered } from "./dialog";
import { byId } from "./dom";

export const api = new Api((path, init) => fetch(path, init));

/** The installation's title, which the server fills into the page. */
export const title = document.querySelector<HTMLMetaElement>('meta[name="application-name"]')?.content || "Depot";

export const session = { signedIn: false };

let renderer: () => void = () => {};

/** Sets the function that shows the view of the current address. */
export function setRenderer(f: () => void): void {
  renderer = f;
}

let viewSeq = 0;

/**
 * Starts a new view and returns its liveness check: async work of a view
 * changes the page only while no later view has started.
 */
export function newView(): () => boolean {
  const mine = ++viewSeq;
  return () => mine === viewSeq;
}

/** Shows the view of the current address again. */
export function render(): void {
  shown = here();
  shownState = history.state;
  renderer();
}

const here = () => location.pathname + location.search + location.hash;

/** The address of the view on screen, and its history state. */
let shown = here();
let shownState: unknown = null;

/** Changes the address without a new history entry or a new view. */
export function replaceAddress(address: string): void {
  history.replaceState(history.state, "", address);
  shown = here();
  shownState = history.state;
}

let guard: (() => boolean) | null = null;
let keepSignedOut: (() => void) | null = null;

/**
 * Sets the check that the view has unsaved changes, or removes it. When
 * the session ends while the check is true, signedOut is called instead
 * of showing the sign-in page, so the view keeps the changes.
 */
export function setGuard(f: (() => boolean) | null, signedOut?: () => void): void {
  guard = f;
  keepSignedOut = f ? (signedOut ?? null) : null;
}

/** After a 401: a view with unsaved changes stays and asks for a sign-in; otherwise the sign-in page shows. */
export function sessionEnded(): void {
  session.signedIn = false;
  if (guard?.() && keepSignedOut) keepSignedOut();
  else render();
}

const leaveQuestion = "Leave without saving? Your changes will be lost.";

/** Asks before leaving a view with unsaved changes; resolves true when the user may leave. */
export async function mayLeave(): Promise<boolean> {
  if (!guard?.()) return true;
  if (!(await confirmBox(leaveQuestion, "Leave", "Stay"))) return false;
  guard = null;
  return true;
}

/**
 * Goes to an address inside the app, after asking when the view has
 * unsaved changes. The new history entry remembers the address it came
 * from, so leaveTo can step back instead of piling up entries.
 */
export async function go(address: string, replace = false): Promise<void> {
  if (!(await mayLeave())) return;
  if (replace) history.replaceState(history.state, "", address);
  else history.pushState({ from: shown }, "", address);
  window.scrollTo(0, 0);
  render();
}

/** Leaves a form for address: Back when the form was opened from there, otherwise a replacement. */
export async function leaveTo(address: string): Promise<void> {
  if (!(await mayLeave())) return;
  const from = (history.state as { from?: string } | null)?.from;
  if (from === address) history.back();
  else await go(address, true);
}

window.addEventListener("popstate", () => {
  if (!guard?.()) {
    render();
    return;
  }
  // Back left a form with unsaved changes: put the form's address back
  // and ask; leaving steps back again.
  history.pushState(shownState, "", shown);
  if (byId<HTMLDialogElement>("confirm").open) return;
  void confirmBox(leaveQuestion, "Leave", "Stay").then((leave) => {
    if (leave) {
      guard = null;
      history.back();
    }
  });
});

window.addEventListener("beforeunload", (e) => {
  if (guard?.()) e.preventDefault();
});

document.addEventListener("click", (e) => {
  const a = (e.target as Element | null)?.closest?.("a[data-link]") as HTMLAnchorElement | null | undefined;
  if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  const url = new URL(a.href);
  if (url.origin !== location.origin) return;
  e.preventDefault();
  void go(url.pathname + url.search + url.hash);
});

/**
 * Asks a question in a dialog and resolves true when the user picks yes.
 * With no set to null, the dialog shows one button and only informs.
 */
export function confirmBox(text: string, yes: string, no: string | null = "Cancel"): Promise<boolean> {
  const d = byId<HTMLDialogElement>("confirm");
  const y = byId<HTMLButtonElement>("confirm-yes");
  const n = byId<HTMLButtonElement>("confirm-no");
  byId("confirm-text").textContent = text;
  y.textContent = yes;
  n.textContent = no ?? "";
  n.hidden = no === null;
  return answered(d, (done) => {
    const onYes = () => done(true);
    const onNo = () => done(false);
    y.addEventListener("click", onYes);
    n.addEventListener("click", onNo);
    return () => {
      y.removeEventListener("click", onYes);
      n.removeEventListener("click", onNo);
    };
  }, false);
}

let flash = "";

/** Keeps a message for the next view to show once. */
export function setFlash(text: string): void {
  flash = text;
}

export function takeFlash(): string {
  const t = flash;
  flash = "";
  return t;
}
