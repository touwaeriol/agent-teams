// A signal to the app's other tabs (same origin): a BroadcastChannel, or where there is none the
// storage event of a localStorage key. The sending tab does not get its own signal.

export interface CrossTab {
  post(): void;
  close(): void;
}

/** Calls onSignal when another tab posts on `name` (Channel null: use the storage event). */
export function crossTab(name: string, onSignal: () => void, Channel: typeof BroadcastChannel | null = globalThis.BroadcastChannel ?? null): CrossTab {
  if (Channel) {
    const ch = new Channel(name);
    ch.onmessage = () => onSignal();
    return { post: () => ch.postMessage(Date.now()), close: () => ch.close() };
  }
  if (typeof window === "undefined") return { post: () => {}, close: () => {} };
  const key = `${name}:signal`;
  const onStorage = (e: StorageEvent) => e.key === key && e.newValue !== null && onSignal();
  window.addEventListener("storage", onStorage);
  return {
    post: () => {
      try {
        localStorage.setItem(key, String(Date.now()));
      } catch {
        // no storage either: the other tabs find out on their next request (401) instead
      }
    },
    close: () => window.removeEventListener("storage", onStorage),
  };
}
