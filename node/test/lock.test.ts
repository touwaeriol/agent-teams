import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { clearStaleGitLocks, removeIfStale, withLock } from "../src/git/lock.js";

let dir: string;
beforeEach(() => (dir = mkdtempSync(join(tmpdir(), "lock-"))));
afterEach(() => rmSync(dir, { recursive: true, force: true }));

/** A pid that has exited (a short-lived child, reaped). */
function deadPid(): number {
  return Number(execFileSync(process.execPath, ["-e", "process.stdout.write(String(process.pid))"], { encoding: "utf8" }));
}

const old = (path: string) => utimesSync(path, new Date(Date.now() - 60 * 60_000), new Date(Date.now() - 60 * 60_000));

describe("lock file holder", () => {
  it("records pid and start time, removed on release", async () => {
    const path = join(dir, "a.lock");
    await withLock(path, async () => {
      const h = JSON.parse(readFileSync(path, "utf8"));
      expect(h.pid).toBe(process.pid);
      if (process.platform === "linux") expect(h.start).toMatch(/^\d+$/);
    });
    expect(existsSync(path)).toBe(false);
  });

  it("takes over at once a lock whose holder is dead", async () => {
    const path = join(dir, "a.lock");
    writeFileSync(path, JSON.stringify({ pid: deadPid() }));
    expect(await withLock(path, async () => "ran", 1_000)).toBe("ran");
  });

  it("takes over a lock whose pid was reused by another process", async () => {
    const path = join(dir, "a.lock");
    writeFileSync(path, JSON.stringify({ pid: process.pid, start: "1" }));
    removeIfStale(path);
    expect(existsSync(path)).toBe(process.platform !== "linux");
  });

  it("keeps a lock a live process holds", async () => {
    const child = spawn(process.execPath, ["-e", "setTimeout(() => {}, 30000)"]);
    try {
      const path = join(dir, "a.lock");
      writeFileSync(path, JSON.stringify({ pid: child.pid }));
      removeIfStale(path);
      expect(existsSync(path)).toBe(true);
      await expect(withLock(path, async () => "ran", 500)).rejects.toThrow(/timed out/);
    } finally {
      child.kill();
    }
  });

  it("old format (empty file): kept while fresh, removed past the stale age", () => {
    const path = join(dir, "a.lock");
    writeFileSync(path, "");
    removeIfStale(path);
    expect(existsSync(path)).toBe(true);
    old(path);
    removeIfStale(path);
    expect(existsSync(path)).toBe(false);
  });
});

describe("clearStaleGitLocks", () => {
  function repo(): string {
    const r = join(dir, "repo");
    execFileSync("git", ["init", "-q", r]);
    return r;
  }

  it.runIf(process.platform === "linux")("removes git locks older than the daemon, keeps newer ones and other files", () => {
    const r = repo();
    const gd = join(r, ".git");
    mkdirSync(join(gd, "refs", "heads", "thread"), { recursive: true });
    mkdirSync(join(gd, "worktrees", "w1"), { recursive: true });
    const stale = [join(gd, "index.lock"), join(gd, "refs", "heads", "thread", "x.lock"), join(gd, "worktrees", "w1", "index.lock")];
    for (const f of stale) writeFileSync(f, "");
    for (const f of stale) old(f);
    const fresh = join(gd, "HEAD.lock");
    writeFileSync(fresh, "");
    clearStaleGitLocks([r], Date.now() - 60_000);
    for (const f of stale) expect(existsSync(f)).toBe(false);
    expect(existsSync(fresh)).toBe(true);
    expect(existsSync(join(gd, "HEAD"))).toBe(true);
  });

  it.runIf(process.platform === "linux")("follows a worktree's gitdir file and a bare repository", () => {
    const r = repo();
    const wtGit = join(dir, "elsewhere");
    mkdirSync(wtGit);
    const wt = join(dir, "wt");
    mkdirSync(wt);
    writeFileSync(join(wt, ".git"), `gitdir: ${wtGit}\n`);
    const bare = join(dir, "bare.git");
    execFileSync("git", ["init", "-q", "--bare", bare]);
    const locks = [join(wtGit, "index.lock"), join(bare, "shallow.lock")];
    for (const f of locks) writeFileSync(f, "");
    for (const f of locks) old(f);
    clearStaleGitLocks([r, wt, bare, join(dir, "missing")], Date.now() - 60_000);
    for (const f of locks) expect(existsSync(f)).toBe(false);
  });

  it.runIf(process.platform === "linux")("leaves locks alone while a git process runs in the repository", async () => {
    const r = repo();
    const lock = join(r, ".git", "index.lock");
    writeFileSync(lock, "");
    old(lock);
    // git cat-file --batch waits on stdin: a live git process whose cwd is the repository.
    const child = spawn("git", ["cat-file", "--batch"], { cwd: r });
    try {
      await new Promise((ok) => child.once("spawn", ok));
      clearStaleGitLocks([r], Date.now() - 60_000);
      expect(existsSync(lock)).toBe(true);
    } finally {
      child.kill();
    }
  });
});
