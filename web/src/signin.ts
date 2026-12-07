// The sign-in page and the page that adds a device with an enrollment link.

import { api, newView, render, session, title } from "./app";
import { h } from "./dom";
import { signInMessage } from "./messages";
import { safeReturn } from "./returnpath";

export function signInView(main: HTMLElement, alive: () => boolean): void {
  document.title = title;
  // The address the page was opened at; sign-in returns there.
  const openedAt = location.pathname + location.search + location.hash;
  const msg = h("p", { class: "message", role: "alert" });
  const button = h("button", { type: "button", class: "primary" }, "Sign in with passkey");
  button.addEventListener("click", async () => {
    button.disabled = true;
    msg.textContent = "";
    try {
      await api.signIn();
    } catch (err) {
      if (!alive()) return;
      button.disabled = false;
      msg.textContent = signInMessage(err);
      return;
    }
    if (!alive()) return;
    session.signedIn = true;
    history.replaceState(null, "", safeReturn(openedAt, location.origin));
    render();
  });
  main.replaceChildren(h("section", { class: "panel" }, h("h1", {}, title), h("p", {}, "Sign in with the passkey of this device."), msg, button));
}

export function enrollView(main: HTMLElement, alive: () => boolean): void {
  document.title = title;
  const token = new URLSearchParams(location.hash.slice(1)).get("t") ?? "";
  if (token === "") {
    main.replaceChildren(h("section", { class: "panel" }, h("h1", {}, "Add this device"), h("p", { class: "message" }, "This link is not complete. Ask for a new one.")));
    return;
  }
  const name = h("input", { id: "device-name", maxlength: 64, autocomplete: "off", placeholder: "Phone" });
  const msg = h("p", { class: "message", role: "alert" });
  const button = h("button", { type: "button", class: "primary" }, "Create passkey");
  button.addEventListener("click", async () => {
    button.disabled = true;
    msg.textContent = "";
    try {
      await api.enroll(token, name.value.trim());
    } catch (err) {
      if (!alive()) return;
      button.disabled = false;
      msg.textContent = signInMessage(err);
      return;
    }
    if (!alive()) return;
    session.signedIn = true;
    history.replaceState(null, "", "/");
    newView();
    render();
  });
  main.replaceChildren(
    h(
      "section",
      { class: "panel" },
      h("h1", {}, "Add this device"),
      h("p", {}, `Create a passkey to use ${title} on this device.`),
      h("div", { class: "field" }, h("label", { for: "device-name" }, "Device name"), name),
      msg,
      button,
    ),
  );
}
