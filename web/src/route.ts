// The page addresses and the view each one shows.

export type Route =
  | { view: "home" | "new" | "enroll" | "missing" }
  | { view: "item" | "edit"; id: number };

/** Reads a canonical decimal id of at least 1 that JavaScript holds exactly. */
function parseID(s: string): number | null {
  if (!/^[1-9][0-9]*$/.test(s)) return null;
  const n = Number(s);
  return Number.isSafeInteger(n) ? n : null;
}

/** Returns the view of a path: /, /items/new, /items/{id}, /items/{id}/edit or /enroll. */
export function parseRoute(path: string): Route {
  if (path === "/") return { view: "home" };
  if (path === "/items/new") return { view: "new" };
  if (path === "/enroll") return { view: "enroll" };
  const m = /^\/items\/([^/]+)(\/edit)?$/.exec(path);
  const id = m ? parseID(m[1]!) : null;
  if (m && id !== null) return { view: m[2] ? "edit" : "item", id };
  return { view: "missing" };
}
