// The browser wired into the daemon: every runtime's environment, browser.dial, sessions without one.
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { WebSocket } from "ws";
import type { DaemonOptions } from "../src/daemon.js";
import { claudeOpen, startHarness, type Harness } from "./helpers/daemon.js";

const helper = (name: string) => [process.execPath, join(import.meta.dirname, "helpers", name)];
const browser = { enabled: true, host_label: "n7f3a" };

let h: Harness | undefined;
const cleanup: Array<() => unknown> = [];
afterEach(async () => {
  const invalid = [...(h?.console.invalid ?? [])];
  await h?.close();
  h = undefined;
  for (const f of cleanup.splice(0)) await f();
  expect(invalid).toEqual([]);
});

const tool = { name: "complete_task", description: "Finish", blocking: false, input_schema: { type: "object", properties: {} } };
const common = (id: string, runtime: string) => ({
  session_id: id, open_gen: 1, employee: { name: "dev-1", role: "dev", tier: "member", project_id: "p1", thread_no: 3 },
  runtime, cwd: `projects/p1/threads/3/${id}`, resume: null, platform_tools: [tool],
});
const codexOpen = (id: string) => ({
  ...common(id, "codex"), claude: null,
  codex: { model: "gpt-5.5-codex", sandbox: "workspace-write", approval_policy: "never", developer_instructions: "x", config: { sandbox_workspace_write: { network_access: true } } },
});
const agyOpen = (id: string) => ({ ...common(id, "antigravity"), antigravity: { model: "", read_only: false, approval: "ask", system_append: "x" } });

/** A log file the fake runtimes write their calls to, its variable passed on to them. */
function runtimeLog(name: string): { file: string; calls: () => any[] } {
  const file = join(mkdtempSync(join(tmpdir(), "at-bl-")), "log.jsonl");
  process.env[name] = file;
  cleanup.push(() => {
    delete process.env[name];
    rmSync(join(file, ".."), { recursive: true, force: true });
  });
  return { file, calls: () => readFileSync(file, "utf8").trim().split("\n").map((l) => JSON.parse(l)) };
}

async function sessionEnvOf(runtime: "claude" | "codex" | "antigravity", extra: Record<string, unknown>, o: Partial<DaemonOptions> = {}): Promise<Record<string, string>> {
  const fake = { claude: {}, codex: { codexCommand: helper("fake-codex.mjs") }, antigravity: { agyCommand: helper("fake-agy.mjs") } }[runtime];
  const log = runtimeLog(runtime === "codex" ? "FAKE_CODEX_LOG" : "FAKE_AGY_LOG");
  h = await startHarness({ ...fake, ...o, passEnv: ["FAKE_CODEX_LOG", "FAKE_AGY_LOG", ...(o.passEnv ?? [])] });
  const body = { claude: claudeOpen("s_B1"), codex: codexOpen("s_B1"), antigravity: agyOpen("s_B1") }[runtime];
  h.console.command("session.open", { ...body, ...extra });
  await h.console.waitType("session.opened");
  if (runtime === "claude") return h.log.options[0]!.env as Record<string, string>;
  if (runtime === "codex") return log.calls().find((c) => c.method === "thread/start").params.config.shell_environment_policy.set;
  return log.calls().find((c) => c.method === "__start").env;
}

