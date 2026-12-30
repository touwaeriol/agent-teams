import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { shellQuote, writeExec } from "../git/platform.js";
import { runInherited } from "../util/proc.js";
import type { BrowserCli } from "./install.js";

const INSTALL_TIMEOUT_MS = 11 * 60_000;

/**
 * Writes the `agent-browser` employees run: the downloaded program once it is there, else this
 * daemon's `agent-browser` subcommand, which has it downloaded first. In a directory of its own,
 * so only sessions with a browser have it on PATH.
 */
export function installBrowserWrapper(platformDir: string, nodeCmd: string[], cli: BrowserCli): string {
  const dir = join(platformDir, "browser-bin");
  const bin = shellQuote(cli.bin);
  mkdirSync(dir, { recursive: true, mode: 0o755 });
  writeExec(join(dir, "agent-browser"), `#!/bin/sh\n[ -x ${bin} ] && exec ${bin} "$@"\nexec ${nodeCmd.map(shellQuote).join(" ")} agent-browser "$@"\n`);
  return dir;
}

/** `agent-teams-node agent-browser …`: the first use on this node. The daemon downloads (a sandboxed command could not write the tools directory). */
export async function agentBrowserMain(argv: string[], env: NodeJS.ProcessEnv): Promise<number> {
  const say = (text: string) => process.stderr.write(`agent-teams: ${text}\n`);
  const fail = (text: string) => (say(text), 127);
  const url = /^ws(:\/\/127\.0\.0\.1:\d+\/[^/]+)\//.exec(env.AGENT_BROWSER_CDP ?? "")?.[1];
  if (!url) return fail("AGENT_BROWSER_CDP is not the address the platform set; run agent-browser with the session's own environment");
  say("installing agent-browser on this node (first use, about 25 MB); if this command times out, run it again");
  try {
    const res = await fetch(`http${url}/install`, { method: "POST", signal: AbortSignal.timeout(INSTALL_TIMEOUT_MS) });
    const text = await res.text();
    if (!res.ok) return fail(`agent-browser cannot be used: ${text}`);
    return await runInherited(text, argv, env);
  } catch (err) {
    return fail(`agent-browser cannot be used: the node daemon did not answer (${(err as Error).message})`);
  }
}
