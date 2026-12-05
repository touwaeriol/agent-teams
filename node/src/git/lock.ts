import { closeSync, mkdirSync, openSync, readdirSync, readFileSync, readlinkSync, rmSync, statSync, writeSync } from "node:fs";
import { dirname, join, sep } from "node:path";
import { sleep } from "../util/async.js";

export class LockTimeout extends Error {
  readonly code = "locked_timeout";
}

/** Fallback for any lock file, including ones whose holder cannot be checked (old format, or created but not yet filled). */
const STALE_MS = 15 * 60_000;
const inProcess = new Map<string, Promise<void>>();

/** Who holds a lock file: pid plus its start time (/proc ticks since boot; absent off Linux), so a reused pid is not taken for the holder. */
interface Holder {
  pid: number;
  start?: string;
}

/** Per-path mutex: in-process queue plus an O_EXCL lock file shared with other processes. */
export async function withLock<T>(path: string, fn: () => Promise<T>, timeoutMs = 5 * 60_000): Promise<T> {
  const prev = inProcess.get(path) ?? Promise.resolve();
  let release!: () => void;
  const mine = new Promise<void>((r) => (release = r));
  inProcess.set(path, prev.then(() => mine));
  await prev;
  try {
    await acquireFile(path, timeoutMs);
    try {
      return await fn();
    } finally {
      rmSync(path, { force: true });
    }
  } finally {
    release();
    if (inProcess.get(path) === mine) inProcess.delete(path);
  }
}

async function acquireFile(path: string, timeoutMs: number): Promise<void> {
  mkdirSync(dirname(path), { recursive: true });
  const deadline = Date.now() + timeoutMs;
  while (!tryCreate(path)) {
    if (Date.now() > deadline) throw new LockTimeout(`timed out waiting for ${path}`);
    await sleep(200);
  }
}

function tryCreate(path: string): boolean {
  let fd: number;
  try {
    fd = openSync(path, "wx", 0o600);
  } catch {
    removeIfStale(path);
    return false;
  }
  try {
    writeSync(fd, JSON.stringify(self()));
  } finally {
    closeSync(fd);
  }
  return true;
}

/** Removes the lock file at once when its holder is gone (a killed daemon's), else past STALE_MS. */
export function removeIfStale(path: string): void {
  try {
    const text = readFileSync(path, "utf8");
    const holder = parseHolder(text);
    const stale = (holder !== undefined && !alive(holder)) || Date.now() - statSync(path).mtimeMs > STALE_MS;
    // Re-read so a lock another process just took over is not removed.
    if (stale && readFileSync(path, "utf8") === text) rmSync(path, { force: true });
  } catch {
    // vanished in between
  }
}

function parseHolder(text: string): Holder | undefined {
  try {
    const h = JSON.parse(text) as Partial<Holder>;
    return Number.isInteger(h.pid) && h.pid! > 0 ? { pid: h.pid!, start: typeof h.start === "string" ? h.start : undefined } : undefined;
  } catch {
    return undefined;
  }
}

function self(): Holder {
  const start = procStart(process.pid);
  return start ? { pid: process.pid, start } : { pid: process.pid };
}

function alive(h: Holder): boolean {
  try {
    process.kill(h.pid, 0);
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code !== "EPERM") return false;
  }
  return h.start === undefined || procStart(h.pid) === h.start;
}

/** Field 22 of /proc/<pid>/stat (start time); the command name in field 2 may hold spaces, so count after its ")". */
function procStart(pid: number): string | undefined {
  try {
    const stat = readFileSync(`/proc/${pid}/stat`, "utf8");
    return stat.slice(stat.lastIndexOf(")") + 2).split(" ")[19];
  } catch {
    return undefined;
  }
}

/** When this daemon process started: git locks older than that were left by an earlier instance. */
const BOOTED_MS = Date.now() - process.uptime() * 1000;

/**
 * Removes git's own lock files (index.lock, HEAD.lock, ref locks…) in the git dirs of the given
 * daemon-managed repositories when a killed earlier daemon left them: only locks older than this
 * process, and only while no git process runs there. Without /proc nothing is removed.
 */
export function clearStaleGitLocks(repos: string[], bootedMs = BOOTED_MS): void {
  const dirs = repos.flatMap(gitDirs);
  if (!dirs.length || gitRunningIn(repos)) return;
  for (const file of dirs.flatMap(lockFiles)) {
    try {
      if (statSync(file).mtimeMs < bootedMs) rmSync(file, { force: true });
    } catch {
      // vanished in between
    }
  }
}

/** A repository's own git dir: .git (a directory, or a worktree's "gitdir:" file), or the repository itself when bare. */
function gitDirs(repo: string): string[] {
  const dotGit = join(repo, ".git");
  try {
    if (statSync(dotGit).isDirectory()) return [dotGit];
    const m = /^gitdir: (.+)$/m.exec(readFileSync(dotGit, "utf8"));
    return m ? [m[1]!.trim()] : [];
  } catch {
    return isDir(join(repo, "refs")) ? [repo] : [];
  }
}

/** *.lock at the git dir's top, in its worktrees/<name>/, and anywhere under refs/. */
function lockFiles(gitDir: string): string[] {
  const top = (dir: string) => entries(dir).filter((e) => e.isFile() && e.name.endsWith(".lock")).map((e) => join(dir, e.name));
  const worktrees = entries(join(gitDir, "worktrees")).filter((e) => e.isDirectory()).flatMap((e) => top(join(gitDir, "worktrees", e.name)));
  return [...top(gitDir), ...worktrees, ...refLocks(join(gitDir, "refs"))];
}

function refLocks(dir: string): string[] {
  return entries(dir).flatMap((e) => (e.isDirectory() ? refLocks(join(dir, e.name)) : e.name.endsWith(".lock") ? [join(dir, e.name)] : []));
}

function entries(dir: string) {
  try {
    return readdirSync(dir, { withFileTypes: true });
  } catch {
    return [];
  }
}

function isDir(path: string): boolean {
  try {
    return statSync(path).isDirectory();
  } catch {
    return false;
  }
}

/** A git process whose working directory is inside one of the repositories; true when /proc cannot tell. */
function gitRunningIn(repos: string[]): boolean {
  let pids: string[];
  try {
    pids = readdirSync("/proc").filter((p) => /^\d+$/.test(p));
  } catch {
    return true;
  }
  return pids.some((pid) => isGitIn(pid, repos));
}

function isGitIn(pid: string, repos: string[]): boolean {
  try {
    if (!readFileSync(`/proc/${pid}/comm`, "utf8").startsWith("git")) return false;
    const cwd = readlinkSync(`/proc/${pid}/cwd`);
    return repos.some((r) => cwd === r || cwd.startsWith(r + sep));
  } catch {
    return false;
  }
}
