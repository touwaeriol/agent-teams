// agy's PreToolUse hook, brought back to the SDK: agy runs a shell command for each tool call with
// its JSON on stdin and reads the decision on stdout. The command POSTs that JSON to a loopback URL
// the SDK answers (canUseTool); any failure exits non-zero, which agy takes as a refusal (fail-closed).
// The URL comes from an AgyHookHost: the SDK's own small server, or one the caller already runs.
import { randomBytes, timingSafeEqual } from "node:crypto";
import { createServer, request, type IncomingMessage, type Server } from "node:http";
import type { AddressInfo } from "node:net";

/** Answers one hook call (agy's JSON in, the hook's JSON out); the signal aborts when agy hangs up. */
export type AgyHookHandler = (payload: Record<string, unknown>, signal: AbortSignal) => Promise<unknown>;

/** Serves hook calls on a loopback URL. url() is called on every agy start and may hand out a new URL. */
export interface AgyHookHost {
  url(handler: AgyHookHandler): string | Promise<string>;
  close?(): void | Promise<void>;
}

const MAX_BODY = 1024 * 1024;

/** The SDK's own hook host: one 127.0.0.1 port, one random path. */
export class LoopbackHookHost implements AgyHookHost {
  private server: Server | null = null;
  private handler: AgyHookHandler | null = null;
  private readonly secret = randomBytes(32).toString("base64url");
  private base = "";

  async url(handler: AgyHookHandler): Promise<string> {
    this.handler = handler;
    if (!this.server) {
      const server = createServer((req, res) => {
        void this.serve(req).then(
          (answer) => res.writeHead(answer === null ? 404 : 200, { "content-type": "application/json" }).end(answer === null ? "" : JSON.stringify(answer)),
          () => res.headersSent || res.writeHead(500).end(),
        );
      });
      server.requestTimeout = 0;
      await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
      this.server = server;
      this.base = `http://127.0.0.1:${(server.address() as AddressInfo).port}/hook/`;
    }
    return this.base + this.secret;
  }

  async close(): Promise<void> {
    const s = this.server;
    this.server = null;
    if (!s) return;
    s.closeAllConnections();
    await new Promise<void>((resolve) => s.close(() => resolve()));
  }

  private async serve(req: IncomingMessage): Promise<unknown> {
    const key = /^\/hook\/([^/?#]+)$/.exec(req.url ?? "")?.[1] ?? "";
    if (req.method !== "POST" || !this.handler || !sameSecret(key, this.secret)) return null;
    const payload = JSON.parse(await readBody(req)) as Record<string, unknown>;
    const ac = new AbortController();
    req.socket.once("close", () => ac.abort());
    return this.handler(payload, ac.signal);
  }
}

function sameSecret(a: string, b: string): boolean {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
}

function readBody(req: IncomingMessage): Promise<string> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    let size = 0;
    req.on("data", (c: Buffer) => {
      size += c.length;
      if (size > MAX_BODY) return req.destroy(new Error("hook body too large"));
      chunks.push(c);
    });
    req.on("end", () => resolve(Buffer.concat(chunks).toString("utf8")));
    req.on("error", reject);
  });
}

/** POSTs stdin to the hook URL and prints the answer (what the hook command runs). */
const HOOK_SCRIPT = `const u=process.argv[1];let b="";process.stdin.on("data",d=>b+=d).on("end",()=>{const r=require("http").request(u,{method:"POST",headers:{"content-type":"application/json"}},s=>{let o="";s.on("data",d=>o+=d).on("end",()=>{if(s.statusCode!==200)process.exit(1);process.stdout.write(o)})});r.on("error",()=>process.exit(1));r.end(b)})`;

/** The default hook command: this node binary with a tiny inline script. */
export function defaultHookCommand(url: string): string {
  return [process.execPath, "-e", HOOK_SCRIPT, url].map(shellQuote).join(" ");
}

function shellQuote(s: string): string {
  return `'${s.replace(/'/g, `'\\''`)}'`;
}

/**
 * The same as a CLI entry point (`<cli> agy-hook <url>` with agy's JSON on stdin): only loopback hook
 * URLs, exit 0 with the answer, 1 on any failure, 2 for a bad URL.
 */
export async function agyHookMain(argv: string[], stdin: string): Promise<{ code: number; out: string }> {
  const url = argv[0];
  if (!url || !/^http:\/\/127\.0\.0\.1:\d+\/hook\//.test(url)) return { code: 2, out: "" };
  try {
    return { code: 0, out: await post(url, stdin) };
  } catch {
    return { code: 1, out: "" };
  }
}

function post(url: string, body: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const req = request(url, { method: "POST", headers: { "content-type": "application/json" } }, (res) => {
      const chunks: Buffer[] = [];
      res.on("data", (c: Buffer) => chunks.push(c));
      res.on("end", () => (res.statusCode === 200 ? resolve(Buffer.concat(chunks).toString("utf8")) : reject(new Error(`HTTP ${res.statusCode}`))));
      res.on("error", reject);
    });
    req.on("error", reject);
    req.end(body);
  });
}
