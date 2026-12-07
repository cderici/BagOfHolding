// The home page: the search box, the filter chips and the list of items.

import type { AllValues, Entry, ListReply } from "./api";
import { api, replaceAddress, title } from "./app";
import { answered } from "./dialog";
import { boxIcon, byId, closeIcon, h, searchIcon } from "./dom";
import { type Filter, filters, homeAddress, homeQuery, isFiltered, listPath, readHome } from "./homestate";
import type { ValueCount } from "./keys";
import { bestHundred, listMessage, noItems, nothingFound } from "./messages";
import { Searcher } from "./search";
import { itemTitle } from "./text";

const label: Record<Filter, string> = { owner: "Owner", category: "Category", location: "Location", tag: "Tag" };
const plural: Record<Filter, keyof AllValues> = { owner: "owners", category: "categories", location: "locations", tag: "tags" };

export function homeView(main: HTMLElement, alive: () => boolean): void {
  document.title = title;
  const state = readHome(location.search);
  const values = api.values();
  values.catch(() => {}); // a failure shows when a chip needs the values

  const input = h("input", { type: "search", id: "search", "aria-label": "Search", placeholder: "Search", autocomplete: "off", enterkeyhint: "search" });
  input.value = state.q;
  const chips = h("div", { class: "filters" });
  const status = h("p", { class: "status", role: "status" });
  const cards = h("div", { class: "cards" });
  const more = h("button", { type: "button", class: "more", hidden: true }, "Show more");
  let next: string | null = null;

  const show = (req: { after: string | null }, reply: ListReply) => {
    if (!alive()) return;
    const nodes = reply.items.map(card);
    if (req.after === null) cards.replaceChildren(...nodes);
    else cards.append(...nodes);
    let text = "";
    if (req.after === null && reply.items.length === 0) text = isFiltered(state) ? nothingFound : noItems;
    else if (reply.more) text = bestHundred;
    status.textContent = text;
    next = reply.next;
    more.hidden = next === null;
  };
  const fail = (req: { after: string | null }, err: unknown) => {
    if (!alive()) return;
    if (req.after === null) {
      cards.replaceChildren();
      more.hidden = true;
    }
    status.textContent = listMessage(err);
  };
  const searcher = new Searcher<ListReply>(
    {
      fetch: (req, signal) => api.list(listPath(req.query, req.after), signal),
      setTimer: (f, ms) => window.setTimeout(f, ms),
      clearTimer: (id) => window.clearTimeout(id),
    },
    show,
    fail,
  );

  const changed = (now: boolean) => {
    replaceAddress(homeAddress(state));
    if (now) searcher.now(homeQuery(state));
    else searcher.input(homeQuery(state));
  };
  input.addEventListener("input", () => {
    state.q = input.value;
    changed(input.value === "");
  });
  const form = h(
    "form",
    {
      class: "search-wrap",
      role: "search",
      onsubmit: (e: Event) => {
        e.preventDefault();
        state.q = input.value;
        changed(true);
        input.blur();
      },
    },
    h("div", { class: "search" }, searchIcon(), input),
  );
  more.addEventListener("click", () => {
    if (next !== null) searcher.more(next);
  });

  const setFilter = (f: Filter, v: string) => {
    state[f] = v;
    renderChips();
    changed(true);
  };
  const pick = async (f: Filter) => {
    let all: AllValues;
    try {
      all = await values;
    } catch (err) {
      if (alive()) status.textContent = listMessage(err);
      return;
    }
    if (!alive()) return;
    const v = await pickValue(label[f], all[plural[f]]);
    if (v !== null && alive()) setFilter(f, v);
  };
  const renderChips = () => {
    chips.replaceChildren(
      ...filters.map((f) =>
        state[f] === ""
          ? h("button", { type: "button", class: "chip", onclick: () => void pick(f) }, label[f])
          : h(
              "span",
              { class: "chip-group" },
              h("button", { type: "button", class: "chip active", onclick: () => void pick(f) }, `${label[f]}: ${state[f]}`),
              h("button", { type: "button", class: "chip clear", "aria-label": `Clear ${label[f].toLowerCase()}`, onclick: () => setFilter(f, "") }, closeIcon()),
            ),
      ),
    );
  };
  renderChips();

  main.replaceChildren(form, chips, status, cards, more);
  searcher.now(homeQuery(state));
}

function card(e: Entry): HTMLElement {
  const thumb =
    e.cover_photo !== null
      ? h("img", { class: "thumb", src: `/media/${e.cover_photo}.thumb.jpg`, alt: "", loading: "lazy", width: 72, height: 72 })
      : h("span", { class: "thumb empty" }, boxIcon());
  const meta = [e.category, e.location].filter((x): x is string => x !== null && x !== "").join(" · ");
  return h(
    "a",
    { class: "card", href: `/items/${e.id}`, "data-link": true },
    thumb,
    h(
      "div",
      {},
      h("div", { class: "card-head" }, h("span", { class: e.number === null ? "number none" : "number" }, itemTitle(e.number)), meta !== "" && h("span", { class: "meta" }, meta)),
      e.owners.length > 0 && h("div", { class: "meta" }, e.owners.join(", ")),
      e.excerpt !== "" && h("p", { class: "excerpt" }, e.excerpt),
    ),
  );
}

/** Shows the values of a filter with their counts and resolves the one picked, or null. */
function pickValue(name: string, values: ValueCount[]): Promise<string | null> {
  const d = byId<HTMLDialogElement>("sheet");
  const close = byId("sheet-close");
  byId("sheet-title").textContent = name;
  return answered<string | null>(
    d,
    (done) => {
      byId("sheet-list").replaceChildren(
        ...(values.length === 0
          ? [h("p", { class: "note" }, "No values yet.")]
          : values.map((v) =>
              h("button", { type: "button", onclick: () => done(v.value) }, h("span", {}, v.value), h("span", { class: "count" }, String(v.count))),
            )),
      );
      const onClose = () => done(null);
      close.addEventListener("click", onClose);
      return () => close.removeEventListener("click", onClose);
    },
    null,
  );
}
