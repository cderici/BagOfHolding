// The field-by-field merge of a save that conflicts: base is what the form
// loaded, mine what the user typed, theirs the item as it is now.

import { valueKey } from "./keys";
import type { Values } from "./values";

/** A field that both sides changed to different values. */
export type Choice =
  | { field: "number"; mine: number | null; theirs: number | null }
  | { field: "category" | "location"; mine: string; theirs: string }
  | { field: "contents"; mine: string; theirs: string };

export interface Merged {
  /** The merged values; a field with a choice holds mine until the user picks. */
  values: Values;
  choices: Choice[];
}

function pick<T>(b: T, m: T, t: T): { value: T; conflict: boolean } {
  if (m === b) return { value: t, conflict: false };
  if (t === b || t === m) return { value: m, conflict: false };
  return { value: m, conflict: true };
}

/** Theirs, plus what mine added to base, minus what mine removed, by key. */
function mergeSet(b: string[], m: string[], t: string[]): string[] {
  const bk = new Set(b.map(valueKey));
  const mk = new Set(m.map(valueKey));
  const out = t.filter((x) => !(bk.has(valueKey(x)) && !mk.has(valueKey(x))));
  const have = new Set(out.map(valueKey));
  for (const x of m) {
    const k = valueKey(x);
    if (!bk.has(k) && !have.has(k)) {
      out.push(x);
      have.add(k);
    }
  }
  return out;
}

/**
 * Merges mine and theirs against base. Number, category, location and
 * contents: the side that changed the field wins; when both changed it to
 * different values, the field is a choice. Owners and tags never need a
 * choice.
 */
export function merge(base: Values, mine: Values, theirs: Values): Merged {
  const choices: Choice[] = [];
  const number = pick(base.number, mine.number, theirs.number);
  if (number.conflict) choices.push({ field: "number", mine: mine.number, theirs: theirs.number });
  const contents = pick(base.contents, mine.contents, theirs.contents);
  if (contents.conflict) choices.push({ field: "contents", mine: mine.contents, theirs: theirs.contents });
  const category = pick(base.category, mine.category, theirs.category);
  if (category.conflict) choices.push({ field: "category", mine: mine.category, theirs: theirs.category });
  const location = pick(base.location, mine.location, theirs.location);
  if (location.conflict) choices.push({ field: "location", mine: mine.location, theirs: theirs.location });
  return {
    values: {
      number: number.value,
      contents: contents.value,
      category: category.value,
      location: location.value,
      owners: mergeSet(base.owners, mine.owners, theirs.owners),
      tags: mergeSet(base.tags, mine.tags, theirs.tags),
    },
    choices,
  };
}
