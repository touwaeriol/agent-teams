// The bundled Codex CLI with a mock model and an empty CODEX_HOME (no login, no network): the two
// things that kept employees from agent-browser there, `bash -lc` and the workspace-write sandbox.
import { existsSync, mkdirSync, writeFileSync } from "node:fs";
import { createServer, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import { zstdDecompressSync } from "node:zlib";
import { afterEach, describe, expect, it } from "vitest";
import { startHarness, type Harness } from "./helpers/daemon.js";

let h: Harness | undefined;
const cleanup: Array<() => unknown> = [];
afterEach(async () => {
  await h?.close();
  h = undefined;
  for (const f of cleanup.splice(0)) await f();
});

const codexOpen = (id: string, sandbox: string) => ({
  session_id: id, open_gen: 1, employee: { name: "dev-1", role: "dev", tier: "member", project_id: "p1", thread_no: 3 },
  runtime: "codex", cwd: `projects/p1/threads/3/${id}`, resume: null, claude: null, platform_tools: [],
  codex: { model: "gpt-5.5-codex", sandbox, approval_policy: "never", developer_instructions: "x", config: { sandbox_workspace_write: { network_access: true } } },
  browser: { enabled: true, host_label: "n7f3a" },
});

describe.skipIf(process.platform !== "linux" || !existsSync("/bin/bash"))("the real Codex", () => {
  /** A model that runs one command and then says ok; resolves with the command's output. */
  async function mockModel(cmd: string): Promise<{ url: string; output: Promise<string> }> {
    let got!: (s: string) => void;
    const output = new Promise<string>((r) => (got = r));
    const server: Server = createServer(async (req, res) => {
      const chunks: Buffer[] = [];
      for await (const c of req) chunks.push(c as Buffer);
      if (!req.url!.includes("/responses")) return void res.writeHead(404).end("{}");
      const raw = Buffer.concat(chunks);
      const body = JSON.parse((req.headers["content-encoding"] === "zstd" ? zstdDecompressSync(raw) : raw).toString()) as { input: Array<{ type: string; output?: unknown }> };
      const result = body.input.find((i) => i.type === "function_call_output");
      if (result) got(JSON.stringify(result.output));
      const item = result
        ? { type: "message", id: "m1", role: "assistant", status: "completed", content: [{ type: "output_text", text: "ok", annotations: [] }] }
        : { type: "function_call", id: "f1", call_id: "c1", name: "exec_command", arguments: JSON.stringify({ cmd, yield_time_ms: 20_000 }) };
      const usage = { input_tokens: 1, output_tokens: 1, total_tokens: 2, input_tokens_details: { cached_tokens: 0 }, output_tokens_details: { reasoning_tokens: 0 } };
      res.writeHead(200, { "content-type": "text/event-stream" });
      for (const [type, data] of [["response.created", { response: { id: "r" } }], ["response.output_item.done", { output_index: 0, item }], ["response.completed", { response: { id: "r", output: [item], usage } }]] as const) {
        res.write(`event: ${type}\ndata: ${JSON.stringify({ type, ...data })}\n\n`);
      }
      res.end();
    });
    await new Promise<void>((r) => server.listen(0, "127.0.0.1", () => r()));
    cleanup.push(() => (server.closeAllConnections(), server.close()));
    return { url: `http://127.0.0.1:${(server.address() as AddressInfo).port}/v1`, output };
  }

  async function runInCodex(id: string, sandbox: string, cmd: string): Promise<string> {
    const model = await mockModel(cmd);
    h = await startHarness({ browserTmpDir: "/tmp" }); // the real place: what the sandbox lets commands write
    mkdirSync(h.opts.codexHome, { recursive: true });
    writeFileSync(join(h.opts.codexHome, "config.toml"), `model_provider = "mock"\n[model_providers.mock]\nname = "mock"\nbase_url = "${model.url}"\nwire_api = "responses"\n`);
    h.console.command("session.open", codexOpen(id, sandbox));
    await h.console.waitType("session.opened", undefined, 15_000);
    h.console.command("session.release", { session_id: id, open_gen: 1 });
    h.console.command("session.send", { session_id: id, msg_id: "m_b1", text: "go" });
    return Promise.race([model.output, new Promise<string>((_, no) => setTimeout(() => no(new Error(`the command never ran: ${JSON.stringify(h!.console.ofType("session.event").map((f) => f.body)).slice(0, 2000)}`)), 15_000))]);
  }

  // /etc/profile resets PATH; Codex restores the one in shell_environment_policy.set, as for gh and ssh.
  it("finds agent-browser from a login shell", async () => {
    const out = await runInCodex("s_C1", "danger-full-access", "command -v agent-browser");
    expect(out).toContain(join(h!.opts.platformDir, "browser-bin", "agent-browser"));
    expect(JSON.stringify(h!.console.ofType("session.event"))).toContain("bash -lc"); // what Codex was asked to run
  }, 60_000);

  it("lets agent-browser keep its sockets in the workspace-write sandbox", async () => {
    // Not every machine can run Codex's sandbox (user namespaces off in a container).
    const out = await runInCodex("s_C2", "workspace-write", 'echo ran; node -e "require(\'net\').createServer().listen(process.env.AGENT_BROWSER_SOCKET_DIR+\'/s_C2.sock\',()=>{console.log(\'LISTENING\');process.exit()})"');
    if (!out.includes("ran")) return console.warn(`skipped: ${out.slice(0, 300)}`);
    expect(out).toContain("LISTENING");
  }, 60_000);
});
