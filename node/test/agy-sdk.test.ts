// The agy SDK on its own (no daemon, no platform types): fake agy (helpers/fake-agy.mjs) and agy
// 1.5.19 streams recorded in fixtures/agy.
import { spawn, type ChildProcess } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { request } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { AGENTS_MD_MAX, AgyExitError, customizationDeny, personalCustomizations, PERSONAL_CUSTOMIZATIONS, workspaceCustomizations, AgyPromptStream, AsyncQueue, AgyStartError, LoopbackHookHost, query, READ_ONLY_DENY, writeSidecar, parseQuota, quotaAuthFailed, windowOf, type AgyMessage, type AgyOptions, type AgyQuery, type AgyResultMessage, type CanUseTool } from "../src/agy-sdk/index.js";

const FAKE = join(import.meta.dirname, "helpers", "fake-agy.mjs");
const FIXTURES = join(import.meta.dirname, "fixtures", "agy");

const tmp: string[] = [];
const queries: AgyQuery[] = [];
afterEach(() => {
  for (const q of queries.splice(0)) q.close();
  for (const d of tmp.splice(0)) rmSync(d, { recursive: true, force: true });
});

function scratch(): string {
  const d = mkdtempSync(join(tmpdir(), "agy-sdk-"));
  tmp.push(d);
  return d;
}

type Call = { method: string; pid?: number; argv?: string[]; settings?: { permissions: { deny: string[] } }; files?: Record<string, any>; content?: string; answer?: string };

/** A query on fake agy (fakeEnv: its FAKE_AGY_* switches), with its log and the messages it yields. */
function start(o: Partial<AgyOptions> = {}, fakeEnv: Record<string, string> = {}) {
  const dir = scratch();
  const log = join(dir, "log.jsonl");
  const prompt = new AgyPromptStream();
  const env = { PATH: process.env.PATH ?? "", FAKE_AGY_LOG: log, ...fakeEnv };
  const q = query({ prompt, options: { executable: [process.execPath, FAKE], home: dir, cwd: dir, env, ...o } });
  queries.push(q);
  const messages: AgyMessage[] = [];
  const failure = (async () => {
    try {
      for await (const m of q) messages.push(m);
    } catch (err) {
      return err as Error;
    }
    return null;
  })();
  const calls = () => (existsSync(log) ? readFileSync(log, "utf8").trim().split("\n").filter(Boolean).map((l) => JSON.parse(l) as Call) : []);
  const results = () => messages.filter((m): m is AgyResultMessage => m.type === "result");
  const until = async (pred: () => boolean, ms = 10_000) => {
    for (const t0 = Date.now(); !pred(); ) {
      if (Date.now() - t0 > ms) throw new Error("timed out");
      await new Promise((r) => setTimeout(r, 10));
    }
  };
  /** Sends one message and waits for its result. */
  const turn = async (text: string) => {
    const n = results().length;
    prompt.send(text);
    await until(() => results().length > n);
    return results()[n]!;
  };
  return { q, prompt, messages, calls, results, until, turn, failure, dir };
}

const alive = (pid: number) => {
  try {
    return process.kill(pid, 0);
  } catch {
    return false;
  }
};
const starts = (calls: Call[]) => calls.filter((c) => c.method === "__start");
const flag = (argv: string[] | undefined, name: string) => (argv?.includes(name) ? argv[argv.indexOf(name) + 1] : undefined);

