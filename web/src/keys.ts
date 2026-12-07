// Value keys and suggestions. Two list values (owners, tags, category,
// location) are the same when their keys are equal; the server computes
// the same key (internal/fold), and both pass the table in
// internal/fold/testdata/keys.json.

/**
 * Returns the key of a value: after NFC (the server's stored form), ı and
 * İ become i, then the value is lowercased, then final sigma becomes
 * sigma. The two replacements remove the places where JavaScript's
 * lowercasing differs from Go's.
 */
export function valueKey(s: string): string {
  return s.normalize("NFC").replace(/[ıİ]/g, "i").toLowerCase().replaceAll("ς", "σ");
}

/** Returns a value as the server stores it: NFC, trimmed, inner whitespace collapsed to one space. */
export function normalizeValue(s: string): string {
  return s.normalize("NFC").trim().replace(/\s+/g, " ");
}

export interface ValueCount {
  value: string;
  count: number;
}

/**
 * Returns up to limit values whose key starts with the key of typed,
 * leaving out values whose key is in chosen. The value with the same key
 * as typed comes first, so the form offers the existing spelling; the rest
 * follow by count (highest first), then by key.
 */
export function suggestions(typed: string, values: ValueCount[], chosen: string[] = [], limit = 8): string[] {
  const key = valueKey(normalizeValue(typed));
  const taken = new Set(chosen.map(valueKey));
  return values
    .map((v) => ({ ...v, key: valueKey(v.value) }))
    .filter((v) => v.key.startsWith(key) && !taken.has(v.key))
    .sort((a, b) => Number(b.key === key) - Number(a.key === key) || b.count - a.count || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0))
    .slice(0, limit)
    .map((v) => v.value);
}

/**
 * Returns the value Enter adds to a chip input or a field: the existing
 * spelling when a value has the same key as the typed text, and otherwise
 * the typed text itself. A value that only starts with the typed text is
 * not taken.
 */
export function enterValue(typed: string, values: ValueCount[]): string {
  const v = normalizeValue(typed);
  const key = valueKey(v);
  return values.find((x) => valueKey(x.value) === key)?.value ?? v;
}

/**
 * Returns the highlighted suggestion after an arrow key: ArrowDown moves
 * to the next one and stays on the last, ArrowUp moves to the previous
 * one and from the first back to none (-1). count is the number of
 * suggestions shown; a highlight beyond them counts as the last one.
 */
export function moveHighlight(active: number, count: number, key: "ArrowDown" | "ArrowUp"): number {
  if (count === 0) return -1;
  const at = Math.min(active, count - 1);
  return key === "ArrowDown" ? Math.min(at + 1, count - 1) : Math.max(at - 1, -1);
}

/**
 * Compares two strings by code point, which is the order of their UTF-8
 * bytes and so the order the server sorts keys in. Plain string comparison
 * differs for characters above U+FFFF.
 */
export function compareCodePoints(a: string, b: string): number {
  const x = [...a];
  const y = [...b];
  for (let i = 0; i < x.length && i < y.length; i++) {
    const d = (x[i]!.codePointAt(0) ?? 0) - (y[i]!.codePointAt(0) ?? 0);
    if (d !== 0) return d;
  }
  return x.length - y.length;
}
