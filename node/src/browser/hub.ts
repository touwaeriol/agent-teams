import { createServer, type IncomingMessage, type Server, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import type { Duplex } from "node:stream";
import { pipeline } from "node:stream/promises";
import { createWebSocketStream, WebSocketServer } from "ws";
import type { BrowserDial, BrowserDialResult } from "../protocol.js";
import { randomSecret } from "../util/ids.js";
import type { Logger } from "../util/log.js";
import { safeEqual } from "../util/secret.js";
import { BrowserApi, MAX_MESSAGE, type BrowserTiming } from "./api.js";
import type { CliHomes } from "./cli-home.js";
import { DialError, dialLoopback } from "./dial.js";
import { DownloadAllowance } from "./downloads.js";
import { BrowserFiles } from "./files.js";
import type { BrowserCli } from "./install.js";
import { relayCdp } from "./relay.js";

export interface BrowserHubOptions {
  /** http(s)://<console> */
  base: string;
  token: string;
  cli: BrowserCli;
  homes: CliHomes;
  send: (type: "browser.dial_result", body: BrowserDialResult) => void;
  /** Loopback ports of the daemon itself: a web page must not reach them through localhost. */
  ownPorts: () => number[];
  log: Logger;
  /** Tests: shorter waits, and a smaller total of downloads per session. */
  timing?: Partial<BrowserTiming>;
  maxDownloads?: number;
}

export interface BrowserSessionInput {
  id: string;
  openGen: number;
  cwd: string;
  denyRead: (path: string) => string | null;
}

/** What a session has while its runtime runs: its key, its files and everything connected. */
class Run {
  readonly api: BrowserApi;
  readonly files: BrowserFiles;
  private readonly over = new AbortController();
  private readonly cuts = new Set<() => void>();

  constructor(o: BrowserHubOptions, s: BrowserSessionInput, allowance: DownloadAllowance) {
    this.api = new BrowserApi({ base: o.base, token: o.token, sessionId: s.id, openGen: s.openGen, signal: this.over.signal, ...(o.timing ? { timing: o.timing } : {}) });
    this.files = new BrowserFiles({ api: this.api, cwd: s.cwd, denyRead: s.denyRead, allowance });
  }

  /** Cuts something when the run ends (at once when it has); returns what forgets it. */
  onEnd(cut: () => void): () => void {
    if (this.over.signal.aborted) cut();
    else this.cuts.add(cut);
    return () => this.cuts.delete(cut);
  }

  end(): void {
    this.over.abort();
    for (const cut of this.cuts) cut();
    this.cuts.clear();
  }
}

/** The local address and agent-browser state outlive a parked runtime: the employee's tab is found again. */
interface BrowserSession {
  secret: string;
  dir: string;
  allowance: DownloadAllowance;
  run: Run | null;
}

/**
 * Employee browsers on the node side (docs/v2/browser.md §5): one loopback port where each session
 * has its own secret path, relayed to the console with a session key only this process knows.
 */
export class BrowserHub {
  private readonly sessions = new Map<string, BrowserSession>();
  private readonly wss = new WebSocketServer({ noServer: true, maxPayload: MAX_MESSAGE, perMessageDeflate: false });
  private readonly removing = new Set<Promise<void>>();
  private server: Server | null = null;
  private port = 0;

  constructor(private readonly o: BrowserHubOptions) {}

  async start(): Promise<void> {
    const server = createServer((req, res) => void this.onRequest(req, res));
    server.on("upgrade", (req, socket, head) => this.onUpgrade(req, socket, head));
    await new Promise<void>((resolve, reject) => {
      server.on("error", reject); // stays: a failed accept later must not end the process
      server.listen(0, "127.0.0.1", resolve);
    });
    this.port = (server.address() as AddressInfo).port;
    this.server = server;
    this.track(this.o.homes.clear());
  }

  async stop(): Promise<void> {
    for (const id of [...this.sessions.keys()]) this.forget(id);
    for (const client of this.wss.clients) client.terminate();
    this.server?.closeAllConnections();
    await new Promise<void>((resolve) => (this.server ? this.server.close(() => resolve()) : resolve()));
    this.server = null;
    await Promise.all(this.removing);
  }

  /** A runtime is being created for the session: a new run; returns the employee's environment. */
  open(input: BrowserSessionInput): Record<string, string> {
    const s = this.sessions.get(input.id) ?? { secret: randomSecret(), dir: this.o.homes.create(), allowance: new DownloadAllowance(this.o.maxDownloads), run: null };
    this.sessions.set(input.id, s);
    s.run?.end();
    s.run = new Run(this.o, input, s.allowance);
    return {
      AGENT_BROWSER_CDP: `ws://127.0.0.1:${this.port}/${s.secret}/devtools/browser/${input.id}`,
      AGENT_BROWSER_SESSION: input.id,
      AGENT_BROWSER_PIN_TAB: "1",
      AGENT_BROWSER_NO_VERSION_CHECK: "1",
      AGENT_BROWSER_SOCKET_DIR: s.dir,
    };
  }

  /** The runtime is gone (parked, crashed, replaced): connections cut, the key dropped. */
  suspend(sessionId: string): void {
    const s = this.sessions.get(sessionId);
    s?.run?.end();
    if (s) s.run = null;
  }

  /** The session ended for good. */
  forget(sessionId: string): void {
    const s = this.sessions.get(sessionId);
    if (!s) return;
    this.suspend(sessionId);
    this.sessions.delete(sessionId);
    this.track(this.o.homes.remove(s.dir));
  }

  private track(p: Promise<void>): void {
    const done = p.catch((err: Error) => this.o.log.warn({ err: err.message }, "agent-browser directory not removed")).finally(() => this.removing.delete(done));
    this.removing.add(done);
  }

  // ---- the local address ----

  private onUpgrade(req: IncomingMessage, socket: Duplex, head: Buffer): void {
    socket.on("error", () => socket.destroy()); // http took its own listener off: a reset would end the process
    const m = this.match(req.url, /^devtools\/browser(\/|$)/);
    if (!m) return void socket.end("HTTP/1.1 404 Not Found\r\nConnection: close\r\nContent-Length: 0\r\n\r\n");
    this.wss.handleUpgrade(req, socket, head, (client) => {
      const run = m.run;
      const dial = () => (run ? run.api.cdp() : Promise.reject(new Error("this session is not running")));
      const cut = relayCdp({ client, dial, files: () => run?.files ?? null, log: this.o.log });
      if (run) client.once("close", run.onEnd(cut));
    });
  }

  /** POST /<secret>/install: agent-browser's path once it is on this node (wrapper.ts). */
  private async onRequest(req: IncomingMessage, res: ServerResponse): Promise<void> {
    if (req.method !== "POST" || !this.match(req.url, /^install$/)) return void res.writeHead(404).end();
    try {
      res.end(await this.o.cli.resolve());
    } catch (err) {
      this.o.log.warn({ err: (err as Error).message }, "agent-browser download failed; retried on next use");
      res.writeHead(503).end(`download failed: ${(err as Error).message}`);
    }
  }

  private match(url: string | undefined, rest: RegExp): BrowserSession | null {
    const [, secret, path] = /^\/([^/?#]+)\/([^?#]*)/.exec(url ?? "") ?? [];
    if (!secret || !rest.test(path!)) return null;
    return [...this.sessions.values()].find((s) => safeEqual(s.secret, secret)) ?? null;
  }

  // ---- localhost pages ----

  /** browser.dial: joins a port of this node to the console's stream; only a failure is answered. */
  async dial(d: BrowserDial): Promise<void> {
    try {
      await this.join(d);
    } catch (err) {
      const e = err as Error;
      this.o.send("browser.dial_result", { stream_id: d.stream_id, session_id: d.session_id, error: e instanceof DialError ? e.code : "failed", message: e.message.slice(0, 500) });
    }
  }

  private async join(d: BrowserDial): Promise<void> {
    const run = this.sessions.get(d.session_id)?.run;
    if (!run) throw new DialError("unknown_session", "no running session with a browser");
    if ([this.port, ...this.o.ownPorts()].includes(d.port)) throw new DialError("refused", "the port belongs to the node daemon");
    const socket = await dialLoopback(d.port);
    const release = run.onEnd(() => socket.destroy());
    socket.once("close", release);
    try {
      const stream = createWebSocketStream(await run.api.stream(d.stream_id));
      stream.on("error", () => undefined); // also after the pipeline let go of it
      void pipeline(socket, stream, socket).catch(() => stream.destroy()); // either side breaking off ends both
    } catch (err) {
      socket.destroy();
      throw err;
    }
  }
}