describe("a session with a browser", () => {
  for (const runtime of ["claude", "codex", "antigravity"] as const) {
    it(`gets its environment in ${runtime}, whatever the role's own says`, async () => {
      process.env.NO_PROXY = "corp.example";
      cleanup.push(() => delete process.env.NO_PROXY);
      const env = await sessionEnvOf(runtime, { browser, env: { AGENT_BROWSER_CDP: "ws://elsewhere/", HTTPS_PROXY: "http://u:p@proxy:1" } }, { passEnv: ["NO_PROXY"] });
      expect(env.AGENT_BROWSER_CDP).toMatch(/^ws:\/\/127\.0\.0\.1:\d+\/[\w-]{43}\/devtools\/browser\/s_B1$/);
      expect(env).toMatchObject({
        AGENT_BROWSER_SESSION: "s_B1", AGENT_BROWSER_NO_VERSION_CHECK: "1",
        NO_PROXY: "corp.example,127.0.0.1,localhost", HTTPS_PROXY: "http://u:p@proxy:1",
      });
      expect(existsSync(env.AGENT_BROWSER_SOCKET_DIR!)).toBe(true);
      expect(existsSync(join(env.PATH!.split(":")[0]!, "agent-browser"))).toBe(true);
      expect(JSON.stringify(env)).not.toContain(h!.opts.token);
    });
  }

  it("is relayed until it closes, and answers browser.dial", async () => {
    const env = await sessionEnvOf("claude", { browser });
    expect(h!.console.ofType("hello")[0]!.body.features).toContain("browser");
    const ws = new WebSocket(env.AGENT_BROWSER_CDP!);
    const echo = new Promise<string>((r) => ws.once("message", (d) => r(d.toString())));
    ws.on("open", () => ws.send('{"id":1}'));
    expect(await echo).toBe('{"id":1}');
    expect(h!.console.browser.keyAsks).toEqual([{ auth: "Bearer test-token", session: "s_B1", gen: "1" }]);

    const toolhost = (h!.daemon as unknown as { toolhost: { port: number } }).toolhost.port;
    const dial = (n: number, port: number) => h!.console.unreliable("browser.dial", { stream_id: `bst_${String(n).padStart(16, "0")}`, session_id: "s_B1", port });
    dial(1, toolhost);
    dial(2, Number(new URL(env.AGENT_BROWSER_CDP!).port));
    for (const n of [1, 2]) expect((await h!.console.waitType("browser.dial_result", (b) => b.stream_id.endsWith(`${n}`))).body).toMatchObject({ session_id: "s_B1", error: "refused" });

    const closed = new Promise((r) => ws.once("close", r));
    h!.console.command("session.close", { session_id: "s_B1", reason: "thread_done" });
    await closed;
    await h!.console.waitType("session.closed");
    dial(3, toolhost);
    expect((await h!.console.waitType("browser.dial_result", (b) => b.stream_id.endsWith("3"))).body.error).toBe("unknown_session");
    await expect.poll(() => existsSync(env.AGENT_BROWSER_SOCKET_DIR!)).toBe(false);
  });
});

it("a session that fails to resume leaves no local address or directory", async () => {
  runtimeLog("FAKE_CODEX_LOG");
  h = await startHarness({ codexCommand: helper("fake-codex.mjs"), passEnv: ["FAKE_CODEX_LOG"] });
  h.console.command("session.open", { ...codexOpen("s_R1"), resume: { codex_thread_id: "th_missing" }, browser });
  expect((await h.console.waitType("session.opened")).body.resume_failed).toBe(true);
  const { sessions } = (h.daemon as unknown as { browser: { sessions: Map<string, unknown> } }).browser;
  await expect.poll(() => [sessions.size, existsSync(join(h!.dir, "tmp")) ? readdirSync(join(h!.dir, "tmp")) : []]).toEqual([0, []]);
});

describe("a session without one", () => {
  it("is as before: no variables, no command, no directory, no request", async () => {
    for (const extra of [{}, { browser: { ...browser, enabled: false } }]) {
      const env = await sessionEnvOf("claude", extra);
      expect(Object.keys(env).filter((k) => /AGENT_BROWSER|NO_PROXY/i.test(k))).toEqual([]);
      expect(env.PATH).not.toContain("browser-bin");
      expect(existsSync(join(h!.dir, "tmp"))).toBe(false);
      expect(h!.console.browser.keyAsks).toEqual([]);
      await h!.close();
      h = undefined;
    }
  });

  it("runs as before on a console that does not know browsers", async () => {
    h = await startHarness();
    h.console.welcomeDrop.push("browser");
    await h.restart();
    await h.console.waitFor(() => h!.console.ofType("sessions.report").length >= 2, 5000, "reconnect");
    h.console.command("session.open", claudeOpen("s_B1"));
    await h.console.waitType("session.opened");
    h.console.command("session.close", { session_id: "s_B1", reason: "thread_done" });
    await h.console.waitType("session.closed");
    expect(h.console.browser.keyAsks).toEqual([]);
    expect(h.console.frames.filter((f) => f.type.startsWith("browser."))).toEqual([]);
  });

  it("neither does a Claude session in the Bash sandbox, which could not reach it", async () => {
    const open = claudeOpen("s_B1");
    const env = await sessionEnvOf("claude", { browser, claude: { ...open.claude, sandbox: { enabled: true } } });
    expect(env.AGENT_BROWSER_CDP).toBeUndefined();
  });
});
