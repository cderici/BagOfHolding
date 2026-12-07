// The server's error answers: JSON with a code, a message and, for some
// codes, more fields.

export class ApiError extends Error {
  constructor(
    readonly status: number,
    /** The server's code, such as "invalid" or "version_conflict"; "unknown" for an answer without one. */
    readonly code: string,
    message: string,
    /** invalid and number_taken: the field. */
    readonly field?: string,
    /** invalid: why the value was refused. */
    readonly reason?: string,
    /** number_taken: the id of the item that has the number. */
    readonly id?: number,
    /** version_conflict: the current item. */
    readonly item?: unknown,
  ) {
    super(message);
  }
}

/** Reads an error answer's body; a body that isn't the server's JSON gives the code "unknown". */
export function parseError(status: number, body: string): ApiError {
  try {
    const j = JSON.parse(body) as Record<string, unknown>;
    if (j && typeof j.code === "string") {
      const str = (v: unknown) => (typeof v === "string" ? v : undefined);
      return new ApiError(
        status,
        j.code,
        str(j.message) ?? `request failed (${status})`,
        str(j.field),
        str(j.reason),
        typeof j.id === "number" ? j.id : undefined,
        j.item ?? undefined,
      );
    }
  } catch {
    // not JSON
  }
  return new ApiError(status, "unknown", `request failed (${status})`);
}
