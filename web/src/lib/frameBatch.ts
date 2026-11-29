/**
 * Calls of `apply` whose first argument is one of `deferred` wait for the next animation frame, so a burst of them
 * renders once; any other call first runs the waiting ones, so the order is kept. Hidden tabs (no frames, no
 * rendering) and environments without requestAnimationFrame run every call at once.
 */
export function frameBatched<A extends [string, ...unknown[]]>(apply: (...a: A) => void, deferred: ReadonlySet<string>) {
  let queue: A[] = [];
  let frame = 0;
  const flush = () => {
    if (frame) cancelAnimationFrame(frame);
    frame = 0;
    const run = queue;
    queue = [];
    for (const a of run) apply(...a);
  };
  const immediate = () => typeof requestAnimationFrame === "undefined" || document.visibilityState === "hidden";
  const push = (...a: A) => {
    if (!deferred.has(a[0]) || immediate()) {
      flush();
      apply(...a);
      return;
    }
    queue.push(a);
    frame ||= requestAnimationFrame(flush);
  };
  return { push, flush };
}
