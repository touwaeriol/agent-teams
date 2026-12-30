import { request as httpRequest, type IncomingMessage } from "node:http";
import { request as httpsRequest } from "node:https";
import type { Socket } from "node:net";
import type { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";
import { WebSocket } from "ws";
import { proxyAgentFor } from "../link/proxy.js";

/** Renew the session key when less than this is left (docs/v2/browser.md §5). */
const RENEW_MARGIN_MS = 3 * 60_000;
const TIMING = {
  /** The console may hold a connection while the browser starts or waits for a free place. */
  answerMs: 60_000,
  /** Silence allowed in a file transfer: after the last byte of an upload the console still puts it into the browser. */
  transferMs: 5 * 60_000,
  pingMs: 30_000,
};
export type BrowserTiming = typeof TIMING;
/** One CDP message, both ways (server browsers.MaxMessage). */
export const MAX_MESSAGE = 64 * 1024 * 1024;

/** What the console's error codes mean to the employee (browser.md §6); others show their own detail. */
const REASONS: Record<string, string> = {
  browser_unavailable: "the platform has no browser service right now",
  browser_full: "every browser is in use; try again in a minute",
  browser_not_running: "the browser is not running; try again",
};

/** The console said no; the message is for the employee. */
export class Refused extends Error {
  constructor(readonly status: number, message: string) {
    super(message);
  }
}

export interface BrowserApiOptions {
  /** http(s)://<console> */
  base: string;
  token: string;
  sessionId: string;
  openGen: number;
  /** The session stopped running: transfers end. */
  signal: AbortSignal;
  timing?: Partial<BrowserTiming>;
}

/** The console's /nodes/browser/* for one run of a session, with its session key kept in memory only. */
export class BrowserApi {
  private key: { value: string; until: number } | null = null;
  private asking: Promise<string> | null = null;
  private readonly timing: BrowserTiming;

  constructor(private readonly o: BrowserApiOptions) {
    this.timing = { ...TIMING, ...o.timing };
  }

  cdp(): Promise<WebSocket> {
    return this.withKey((key) => this.connect("/cdp", key));
  }

  stream(streamId: string): Promise<WebSocket> {
    return this.withKey((key) => this.connect(`/streams/${encodeURIComponent(streamId)}`, key));
  }

  /** Sends a file; returns its path in the browser's container. body() is called again when the key had to be replaced. */
  async upload(name: string, body: () => Readable): Promise<string> {
    const res = await this.withKey((key) => this.request("POST", `/files?name=${encodeURIComponent(name)}`, bearer(key), this.timing.transferMs, body()));
    const { path } = (await json(res)) as { path?: unknown };
    if (typeof path !== "string" || !path) throw new Error("the platform returned no path for the file");
    return path;
  }

  download(guid: string): Promise<IncomingMessage> {
    return this.withKey((key) => this.request("GET", `/files/${encodeURIComponent(guid)}`, bearer(key), this.timing.transferMs));
  }

  /** Runs one request with the session key; a key the console no longer takes is replaced once. */
  private async withKey<T>(use: (key: string) => Promise<T>): Promise<T> {
    try {
      return await use(await this.currentKey());
    } catch (err) {
      if (!(err instanceof Refused) || err.status !== 401) throw err;
      this.key = null;
      return use(await this.currentKey());
    }
  }

  private currentKey(): Promise<string> {
    if (this.key && this.key.until - RENEW_MARGIN_MS > Date.now()) return Promise.resolve(this.key.value);
    return (this.asking ??= this.askKey().finally(() => (this.asking = null)));
  }

  private async askKey(): Promise<string> {
    const headers = { ...bearer(this.o.token), "X-AT-Session": this.o.sessionId, "X-AT-Open-Gen": String(this.o.openGen) };
    const { key, expires_at } = (await json(await this.request("POST", "/keys", headers, this.timing.answerMs))) as { key?: unknown; expires_at?: unknown };
    const until = Date.parse(String(expires_at));
    if (typeof key !== "string" || !key || Number.isNaN(until)) throw new Error("the platform returned no browser key");
    this.key = { value: key, until };
    return key;
  }

  private request(method: string, path: string, headers: Record<string, string>, timeout: number, body?: Readable): Promise<IncomingMessage> {
    const url = `${this.o.base}/nodes/browser${path}`;
    const start = url.startsWith("https:") ? httpsRequest : httpRequest;
    const req = start(url, { method, headers, agent: proxyAgentFor(url), timeout, signal: this.o.signal });
    return new Promise((resolve, reject) => {
      req.on("timeout", () => req.destroy(new Error("the platform did not answer")));
      req.on("error", reject);
      req.on("response", (res) => {
        res.on("error", () => undefined); // cut off before the caller reads it: reading then fails
        return res.statusCode! < 300 ? resolve(res) : void refusal(res).then(reject);
      });
      if (body) pipeline(body, req).catch(reject);
      else req.end();
    });
  }

  /** Opens a WebSocket and hands it over paused: its first message may come with the handshake, before a listener is there. */
  private connect(path: string, key: string): Promise<WebSocket> {
    const url = `${this.o.base.replace(/^http/, "ws")}/nodes/browser${path}`;
    const ws = new WebSocket(url, { headers: bearer(key), agent: proxyAgentFor(url), maxPayload: MAX_MESSAGE, perMessageDeflate: false, handshakeTimeout: this.timing.answerMs });
    ws.once("upgrade", (res) => keepAlive(ws, res.socket, this.timing.pingMs));
    const abort = () => ws.terminate();
    this.o.signal.addEventListener("abort", abort, { once: true });
    return new Promise<WebSocket>((resolve, reject) => {
      ws.once("open", () => {
        ws.pause();
        resolve(ws);
      });
      ws.once("unexpected-response", (_req, res) => void refusal(res).then(reject));
      ws.on("error", (err) => reject(new Error(`cannot reach the platform's browser: ${err.message}`)));
    }).finally(() => this.o.signal.removeEventListener("abort", abort));
  }
}

/**
 * Pings the console and ends a connection that stayed silent since, so one lost without a word does
 * not swallow commands. Any byte counts: a pong waits behind a big message still on its way.
 */
function keepAlive(ws: WebSocket, socket: Socket, everyMs: number): void {
  let seen = -1;
  const timer = setInterval(() => {
    if (ws.isPaused) return void (seen = -1); // held back for a slow client: nothing is read
    if (socket.bytesRead === seen) return ws.terminate();
    seen = socket.bytesRead;
    ws.ping();
  }, everyMs);
  ws.once("close", () => clearInterval(timer));
}

const bearer = (key: string) => ({ Authorization: `Bearer ${key}` });

/** The console's refusal in words: its error code, else what the body says. */
async function refusal(res: IncomingMessage): Promise<Refused> {
  const text = await readText(res).catch(() => "");
  const { code, detail } = parseError(text);
  const why = REASONS[code] ?? ([detail || text.trim().slice(0, 300), code && `(${code})`].filter(Boolean).join(" ") || "no reason given");
  return new Refused(res.statusCode!, `the platform refused (HTTP ${res.statusCode}): ${why}`);
}

function parseError(text: string): { code: string; detail: string } {
  try {
    const v = JSON.parse(text) as { code?: unknown; detail?: unknown };
    return { code: String(v.code ?? ""), detail: String(v.detail ?? "") };
  } catch {
    return { code: "", detail: "" };
  }
}

async function json(res: IncomingMessage): Promise<unknown> {
  return JSON.parse(await readText(res));
}

async function readText(res: IncomingMessage, max = 64 * 1024): Promise<string> {
  res.setEncoding("utf8");
  let out = "";
  for await (const part of res) if (out.length < max) out += part;
  return out;
}
