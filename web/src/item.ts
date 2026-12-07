// The item page and the full-screen photo viewer.

import type { Item } from "./api";
import { ApiError } from "./apierror";
import { api, takeFlash, title } from "./app";
import { byId, fill, h } from "./dom";
import type { Photo } from "./form";
import { emptyHome, type Filter, homeAddress } from "./homestate";
import { itemMissing, loadFailed } from "./messages";
import { changedLine, itemTitle } from "./text";
import { swipeTarget } from "./viewer";

/** The view for a page that can't load: the message and a Retry button. */
export function failed(main: HTMLElement, text: string, retry: (() => void) | null): void {
  fill(main, h("p", { class: "message", role: "alert" }, text), retry && h("button", { type: "button", onclick: retry }, "Retry"));
}

export async function itemView(main: HTMLElement, id: number, alive: () => boolean, again: () => void): Promise<void> {
  document.title = title;
  main.replaceChildren();
  let it: Item;
  try {
    it = await api.item(id);
  } catch (err) {
    if (!alive()) return;
    if (err instanceof ApiError && err.code === "not_found") failed(main, itemMissing, null);
    else failed(main, loadFailed, again);
    return;
  }
  if (!alive()) return;
  document.title = `${itemTitle(it.number)} · ${title}`;
  const flash = takeFlash();
  const chip = (f: Filter, v: string) => h("a", { class: "tag", href: homeAddress({ ...emptyHome(), [f]: v }), "data-link": true }, v);
  const row = (name: string, f: Filter, vs: string[]) => vs.length > 0 && [h("dt", {}, name), h("dd", {}, ...vs.map((v) => chip(f, v)))];
  const photos = it.photos;
  fill(
    main,
    flash !== "" && h("p", { class: "notice", role: "status" }, flash),
    h(
      "div",
      { class: "item-head" },
      h("h1", {}, itemTitle(it.number)),
      h("span", { class: "spacer" }),
      h("a", { class: "button", href: `/items/${id}/edit`, "data-link": true }, "Edit"),
    ),
    photos.length > 0 &&
      h(
        "div",
        { class: "photos" },
        ...photos.map((p, i) =>
          h(
            "button",
            { type: "button", "aria-label": `Photo ${i + 1} of ${photos.length}`, onclick: () => openViewer(photos, i) },
            h("img", { src: `/media/${p.id}.thumb.jpg`, alt: "", loading: "lazy" }),
          ),
        ),
      ),
    it.contents !== "" && h("div", { class: "contents" }, it.contents),
    h(
      "dl",
      { class: "details" },
      row("Category", "category", it.category ? [it.category] : []),
      row("Location", "location", it.location ? [it.location] : []),
      row("Owners", "owner", it.owners),
      row("Tags", "tag", it.tags),
    ),
    h("p", { class: "changed" }, changedLine(it.updated_by, it.updated_at, Date.now())),
  );
}

let viewerPhotos: Photo[] = [];
let viewerIndex = 0;

function showPhoto(i: number): void {
  const p = viewerPhotos[i];
  if (!p) return;
  viewerIndex = i;
  const img = byId<HTMLImageElement>("viewer-img");
  img.width = p.width;
  img.height = p.height;
  img.src = `/media/${p.id}.jpg`;
  byId("viewer-count").textContent = `${i + 1} / ${viewerPhotos.length}`;
  byId<HTMLButtonElement>("viewer-prev").disabled = i === 0;
  byId<HTMLButtonElement>("viewer-next").disabled = i === viewerPhotos.length - 1;
}

function openViewer(photos: Photo[], i: number): void {
  viewerPhotos = photos;
  showPhoto(i);
  byId<HTMLDialogElement>("viewer").showModal();
}

/** Connects the viewer's buttons, keys and swipes; called once. */
export function setupViewer(): void {
  const d = byId<HTMLDialogElement>("viewer");
  const img = byId<HTMLImageElement>("viewer-img");
  byId("viewer-prev").addEventListener("click", () => showPhoto(viewerIndex - 1));
  byId("viewer-next").addEventListener("click", () => showPhoto(viewerIndex + 1));
  byId("viewer-close").addEventListener("click", () => d.close());
  d.addEventListener("keydown", (e) => {
    if (e.key === "ArrowLeft") showPhoto(viewerIndex - 1);
    else if (e.key === "ArrowRight") showPhoto(viewerIndex + 1);
  });
  let startX: number | null = null;
  img.addEventListener("pointerdown", (e) => {
    startX = e.clientX;
  });
  img.addEventListener("pointerup", (e) => {
    if (startX === null) return;
    showPhoto(swipeTarget(viewerIndex, viewerPhotos.length, e.clientX - startX));
    startX = null;
  });
  img.addEventListener("pointercancel", () => {
    startX = null;
  });
}
