import type { ChildProcess } from "node:child_process";
import { join } from "node:path";
import { readJsonFile, writeFileAtomic } from "../util/jsonl.js";
import type { Logger } from "../util/log.js";
import { procComm, procStart, procTree } from "../util/proc.js";

/**
 * The runtime processes (Claude CLI, codex app-server, agy) this daemon started, by pid and start
 * time, in <stateDir>/runtimes.json. A killed daemon (SIGKILL, OOM) leaves them running its cut
 * turns; an older launcher does not kill the daemon's process group (launcher.ts killGroup), so the
 * next daemon kills them, with what runs below them, before it resumes anything. A module-level
 * ledger: the three runtimes spawn far apart, and a node runs one daemon.
 */
type Entry = { pid: number; start: string };

let file: string | null = null;
const live = new Map<number, string>();

/** At daemon start: kills the runtimes an earlier daemon of this state dir left, then records this daemon's. */
export function killLeftovers(stateDir: string, log: Logger): void {
  file = join(stateDir, "runtimes.json");
  live.clear();
  for (const e of readJsonFile<Entry[]>(file, [])) {
    if (procStart(e.pid) !== e.start) continue; // gone, or the pid now belongs to another process
    for (const pid of procTree(e.pid)) {
      const comm = procComm(pid);
      if (kill(pid)) log.info({ pid, ...(comm ? { comm } : {}) }, "leftover runtime process killed");
    }
  }
  save();
}

/** Records a runtime process until it exits. */
export function trackRuntime(child: ChildProcess): void {
  const start = child.pid && procStart(child.pid);
  if (!file || !child.pid || !start) return;
  const pid = child.pid;
  live.set(pid, start);
  save();
  child.once("exit", () => {
    if (live.get(pid) === start && live.delete(pid)) save();
  });
}

function save(): void {
  if (file) writeFileAtomic(file, JSON.stringify([...live].map(([pid, start]) => ({ pid, start }))));
}

function kill(pid: number): boolean {
  try {
    process.kill(pid, "SIGKILL");
    return true;
  } catch {
    return false; // gone meanwhile
  }
}
