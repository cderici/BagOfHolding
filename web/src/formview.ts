// The add and edit form. FormModel holds the values and the rules; this
// file connects them to the page.

import type { AllValues, Item } from "./api";
import { ApiError } from "./apierror";
import { api, confirmBox, leaveTo, replaceAddress, session, setFlash, setGuard, title } from "./app";
import { closeIcon, h } from "./dom";
import { FormModel, type Photo } from "./form";
import { failed } from "./item";
import { enterValue, moveHighlight, normalizeValue, suggestions, type ValueCount, valueKey } from "./keys";
import { deletedMeanwhile, itemMissing, loadFailed, signInMessage, signInToSave, uploadFailed, waitForSave } from "./messages";
import { prepare, unreadable } from "./photo";
import { choiceText, numberText } from "./text";
import { createBody } from "./values";

type TextField = "category" | "location";
type ListField = "owners" | "tags";
type ChoiceField = "number" | "category" | "location";

/** A photo picked in the form that hasn't uploaded yet. */
interface Queued {
  jpeg: Blob;
  preview: HTMLCanvasElement;
}

/** Opens the form: for a new item when id is null, otherwise for that item. */
export async function formView(main: HTMLElement, id: number | null, alive: () => boolean, again: () => void): Promise<void> {
  document.title = title;
  main.replaceChildren();
  let item: Item | null = null;
  let next: number | null = null;
  let values: AllValues;
  try {
    if (id === null) [next, values] = await Promise.all([api.nextNumber(), api.values()]);
    else [item, values] = await Promise.all([api.item(id), api.values()]);
  } catch (err) {
    if (!alive()) return;
    if (err instanceof ApiError && err.code === "not_found") failed(main, itemMissing, null);
    else failed(main, loadFailed, again);
    return;
  }
  if (!alive()) return;
  new Form(main, alive, item, next, values, []).mount();
}

/** A square preview of a prepared photo, drawn on a canvas (img-src allows no blob: URLs). */
async function previewOf(jpeg: Blob): Promise<HTMLCanvasElement> {
  const c = document.createElement("canvas");
  c.width = 176;
  c.height = 176;
  try {
    const b = await createImageBitmap(jpeg);
    const s = Math.min(b.width, b.height);
    c.getContext("2d")?.drawImage(b, (b.width - s) / 2, (b.height - s) / 2, s, s, 0, 0, c.width, c.height);
    b.close();
  } catch {
    // an empty preview; the upload itself still checks the photo
  }
  return c;
}

/**
 * Shows suggestions under an input inside box while the input or a
 * suggestion has focus. The arrow keys move a highlight through them;
 * Enter takes the highlighted suggestion, or calls enter when none is
 * highlighted. After a pick the list shows again when more values may
 * follow (chip inputs), and hides otherwise. Escape hides it. Tab onto a
 * suggestion keeps it open; focus leaving box hides it.
 */
function suggest(box: HTMLElement, input: HTMLInputElement, list: () => string[], pick: (v: string) => void, enter: () => void, more: boolean): void {
  const sug = h("div", { class: "suggest" });
  box.append(sug);
  let shown: string[] = [];
  let active = -1;
  const highlight = () => {
    [...sug.children].forEach((b, i) => b.classList.toggle("on", i === active));
  };
  const show = () => {
    shown = list();
    active = -1;
    sug.replaceChildren(
      ...shown.map((v) =>
        h(
          "button",
          {
            type: "button",
            onmousedown: (e: Event) => e.preventDefault(),
            onclick: () => {
              pick(v);
              input.focus();
              after();
            },
          },
          v,
        ),
      ),
    );
  };
  const hide = () => {
    shown = [];
    active = -1;
    sug.replaceChildren();
  };
  const after = () => (more ? show() : hide());
  input.addEventListener("input", show);
  input.addEventListener("focus", show);
  input.addEventListener("keydown", (e) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      active = moveHighlight(active, shown.length, e.key);
      highlight();
    } else if (e.key === "Enter") {
      e.preventDefault();
      const v = shown[active];
      if (v !== undefined) pick(v);
      else enter();
      after();
    } else if (e.key === "Escape") hide();
  });
  box.addEventListener("focusout", (e) => {
    if (!box.contains(e.relatedTarget as Node | null)) hide();
  });
}

class Form {
  private readonly model: FormModel;
  private readonly id: number | null;
  private autoMerged = false;
  private retry = false;
  private lastNumber: string;

