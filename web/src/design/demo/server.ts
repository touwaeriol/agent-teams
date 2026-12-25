// The page's own API server: fetch, EventSource and media addresses are answered by the mock API (web/mock/app.mjs)
// in this page. State lives in memory, so a reload starts over; the visitor is already signed in.
import { createFetchEventSource } from "@/lib/fetchSse";
import { handle } from "../../../mock/app.mjs";

const LOCAL = /^\/(api|auth|healthz)(\/|$)/;
let session = "agent_teams_session=mock; ";

type Listener = (chunk?: unknown) => void;

/** The part of Node's IncomingMessage the mock reads. */
function request(method: string, url: string, headers: Headers, body: Uint8Array, signal?: AbortSignal | null) {
  const h: Record<string, string> = Object.fromEntries(headers);
  h.cookie = `${session}agent_teams_csrf=csrf-mock`;
  h["x-csrf-token"] = "csrf-mock";
  const chunk = Buffer.from(body);
  return {
    method,
    url,
    headers: h,
    on(type: string, fn: Listener) {
      if (type === "data" && chunk.length) queueMicrotask(() => fn(chunk));
      if (type === "end") setTimeout(fn, 0);
      if (type === "close") signal?.addEventListener("abort", () => fn());
      return this;
    },
    async *[Symbol.asyncIterator]() {
      yield chunk;
    },
  };
}

interface Reply {
  status: number;
  headers: Headers;
  body: BodyInit | null;
}

/** The part of Node's ServerResponse the mock writes; `done` gets the reply (an event stream at its first bytes). */
function response(done: (r: Reply) => void) {
  const out: Reply = { status: 200, headers: new Headers(), body: null };
  let stream: ReadableStreamDefaultController<Uint8Array> | null = null;
  const bytes = (v: unknown) => (typeof v === "string" ? new TextEncoder().encode(v) : (v as Uint8Array));
  const res = {
    writeHead(status: number, headers: Record<string, string | string[]> = {}) {
      out.status = status;
      for (const [k, v] of Object.entries(headers)) {
        if (k.toLowerCase() === "set-cookie") session = String(v).includes("agent_teams_session=mock") ? "agent_teams_session=mock; " : "";
        else out.headers.set(k, String(v));
      }
      return res;
    },
    write(v: unknown) {
      if (!stream) {
        out.body = new ReadableStream<Uint8Array>({ start: (c) => void (stream = c) });
        done(out);
      }
      try {
        stream!.enqueue(bytes(v));
      } catch {
        /* the page closed this stream */
      }
    },
    end(v?: unknown) {
      if (v !== undefined && v !== "" && out.status !== 204) out.body = bytes(v) as BodyInit;
      done(out);
    },
  };
  return res;
}

const localPath = (url: string) => {
  const u = new URL(url, "http://demo.local");
  return LOCAL.test(u.pathname) ? u.pathname + u.search : null;
};

function answer(input: Request, path: string): Promise<Response> {
  return new Promise((resolve, reject) => {
    const abort = () => reject(new DOMException("Aborted", "AbortError"));
    if (input.signal.aborted) return abort();
    input.signal.addEventListener("abort", abort);
    void input.arrayBuffer().then((body) => {
      const res = response((r) => resolve(new Response(r.body, { status: r.status, headers: r.headers })));
      return handle(request(input.method, path, input.headers, new Uint8Array(body), input.signal), res);
    }).catch(reject);
  });
}

/** A file under /api as a data: URL: the mock answers those at once. */
function media(path: string): string | null {
  let url: string | null = null;
  const res = response((r) => {
    if (r.status === 200 && r.body) url = `data:${r.headers.get("Content-Type") ?? "application/octet-stream"};base64,${Buffer.from(r.body as Uint8Array).toString("base64")}`;
  });
  void handle(request("GET", path, new Headers(), new Uint8Array()), res);
  return url;
}

const network = window.fetch.bind(window);
window.fetch = (input, init) => {
  const req = new Request(input, init);
  const path = localPath(req.url);
  return path ? answer(req, path) : network(req);
};
window.EventSource = class {
  static CONNECTING = 0;
  static OPEN = 1;
  static CLOSED = 2;
  constructor(url: string) {
    return createFetchEventSource(url);
  }
} as unknown as typeof EventSource;
window.__DESIGN_MEDIA__ = (path) => (localPath(path) ? media(path) : null);
