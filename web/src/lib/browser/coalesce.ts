/** Sends at most one value per `ms`: the first at once, later ones merged into the last. */
export function coalesce<T>(ms: number, send: (v: T) => void, merge: (old: T, next: T) => T = (_old, next) => next) {
  let waiting: T | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const flush = () => {
    const v = waiting;
    waiting = undefined;
    if (v !== undefined) send(v);
  };
  const tick = () => {
    timer = undefined;
    if (waiting === undefined) return;
    flush();
    timer = setTimeout(tick, ms);
  };
  return {
    push(v: T) {
      waiting = waiting === undefined ? v : merge(waiting, v);
      if (timer === undefined) tick();
    },
    /** What waits goes now: something that must come after it is about to be sent. */
    flush,
    stop() {
      clearTimeout(timer);
      timer = waiting = undefined;
    },
  };
}
