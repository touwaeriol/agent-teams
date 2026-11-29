// A push-driven async queue: the SDK's output channel, and a ready-made multi-turn prompt stream.

export class AsyncQueue<T> implements AsyncIterable<T> {
  private readonly items: T[] = [];
  private readonly waiters: Array<{ resolve: (r: IteratorResult<T>) => void; reject: (err: unknown) => void }> = [];
  private failure: unknown = undefined;
  private done = false;

  get closed(): boolean {
    return this.done;
  }

  push(item: T): void {
    if (this.done) return;
    const w = this.waiters.shift();
    if (w) w.resolve({ value: item, done: false });
    else this.items.push(item);
  }

  /** Ends the queue (after the queued items); with an error, the reader gets it after them. */
  end(error?: unknown): void {
    if (this.done) return;
    this.done = true;
    this.failure = error;
    if (!this.waiters.length) return; // the next next() gets the end (waiters exist only while nothing is queued)
    const failure = this.takeFailure();
    for (const w of this.waiters.splice(0)) failure === undefined ? w.resolve({ value: undefined, done: true }) : w.reject(failure);
  }

  next(): Promise<IteratorResult<T>> {
    if (this.items.length) return Promise.resolve({ value: this.items.shift()!, done: false });
    if (this.done) return this.failure === undefined ? Promise.resolve({ value: undefined, done: true }) : Promise.reject(this.takeFailure());
    return new Promise((resolve, reject) => this.waiters.push({ resolve, reject }));
  }

  [Symbol.asyncIterator](): AsyncIterator<T> {
    return { next: () => this.next() };
  }

  private takeFailure(): unknown {
    const f = this.failure;
    this.failure = undefined;
    return f;
  }
}

/** A user message of agy's stream input (text only: agy 1.5.19 refuses other blocks). */
export interface AgyUserMessage {
  type: "user";
  text: string;
}

/** A prompt stream for multi-turn queries: push() a message, end() to let agy finish and exit. */
export class AgyPromptStream extends AsyncQueue<AgyUserMessage> {
  send(text: string): void {
    this.push({ type: "user", text });
  }
}
