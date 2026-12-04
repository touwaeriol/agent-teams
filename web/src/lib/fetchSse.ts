// Fetch-backed EventSource adapter for bundled client shells where `Authorization: Bearer` must be
// sent in request headers (native EventSource cannot set headers). Implements the EventSource subset
// used by `openEventStream` in `api/sse.ts`.

export interface FetchSseOptions {
  token?: () => string;
  fetcher?: typeof fetch;
  onUnauthorized?: () => void;
}

/** Opens an SSE connection over `fetch` + `ReadableStream` and exposes an EventSource-shaped handle. */
export function createFetchEventSource(url: string, opts: FetchSseOptions = {}): EventSource {
  const fetcher = opts.fetcher ?? ((input, init) => globalThis.fetch(input, init));
  const listeners = new Map<string, Set<EventListener>>();
  const abort = new AbortController();
  let state = 0; // 0 = CONNECTING, 1 = OPEN, 2 = CLOSED
  let lastEventId = "";

  const handle = {
    get readyState() {
      return state;
    },
    onopen: null as ((this: EventSource, ev: Event) => unknown) | null,
    onerror: null as ((this: EventSource, ev: Event) => unknown) | null,
    onmessage: null as ((this: EventSource, ev: MessageEvent) => unknown) | null,
    addEventListener(type: string, listener: EventListener) {
      let set = listeners.get(type);
      if (!set) {
        set = new Set();
        listeners.set(type, set);
      }
      set.add(listener);
    },
    removeEventListener(type: string, listener: EventListener) {
      listeners.get(type)?.delete(listener);
    },
    close() {
      if (state === 2) return;
      state = 2;
      abort.abort();
    },
  };

  const emit = (type: string, data: string) => {
    const ev = new MessageEvent(type, { data, lastEventId });
    if (type === "message") handle.onmessage?.call(handle as unknown as EventSource, ev);
    listeners.get(type)?.forEach((fn) => fn(ev));
  };

  const fail = () => {
    if (state === 2) return;
    state = 2;
    abort.abort();
    handle.onerror?.call(handle as unknown as EventSource, new Event("error"));
  };

  void (async () => {
    const headers: Record<string, string> = { Accept: "text/event-stream" };
    const tok = opts.token?.() ?? "";
    if (tok) headers.Authorization = `Bearer ${tok}`;
    try {
      const res = await fetcher(url, { headers, credentials: "omit", cache: "no-store", signal: abort.signal });
      if (state === 2) return;
      if (res.status === 401) opts.onUnauthorized?.();
      if (!res.ok || !res.body) return fail();
      state = 1;
      handle.onopen?.call(handle as unknown as EventSource, new Event("open"));
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = "";
      let eventType = "message";
      let dataLines: string[] = [];
      let hasData = false;

      const dispatchLine = (line: string) => {
        if (line === "") {
          if (hasData) emit(eventType || "message", dataLines.join("\n"));
          eventType = "message";
          dataLines = [];
          hasData = false;
          return;
        }
        if (line.startsWith(":")) return;
        const colon = line.indexOf(":");
        const field = colon === -1 ? line : line.slice(0, colon);
        let value = colon === -1 ? "" : line.slice(colon + 1);
        if (value.startsWith(" ")) value = value.slice(1);
        if (field === "event") eventType = value;
        else if (field === "data") {
          dataLines.push(value);
          hasData = true;
        } else if (field === "id" && !value.includes("\0")) {
          lastEventId = value;
        }
      };

      while (state !== 2) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        let nl: number;
        while ((nl = buf.indexOf("\n")) !== -1) {
          let line = buf.slice(0, nl);
          buf = buf.slice(nl + 1);
          if (line.endsWith("\r")) line = line.slice(0, -1);
          dispatchLine(line);
        }
      }
      fail();
    } catch {
      fail();
    }
  })();

  return handle as unknown as EventSource;
}