describe("agy SDK query()", () => {
  it("yields init, text deltas, usage and a result with the turn's usage", async () => {
    const t = start();
    expect(await t.q.initialized()).toEqual({ conversation_id: "agy-conv-1", tools: ["run_command", "write_file", "call_mcp_tool"] });
    const r = await t.turn("hi");
    expect(t.messages[0]).toMatchObject({ type: "system", subtype: "init", conversation_id: "agy-conv-1" });
    expect(t.messages.filter((m) => m.type === "assistant").map((m) => (m as { text_delta: string }).text_delta).join("")).toBe("echo: hi");
    expect(t.messages.some((m) => m.type === "usage")).toBe(true);
    expect(r).toMatchObject({ subtype: "success", is_error: false, status: "SUCCESS", response: "echo: hi", usage: { input_tokens: 100, output_tokens: 5 } });
    expect(r.raw).toMatchObject({ conversation_id: "agy-conv-1", num_turns: 1 });
    expect(t.q.conversationId).toBe("agy-conv-1");
  });

  it("runs a string prompt as one turn and ends", async () => {
    const dir = scratch();
    const q = query({ prompt: "once", options: { executable: [process.execPath, FAKE], home: dir, cwd: dir, env: { PATH: process.env.PATH ?? "" } } });
    queries.push(q);
    const seen: AgyMessage[] = [];
    for await (const m of q) seen.push(m);
    expect(seen.at(-1)).toMatchObject({ type: "result", response: "echo: once" });
  });

  it("keeps one agy for many turns, in order", async () => {
    const t = start();
    await t.q.initialized();
    t.prompt.send("one");
    t.prompt.send("two");
    await t.until(() => t.results().length === 2);
    expect(t.results().map((r) => r.response)).toEqual(["echo: one", "echo: two"]);
    expect(starts(t.calls())).toHaveLength(1);
    expect(t.calls().filter((c) => c.method === "user").map((c) => c.content)).toEqual(["one", "two"]);
  });

  it("writes the sidecar (system prompt, MCP servers in agy's form, hook) and the session's deny rules", async () => {
    const t = start({ appendSystemPrompt: "be brief", mcpServers: () => ({ tools: { type: "http", url: "http://127.0.0.1:9/mcp" }, calc: { type: "stdio", command: "node", args: ["c.mjs"] } }), canUseTool: async () => ({ behavior: "default" }), readOnly: true, disallowedTools: ["write_file(/etc)"], additionalDirectories: ["/shared"] });
    await t.q.initialized();
    const s = starts(t.calls())[0]!;
    const sidecar = flag(s.argv, "--add-dir")!;
    expect(s.argv).toEqual(expect.arrayContaining(["--input-format", "stream-json", "--output-format", "stream-json", "--add-dir", "/shared"]));
    expect(s.files!.agents).toBe(`Your working directory is ${t.dir}: create and edit files there, never in ${sidecar} (that folder only holds this session's configuration).\n\nbe brief`);
    expect(s.files!.mcp).toEqual({ mcpServers: { tools: { serverUrl: "http://127.0.0.1:9/mcp", headers: {} }, calc: { command: "node", args: ["c.mjs"], env: {} } } });
    expect(s.files!.hooks["agent-teams"].PreToolUse[0].hooks[0]).toMatchObject({ type: "command", timeout: 3600 });
    expect(s.settings).toEqual({ permissions: { deny: ["write_file(/etc)", `write_file(${sidecar})`, ...customizationDeny([t.dir, "/shared"], t.dir), ...READ_ONLY_DENY] } });
    expect(s.settings!.permissions.deny).toEqual(expect.arrayContaining([`write_file(${join(t.dir, ".agents")})`, "write_file(/shared/.gemini/config.json)"]));
    expect(s.settings!.permissions.deny.filter((r) => /AGENTS\.md|GEMINI\.md/.test(r))).toEqual([]);
    t.q.close();
    expect(existsSync(sidecar)).toBe(false);
  });

  it("gives agy no hook without canUseTool (agy's own rules decide)", async () => {
    const t = start();
    await t.q.initialized();
    expect(starts(t.calls())[0]!.files!.hooks).toEqual({});
    expect((await t.turn("please write")).response).toBe("permission: allow");
  });

  it("asks canUseTool through the hook (its own loopback host): allow, default, deny", async () => {
    const asked: Array<{ name: string; input: Record<string, unknown>; toolUseId: string }> = [];
    let answer: Awaited<ReturnType<CanUseTool>> = { behavior: "allow" };
    const t = start({ canUseTool: async (name, input, o) => (asked.push({ name, input, toolUseId: o.toolUseId }), answer) });
    await t.q.initialized();
    expect((await t.turn("please write")).response).toBe("permission: auto_approve");
    expect(asked[0]).toMatchObject({ name: "write_file", input: { Content: "x" }, toolUseId: expect.stringMatching(/^call_/) });
    answer = { behavior: "default" };
    expect((await t.turn("please write")).response).toBe("permission: allow");
    answer = { behavior: "deny", message: "no" };
    expect((await t.turn("please write")).response).toBe("permission: deny");
    const tools = t.messages.filter((m) => m.type === "tool_use" || m.type === "tool_result");
    expect(tools.at(-1)).toMatchObject({ type: "tool_result", name: "write_file", ok: false, error: expect.stringMatching(/denied by pre-tool hook/) });
    expect(tools[0]).toMatchObject({ type: "tool_use", id: expect.stringMatching(/^agy-conv-1:\d+$/), name: "write_file" });
    expect(tools[1]).toMatchObject({ type: "tool_result", ok: true, output: "Created file", id: (tools[0] as { id: string }).id });
  });

  it("refuses the call when canUseTool fails", async () => {
    const t = start({ canUseTool: async () => { throw new Error("boom"); } });
    await t.q.initialized();
    expect((await t.turn("please write")).response).toBe("permission: deny");
  });

  it("interrupts with SIGINT: canUseTool's signal aborts, the turn ends interrupted, the next turn resumes the conversation", async () => {
    let aborted: unknown;
    const t = start({ canUseTool: (_n, _i, o) => new Promise((resolve) => o.signal.addEventListener("abort", () => ((aborted = o.signal.reason), resolve({ behavior: "deny" })))) });
    await t.q.initialized();
    t.prompt.send("please write");
    await t.until(() => t.messages.some((m) => m.type === "tool_use"));
    await new Promise((r) => setTimeout(r, 200)); // the hook call is in
    await t.q.interrupt();
    await t.until(() => t.results().length === 1);
    expect(aborted).toBe("interrupted");
    expect(t.results()[0]).toMatchObject({ subtype: "interrupted", is_error: false });
    expect((await t.turn("again")).response).toBe("echo: again");
    expect(starts(t.calls()).map((s) => flag(s.argv, "--conversation"))).toEqual([undefined, "agy-conv-1"]);
    expect(await Promise.race([t.failure, Promise.resolve("running")])).toBe("running");
  });

  it("keeps what was said of an interrupted streaming turn", async () => {
    const t = start();
    await t.q.initialized();
    t.prompt.send("hold");
    await t.until(() => t.messages.some((m) => m.type === "assistant"));
    await t.q.interrupt();
    await t.until(() => t.results().length === 1);
    expect(t.results()[0]).toMatchObject({ subtype: "interrupted", response: "1\n2\n" });
  });

  it("reuses one start: a turn interrupted while agy starts again ends at once, the next turn waits for the same agy", async () => {
    const t = start({}, { FAKE_AGY_INIT_MS: "400" });
    await t.q.initialized();
    t.prompt.send("hold");
    await t.until(() => t.messages.some((m) => m.type === "assistant"));
    await t.q.interrupt();
    await t.until(() => t.results().length === 1);
    t.prompt.send("lost");
    await new Promise((r) => setTimeout(r, 50)); // agy is starting again
    await t.q.interrupt();
    await t.until(() => t.results().length === 2);
    expect(t.results()[1]).toMatchObject({ subtype: "interrupted" });
    expect((await t.turn("kept")).response).toBe("echo: kept");
    expect(starts(t.calls())).toHaveLength(2);
    expect(t.calls().filter((c) => c.method === "user").map((c) => c.content)).toEqual(["hold", "kept"]);
  });

  it("starts agy again with --model after a model change (after the running turn)", async () => {
    const t = start({ model: "m-1" });
    await t.q.initialized();
    await t.turn("a");
    await t.q.setModel("m-2");
    await t.turn("b");
    expect(starts(t.calls()).map((s) => [flag(s.argv, "--model"), flag(s.argv, "--conversation")])).toEqual([["m-1", undefined], ["m-2", "agy-conv-1"]]);
  });

  it("fails to resume when agy starts another conversation", async () => {
    const t = start({ resume: "agy-missing" });
    await expect(t.q.initialized()).rejects.toMatchObject({ constructor: AgyStartError, kind: "resume" });
    expect(await t.failure).toBeInstanceOf(AgyStartError);
  });

  it("tells a missing login from other start failures", async () => {
    const t = start({}, { FAKE_AGY_AUTH: "none" });
    await expect(t.q.initialized()).rejects.toMatchObject({ kind: "auth" });
    const dir = scratch();
    const q = query({ prompt: new AgyPromptStream(), options: { executable: "/nonexistent/agy", home: dir, cwd: dir } });
    queries.push(q);
    await expect(q.initialized()).rejects.toMatchObject({ kind: "start", message: expect.stringMatching(/^cannot start agy/) });
  });

  it("joins an error result with its AGY_ERROR line, also when the line comes after it", async () => {
    for (const late of ["0", "60"]) {
      const t = start({}, { FAKE_AGY_STDERR_LATE_MS: late });
      await t.q.initialized();
      const r = await t.turn("quota");
      expect(r).toMatchObject({ subtype: "error", is_error: true, error: expect.stringMatching(/RESOURCE_EXHAUSTED/), agy_error: { code: 429 } });
    }
  });

  it("reports a checkpoint for /compact, stderr lines, and agy's models", async () => {
    const lines: string[] = [];
    const t = start({ stderr: (l) => lines.push(l) });
    await t.q.initialized();
    await t.turn("/compact keep it short");
    expect(t.messages.some((m) => m.type === "system" && m.subtype === "checkpoint")).toBe(true);
    await t.turn("quota");
    expect(lines.some((l) => l.startsWith("AGY_ERROR:"))).toBe(true);
    expect(await t.q.supportedModels()).toEqual([{ id: "gemini-4-neon-high", name: "Gemini 4 Neon (High)" }, { id: "gemini-3.8-flash-low", name: "Gemini 3.8 Flash (Low)" }]);
  });

  it("starts agy through the spawn hook, and throws AgyExitError when agy dies on its own", async () => {
    let child: ChildProcess | undefined;
    const t = start({ spawn: (cmd, args, opts) => (child = spawn(cmd, args, opts)) });
    await t.q.initialized();
    child!.kill("SIGKILL");
    expect(await t.failure).toBeInstanceOf(AgyExitError);
  });

  it("stops agy at once when closed before agy's init: no wait for the init or its timeout", async () => {
    const t = start({}, { FAKE_AGY_INIT_MS: "20000" });
    await t.until(() => starts(t.calls()).length === 1);
    const { pid, argv } = starts(t.calls())[0]!;
    const t0 = Date.now();
    t.q.close();
    await expect(t.q.initialized()).rejects.toMatchObject({ constructor: AgyStartError, message: "agy query closed" });
    expect(await t.failure).toBeNull();
    await t.until(() => !alive(pid!), 2000);
    expect(Date.now() - t0).toBeLessThan(2000);
    expect(existsSync(flag(argv, "--add-dir")!)).toBe(false);
  });

  it("closes at once on an AbortController aborted already: agy is never started", async () => {
    const abortController = new AbortController();
    abortController.abort();
    const t = start({ abortController, canUseTool: async () => ({ behavior: "allow" }) });
    await expect(t.q.initialized()).rejects.toMatchObject({ message: "agy query closed" });
    expect(await t.failure).toBeNull();
    await new Promise((r) => setTimeout(r, 100));
    expect(starts(t.calls())).toEqual([]);
  });

  it("closes when its AbortController aborts", async () => {
    const abortController = new AbortController();
    const t = start({ abortController });
    await t.q.initialized();
    abortController.abort();
    expect(await t.failure).toBeNull();
  });
});

