import { mkdirSync } from "node:fs";
import { request } from "node:http";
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
export async function agentBrowserMain(argv: string[], env: NodeJS.ProcessEnv, timeoutMs = INSTALL_TIMEOUT_MS): Promise<number> {
  const say = (text: string) => process.stderr.write(`agent-teams: ${text}\n`);
  const fail = (text: string) => (say(text), 127);
  const url = /^ws(:\/\/127\.0\.0\.1:\d+\/[^/]+)\//.exec(env.AGENT_BROWSER_CDP ?? "")?.[1];
  if (!url) return fail("AGENT_BROWSER_CDP is not the address the platform set; run agent-browser with the session's own environment");
  say("installing agent-browser on this node (first use, about 25 MB); if this command times out the download goes on: run the same command again in a minute");
  try {
    const res = await post(`http${url}/install`, timeoutMs);
    if (!res) return fail("agent-browser is still being downloaded; run the same command again in a minute");
    if (res.status !== 200) return fail(`agent-browser cannot be used: ${res.text}. Run the command again to retry`);
    return await runInherited(res.text, argv, env);
  } catch (err) {
    return fail(`agent-browser cannot be used: the node daemon did not answer (${(err as Error).message})`);
  }
}

/** POSTs and waits for the whole answer, null when it takes longer (not fetch: it gives up on its own after 5 minutes). */
function post(url: string, timeoutMs: number): Promise<{ status: number; text: string } | null> {
  return new Promise((resolve, reject) => {
    const req = request(url, { method: "POST" }, (res) => {
      let text = "";
      res.setEncoding("utf8").on("data", (d: string) => (text += d)).on("error", reject);
      res.on("end", () => (clearTimeout(timer), resolve({ status: res.statusCode!, text })));
    });
    const timer = setTimeout(() => (resolve(null), req.destroy()), timeoutMs);
    req.on("error", (err) => (clearTimeout(timer), reject(err))).end();
  });
}
