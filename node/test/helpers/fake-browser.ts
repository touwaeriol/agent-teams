import { createServer, type IncomingMessage, type Server, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import type { Duplex } from "node:stream";
import { WebSocketServer, type WebSocket } from "ws";

export interface Refusal {
  status: number;
  body: string;
}

/** The console's /nodes/browser/* (docs/v2/browser.md §5) for tests: hands out keys, takes files, records what arrives. */
export class FakeBrowserPlatform {
  /** POST …/keys as seen, and the keys still good. */
  readonly keyAsks: Array<{ auth?: string; session?: string; gen?: string }> = [];
  readonly keys = new Set<string>();
  keyTtlMs = 10 * 60_000;
  readonly uploads: Array<{ name: string; body: Buffer }> = [];
  readonly downloads = new Map<string, Buffer>();
  readonly downloadHits: string[] = [];
  /** Runs before a file request is answered (delays, counting). */
  beforeFile: () => Promise<void> = async () => undefined;
  readonly cdp: WebSocket[] = [];
  readonly streams: string[] = [];
  /** Answers a CDP command (default: echo the frame back). */
  onCdp: (ws: WebSocket, raw: Buffer) => void = (ws, raw) => ws.send(raw, { binary: false });
  onCdpOpen: (ws: WebSocket) => void = () => undefined;
  onStream: (ws: WebSocket, id: string) => void = () => undefined;
  refuse: { keys?: Refusal; cdp?: Refusal; streams?: Refusal; files?: Refusal } = {};
  private n = 0;
  private server: Server | null = null;
  private readonly wss = new WebSocketServer({ noServer: true, maxPayload: 64 * 1024 * 1024, perMessageDeflate: false });

  constructor(private readonly token = "test-token") {}

  async start(): Promise<string> {
    this.server = createServer((req, res) => void this.request(req, res));
    this.server.on("upgrade", (req, socket, head) => this.upgrade(req, socket, head));
    await new Promise<void>((r) => this.server!.listen(0, "127.0.0.1", r));
    return `http://127.0.0.1:${(this.server.address() as AddressInfo).port}`;
  }

  async stop(): Promise<void> {
    for (const c of this.wss.clients) c.terminate();
    this.server?.closeAllConnections();
    await new Promise<void>((r) => (this.server ? this.server.close(() => r()) : r()));
  }

  async request(req: IncomingMessage, res: ServerResponse): Promise<void> {
    const url = new URL(req.url ?? "", "http://x");
    if (url.pathname === "/nodes/browser/keys") return this.giveKey(req, res);
    const refused = this.unauthorized(req) ?? this.refuse.files;
    const chunks: Buffer[] = [];
    for await (const c of req) chunks.push(c as Buffer);
    if (refused) return void res.writeHead(refused.status).end(refused.body);
    await this.beforeFile();
    if (req.method === "POST") {
      this.uploads.push({ name: url.searchParams.get("name") ?? "", body: Buffer.concat(chunks) });
      return void res.end(JSON.stringify({ path: this.storeUpload(this.uploads.length) }));
    }
    const guid = url.pathname.split("/").pop()!;
    this.downloadHits.push(guid);
    const data = this.downloads.get(guid);
    if (!data) return void res.writeHead(404).end(JSON.stringify({ code: "not_found", detail: "no such file" }));
    res.end(data);
  }

  /** The browser-side path of the n-th upload (the end-to-end test puts a real file there). */
  storeUpload: (n: number) => string = (n) => `/files/${n}/x`;

  private giveKey(req: IncomingMessage, res: ServerResponse): void {
    this.keyAsks.push({ auth: req.headers.authorization, session: req.headers["x-at-session"] as string, gen: req.headers["x-at-open-gen"] as string });
    const refused = this.refuse.keys ?? (req.headers.authorization === `Bearer ${this.token}` ? null : { status: 401, body: "bad token" });
    if (refused) return void res.writeHead(refused.status).end(refused.body);
    const key = `key-${++this.n}`;
    this.keys.add(key);
    res.end(JSON.stringify({ key, expires_at: new Date(Date.now() + this.keyTtlMs).toISOString() }));
  }

  private unauthorized(req: IncomingMessage): Refusal | null {
    return this.keys.has((req.headers.authorization ?? "").replace(/^Bearer /, "")) ? null : { status: 401, body: "bad key" };
  }

  upgrade(req: IncomingMessage, socket: Duplex, head: Buffer): void {
    const [, kind, id] = /^\/nodes\/browser\/(cdp|streams)\/?(.*)$/.exec(req.url ?? "") ?? [];
    const refused = this.unauthorized(req) ?? this.refuse[kind as "cdp" | "streams"];
    if (refused) return void socket.end(`HTTP/1.1 ${refused.status} No\r\nContent-Length: ${Buffer.byteLength(refused.body)}\r\nConnection: close\r\n\r\n${refused.body}`);
    this.wss.handleUpgrade(req, socket, head, (ws) => {
      if (kind === "streams") {
        this.streams.push(id!);
        return this.onStream(ws, id!);
      }
      this.cdp.push(ws);
      ws.on("message", (raw: Buffer) => this.onCdp(ws, raw));
      this.onCdpOpen(ws);
    });
  }
}
