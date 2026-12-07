// The home list's requests: a keystroke sends one 180 ms after the last
// keystroke; a filter change, a cleared box and "Show more" send one at
// once. A new request cancels the one before it, and a reply counts only
// while it belongs to the current input.

export const debounceMs = 180;

/** One list request: the query (search text and filters) and the cursor of "Show more". */
export interface ListRequest {
  query: string;
  after: string | null;
}

export interface SearchDeps<T> {
  fetch: (req: ListRequest, signal: AbortSignal) => Promise<T>;
  setTimer: (f: () => void, ms: number) => number;
  clearTimer: (id: number) => void;
}

export class Searcher<T> {
  private current = ""; // the latest query
  private timer: number | null = null;
  private controller: AbortController | null = null;
  private seq = 0; // the number of the latest request

  constructor(
    private readonly deps: SearchDeps<T>,
    private readonly show: (req: ListRequest, reply: T) => void,
    private readonly fail: (req: ListRequest, err: unknown) => void,
  ) {}

  /** Records a keystroke: the request goes out after debounceMs without another one. */
  input(query: string): void {
    this.current = query;
    this.cancelTimer();
    this.timer = this.deps.setTimer(() => {
      this.timer = null;
      this.send({ query, after: null });
    }, debounceMs);
  }

  /** Sends a request at once, for a change that isn't typing (a filter, a cleared box). */
  now(query: string): void {
    this.current = query;
    this.cancelTimer();
    this.send({ query, after: null });
  }

  /** Asks for the page after the cursor, for the current query. */
  more(after: string): void {
    this.send({ query: this.current, after });
  }

  private cancelTimer(): void {
    if (this.timer !== null) this.deps.clearTimer(this.timer);
    this.timer = null;
  }

  private send(req: ListRequest): void {
    this.controller?.abort();
    const controller = new AbortController();
    this.controller = controller;
    const seq = ++this.seq;
    const belongs = () => seq === this.seq && this.timer === null && req.query === this.current;
    this.deps.fetch(req, controller.signal).then(
      (reply) => {
        if (belongs()) this.show(req, reply);
      },
      (err: unknown) => {
        if (belongs() && !controller.signal.aborted) this.fail(req, err);
      },
    );
  }
}
