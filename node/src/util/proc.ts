import { spawn } from "node:child_process";
import { readdirSync, readFileSync } from "node:fs";

/** Field 22 of /proc/<pid>/stat (start time, ticks since boot); the command name in field 2 may hold spaces, so count after its ")". Undefined off Linux or when gone. */
export function procStart(pid: number): string | undefined {
  return statFields(pid)?.[19];
}

/** The command name in /proc/<pid>/comm; undefined off Linux or when gone. */
export function procComm(pid: number): string | undefined {
  try {
    return readFileSync(`/proc/${pid}/comm`, "utf8").trim() || undefined;
  } catch {
    return undefined;
  }
}

/** Process group of pid (field 5 of /proc/<pid>/stat); undefined off Linux or when gone. */
export function procGroup(pid: number): number | undefined {
  const g = statFields(pid)?.[2];
  return g === undefined ? undefined : Number(g);
}

/** pid and the processes below it (by /proc parent links), collected before any is killed. */
export function procTree(pid: number): number[] {
  return treeOf([pid], scan());
}

/**
 * The processes of process group pgid and everything below them, by parent links: a child that
 * left the group (setsid, like the Claude CLI's shell commands) is still below its parent.
 */
export function procGroupTree(pgid: number): number[] {
  const rows = scan();
  return treeOf(rows.filter((r) => r.pgrp === pgid).map((r) => r.pid), rows);
}

interface Row {
  pid: number;
  ppid: number;
  pgrp: number;
}

function scan(): Row[] {
  const rows: Row[] = [];
  for (const name of readdirSync("/proc").filter((n) => /^\d+$/.test(n))) {
    const f = statFields(Number(name));
    if (f) rows.push({ pid: Number(name), ppid: Number(f[1]), pgrp: Number(f[2]) });
  }
  return rows;
}

function treeOf(roots: number[], rows: Row[]): number[] {
  const children = new Map<number, number[]>();
  for (const r of rows) children.set(r.ppid, [...(children.get(r.ppid) ?? []), r.pid]);
  const tree = [...new Set(roots)];
  const seen = new Set(tree);
  for (let i = 0; i < tree.length; i++) {
    for (const c of children.get(tree[i]!) ?? []) {
      if (seen.has(c)) continue;
      seen.add(c);
      tree.push(c);
    }
  }
  return tree;
}

/** The fields of /proc/<pid>/stat after the command name (state first). */
function statFields(pid: number): string[] | undefined {
  try {
    const stat = readFileSync(`/proc/${pid}/stat`, "utf8");
    return stat.slice(stat.lastIndexOf(")") + 2).split(" ");
  } catch {
    return undefined;
  }
}

/** Runs a program in place of this one (same stdio) and returns its exit code; 127 when it cannot start. */
export function runInherited(bin: string, argv: string[], env: NodeJS.ProcessEnv, cwd = process.cwd()): Promise<number> {
  return new Promise((resolve) => {
    const child = spawn(bin, argv, { stdio: "inherit", env, cwd });
    child.on("close", (code) => resolve(code ?? 1));
    child.on("error", () => resolve(127));
  });
}