  private readonly top = h("p", { class: "message", role: "alert" });
  /** Shown when the session ended while the form had unsaved changes. */
  private readonly signInError = h("p", { class: "message", role: "alert" });
  private readonly signInButton = h("button", { type: "button", class: "primary" }, "Sign in with passkey");
  private readonly signInBox = h("div", { class: "notice", role: "alert", hidden: true }, h("p", {}, signInToSave), this.signInError, this.signInButton);
  private readonly choiceNote = h("p", { class: "notice", role: "status" });
  private readonly msgs: Record<string, HTMLElement> = {};
  private readonly rows: Partial<Record<ChoiceField, HTMLElement>> = {};
  private readonly choiceBoxes: Partial<Record<ChoiceField, HTMLElement>> = {};
  private readonly syncers: (() => void)[] = [];
  private readonly pending: { text: () => string; commit: () => void }[] = [];
  private readonly num = h("input", { id: "f-number", inputmode: "numeric", pattern: "[0-9]*", maxlength: 6, autocomplete: "off" });
  private readonly noNum = h("input", { type: "checkbox", id: "f-nonumber" });
  private readonly contents = h("textarea", { id: "f-contents", rows: 4 });
  private readonly theirs = h("div", { class: "field", hidden: true });
  private readonly strip = h("div", { class: "strip" });
  private readonly progress = h("p", { class: "note", role: "status" });
  private readonly bar = h("span");
  private readonly barBox = h("div", { class: "bar", hidden: true }, this.bar);
  private readonly retryButton = h("button", { type: "button", hidden: true }, "Retry");
  private readonly saveButton = h("button", { type: "button", class: "primary" }, "Save");
  /** "Add photos" and "Take a photo". */
  private photoButtons: HTMLButtonElement[] = [];

  constructor(
    private readonly main: HTMLElement,
    private readonly alive: () => boolean,
    item: Item | null,
    next: number | null,
    private readonly values: AllValues,
    private readonly queue: Queued[],
  ) {
    this.model = new FormModel(item, next);
    this.id = item?.id ?? null;
    this.lastNumber = numberText(this.model.values.number);
  }

  mount(): void {
    const m = this.model;
    const isNew = this.id === null;
    for (const f of ["number", "contents", "category", "location", "owners", "tags", "photo"]) {
      this.msgs[f] = h("p", { class: "field-message", id: `m-${f}`, role: "alert" });
    }

    this.num.addEventListener("input", () => {
      const digits = this.num.value.replace(/[^0-9]/g, "");
      if (digits !== this.num.value) this.num.value = digits;
      m.values.number = digits === "" ? null : Number(digits);
    });
    this.noNum.addEventListener("change", () => {
      if (this.noNum.checked) {
        this.lastNumber = this.num.value;
        this.num.value = "";
        m.values.number = null;
      } else {
        this.num.value = this.lastNumber;
        m.values.number = this.lastNumber === "" ? null : Number(this.lastNumber);
      }
      this.num.disabled = this.noNum.checked;
    });
    const grow = () => {
      this.contents.style.height = "auto";
      this.contents.style.height = `${this.contents.scrollHeight + 2}px`;
    };
    this.contents.addEventListener("input", () => {
      m.values.contents = this.contents.value;
      grow();
    });
    this.syncers.push(() => {
      this.num.value = numberText(m.values.number);
      this.noNum.checked = m.values.number === null;
      this.num.disabled = this.noNum.checked;
      this.contents.value = m.values.contents;
      grow();
    });

    const files = (camera: boolean) => {
      const input = h("input", { type: "file", accept: "image/*", hidden: true, multiple: !camera, capture: camera ? "environment" : undefined });
      input.addEventListener("change", () => {
        const picked = [...(input.files ?? [])];
        input.value = "";
        void this.addFiles(picked);
      });
      return input;
    };
    const pickFiles = files(false);
    const takePhoto = files(true);
    this.photoButtons = [
      h("button", { type: "button", onclick: () => pickFiles.click() }, "Add photos"),
      h("button", { type: "button", onclick: () => takePhoto.click() }, "Take a photo"),
    ];
    this.retryButton.addEventListener("click", () => void this.upload());
    this.saveButton.addEventListener("click", () => void this.save());

    const label = (forId: string, text: string) => h("label", { for: forId }, text);
    const numberRow = h(
      "div",
      { class: "row" },
      this.num,
      h("label", { class: "check" }, this.noNum, "No number: a free-standing thing"),
    );
    this.rows.number = numberRow;

    const form = h(
      "div",
      { class: "form" },
      h("h1", {}, isNew ? "New item" : "Edit item"),
      this.signInBox,
      this.top,
      this.choiceNote,
      h("div", { class: "field" }, label("f-number", "Box number"), numberRow, this.choiceBox("number"), this.msgs.number),
      h("div", { class: "field" }, label("f-contents", "Contents"), this.contents, this.theirs, this.msgs.contents),
      this.textField("category", "Category", this.values.categories),
      this.textField("location", "Location", this.values.locations),
      this.listField("owners", "Owners", this.values.owners),
      this.listField("tags", "Tags", this.values.tags),
      h(
        "div",
        { class: "field" },
        h("span", { class: "label" }, "Photos"),
        !isNew && h("p", { class: "note" }, "Photo changes are saved at once. Cancel discards only the other fields."),
        this.strip,
        h(
          "div",
          { class: "row" },
          ...this.photoButtons,
          pickFiles,
          takePhoto,
        ),
        this.progress,
        this.barBox,
        this.retryButton,
        this.msgs.photo,
      ),
      h(
        "div",
        { class: "actions" },
        h("button", { type: "button", onclick: () => void leaveTo(this.id === null ? "/" : `/items/${this.id}`) }, "Cancel"),
        this.saveButton,
      ),
      !isNew && h("div", { class: "danger-zone" }, h("button", { type: "button", onclick: () => void this.deleteItem() }, "Delete item")),
    );
    this.main.replaceChildren(form);
    this.syncValues();
    this.noNum.checked = !isNew && m.values.number === null;
    this.num.disabled = this.noNum.checked;
    this.sync();
    setGuard(
      () => this.dirty(),
      () => {
        this.model.signedOut = true;
        this.sync();
      },
    );
    this.signInButton.addEventListener("click", () => void this.signIn());
  }

