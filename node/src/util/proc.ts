import { readdirSync, readFileSync } from "node:fs";

/** Field 22 of /proc/<pid>/stat (start time, ticks since boot); the command name in field 2 may hold spaces, so count after its ")". Undefined off Linux or when gone. */
export function procStart(pid: number): string | undefined {
  return statFields(pid)?.[19];
}

/** pid and the processes below it (by /proc parent links), collected before any is killed. */
export function procTree(pid: number): number[] {
  const children = new Map<number, number[]>();
  for (const name of readdirSync("/proc").filter((n) => /^\d+$/.test(n))) {
    const ppid = Number(statFields(Number(name))?.[1]);
    if (ppid) children.set(ppid, [...(children.get(ppid) ?? []), Number(name)]);
  }
  const tree = [pid];
  for (let i = 0; i < tree.length; i++) tree.push(...(children.get(tree[i]!) ?? []));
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
