// The home page's state: the search text and the filters. The page keeps
// it in its own address (/?q=lamp&owner=Ada), so Back from an item shows
// the same list.

export interface HomeState {
  q: string;
  owner: string;
  category: string;
  location: string;
  tag: string;
}

/** The filters, in the order the address and the chips use. */
export const filters = ["owner", "category", "location", "tag"] as const;
export type Filter = (typeof filters)[number];

const keys = ["q", ...filters] as const;

export function emptyHome(): HomeState {
  return { q: "", owner: "", category: "", location: "", tag: "" };
}

/** Reads the state from an address's query ("?q=lamp"); other parameters are ignored. */
export function readHome(search: string): HomeState {
  const p = new URLSearchParams(search);
  const s = emptyHome();
  for (const k of keys) s[k] = p.get(k) ?? "";
  return s;
}

/**
 * Returns the state as a query string without "?": the parameters in a
 * fixed order, empty ones left out. Two equal states give the same
 * string, so the search compares requests by it.
 */
export function homeQuery(s: HomeState): string {
  const p = new URLSearchParams();
  for (const k of keys) if (s[k] !== "") p.set(k, s[k]);
  return p.toString();
}

/** The home page's address for a state: "/" or "/?q=lamp". */
export function homeAddress(s: HomeState): string {
  const q = homeQuery(s);
  return q === "" ? "/" : `/?${q}`;
}

/** The list request for a query string and a cursor. */
export function listPath(query: string, after: string | null): string {
  const p = new URLSearchParams(query);
  if (after !== null) p.set("after", after);
  const q = p.toString();
  return q === "" ? "/api/items" : `/api/items?${q}`;
}

/** Whether the state narrows the list: any search text or filter. */
export function isFiltered(s: HomeState): boolean {
  return keys.some((k) => s[k] !== "");
}
