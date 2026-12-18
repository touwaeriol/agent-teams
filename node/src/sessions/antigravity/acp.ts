// `agy acp --process-per-session` over the official ACP SDK (@agentclientprotocol/sdk, its /unstable
// entry: PromptResponse.usage is an unstable field the stable entry strips). This file only owns the
// process and the connection: spawn (confined), stdio NDJSON, initialize, the client handlers, exit.
// What the session does with agy (sessions, prompts, permissions) is driver.ts.
import { spawn, type ChildProcess } from "node:child_process";
import { createInterface } from "node:readline";
import { Readable, Writable } from "node:stream";
import * as acp from "@agentclientprotocol/sdk/unstable";
import type { Logger } from "../../util/log.js";
import type { Confine } from "../confine.js";
import { trackRuntime } from "../leftovers.js";

export { acp };

export interface AgyAcpHandlers {
  /** session/update notifications, in arrival order (handled synchronously). */
  update(n: acp.SessionNotification): void;
  /** session/request_permission; signal aborts when agy withdraws the request ($/cancel_request) or the connection ends. */
  permission(req: acp.RequestPermissionRequest, signal: AbortSignal): Promise<acp.RequestPermissionResponse>;
  /** agy went away without close(). */
  exited(err: Error): void;
}

export interface AgyAcpOptions {
  /** The agy executable and leading arguments. */
  command: string[];
  env: Record<string, string>;
  cwd: string;
  confine?: Confine;
  log: Logger;
  handlers: AgyAcpHandlers;
  /** How long initialize may take (default 60 s). */
  timeoutMs?: number;
  /** Aborting it while connecting stops agy (the session closed meanwhile). */
  signal?: AbortSignal;
}

/** What starts agy outside a session's driver (a transcript replay). */
export type AgyLaunch = Pick<AgyAcpOptions, "command" | "env" | "confine">;

/** agy's arguments: one ACP server, a worker process per session (user decision #96). */
export const AGY_ACP_ARGS = ["acp", "--process-per-session"];
const STDERR_LINES = 20;
/** How long close() lets agy go on SIGTERM before SIGKILL. */
export const KILL_AFTER_MS = 3_000;

/** A JSON-RPC error code of a failed request, if it is one. */
export function errorCode(err: unknown): number | undefined {
  const c = (err as { code?: unknown } | null)?.code;
  return typeof c === "number" ? c : undefined;
}

/** ACP's "authentication required" (agy answers session/new with it when nobody is logged in). */
export const AUTH_REQUIRED = -32000;

export class AgyAcp {
  private closing = false;
  private readonly stderr: string[] = [];
  /** Settles when agy has exited, with what it said last. */
  private exit!: Promise<Error>;

  private constructor(private readonly child: ChildProcess, private readonly conn: acp.ClientConnection, readonly info: acp.InitializeResponse) {}

  get agent(): acp.ClientContext {
    return this.conn.agent;
  }

  /** The connection is gone (agy's output ended: it is exiting or closed). */
  get disconnected(): boolean {
    return this.conn.signal.aborted;
  }

  /** Spawns agy, connects and initializes; rejects (agy stopped) when any of it fails. */
  static async connect(o: AgyAcpOptions): Promise<AgyAcp> {
    const [bin, ...pre] = o.command;
    const c = (o.confine ?? ((cmd, args) => ({ cmd, args })))(bin!, [...pre, ...AGY_ACP_ARGS]);
    const child = spawn(c.cmd, c.args, { env: o.env, cwd: o.cwd, stdio: ["pipe", "pipe", "pipe"] });
    trackRuntime(child);
    const spawned = new Promise<void>((resolve, reject) => {
      child.once("spawn", resolve);
      child.once("error", reject);
    });
    // A write racing agy's exit fails with EPIPE; the exit reports it.
    child.stdin!.on("error", (err) => o.log.debug({ err: err.message }, "agy stdin"));
    const stream = acp.ndJsonStream(Writable.toWeb(child.stdin!) as WritableStream<Uint8Array>, Readable.toWeb(child.stdout!) as ReadableStream<Uint8Array>);
    const conn = acp.client({ name: "agent-teams-node" })
      .onNotification(acp.methods.client.session.update, ({ params }) => o.handlers.update(params))
      .onRequest(acp.methods.client.session.requestPermission, ({ params, signal }) => o.handlers.permission(params, signal))
      .onRequest("*", ({ method }) => {
        throw acp.RequestError.methodNotFound(method);
      })
      .connect(stream);
    const stop = () => child.kill("SIGTERM");
    o.signal?.addEventListener("abort", stop, { once: true });
    try {
      if (o.signal?.aborted) throw new Error("session closed while agy was starting");
      await spawned;
      const init = await withTimeout(conn.agent.request(acp.methods.agent.initialize, { protocolVersion: acp.PROTOCOL_VERSION, clientCapabilities: {} }), o.timeoutMs ?? 60_000, "agy acp did not answer initialize");
      if (o.signal?.aborted) throw new Error("session closed while agy was starting");
      const self = new AgyAcp(child, conn, init);
      self.watch(o);
      return self;
    } catch (err) {
      conn.close();
      stop();
      throw err;
    } finally {
      o.signal?.removeEventListener("abort", stop);
    }
  }

  private watch(o: AgyAcpOptions): void {
    createInterface({ input: this.child.stderr! }).on("line", (line) => {
      this.stderr.push(line.slice(0, 500));
      if (this.stderr.length > STDERR_LINES) this.stderr.shift();
      o.log.debug({ stderr: line.slice(0, 2000) }, "agy");
    });
    this.exit = new Promise((resolve) => this.child.once("close", (code, signal) => {
      this.conn.close();
      const err = new Error(`agy exited (${code ?? signal})${this.stderr.length ? `: ${this.stderr.at(-1)}` : ""}`);
      resolve(err);
      if (!this.closing) o.handlers.exited(err);
    }));
  }

  /** Ends the connection and agy (its per-session workers go with it): SIGTERM, SIGKILL when it stays; settles once it has exited. */
  close(): Promise<Error> {
    if (this.closing) return this.exit;
    this.closing = true;
    this.conn.close();
    this.child.stdin?.end();
    this.child.kill("SIGTERM");
    const kill = setTimeout(() => this.child.kill("SIGKILL"), KILL_AFTER_MS);
    kill.unref();
    void this.exit.finally(() => clearTimeout(kill));
    return this.exit;
  }
}

export function withTimeout<T>(p: Promise<T>, ms: number, message: string): Promise<T> {
  let timer: NodeJS.Timeout | undefined;
  return Promise.race([p, new Promise<never>((_, reject) => (timer = setTimeout(() => reject(new Error(message)), ms)))]).finally(() => clearTimeout(timer));
}
