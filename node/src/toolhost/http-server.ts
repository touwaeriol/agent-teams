import { createServer, type IncomingMessage, type Server as HttpServer, type ServerResponse } from "node:http";
import type { AddressInfo } from "node:net";
import { timingSafeEqual } from "node:crypto";
import { Server } from "@modelcontextprotocol/sdk/server/index.js";
import { StreamableHTTPServerTransport } from "@modelcontextprotocol/sdk/server/streamableHttp.js";
import { CallToolRequestSchema, ListToolsRequestSchema } from "@modelcontextprotocol/sdk/types.js";
import type { PlatformToolSpec } from "../protocol.js";
import { randomSecret } from "../util/ids.js";
import type { Logger } from "../util/log.js";
import type { ToolInvoker } from "./sdk-server.js";

/** Answers one hook call of the session's runtime (agy's PreToolUse hook); aborted when the caller hangs up. */
export type HookHandler = (payload: Record<string, unknown>, signal: AbortSignal) => Promise<unknown>;

interface Route {
  secret: string;
  tools: PlatformToolSpec[];
  invoke: ToolInvoker;
  hook?: HookHandler;
}

const MAX_HOOK_BODY = 1024 * 1024;

/**
 * Loopback streamable-HTTP MCP server for Codex and Antigravity sessions (architecture.md §6.3).
 * Only listens on 127.0.0.1; each session is served at /mcp/<session_id>/<random secret>,
 * and every rotate() (thread/start, thread/resume, agy start) invalidates the previous path.
 * A session may also take hook calls (JSON in, JSON out) at /hook/<session_id>/<same secret>.
 */
export class LoopbackToolHost {
  private server: HttpServer | null = null;
  private port = 0;
  private readonly routes = new Map<string, Route>();

  constructor(private readonly log: Logger) {}

  async start(): Promise<void> {
    if (this.server) return;
    const server = createServer((req, res) => void this.onRequest(req, res));
    server.requestTimeout = 0;
    server.headersTimeout = 60_000;
    await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
    this.port = (server.address() as AddressInfo).port;
    this.server = server;
  }

  async stop(): Promise<void> {
    const s = this.server;
    this.server = null;
    if (!s) return;
    s.closeAllConnections();
    await new Promise<void>((resolve) => s.close(() => resolve()));
  }

  /** Registers (or re-keys) a session and returns its new URL. */
  rotate(sessionId: string, tools: PlatformToolSpec[], invoke: ToolInvoker): string {
    const secret = randomSecret();
    this.routes.set(sessionId, { secret, tools, invoke });
    return `http://127.0.0.1:${this.port}/mcp/${encodeURIComponent(sessionId)}/${secret}`;
  }

  /** Lets the session (registered with rotate) take hook calls; returns their URL, null when it is not registered. */
  setHook(sessionId: string, hook: HookHandler): string | null {
    const route = this.routes.get(sessionId);
    if (!route) return null;
    route.hook = hook;
    return `http://127.0.0.1:${this.port}/hook/${encodeURIComponent(sessionId)}/${route.secret}`;
  }

  remove(sessionId: string): void {
    this.routes.delete(sessionId);
  }

  private async onRequest(req: IncomingMessage, res: ServerResponse): Promise<void> {
    const m = this.match(req.url ?? "");
    if (!m) return void res.writeHead(404).end();
    try {
      if (m.kind === "mcp") await this.serve(m.route, req, res);
      else await this.serveHook(m.route, req, res);
    } catch (err) {
      this.log.warn({ err: (err as Error).message, kind: m.kind }, "loopback request failed");
      if (!res.headersSent) res.writeHead(500).end();
    }
  }

  private match(url: string): { kind: "mcp" | "hook"; route: Route } | null {
    const m = /^\/(mcp|hook)\/([^/]+)\/([^/?#]+)/.exec(url);
    if (!m) return null;
    const route = this.routes.get(decodeURIComponent(m[2]!));
    if (!route || !safeEqual(route.secret, m[3]!)) return null;
    return { kind: m[1] as "mcp" | "hook", route };
  }

  private async serveHook(route: Route, req: IncomingMessage, res: ServerResponse): Promise<void> {
    if (!route.hook || req.method !== "POST") return void res.writeHead(404).end();
    const payload = await readJson(req);
    if (!payload) return void res.writeHead(400).end();
    const ac = new AbortController();
    res.on("close", () => ac.abort());
    const answer = await route.hook(payload, ac.signal);
    if (!res.writableEnded) res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify(answer));
  }

  private async serve(route: Route, req: IncomingMessage, res: ServerResponse): Promise<void> {
    const server = buildMcpServer(route);
    const transport = new StreamableHTTPServerTransport({ sessionIdGenerator: undefined });
    res.on("close", () => {
      void transport.close();
      void server.close();
    });
    await server.connect(transport);
    await transport.handleRequest(req, res);
  }
}

function buildMcpServer(route: Route): Server {
  const server = new Server({ name: "platform", version: "2.0.0" }, { capabilities: { tools: {} } });
  server.setRequestHandler(ListToolsRequestSchema, async () => ({
    tools: route.tools.map((t) => ({ name: t.name, description: t.description, inputSchema: t.input_schema as { type: "object" } })),
  }));
  server.setRequestHandler(CallToolRequestSchema, async (req) => {
    const known = route.tools.some((t) => t.name === req.params.name);
    if (!known) return { content: [{ type: "text", text: `unknown tool ${req.params.name}` }], isError: true };
    return route.invoke(req.params.name, (req.params.arguments ?? {}) as Record<string, unknown>);
  });
  return server;
}

async function readJson(req: IncomingMessage): Promise<Record<string, unknown> | null> {
  let size = 0;
  const chunks: Buffer[] = [];
  for await (const c of req) {
    size += (c as Buffer).length;
    if (size > MAX_HOOK_BODY) return null;
    chunks.push(c as Buffer);
  }
  try {
    const v = JSON.parse(Buffer.concat(chunks).toString("utf8")) as unknown;
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

function safeEqual(a: string, b: string): boolean {
  const x = Buffer.from(a);
  const y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
}
