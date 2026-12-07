// Depot's web page: shows the view of the current address.

import { ApiError } from "./apierror";
import { api, confirmBox, mayLeave, newView, render, session, sessionEnded, setGuard, setRenderer } from "./app";
import { byId } from "./dom";
import { formView } from "./formview";
import { homeView } from "./home";
import { failed, itemView, setupViewer } from "./item";
import { formMessage, itemMissing, loadFailed } from "./messages";
import { parseRoute } from "./route";
import { enrollView, signInView } from "./signin";
import { deviceLinkText } from "./text";

const main = byId("main");

function show(): void {
  const alive = newView();
  // A form sets its own unsaved-changes check when it opens.
  setGuard(null);
  const route = parseRoute(location.pathname);
  const signedIn = session.signedIn && route.view !== "enroll";
  const browsing = signedIn && (route.view === "home" || route.view === "item");
  byId("menu-wrap").hidden = !signedIn;
  byId("add-link").hidden = !browsing;
  byId("fab").hidden = !browsing;
  closeMenu();
  if (route.view === "enroll") return enrollView(main, alive);
  if (!session.signedIn) return signInView(main, alive);
  switch (route.view) {
    case "home":
      return homeView(main, alive);
    case "item":
      return void itemView(main, route.id, alive, render);
    case "edit":
      return void formView(main, route.id, alive, render);
    case "new":
      return void formView(main, null, alive, render);
    case "missing":
      return failed(main, itemMissing, null);
  }
}

function closeMenu(): void {
  byId("menu").hidden = true;
  byId("menu-button").setAttribute("aria-expanded", "false");
}

function setupMenu(): void {
  const menu = byId("menu");
  const button = byId("menu-button");
  button.addEventListener("click", (e) => {
    e.stopPropagation();
    const open = menu.hidden;
    menu.hidden = !open;
    button.setAttribute("aria-expanded", String(open));
  });
  document.addEventListener("click", (e) => {
    if (!menu.hidden && !menu.contains(e.target as Node)) closeMenu();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape") closeMenu();
  });

  const dialog = byId<HTMLDialogElement>("device");
  const text = byId("device-text");
  const link = byId<HTMLInputElement>("device-link");
  const note = byId("device-note");
  const copy = byId<HTMLButtonElement>("device-copy");
  byId("add-device").addEventListener("click", async () => {
    closeMenu();
    note.textContent = "";
    try {
      const r = await api.enrollment();
      text.textContent = deviceLinkText(r.expires_at);
      link.value = r.link;
      link.hidden = false;
      copy.hidden = false;
    } catch (err) {
      if (!session.signedIn) return;
      text.textContent = formMessage(err, null).text;
      link.hidden = true;
      copy.hidden = true;
    }
    dialog.showModal();
  });
  copy.addEventListener("click", () => {
    navigator.clipboard?.writeText(link.value).then(
      () => {
        note.textContent = "Copied.";
      },
      () => {
        link.select();
        note.textContent = "Select the link and copy it.";
      },
    );
  });
  byId("device-close").addEventListener("click", () => dialog.close());

  byId("sign-out").addEventListener("click", async () => {
    closeMenu();
    if (!(await mayLeave())) return;
    try {
      await api.logout();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        // the session had already ended
      } else {
        await confirmBox(formMessage(err, null).text, "OK", null);
        return;
      }
    }
    session.signedIn = false;
    render();
  });
}

async function start(): Promise<void> {
  if (parseRoute(location.pathname).view === "enroll") {
    render();
    return;
  }
  try {
    await api.me();
  } catch (err) {
    // A 401 has shown the sign-in page already.
    if (!(err instanceof ApiError && err.status === 401)) failed(main, loadFailed, () => void start());
    return;
  }
  session.signedIn = true;
  render();
}

setRenderer(show);
api.onUnauthorized = sessionEnded;
setupMenu();
setupViewer();
void start();
