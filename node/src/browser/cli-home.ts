import { execFile } from "node:child_process";
import { lstatSync, mkdirSync, readdirSync, rmdirSync, rmSync } from "node:fs";
import { join } from "node:path";
import { ensurePrivateDir } from "../ssh/config.js";
import { randomSecret, sha256Hex } from "../util/ids.js";
import type { BrowserCli } from "./install.js";

const CLOSE_TIMEOUT_MS = 5_000;
const PREFIX = "s-";

/**
 * Where a session's agent-browser keeps its unix sockets and state (AGENT_BROWSER_SOCKET_DIR).
 * Under /tmp by its literal name: it is what Codex's workspace-write sandbox lets commands write
 * (~/.agent-browser is not), and short enough for a socket path (about 100 bytes).
 */
export class CliHomes {
  private readonly base: string;

  constructor(dataDir: string, private readonly cli: BrowserCli, tmp = "/tmp") {
    this.base = join(tmp, `at-browser-${process.getuid?.() ?? 0}-${sha256Hex(dataDir).slice(0, 12)}`);
  }

  create(): string {
    mkdirSync(this.base, { recursive: true, mode: 0o700 });
    if (!isOwnDir(this.base)) throw new Error(`${this.base} is not a directory of this user`);
    const dir = join(this.base, PREFIX + randomSecret(6));
    ensurePrivateDir(dir);
    return dir;
  }

  /** Ends the agent-browser processes that live in the directory (they outlast the session's commands), then removes it. */
  async remove(dir: string): Promise<void> {
    if (this.cli.installed && readNames(dir).some((n) => n.endsWith(".sock"))) await this.closeAll(dir);
    rmSync(dir, { recursive: true, force: true });
    if (isOwnDir(this.base) && readNames(this.base).length === 0) rmdirSync(this.base);
  }

  /** Clears what a previous daemon left behind. Anyone can put a link at a name in /tmp: only a real directory of ours is emptied. */
  async clear(): Promise<void> {
    if (!isOwnDir(this.base)) return;
    await Promise.all(readNames(this.base).filter((n) => n.startsWith(PREFIX)).map((n) => this.remove(join(this.base, n))));
  }

  private closeAll(dir: string): Promise<void> {
    const env = { PATH: process.env.PATH ?? "", HOME: dir, AGENT_BROWSER_SOCKET_DIR: dir, AGENT_BROWSER_NO_VERSION_CHECK: "1" };
    return new Promise((resolve) => execFile(this.cli.bin, ["close", "--all"], { env, cwd: dir, timeout: CLOSE_TIMEOUT_MS }, () => resolve()));
  }
}

function isOwnDir(path: string): boolean {
  const st = lstatSync(path, { throwIfNoEntry: false });
  return !!st?.isDirectory() && st.uid === (process.getuid?.() ?? st.uid);
}

function readNames(dir: string): string[] {
  try {
    return readdirSync(dir);
  } catch {
    return [];
  }
}