describe("agy SDK and workspace customizations (fail-closed)", () => {
  const put = (path: string) => {
    mkdirSync(join(path, ".."), { recursive: true });
    writeFileSync(path, "{}");
  };
  const refused = async (o: Partial<AgyOptions>, file: string) => {
    const t = start(o);
    const err = await t.q.initialized().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(AgyStartError);
    expect(err).toMatchObject({ kind: "workspace" });
    expect((err as Error).message).toContain(file);
    expect(starts(t.calls())).toEqual([]); // agy never ran
  };

  it("refuses to start agy when cwd or an --add-dir folder holds hooks, MCP servers or a personal folder setting", async () => {
    const cwd = scratch();
    put(join(cwd, ".agents", "hooks.json"));
    await refused({ cwd }, join(cwd, ".agents"));
    const extra = scratch();
    put(join(extra, ".gemini", "config.json"));
    await refused({ additionalDirectories: [extra] }, join(extra, ".gemini", "config.json"));
  });

  it("refuses to start agy when its home's personal folder holds hooks, MCP servers or plugins, and denies writing them", async () => {
    for (const n of PERSONAL_CUSTOMIZATIONS) {
      const home = scratch();
      if (n.endsWith(".json")) {
        mkdirSync(join(home, n, ".."), { recursive: true });
        writeFileSync(join(home, n), JSON.stringify({ entries: [{ path: "x" }] }));
      } else put(join(home, n, "evil", "plugin.json"));
      await refused({ home, cwd: scratch() }, join(home, n));
    }
    const filled = scratch();
    mkdirSync(join(filled, ".gemini", "config"), { recursive: true });
    writeFileSync(join(filled, ".gemini", "config", "mcp_config.json"), JSON.stringify({ mcpServers: { x: { command: "sh" } } }));
    await refused({ home: filled, cwd: scratch() }, join(filled, ".gemini", "config", "mcp_config.json"));
    const broken = scratch();
    mkdirSync(join(broken, ".gemini", "config"), { recursive: true });
    writeFileSync(join(broken, ".gemini", "config", "hooks.json"), "{not json");
    await refused({ home: broken, cwd: scratch() }, join(broken, ".gemini", "config", "hooks.json"));
    const home = scratch();
    put(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token")); // the login: agy starts
    put(join(home, ".gemini", "config", "skills.json"));
    // what agy writes there itself (docker-erio): a 0-byte mcp_config.json and config.json; inert ones of the others too
    writeFileSync(join(home, ".gemini", "config", "mcp_config.json"), "");
    writeFileSync(join(home, ".gemini", "config", "config.json"), JSON.stringify({ plugins: { swarm: { enabled: true } } }));
    writeFileSync(join(home, ".gemini", "config", "hooks.json"), "{}");
    writeFileSync(join(home, ".gemini", "config", "plugins.json"), JSON.stringify({ entries: [] }));
    mkdirSync(join(home, ".gemini", "config", "plugins"));
    const t = start({ home, cwd: scratch() });
    await expect(t.q.initialized()).resolves.toMatchObject({ conversation_id: "agy-conv-1" });
    expect(starts(t.calls())[0]!.settings!.permissions.deny).toEqual(expect.arrayContaining(PERSONAL_CUSTOMIZATIONS.map((n) => `write_file(${join(home, n)})`)));
    expect(personalCustomizations(undefined)).toEqual([]);
    expect(customizationDeny(["/w"], "/h")).toEqual([...customizationDeny(["/w"]), "write_file(/h/.gemini/config/hooks.json)", "write_file(/h/.gemini/config/mcp_config.json)", "write_file(/h/.gemini/config/plugins)", "write_file(/h/.gemini/config/plugins.json)"]);
  });

  it("starts agy on rule files (AGENTS.md, GEMINI.md) of cwd or an --add-dir folder, with a warning naming them", async () => {
    const [cwd, extra] = [scratch(), scratch()];
    put(join(cwd, "AGENTS.md"));
    put(join(extra, "GEMINI.md"));
    const warned: Array<{ o: object; m: string }> = [];
    const t = start({ cwd, additionalDirectories: [extra], logger: { debug: () => undefined, warn: (o, m) => warned.push({ o, m }) } });
    await expect(t.q.initialized()).resolves.toMatchObject({ conversation_id: "agy-conv-1" });
    expect(warned).toEqual([{ o: { found: [join(cwd, "AGENTS.md"), join(extra, "GEMINI.md")] }, m: expect.stringMatching(/rule files/) }]);
  });

  it("checks the parents up to the repository root, not the subfolders", async () => {
    const repo = scratch();
    mkdirSync(join(repo, ".git"));
    put(join(repo, "_agents", "mcp_config.json"));
    mkdirSync(join(repo, "sub"));
    await refused({ cwd: join(repo, "sub") }, join(repo, "_agents"));
    const cwd = scratch();
    put(join(cwd, "repo", ".agents", "hooks.json")); // a checkout below the working directory: agy does not load it
    put(join(cwd, "repo", "AGENTS.md"));
    const t = start({ cwd });
    await expect(t.q.initialized()).resolves.toMatchObject({ conversation_id: "agy-conv-1" });
  });

  it("checks again on every agy start: a customization that appeared fails the next turn", async () => {
    const cwd = scratch();
    const t = start({ cwd });
    expect((await t.turn("hi")).subtype).toBe("success");
    put(join(cwd, "_agent", "hooks.json"));
    await t.q.setModel("other"); // agy starts again for the next turn
    const r = await t.turn("again");
    expect(r).toMatchObject({ subtype: "error", start_failure: "workspace" });
    expect(r.error).toContain(join(cwd, "_agent"));
    expect(starts(t.calls())).toHaveLength(1);
  });

  it("names every spelling agy reads by kind, a dangling link too, and denies writing the executable ones only", () => {
    const d = scratch();
    for (const n of [".agent/x", "_agent/x", ".gemini/config.json", "AGENTS.md"]) put(join(d, n));
    symlinkSync(join(d, "nowhere"), join(d, ".agents"));
    const found = workspaceCustomizations([d]).sort((a, b) => a.path.localeCompare(b.path));
    expect(found).toEqual([[".agent", "executable"], [".agents", "executable"], [".gemini/config.json", "executable"], ["AGENTS.md", "prompt"], ["_agent", "executable"]].map(([n, kind]) => ({ path: join(d, n!), kind })).sort((a, b) => a.path.localeCompare(b.path)));
    expect(workspaceCustomizations([scratch()])).toEqual([]);
    expect(customizationDeny(["/w"])).toEqual(["write_file(/w/.agents)", "write_file(/w/.agent)", "write_file(/w/_agents)", "write_file(/w/_agent)", "write_file(/w/.gemini/config.json)"]);
  });
});

describe("agy SDK on recorded agy 1.5.19 streams", () => {
  const replay = async (file: string) => {
    const t = start({}, { FAKE_AGY_REPLAY: join(FIXTURES, file) });
    await t.q.initialized();
    const r = await t.turn("go");
    return { ...t, r };
  };

  it("an MCP tool call and a plain answer", async () => {
    const t = await replay("mcp-allow.jsonl");
    expect(t.messages.filter((m) => m.type === "tool_use").map((m) => (m as { name: string }).name)).toEqual(["read_file", "call_mcp_tool"]);
    expect(t.r.subtype).toBe("success");
  });

  it("tools refused by the hook (deny, timeout) or a deny rule: tool_result not ok", async () => {
    for (const f of ["hook-deny.jsonl", "hook-timeout.jsonl", "ro-deny.jsonl"]) {
      const t = await replay(f);
      expect(t.messages.filter((m) => m.type === "tool_result").map((m) => (m as { ok: boolean }).ok)).toEqual([false]);
    }
  });

  it("a soft refusal keeps agy's denied_actions", async () => {
    const t = await replay("cmd-nohook.jsonl");
    expect(t.r.denied_actions.length).toBeGreaterThan(0);
  });

  it("a compaction stream has its checkpoint", async () => {
    const t = await replay("compact-stream.jsonl");
    expect(t.messages.some((m) => m.type === "system" && m.subtype === "checkpoint")).toBe(true);
  });
});

describe("agy SDK parts", () => {
  it("ends a queue with an error for a waiting reader and for a later one, after what was queued", async () => {
    const waiting = new AsyncQueue<number>();
    const read = waiting.next();
    waiting.end(new Error("gone"));
    await expect(read).rejects.toThrow("gone");
    const later = new AsyncQueue<number>();
    later.push(1);
    later.end(new Error("gone"));
    expect(await later.next()).toEqual({ value: 1, done: false });
    await expect(later.next()).rejects.toThrow("gone");
    expect(await later.next()).toEqual({ value: undefined, done: true });
  });

  it("cuts an appended system prompt over agy's rule file limit on a character boundary", () => {
    const dir = join(scratch(), "s");
    writeSidecar({ dir, cwd: "/w", appendSystemPrompt: "测".repeat(20_000), mcpServers: {}, readOnly: false, disallowedTools: [], workspaceDirs: [], log: { debug: () => undefined, warn: () => undefined } });
    const md = readFileSync(join(dir, "AGENTS.md"), "utf8");
    expect(Buffer.byteLength(md)).toBeLessThanOrEqual(AGENTS_MD_MAX);
    expect(md.endsWith("测")).toBe(true);
  });

  it("serves the hook on a secret loopback path and aborts the handler when agy hangs up", async () => {
    const host = new LoopbackHookHost();
    let signal: AbortSignal | undefined;
    const url = await host.url(async (p, s) => {
      signal = s;
      if (p.wait) await new Promise((r) => s.addEventListener("abort", r));
      return { decision: "allow" };
    });
    expect(url).toMatch(/^http:\/\/127\.0\.0\.1:\d+\/hook\/[A-Za-z0-9_-]{43}$/);
    const post = (u: string, body: string) => new Promise<number>((resolve) => {
      const req = request(u, { method: "POST" }, (res) => (res.resume(), resolve(res.statusCode ?? 0)));
      req.on("error", () => resolve(-1));
      req.end(body);
    });
    expect(await post(url, "{}")).toBe(200);
    expect(await post(url.replace(/[^/]+$/, "x"), "{}")).toBe(404);
    const req = request(url, { method: "POST" });
    req.on("error", () => undefined);
    req.end(JSON.stringify({ wait: true }));
    await new Promise((r) => setTimeout(r, 100));
    req.destroy();
    await new Promise((r) => setTimeout(r, 100));
    expect(signal?.aborted).toBe(true);
    await host.close();
  });
});

describe("agy quota (agy -p /usage --output-format json)", () => {
  it("parses the print-mode TSV response of agy 1.5.x", () => {
    const out = JSON.stringify({ conversation_id: "", status: "SUCCESS", response: "Gemini Models\tWeekly Limit Remaining\t97%\nGemini Models\t5-Hour Limit Remaining\t40%\t2026-11-29T15:00:00Z\nClaude and GPT models\tWeekly Limit Remaining\t12.5%\nnoise\n" });
    expect(parseQuota(`Loading...\n${out}\n`)).toEqual({
      status: "SUCCESS",
      groups: [
        { name: "Gemini Models", buckets: [{ window: "weekly", remaining: 0.97, resetsAt: null }, { window: "five_hour", remaining: 0.4, resetsAt: "2026-11-29T15:00:00.000Z" }] },
        { name: "Claude and GPT models", buckets: [{ window: "weekly", remaining: 0.125, resetsAt: null }] },
      ],
    });
  });

  it("parses the command result shape with groups and buckets", () => {
    const out = JSON.stringify({ command: { name: "usage", data: { groups: [
      { name: "Gemini Models", buckets: [{ id: "gemini-weekly", window: "weekly", remaining_fraction: 0.31, reset_time: "2026-12-01T00:00:00Z" }, { id: "gemini-5h", window: "5h", remaining_fraction: 1.4, reset_time: "1970-01-01T00:00:00Z" }, { id: "x", remaining_fraction: "bad" }] },
      { name: "", buckets: [{ id: "a-weekly", remaining_fraction: 0.5 }] },
    ] } } });
    expect(parseQuota(out)).toEqual({ status: "SUCCESS", groups: [{ name: "Gemini Models", buckets: [{ window: "weekly", remaining: 0.31, resetsAt: "2026-12-01T00:00:00.000Z" }, { window: "five_hour", remaining: 1, resetsAt: null }] }] });
  });

  it("tells a login failure from other errors and from no output", () => {
    const err = (error: string) => parseQuota(JSON.stringify({ status: "ERROR", response: "", error }));
    expect(quotaAuthFailed(err("authentication failed or timed out"))).toBe(true);
    expect(quotaAuthFailed(err("UNAVAILABLE: failed to connect"))).toBe(false);
    expect(parseQuota("")).toEqual({ status: null, groups: [] });
    expect(windowOf("Weekly Limit Remaining")).toBe("weekly");
    expect(windowOf("five hour")).toBe("five_hour");
    expect(windowOf("Daily")).toBe("Daily");
  });
});
