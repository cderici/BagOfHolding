// The values of an item as the form holds them, and the PATCH body that
// sends the user's changes.

import { compareCodePoints, normalizeValue, valueKey } from "./keys";

/** An item's editable values. An empty category or location means none. */
export interface Values {
  number: number | null;
  contents: string;
  category: string;
  location: string;
  owners: string[];
  tags: string[];
}

/** The item fields the server sends, as far as the form uses them. */
export interface ItemFields {
  number: number | null;
  contents: string;
  category: string | null;
  location: string | null;
  owners: string[];
  tags: string[];
}

export function valuesOf(it: ItemFields): Values {
  return {
    number: it.number,
    contents: it.contents,
    category: it.category ?? "",
    location: it.location ?? "",
    owners: [...it.owners],
    tags: [...it.tags],
  };
}

/** Normalizes contents like the server: LF line breaks, NFC, no trailing whitespace. */
export function normalizeContents(s: string): string {
  return s.replace(/\r\n?/g, "\n").normalize("NFC").trimEnd();
}

/**
 * Returns values in the form the server stores: normalized text, and owners
 * and tags without empty values, unique by key (the first spelling stays)
 * and sorted by key.
 */
export function normalized(v: Values): Values {
  const list = (xs: string[]) => {
    const seen = new Set<string>();
    const out: { key: string; value: string }[] = [];
    for (const x of xs.map(normalizeValue)) {
      const key = valueKey(x);
      if (x !== "" && !seen.has(key)) {
        seen.add(key);
        out.push({ key, value: x });
      }
    }
    return out.sort((a, b) => compareCodePoints(a.key, b.key)).map((e) => e.value);
  };
  return {
    number: v.number,
    contents: normalizeContents(v.contents),
    category: normalizeValue(v.category),
    location: normalizeValue(v.location),
    owners: list(v.owners),
    tags: list(v.tags),
  };
}

function sameList(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

export type Patch = Partial<{
  number: number | null;
  contents: string;
  category: string | null;
  location: string | null;
  owners: string[];
  tags: string[];
}>;

/**
 * Returns the PATCH fields where the normalized values differ from base:
 * null clears a number, category or location; owners and tags go as full
 * lists. An empty result means nothing changed.
 */
export function patchBody(base: Values, values: Values): Patch {
  const b = normalized(base);
  const v = normalized(values);
  const p: Patch = {};
  if (v.number !== b.number) p.number = v.number;
  if (v.contents !== b.contents) p.contents = v.contents;
  if (v.category !== b.category) p.category = v.category === "" ? null : v.category;
  if (v.location !== b.location) p.location = v.location === "" ? null : v.location;
  if (!sameList(v.owners, b.owners)) p.owners = v.owners;
  if (!sameList(v.tags, b.tags)) p.tags = v.tags;
  return p;
}

/**
 * Returns the version the form keeps after its own photo change: the
 * returned version when it is exactly one more than the form's, since
 * then no one else changed the item in between; otherwise the form's own,
 * so the next save conflicts and merges.
 */
export function adoptVersion(own: number, returned: number): number {
  return returned === own + 1 ? returned : own;
}

const blank: Values = { number: null, contents: "", category: "", location: "", owners: [], tags: [] };

/**
 * Returns the body that creates an item with values: the fields that are
 * filled, normalized. The server leaves the missing ones empty. A number
 * is sent whenever it isn't null, also when it is the suggested one.
 */
export function createBody(values: Values): Patch {
  return patchBody(blank, values);
}
