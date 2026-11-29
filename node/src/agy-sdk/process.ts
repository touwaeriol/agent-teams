// A child process that speaks newline-delimited JSON: one JSON object per line on stdout, written to
// with write(). It knows nothing of what the messages mean.
import { spawn as nodeSpawn, type ChildProcess, type SpawnOptions } from "node:child_process";
import { EventEmitter } from "node:events";
import { createInterface } from "node:readline";

/** Starts the process (the default is node's spawn); a caller may wrap the command (confinement, containers). */
export type AgySpawn = (command: string, args: string[], options: SpawnOptions) => ChildProcess;

/** The few logger methods the SDK uses (pino and console-like loggers fit). */
export interface AgyLogger {
  debug(obj: object, msg: string): void;
  warn(obj: object, msg: string): void;
}

export const quietLogger: AgyLogger = { debug: () => undefined, warn: () => undefined };

export interface NdjsonExit {
  code: number | null;
  signal: NodeJS.Signals | null;
  /** The last stderr lines (at most STDERR_LINES). */
  stderr: string[];
}

export interface NdjsonEvents {
  message: [Record<string, unknown>];
  stderr: [string];
  exit: [NdjsonExit];
}

export interface NdjsonOptions {
  /** Executable and leading arguments; args are appended. */
  command: string[];
  args: string[];
  env: Record<string, string>;
  cwd?: string;
  spawn?: AgySpawn;
  log: AgyLogger;
  /** Name in log lines. */
  name: string;
}

const STDERR_LINES = 50;

export class NdjsonProcess extends EventEmitter<NdjsonEvents> {
  private child: ChildProcess | null = null;
  private readonly stderr: string[] = [];
  /** Children whose exit was reported ("error" and "close" may both come). */
  private readonly ended = new WeakSet<ChildProcess>();

  constructor(private readonly o: NdjsonOptions) {
    super();
  }

  get running(): boolean {
    return this.child !== null;
  }

  /** Spawns the process; rejects when the executable cannot be started. */
  start(): Promise<void> {
    if (this.child) return Promise.resolve();
    const [bin, ...pre] = this.o.command;
    const child = (this.o.spawn ?? nodeSpawn)(bin!, [...pre, ...this.o.args], { env: this.o.env, cwd: this.o.cwd, stdio: ["pipe", "pipe", "pipe"] });
    this.child = child;
    // A write racing the child's exit fails with EPIPE; the exit event reports it.
    child.stdin?.on("error", (err) => this.o.log.debug({ err: err.message }, `${this.o.name} stdin`));
    createInterface({ input: child.stdout! }).on("line", (line) => this.onLine(line));
    createInterface({ input: child.stderr! }).on("line", (line) => this.onStderr(line));
    // "close", not "exit": the last stdout lines (a result) are read by then.
    child.on("close", (code, signal) => this.onExit(child, code, signal));
    return new Promise((resolve, reject) => {
      child.once("spawn", () => resolve());
      child.once("error", (err) => {
        this.onExit(child, null, null);
        reject(err);
      });
    });
  }

  write(msg: unknown): void {
    this.child?.stdin?.write(JSON.stringify(msg) + "\n");
  }

  /** Closes stdin: a stream-json CLI finishes its turn and exits. */
  endInput(): void {
    this.child?.stdin?.end();
  }

  signal(sig: NodeJS.Signals): void {
    this.child?.kill(sig);
  }

  /** Ends the process (stdin closed, SIGTERM) without waiting for it. */
  stop(): void {
    const child = this.child;
    this.child = null;
    child?.stdin?.end();
    child?.kill("SIGTERM");
  }

  private onLine(line: string): void {
    if (!line.trim()) return;
    try {
      const v = JSON.parse(line) as unknown;
      if (v && typeof v === "object" && !Array.isArray(v)) return void this.emit("message", v as Record<string, unknown>);
    } catch {
      // not JSON: logged below
    }
    this.o.log.debug({ line: line.slice(0, 2000) }, `${this.o.name} stdout (not JSON)`);
  }

  private onStderr(line: string): void {
    this.stderr.push(line.slice(0, 2000));
    if (this.stderr.length > STDERR_LINES) this.stderr.shift();
    this.o.log.debug({ stderr: line.slice(0, 2000) }, this.o.name);
    this.emit("stderr", line);
  }

  private onExit(child: ChildProcess, code: number | null, signal: NodeJS.Signals | null): void {
    if (this.ended.has(child)) return;
    this.ended.add(child);
    if (this.child === child) this.child = null;
    this.emit("exit", { code, signal, stderr: [...this.stderr] });
  }
}