  private dirty(): boolean {
    return this.model.dirty() || this.queue.length > 0 || this.model.preparing > 0 || this.pending.some((p) => p.text() !== "");
  }

  /** The two buttons that replace a field's input while a merge leaves a choice. */
  private choiceBox(field: ChoiceField): HTMLElement {
    const box = h("div", { class: "choice", hidden: true });
    this.choiceBoxes[field] = box;
    return box;
  }

  private textField(f: TextField, name: string, list: ValueCount[]): HTMLElement {
    const m = this.model;
    const input = h("input", { id: `f-${f}`, autocomplete: "off" });
    const set = (v: string) => {
      input.value = v;
      m.values[f] = v;
    };
    input.addEventListener("input", () => {
      m.values[f] = input.value;
    });
    const row = h("div", {}, input);
    suggest(
      row,
      input,
      () => suggestions(input.value, list).filter((v) => v !== normalizeValue(input.value)),
      set,
      () => set(enterValue(input.value, list)),
      false,
    );
    this.syncers.push(() => {
      input.value = m.values[f];
    });
    this.rows[f] = row;
    return h("div", { class: "field" }, h("label", { for: `f-${f}` }, name), row, this.choiceBox(f), this.msgs[f]);
  }

  private listField(f: ListField, name: string, list: ValueCount[]): HTMLElement {
    const m = this.model;
    const input = h("input", { id: `f-${f}`, autocomplete: "off", enterkeyhint: "done" });
    const chips = h("span", { class: "chip-list" });
    const renderChips = () => {
      chips.replaceChildren(
        ...m.values[f].map((v, i) =>
          h(
            "span",
            { class: "tag" },
            v,
            h(
              "button",
              {
                type: "button",
                "aria-label": `Remove ${v}`,
                onclick: () => {
                  m.values[f].splice(i, 1);
                  renderChips();
                },
              },
              closeIcon(),
            ),
          ),
        ),
      );
    };
    /** Adds a value as a chip, unless a chip has its key; the input empties. */
    const add = (v: string) => {
      if (v !== "" && !m.values[f].some((x) => valueKey(normalizeValue(x)) === valueKey(v))) m.values[f].push(v);
      input.value = "";
      renderChips();
    };
    const box = h("div", {}, h("div", { class: "chips-input" }, chips, input));
    suggest(box, input, () => suggestions(input.value, list, m.values[f]), add, () => add(enterValue(input.value, list)), true);
    this.pending.push({
      text: () => normalizeValue(input.value),
      commit: () => add(enterValue(input.value, list)),
    });
    this.syncers.push(renderChips);
    return h("div", { class: "field" }, h("label", { for: `f-${f}` }, name), box, this.msgs[f]);
  }

  /** Puts the model's values into the inputs, after a merge. */
  private syncValues(): void {
    for (const s of this.syncers) s();
  }

