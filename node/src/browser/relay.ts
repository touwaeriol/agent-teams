import { WebSocket } from "ws";
import type { Logger } from "../util/log.js";
import type { BrowserFiles } from "./files.js";

/** A direction that holds more than this many bytes stops reading until some went out. */
const HIGH_WATER = 8 * 1024 * 1024;
/** A refused client gets the reason as the answer to its first command; it is cut off after this. */
const REFUSED_LINGER_MS = 2_000;

interface CdpMessage {
  id?: number;
  sessionId?: string;
  method?: string;
  params?: Record<string, unknown>;
}

export interface RelayOptions {
  /** The employee's connection (agent-browser or another CDP client). */
  client: WebSocket;
  /** Opens the console's side, handed over paused. */
  dial: () => Promise<WebSocket>;
  files: () => BrowserFiles | null;
  log: Logger;
}

/**
 * Carries CDP between a client on this node and the console, message by message and in order, with
 * the files a message names moved along (browser.md §8, rules 6 and 7). Either side closing closes
 * the other; the client connects again by itself. Returns what cuts the relay.
 */
export function relayCdp(o: RelayOptions): () => void {
  const { client, log } = o;
  let upstream: WebSocket | null = null;
  let ended = false;
  const cut = () => {
    ended = true;
    client.terminate();
    upstream?.terminate();
  };
  const opening = o.dial().then((ws) => {
    upstream = ws;
    if (ended) return void ws.terminate();
    pump(ws, (raw) => fromBrowser(raw, client, o.files(), log), cut);
    ws.on("close", (code, reason) => closeLike(client, code, reason));
    ws.resume();
  });
  opening.catch((err: Error) => {
    log.info({ err: err.message }, "browser connection refused");
    setTimeout(() => closeLike(client, 1011, Buffer.from("no browser")), REFUSED_LINGER_MS).unref();
  });
  pump(client, async (raw) => {
    // Only a CDP error reaches the employee: agent-browser drops an HTTP refusal's body and a close reason.
    const refused = await opening.then(() => null, (err: Error) => err);
    if (refused) return send(client, answerError(parse(raw), refused.message));
    const out = await toBrowser(raw, o.files());
    return "error" in out ? send(client, out.error) : send(upstream!, out.data);
  }, cut);
  client.on("error", (err) => log.debug({ err: err.message }, "browser client connection failed"));
  client.on("close", () => {
    ended = true;
    if (upstream) closeLike(upstream, 1000, Buffer.alloc(0));
  });
  return cut;
}

/** Handles a socket's messages one after another; the socket stops reading while HIGH_WATER bytes wait. */
function pump(from: WebSocket, handle: (raw: Buffer) => Promise<void>, fail: () => void): void {
  let waiting = 0;
  let tail = Promise.resolve();
  from.on("message", (raw: Buffer) => {
    waiting += raw.length;
    if (waiting > HIGH_WATER) from.pause();
    tail = tail.then(() => handle(raw)).catch(fail).finally(() => {
      waiting -= raw.length;
      if (from.isPaused && waiting <= HIGH_WATER) from.resume();
    });
  });
}

/** Sends one text message; resolves once it left the process, which is what slows a fast sender down. */
function send(ws: WebSocket, data: Buffer | string): Promise<void> {
  return new Promise((resolve, reject) => ws.send(data, { binary: false }, (err) => (err ? reject(err) : resolve())));
}

/** A client's command as it goes to the console: local files of an upload replaced by their copies in the browser. */
async function toBrowser(raw: Buffer, files: BrowserFiles | null): Promise<{ data: Buffer | string } | { error: string }> {
  if (!files || !raw.includes("setFileInputFiles")) return { data: raw };
  const m = parse(raw);
  if (m.method !== "DOM.setFileInputFiles" || !Array.isArray(m.params?.files)) return { data: raw };
  try {
    const paths: string[] = [];
    for (const f of m.params.files) paths.push(await files.send(String(f)));
    return { data: JSON.stringify({ ...m, params: { ...m.params, files: paths } }) };
  } catch (err) {
    return { error: answerError(m, `upload failed: ${(err as Error).message}`) };
  }
}

/** A message from the browser on its way to the client. A finished download is announced once its file is here; nothing else waits for it. */
async function fromBrowser(raw: Buffer, client: WebSocket, files: BrowserFiles | null, log: Logger): Promise<void> {
  const m = files && raw.includes(".download") ? parse(raw) : {};
  const [, event] = /^(?:Browser|Page)\.(downloadWillBegin|downloadProgress)$/.exec(m.method ?? "") ?? [];
  if (!files || !event) return send(client, raw);
  const guid = String(m.params?.guid ?? "");
  if (event === "downloadWillBegin") files.name(guid, String(m.params?.suggestedFilename ?? ""));
  if (event !== "downloadProgress" || m.params?.state !== "completed") return send(client, raw);
  const announce = async () => {
    try {
      const filePath = await files.receive(guid);
      await send(client, JSON.stringify({ ...m, params: { ...m.params, filePath } }));
    } catch (err) {
      const why = `download of ${files.nameOf(guid)} was not saved: ${(err as Error).message}`;
      log.warn({ err: (err as Error).message }, "browser download not saved");
      if (m.sessionId) await send(client, consoleError(m.sessionId, why));
      await send(client, JSON.stringify({ ...m, params: { ...m.params, state: "canceled" } }));
    }
  };
  void announce().catch(() => undefined); // the client left meanwhile
}

/** A line in the page's console: a canceled download has no field for a reason, `agent-browser console` shows this one. */
function consoleError(sessionId: string, text: string): string {
  const params = { type: "error", args: [{ type: "string", value: `agent-teams: ${text}` }], executionContextId: 0, timestamp: Date.now() };
  return JSON.stringify({ method: "Runtime.consoleAPICalled", params, sessionId });
}

function parse(raw: Buffer): CdpMessage {
  try {
    return (JSON.parse(raw.toString("utf8")) ?? {}) as CdpMessage;
  } catch {
    return {};
  }
}

function answerError(m: CdpMessage, message: string): string {
  return JSON.stringify({ id: m.id, ...(m.sessionId ? { sessionId: m.sessionId } : {}), error: { code: -32000, message: `agent-teams: ${message}` } });
}

/** Closes a socket the way its peer went; codes that may not be sent (1005, 1006…) become 1011. */
function closeLike(ws: WebSocket, code: number, reason: Buffer): void {
  const sendable = code === 1000 || code === 1001 || (code >= 1007 && code <= 1014) || (code >= 3000 && code <= 4999);
  if (ws.isPaused) ws.resume(); // a paused socket never sees the answer to its close
  ws.close(sendable ? code : 1011, reason);
}
