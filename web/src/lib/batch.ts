// Coalesces lookups by id made in the same tick (#75 F4): every message that mentions deliverables
// asks for its own ids while a chat renders; one request per group (project) answers them all.

interface Waiter<T> {
  ids: string[];
  resolve: (items: T[]) => void;
  reject: (e: unknown) => void;
}

/**
 * A loader that gathers the calls made in one microtask per group, asks load() once per chunk of at
 * most `max` distinct ids and gives each caller the items of its own ids (in its order, unknown ids
 * left out). A failed chunk rejects every caller of the batch.
 */
export function batchById<T>(load: (group: string, ids: string[]) => Promise<T[]>, idOf: (item: T) => string, max = 50) {
  const queued = new Map<string, Waiter<T>[]>();

  async function flush(group: string, waiters: Waiter<T>[]) {
    const ids = [...new Set(waiters.flatMap((w) => w.ids))];
    const chunks = Array.from({ length: Math.ceil(ids.length / max) }, (_, i) => ids.slice(i * max, (i + 1) * max));
    try {
      const found = new Map((await Promise.all(chunks.map((c) => load(group, c)))).flat().map((x) => [idOf(x), x] as const));
      waiters.forEach((w) => w.resolve(w.ids.flatMap((id) => (found.has(id) ? [found.get(id)!] : []))));
    } catch (e) {
      waiters.forEach((w) => w.reject(e));
    }
  }

  return (group: string, ids: string[]): Promise<T[]> =>
    new Promise((resolve, reject) => {
      const waiters = queued.get(group);
      if (waiters) return void waiters.push({ ids, resolve, reject });
      queued.set(group, [{ ids, resolve, reject }]);
      queueMicrotask(() => {
        const batch = queued.get(group)!;
        queued.delete(group);
        void flush(group, batch);
      });
    });
}
