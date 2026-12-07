// Friendly times: "3 days ago".

function plural(n: number, unit: string): string {
  return `${n} ${unit}${n === 1 ? "" : "s"} ago`;
}

/** Returns the number of calendar days from the local date of a to that of b. */
function calendarDays(a: Date, b: Date): number {
  const da = Date.UTC(a.getFullYear(), a.getMonth(), a.getDate());
  const db = Date.UTC(b.getFullYear(), b.getMonth(), b.getDate());
  return Math.round((db - da) / 86_400_000);
}

/**
 * Returns how long ago iso was: "just now" within a minute (and for a time
 * in the future), "N minutes ago" within an hour, "N hours ago" on the
 * same day, then "yesterday" and "N days ago" by local calendar date up to
 * 29 days, and after that the date in English ("Nov 6", or "Dec 4, 2025"
 * in another year). An unreadable time gives "".
 */
export function relativeTime(iso: string, nowMs: number): string {
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return "";
  const ago = nowMs - t;
  if (ago < 60_000) return "just now";
  if (ago < 3_600_000) return plural(Math.floor(ago / 60_000), "minute");
  const d = new Date(t);
  const now = new Date(nowMs);
  const days = calendarDays(d, now);
  if (days === 0) return plural(Math.floor(ago / 3_600_000), "hour");
  if (days === 1) return "yesterday";
  if (days < 30) return `${days} days ago`;
  const year = d.getFullYear() === now.getFullYear() ? {} : { year: "numeric" as const };
  return d.toLocaleDateString("en-US", { month: "short", day: "numeric", ...year });
}
