// The address the page returns to after sign-in.

/**
 * Returns the path, query and fragment of address when it resolves to
 * origin, and "/" otherwise. A prefix check would not be enough: browsers
 * read "\" as "/" and drop tabs and newlines, so "/\evil.example/x" would
 * leave the site.
 */
export function safeReturn(address: string, origin: string): string {
  if (address === "") return "/";
  let u: URL;
  try {
    u = new URL(address, origin);
  } catch {
    return "/";
  }
  return u.origin === origin ? u.pathname + u.search + u.hash : "/";
}