  /** Signs in with a passkey without leaving the form, so its changes can still be saved. */
  private async signIn(): Promise<void> {
    this.signInButton.disabled = true;
    this.signInError.textContent = "";
    try {
      await api.signIn();
    } catch (err) {
      if (!this.alive()) return;
      this.signInButton.disabled = false;
      this.signInError.textContent = signInMessage(err);
      return;
    }
    if (!this.alive()) return;
    session.signedIn = true;
    this.signInButton.disabled = false;
    this.model.signedOut = false;
    this.sync();
  }

  /** Shows the messages, the merge choices, the photos and the buttons as the state says. */
  private sync(): void {
    const m = this.model;
    this.signInBox.hidden = !m.signedOut;
    for (const el of Object.values(this.msgs)) el.replaceChildren();
    this.top.replaceChildren();
    const msg = m.message;
    if (msg) {
      const target = (msg.field !== undefined && this.msgs[msg.field]) || this.top;
      target.append(msg.itemId !== undefined ? h("a", { href: `/items/${msg.itemId}`, "data-link": true }, msg.text) : msg.text);
    }
    this.choiceNote.textContent = m.choices.length > 0 ? m.choiceMessage() : "";
    this.choiceNote.hidden = m.choices.length === 0;

    for (const field of ["number", "category", "location"] as const) {
      const c = m.choices.find((x) => x.field === field);
      const box = this.choiceBoxes[field]!;
      this.rows[field]!.hidden = c !== undefined;
      box.hidden = c === undefined;
      box.replaceChildren(
        ...(c === undefined
          ? []
          : (["mine", "theirs"] as const).map((side) =>
              h(
                "button",
                {
                  type: "button",
                  onclick: () => {
                    m.choose(field, side);
                    this.syncValues();
                    this.sync();
                  },
                },
                choiceText(c, side),
              ),
            )),
      );
    }
    const contents = m.choices.find((x) => x.field === "contents");
    this.theirs.hidden = contents === undefined;
    if (contents !== undefined && contents.field === "contents") {
      const text = contents.theirs;
      this.theirs.replaceChildren(
        h("span", { class: "label" }, "Their version"),
        h("div", { class: "theirs" }, text),
        h("div", { class: "row" }, h("button", { type: "button", onclick: () => void navigator.clipboard?.writeText(text) }, "Copy")),
      );
    }

    this.renderStrip();
    this.progress.hidden = !this.model.uploading;
    this.barBox.hidden = !this.model.uploading;
    this.retryButton.hidden = !this.retry || this.model.uploading;
    this.retryButton.disabled = !this.model.canAddPhotos();
    this.saveButton.disabled = !m.canSave();
    for (const b of this.photoButtons) b.disabled = !m.canAddPhotos();
  }

  private renderStrip(): void {
    const photos = this.model.photos;
    this.strip.replaceChildren(
      ...photos.map((p, i) =>
        h(
          "figure",
          {},
          h("img", { src: `/media/${p.id}.thumb.jpg`, alt: "" }),
          h("button", { type: "button", "aria-label": `Delete photo ${i + 1}`, onclick: () => void this.deletePhoto(p) }, closeIcon()),
        ),
      ),
      ...this.queue.map((q, i) =>
        h(
          "figure",
          {},
          q.preview,
          !(i === 0 && this.model.uploading) &&
            h(
              "button",
              {
                type: "button",
                "aria-label": "Remove this photo",
                onclick: () => {
                  const at = this.queue.indexOf(q);
                  if (at >= 0 && !(at === 0 && this.model.uploading)) this.queue.splice(at, 1);
                  this.sync();
                },
              },
              closeIcon(),
            ),
        ),
      ),
    );
  }

  private commitPending(): void {
    for (const p of this.pending) if (p.text() !== "") p.commit();
  }

  private async save(): Promise<void> {
    this.commitPending();
    const m = this.model;
    if (!m.canSave()) return;
    m.message = null;
    if (this.id === null) return this.create();
    const id = this.id;
    const patch = m.patch();
    if (Object.keys(patch).length === 0) {
      this.sync();
      return leaveTo(`/items/${id}`);
    }
    this.model.saving = true;
    this.sync();
    try {
      await api.update(id, patch, m.version);
    } catch (err) {
      if (!this.alive()) return;
      this.model.saving = false;
      const r = m.saveFailed(err);
      if (r !== "show") this.syncValues();
      if (r === "save") {
        this.autoMerged = true;
        return this.save();
      }
      this.autoMerged = false;
      this.sync();
      return;
    }
    if (!this.alive()) return;
    if (this.autoMerged) setFlash(m.mergedMessage());
    setGuard(null);
    await leaveTo(`/items/${id}`);
  }

