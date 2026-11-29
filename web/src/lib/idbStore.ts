// A tiny key-value store over IndexedDB (one database, one object store) for caches that may be
// lost at any time: every failure (private mode, quota, a blocked upgrade) reads as "nothing
// stored" and writes are dropped, so callers never need to handle errors.

export interface KeyValueStore {
  get<T>(key: string): Promise<T | undefined>;
  set(key: string, value: unknown): Promise<void>;
  del(key: string): Promise<void>;
}

const STORE = "kv";

function request<T>(r: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}

/** The page's IndexedDB, if it may use one: reading it throws SecurityError in some sandboxed pages. */
function usable(factory: () => IDBFactory | undefined): IDBFactory | undefined {
  try {
    return factory();
  } catch {
    return undefined;
  }
}

/** The store in database `name`, or null when this page has no IndexedDB (or may not use it). */
export function idbStore(name: string, factory: () => IDBFactory | undefined = () => globalThis.indexedDB): KeyValueStore | null {
  const idb = usable(factory);
  if (!idb) return null;
  let db: Promise<IDBDatabase> | undefined;
  const open = () =>
    (db ??= new Promise((resolve, reject) => {
      const r = idb.open(name, 1);
      r.onupgradeneeded = () => r.result.createObjectStore(STORE);
      r.onsuccess = () => resolve(r.result);
      r.onerror = () => reject(r.error);
      r.onblocked = () => reject(new Error("blocked"));
    }));
  const run = async <T>(mode: IDBTransactionMode, fn: (s: IDBObjectStore) => IDBRequest<T>): Promise<T | undefined> => {
    try {
      return await request(fn((await open()).transaction(STORE, mode).objectStore(STORE)));
    } catch {
      return undefined;
    }
  };
  return {
    get: <T>(key: string) => run("readonly", (s) => s.get(key) as IDBRequest<T>),
    set: async (key, value) => void (await run("readwrite", (s) => s.put(value, key))),
    del: async (key) => void (await run("readwrite", (s) => s.delete(key))),
  };
}

/** The same interface in memory (tests, and pages without IndexedDB that still want one). */
export function memoryStore(): KeyValueStore & { data: Map<string, unknown> } {
  const data = new Map<string, unknown>();
  return {
    data,
    get: async <T>(key: string) => structuredClone(data.get(key)) as T | undefined,
    set: async (key, value) => void data.set(key, structuredClone(value)),
    del: async (key) => void data.delete(key),
  };
}
