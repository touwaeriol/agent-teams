import { spawn, type ChildProcess } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { killLeftovers, trackRuntime } from "../src/sessions/leftovers.js";
import { silentLogger } from "../src/util/log.js";
import { procComm, procStart } from "../src/util/proc.js";

let dir: string;
const children: ChildProcess[] = [];
beforeEach(() => void (dir = mkdtempSync(join(tmpdir(), "at-leftovers-"))));
afterEach(() => {
  for (const c of children.splice(0)) if (c.pid) killPid(c.pid);
  rmSync(dir, { recursive: true, force: true });
});

/** A shell script, or a bare sleep (killing it leaves nothing behind). */
function start(script: string): ChildProcess {
  const c = script === "sleep 300" ? spawn("sleep", ["300"], { stdio: "ignore" }) : spawn("sh", ["-c", script], { stdio: ["ignore", "pipe", "ignore"] });
  children.push(c);
  return c;
}

const record = (entries: Array<{ pid: number; start: string }>) => writeFileSync(join(dir, "runtimes.json"), JSON.stringify(entries));
const ledger = () => JSON.parse(readFileSync(join(dir, "runtimes.json"), "utf8")) as Array<{ pid: number }>;

describe.skipIf(process.platform !== "linux")("leftover runtimes of a killed daemon", () => {
  it("kills a recorded runtime that still runs, with what runs below it", async () => {
    const rt = start("sleep 300 & echo $!; wait");
    const tool = Number(await firstLine(rt));
    await vi.waitFor(() => expect(procComm(tool)).toBe("sleep"), { timeout: 2000 }); // sh prints the pid right after fork, maybe before the child execs sleep
    record([{ pid: rt.pid!, start: procStart(rt.pid!)! }]);
    const killed: unknown[] = [];
    killLeftovers(dir, { info: (o: unknown) => void killed.push(o) } as unknown as typeof silentLogger);
    expect(await gone(rt.pid!)).toBe(true);
    expect(await gone(tool)).toBe(true);
    expect(ledger()).toEqual([]);
    expect(killed).toEqual([{ pid: rt.pid, comm: "sh" }, { pid: tool, comm: "sleep" }]);
  });

  it("leaves a process alone whose pid was reused (another start time)", async () => {
    const other = start("sleep 300");
    await new Promise((r) => other.once("spawn", r));
    record([{ pid: other.pid!, start: "1" }]);
    killLeftovers(dir, silentLogger);
    expect(await gone(other.pid!, 300)).toBe(false);
  });

  it("records a runtime until it exits", async () => {
    killLeftovers(dir, silentLogger);
    const rt = start("sleep 300");
    await new Promise((r) => rt.once("spawn", r));
    trackRuntime(rt);
    expect(ledger()).toEqual([{ pid: rt.pid, start: procStart(rt.pid!) }]);
    rt.kill("SIGKILL");
    await new Promise((r) => rt.once("exit", r));
    expect(ledger()).toEqual([]);
  });
});

function firstLine(c: ChildProcess): Promise<string> {
  return new Promise((r) => c.stdout!.once("data", (d: Buffer) => r(d.toString().trim())));
}

/** Whether pid is gone (or a zombie) within ms. */
async function gone(pid: number, ms = 2000): Promise<boolean> {
  for (const end = Date.now() + ms; Date.now() < end; await new Promise((r) => setTimeout(r, 50))) {
    let state = "";
    try {
      state = readFileSync(`/proc/${pid}/stat`, "utf8").replace(/^.*\) /, "")[0] ?? "";
    } catch {
      return true;
    }
    if (state === "Z") return true;
  }
  return false;
}

function killPid(pid: number): void {
  try {
    process.kill(pid, "SIGKILL");
  } catch {
    // gone
  }
}