  private async create(): Promise<void> {
    this.model.saving = true;
    this.sync();
    let it: Item;
    try {
      it = await api.create(createBody(this.model.values));
    } catch (err) {
      if (!this.alive()) return;
      this.model.saving = false;
      this.model.saveFailed(err);
      this.sync();
      return;
    }
    if (!this.alive()) return;
    // The item exists now: the page becomes its edit form, and the
    // queued photos upload.
    replaceAddress(`/items/${it.id}/edit`);
    const f = new Form(this.main, this.alive, it, null, this.values, this.queue);
    f.mount();
    if (await f.upload()) {
      setGuard(null);
      await leaveTo(`/items/${it.id}`);
    }
  }

  /**
   * Shrinks the picked photos one after another and queues them; the edit
   * form uploads them at once. Save waits until every photo is queued.
   */
  private async addFiles(files: File[]): Promise<void> {
    const m = this.model;
    if (!m.canAddPhotos()) {
      m.message = { field: "photo", text: waitForSave };
      this.sync();
      return;
    }
    m.message = null;
    m.preparing += files.length;
    this.sync();
    for (const file of files) {
      let jpeg: Blob | null = null;
      try {
        jpeg = await prepare(file);
      } catch {
        // reported below
      }
      const preview = jpeg && (await previewOf(jpeg));
      if (!this.alive()) return;
      m.preparing--;
      if (jpeg && preview) this.queue.push({ jpeg, preview });
      else m.message = { field: "photo", text: unreadable };
      this.sync();
      if (jpeg && this.id !== null && !m.uploading) void this.upload();
    }
  }

  /**
   * Uploads the queued photos one after another and resolves true when all
   * of them are stored. A photo the server refuses is dropped with its
   * message; any other failure stops with a message and Retry. It does
   * nothing while photos may not be added (a save runs, or the session
   * ended).
   */
  private async upload(): Promise<boolean> {
    const id = this.id;
    if (id === null || this.model.uploading || !this.model.canAddPhotos()) return false;
    this.model.uploading = true;
    this.retry = false;
    let done = 0;
    let all = true;
    this.sync();
    while (this.queue.length > 0) {
      const q = this.queue[0]!;
      this.progress.textContent = `Uploading ${done + 1} of ${done + this.queue.length}`;
      this.bar.style.width = "0%";
      try {
        const r = await api.uploadPhoto(id, q.jpeg, (f) => {
          this.bar.style.width = `${Math.round(f * 100)}%`;
        });
        if (!this.alive()) return false;
        this.queue.shift();
        done++;
        this.model.photoChanged(r.version, [...this.model.photos, r.photo]);
      } catch (err) {
        if (!this.alive()) return false;
        if (err instanceof ApiError && err.code === "invalid" && err.field === "photo") {
          this.queue.shift();
          this.model.message = { field: "photo", text: err.message };
          all = false;
        } else {
          this.model.uploading = false;
          if (err instanceof ApiError && err.code === "not_found") this.model.message = { text: deletedMeanwhile };
          else {
            this.model.message = { field: "photo", text: uploadFailed };
            this.retry = true;
          }
          this.sync();
          return false;
        }
      }
      this.sync();
    }
    this.model.uploading = false;
    this.sync();
    return all;
  }

  private async deletePhoto(p: Photo): Promise<void> {
    if (this.id === null || !(await confirmBox("Delete this photo?", "Delete"))) return;
    const m = this.model;
    m.message = null;
    try {
      const r = await api.deletePhoto(p.id);
      if (!this.alive()) return;
      m.photoChanged(
        r.version,
        m.photos.filter((x) => x.id !== p.id),
      );
    } catch (err) {
      if (!this.alive()) return;
      if (err instanceof ApiError && err.code === "not_found") {
        // The photo is gone: the item shows which photos are left.
        try {
          const it = await api.item(this.id);
          if (!this.alive()) return;
          m.photoGone(it);
        } catch (err2) {
          if (!this.alive()) return;
          if (err2 instanceof ApiError && err2.code === "not_found") m.photoGone(null);
          else m.showFailure(err2);
        }
      } else m.showFailure(err);
    }
    this.sync();
  }

  private async deleteItem(): Promise<void> {
    if (this.id === null) return;
    const m = this.model;
    for (;;) {
      if (!(await confirmBox(m.deleteQuestion(), "Delete"))) return;
      try {
        await api.remove(this.id, m.deleteVersion());
      } catch (err) {
        if (!this.alive()) return;
        if (m.deleteFailed(err) === "ask") continue;
        this.sync();
        return;
      }
      if (!this.alive()) return;
      setGuard(null);
      await leaveTo("/");
      return;
    }
  }
}
