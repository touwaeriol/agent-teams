// The daemon with a fake Claude, connected to the console at AT_URL: the server's end-to-end test of the
// employees' browsers starts it (server/internal/engine/browser_e2e_test.go). Prints the working
// directory and the environment of every session that has a browser, one JSON line each.
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { Daemon } from "../../src/daemon.js";
import { unconfined } from "../../src/sessions/confine.js";
import { createLogger } from "../../src/util/log.js";
import { fakeQueryFactory } from "./fake-query.js";

const dir = process.env.AT_DIR!;
const root = join(import.meta.dirname, "..", "..");
const query = fakeQueryFactory({ options: [], prompts: [], closed: 0, interrupts: 0, modes: [] });
mkdirSync(join(dir, "remotes"), { recursive: true });

const daemon = new Daemon({
  url: process.env.AT_URL!, token: process.env.AT_TOKEN!, root: join(dir, "root"), stateDir: join(dir, "state"), configDir: join(dir, "config"),
  platformDir: join(dir, "platform"), runtimeDir: join(dir, "run"), installDir: join(dir, "install"),
  maxActive: 4, passEnv: ["ANTHROPIC_API_KEY"], gitBaseUrl: `file://${join(dir, "remotes")}`, claudeConfigDir: join(dir, "claude"), codexHome: join(dir, "codex"),
  nodeCmd: [process.execPath, join(root, "node_modules", "tsx", "dist", "cli.mjs"), join(root, "src", "cli.ts")], log: createLogger(process.env.AT_LOG ?? "error"),
  sshBaseDir: join(dir, "ssh"), sshTmpDir: join(dir, "tmp"), browserTmpDir: "/tmp", probeRuntimes: false, runtimeMonitor: { intervalMs: 0 }, isolation: "none", confine: unconfined,
  ...(process.env.AT_E2E_TOOLS ? { toolsDir: process.env.AT_E2E_TOOLS } : {}),
  queryFn: (params) => {
    if (params.options.env?.AGENT_BROWSER_CDP) console.log(JSON.stringify({ cwd: params.options.cwd, env: params.options.env }));
    return query({ ...params, options: { ...params.options, tools: [] } }); // the fake knows no presets
  },
});
await daemon.start();
process.on("SIGTERM", () => void daemon.stop().then(() => process.exit(0)));
