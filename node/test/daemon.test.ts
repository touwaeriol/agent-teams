import { appendFileSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import type { Query } from "@anthropic-ai/claude-agent-sdk";
import { claudeOpen, startHarness, type Harness } from "./helpers/daemon.js";
import { fakeQueryFactory, type FakeQueryLog } from "./helpers/fake-query.js";
import { Daemon } from "../src/daemon.js";
import { RESTART_DENY } from "../src/sessions/claude/permissions.js";
import { msgUuid } from "../src/util/ids.js";

let h: Harness;
afterEach(async () => {
  const invalid = [...h.console.invalid];
  await h.close();
  expect(invalid).toEqual([]);
});

async function openAndRelease(id: string, extra: Record<string, unknown> = {}) {
  h.console.command("session.open", claudeOpen(id, 1, extra));
  const opened = await h.console.waitType("session.opened", (b) => b.session_id === id);
  h.console.command("session.release", { session_id: id, open_gen: 1 });
  return opened;
}

/** The sessions.report of the connection made after frame index before (a restart). */
function reportAfter(before: number) {
  return h.console.waitFor((f) => f.type === "sessions.report" && h.console.frames.indexOf(f) >= before);
}

describe("daemon with a fake console", () => {
  it("says hello with protocol 2 and reports sessions after welcome", async () => {
    h = await startHarness();
    const hello = h.console.ofType("hello")[0]!;
    expect(hello.body.protocols).toEqual([2]);
    expect(hello.body).toMatchObject({ last_seq: 0, acked_cmd_seq: 0, isolation: "none", capacity: { max_active_sessions: 4 } });
    expect(h.console.ofType("sessions.report")[0]!.body).toEqual({ sessions: [] });
  });

  it("opens a session, holds the first message until release, then delivers it", async () => {
    h = await startHarness();
    h.console.command("session.open", claudeOpen("s_A", 1, { first_message: { msg_id: "m_first", text: "hello there" } }));
    const opened = await h.console.waitType("session.opened");
    expect(opened.body.init.tools).toEqual(["Read", "Bash", "mcp__platform__complete_task", "mcp__platform__ask_lead"]);
    expect(opened.body.init.commands).toEqual([{ name: "agent-teams-skills:design", description: "Make HTML prototypes" }]);
    expect(opened.body.sdk_session_id).toMatch(/^[0-9a-f-]{36}$/);
    await new Promise((r) => setTimeout(r, 200));
    expect(h.log.prompts).toEqual([]);
    h.console.command("session.release", { session_id: "s_A", open_gen: 1 });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_first");
    const text = await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    expect(text.body.text).toBe("echo: hello there");
    const started = h.console.ofType("session.event").find((f) => f.body.kind === "turn_started")!;
    expect(started.body.trigger_msg_ids).toEqual(["m_first"]);
    await h.console.waitType("session.event", (b) => b.kind === "turn_ended" && b.result_subtype === "success");
    const opts = h.log.options[0]!;
    expect(opts).toMatchObject({ settingSources: [], permissionMode: "default", strictMcpConfig: true, includeHookEvents: true });
    expect(opts.env!.MCP_TOOL_TIMEOUT).toBe("86400000");
    expect(Object.keys(opts.env!).some((k) => k.startsWith("AGENT_TEAMS_"))).toBe(false);
  });

  it("runs a bare /skill as the session's own command, not the CLI built-in of that name", async () => {
    h = await startHarness();
    await openAndRelease("s_SL");
    h.console.command("session.send", { session_id: "s_SL", msg_id: "m_sl", text: "/design 做个登录页", priority: "next", kind: "user" });
    await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    expect(h.log.prompts).toContain("/agent-teams-skills:design 做个登录页");
  });

  it("forwards canUseTool as approval.request and applies approval.resolve", async () => {
    h = await startHarness();
    await openAndRelease("s_B");
    h.console.command("session.send", { session_id: "s_B", msg_id: "m_1", text: "run pnpm add -D vitest", priority: "next", kind: "user" });
    const req = await h.console.waitType("approval.request");
    expect(req.body).toMatchObject({ session_id: "s_B", source: "claude_can_use_tool", tool_name: "Bash", input: { command: "pnpm add -D vitest" }, available: ["allow", "allow_always", "deny"] });
    expect(req.body.approval_id).toMatch(/^ap_[0-9a-f]{24}$/);
    h.console.command("approval.resolve", { approval_id: req.body.approval_id, decision: "allow_always", decided_by: "user:1" });
    await h.console.waitType("approval.ack", (b) => b.approval_id === req.body.approval_id && !b.stale);
    const text = await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    expect(text.body.text).toContain('"destination":"session"');
    h.console.command("approval.resolve", { approval_id: "ap_000000000000000000000000", decision: "deny", decided_by: "user:1" });
    await h.console.waitType("approval.ack", (b) => b.stale === true);
  });

  it("allows in place without an approval.request in bypassPermissions sessions", async () => {
    h = await startHarness();
    const open = claudeOpen("s_BP");
    Object.assign(open.claude as Record<string, unknown>, { permission_mode: "bypassPermissions", allow_dangerously_skip_permissions: true });
    h.console.command("session.open", open);
    await h.console.waitType("session.opened");
    h.console.command("session.release", { session_id: "s_BP", open_gen: 1 });
    h.console.command("session.send", { session_id: "s_BP", msg_id: "m_bp", text: "run rm -rf build", priority: "next", kind: "user" });
    const text = await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    expect(text.body.text).toBe("allowed []");
    expect(h.log.options.at(-1)).toMatchObject({ permissionMode: "bypassPermissions", allowDangerouslySkipPermissions: true });
    expect(h.console.ofType("approval.request")).toEqual([]);
  });

  it("downloads attached images and hands them to Claude as image blocks", async () => {
    h = await startHarness();
    h.console.images.set("img_1", Buffer.from("\x89PNG\r\n\x1a\nfake", "binary"));
    await openAndRelease("s_IMG");
    h.console.command("session.send", { session_id: "s_IMG", msg_id: "m_i1", text: "看这张图", kind: "user", images: [{ id: "img_1", media_type: "image/png", name: "a.png", size: 12 }] });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_i1");
    expect(h.log.prompts).toContain("[image image/png 12B] 看这张图");
    h.console.command("session.send", { session_id: "s_IMG", msg_id: "m_i2", text: "还有这张", kind: "user", images: [{ id: "img_missing", media_type: "image/png" }] });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_i2");
    expect(h.log.prompts.find((p) => p.startsWith("还有这张"))).toContain("附带的图片下载失败");
  });

  it("translates an AgentSpec open (no claude block) into the Claude options", async () => {
    h = await startHarness();
    const agent = { instructions: "sys", model: "claude-opus-5-5", profile: "writer", permission: "ask", mode: "default",
      builtin_tools: { mode: "allow", tools: ["Read"] }, allowed_tools: ["Bash(ls:*)"], disallowed_tools: ["WebFetch"] };
    h.console.command("session.open", claudeOpen("s_AGENT", 1, { claude: undefined, agent }));
    await h.console.waitType("session.opened", (b) => b.session_id === "s_AGENT");
    const o = h.log.options.at(-1)!;
    expect(o.tools).toEqual(["Read", "TodoWrite", "AskUserQuestion", "EnterPlanMode", "ExitPlanMode"]);
    expect(o.allowedTools).toEqual(["mcp__platform__*", "Bash(ls:*)"]);
    expect(o.disallowedTools).toContain("WebFetch");
    expect(o.permissionMode).toBe("default");
  });

  it("downloads session.send attachments into .attachments/ and lists them, advertising attachments_v2", async () => {
    h = await startHarness();
    expect(h.console.ofType("hello")[0]!.body.features).toContain("attachments_v2");
    expect(h.console.ofType("hello")[0]!.body.features).toContain("agent_spec");
    // The fake console has no /url endpoint: the daemon falls back to GET /nodes/attachments/{id}.
    h.console.images.set("img_v2a", Buffer.from("\x89PNG\r\n\x1a\nfake", "binary"));
    h.console.images.set("img_v2b", Buffer.from("PK zip"));
    await openAndRelease("s_ATT");
    h.console.command("session.send", {
      session_id: "s_ATT", msg_id: "m_a1", text: "看附件", kind: "user",
      attachments: [
        { id: "img_v2a", name: "a.png", content_type: "image/png", size: 12 },
        { id: "img_v2b", name: "数据.zip", content_type: "application/zip", size: 6 },
        { id: "img_v2c", name: "gone.pdf", content_type: "application/pdf", size: 10 },
      ],
    });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_a1");
    const prompt = h.log.prompts.find((p) => p.includes("看附件"))!;
    expect(prompt.startsWith("[image image/png 12B] 看附件")).toBe(true);
    const cwd = join(h.opts.root, "projects/p1/threads/12/s_ATT");
    expect(prompt).toContain(`img_v2a a.png（image/png，12 B） → ${join(cwd, ".attachments", "img_v2a-a.png")}（已作为图片附上）`);
    expect(prompt).toContain(`${join(cwd, ".attachments", "img_v2b-数据.zip")}（只给路径`);
    expect(prompt).toMatch(/img_v2c gone\.pdf.*下载失败/);
    expect(readFileSync(join(cwd, ".attachments", "img_v2b-数据.zip"), "utf8")).toBe("PK zip");
    expect(JSON.parse(readFileSync(join(h.opts.stateDir, "attachment-dirs.json"), "utf8"))).toEqual([join(cwd, ".attachments")]);
  });

  it("delivers a message whose attachment download outlasts the session's process (parked meanwhile)", async () => {
    let calledDownload!: () => void;
    const called = new Promise<void>((r) => (calledDownload = r));
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const transferFetch: typeof fetch = async (input, init) => {
      const url = String(input);
      if (url.endsWith("/url")) return new Response("", { status: 404 });
      calledDownload();
      await gate;
      return fetch(input, init);
    };
    h = await startHarness({ transferFetch });
    h.console.images.set("img_slow", Buffer.from("slow file"));
    await openAndRelease("s_PARK");
    h.console.command("session.send", { session_id: "s_PARK", msg_id: "m_first", text: "hi" });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_first");
    await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    h.console.command("session.send", { session_id: "s_PARK", msg_id: "m_slow", text: "慢附件", kind: "user", attachments: [{ id: "img_slow", name: "slow.bin", content_type: "application/octet-stream", size: 9 }] });
    await called;
    // The idle sweep (as when the daemon parks everything idle) parks the session while the file is still downloading.
    const manager = (h.daemon as unknown as { sessions: { parkIdle(all: boolean): Promise<void>; sessions: Map<string, { driver: unknown }> } }).sessions;
    const s = manager.sessions.get("s_PARK")!;
    await manager.parkIdle(true);
    expect(s.driver).toBeNull();
    release();
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_slow");
    expect(h.log.prompts.find((p) => p.includes("慢附件"))).toContain("img_slow-slow.bin");
  });

  it("aborts a running attachment download on session.close and delivers nothing", async () => {
    let calledDownload!: () => void;
    const called = new Promise<void>((r) => (calledDownload = r));
    let aborted = false;
    const transferFetch: typeof fetch = async (input, init) => {
      if (String(input).endsWith("/url")) return new Response("", { status: 404 });
      calledDownload();
      await new Promise<void>((_, reject) => init?.signal?.addEventListener("abort", () => {
        aborted = true;
        reject(new Error("aborted"));
      }));
      throw new Error("unreachable");
    };
    h = await startHarness({ transferFetch });
    await openAndRelease("s_CLOSE");
    h.console.command("session.send", { session_id: "s_CLOSE", msg_id: "m_never", text: "不该送达", kind: "user", attachments: [{ id: "img_hang", name: "hang.bin", content_type: "application/octet-stream", size: 9 }] });
    await called;
    h.console.command("session.close", { session_id: "s_CLOSE", open_gen: 1, reason: "thread_done" });
    await h.console.waitType("session.closed", (b) => b.session_id === "s_CLOSE");
    await new Promise((r) => setTimeout(r, 300));
    expect(aborted).toBe(true);
    expect(h.console.ofType("session.delivered").filter((f) => f.body.msg_id === "m_never")).toEqual([]);
    expect(h.log.prompts.some((p) => p.includes("不该送达"))).toBe(false);
  });

  /** A transfer fetch whose attachment downloads wait for release() ("/url" answers 404: legacy endpoint). */
  function gatedFetch() {
    let calledDownload!: () => void;
    const called = new Promise<void>((r) => (calledDownload = r));
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const transferFetch: typeof fetch = async (input, init) => {
      if (String(input).endsWith("/url")) return new Response("", { status: 404 });
      calledDownload();
      await gate;
      return fetch(input, init);
    };
    return { transferFetch, called, release };
  }

  it("keeps the order when the first_message's attachment downloads slowly and a session.send follows", async () => {
    const g = gatedFetch();
    h = await startHarness({ transferFetch: g.transferFetch });
    h.console.images.set("img_brief", Buffer.from("brief file"));
    await openAndRelease("s_ORD", { first_message: { msg_id: "m_brief", text: "简报", attachments: [{ id: "img_brief", name: "brief.bin", content_type: "application/octet-stream", size: 10 }] } });
    await g.called;
    h.console.command("session.send", { session_id: "s_ORD", msg_id: "m_after", text: "后一条" });
    await new Promise((r) => setTimeout(r, 300));
    expect(h.console.ofType("session.delivered").map((f) => f.body.msg_id)).toEqual([]);
    g.release();
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_after");
    expect(h.console.ofType("session.delivered").map((f) => f.body.msg_id)).toEqual(["m_brief", "m_after"]);
    const order = h.log.prompts.filter((p) => p.includes("简报") || p.includes("后一条"));
    expect(order[0]).toContain("简报");
    expect(order[1]).toBe("后一条");
  });

  it("keeps first_message, held messages and a later session.send in order while the brief downloads", async () => {
    const g = gatedFetch();
    h = await startHarness({ transferFetch: g.transferFetch });
    h.console.images.set("img_b2", Buffer.from("brief file"));
    h.console.command("session.open", claudeOpen("s_ORD2", 1, { first_message: { msg_id: "m_b", text: "简报二", attachments: [{ id: "img_b2", name: "b.bin", content_type: "application/octet-stream", size: 10 }] } }));
    await h.console.waitType("session.opened", (b) => b.session_id === "s_ORD2");
    h.console.command("session.send", { session_id: "s_ORD2", msg_id: "m_h1", text: "积压一" });
    h.console.command("session.send", { session_id: "s_ORD2", msg_id: "m_h2", text: "积压二" });
    h.console.command("session.release", { session_id: "s_ORD2", open_gen: 1 });
    await g.called;
    h.console.command("session.send", { session_id: "s_ORD2", msg_id: "m_s", text: "后来的" });
    await new Promise((r) => setTimeout(r, 300));
    g.release();
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_s");
    expect(h.console.ofType("session.delivered").map((f) => f.body.msg_id)).toEqual(["m_b", "m_h1", "m_h2", "m_s"]);
  });

  it("never rejects delivering a release queue, even for a session that is gone", async () => {
    h = await startHarness();
    const manager = (h.daemon as unknown as { sessions: { deliverQueued(s: unknown, q: unknown[]): Promise<void> } }).sessions;
    await expect(manager.deliverQueued({ id: "s_gone" }, [{ session_id: "s_gone", msg_id: "m_x", text: "x" }])).resolves.toBeUndefined();
  });

  it("does not start a runtime for a session object replaced by a newer open while it downloaded", async () => {
    const g = gatedFetch();
    h = await startHarness({ transferFetch: g.transferFetch });
    h.console.images.set("img_old", Buffer.from("old brief"));
    await openAndRelease("s_REP", { first_message: { msg_id: "m_old", text: "旧简报", attachments: [{ id: "img_old", name: "old.bin", content_type: "application/octet-stream", size: 9 }] } });
    await g.called;
    const startsBefore = h.log.options.length;
    h.console.command("session.open", claudeOpen("s_REP", 2));
    await h.console.waitType("session.opened", (b) => b.session_id === "s_REP" && b.open_gen === 2);
    h.console.command("session.release", { session_id: "s_REP", open_gen: 2 });
    g.release();
    await new Promise((r) => setTimeout(r, 500));
    // Only gen 2 was started after the gen-1 download; the gen-1 brief was not pushed into it.
    expect(h.log.options.length).toBe(startsBefore + 1);
    expect(h.log.prompts.some((p) => p.includes("旧简报"))).toBe(false);
    expect(h.console.ofType("session.delivered").filter((f) => f.body.msg_id === "m_old")).toEqual([]);
  });

  it("counts the PDF base64 given to a Claude conversation, persists it and resets it on a compaction", async () => {
    h = await startHarness();
    const pdf = Buffer.alloc(6 * 1024 * 1024, 1);
    for (const id of ["img_pa", "img_pb", "img_pc"]) h.console.images.set(id, pdf);
    await openAndRelease("s_PDF");
    const att = (id: string) => ({ id, name: `${id}.pdf`, content_type: "application/pdf", size: pdf.length });
    const record = () => JSON.parse(readFileSync(join(h.opts.stateDir, "sessions", "s_PDF.json"), "utf8")) as { pdf_budget?: { used: number } };
    h.console.command("session.send", { session_id: "s_PDF", msg_id: "m_p1", text: "two pdfs", kind: "user", attachments: [att("img_pa"), att("img_pb")] });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_p1");
    expect(h.log.prompts.find((p) => p.includes("two pdfs"))!.match(/\[document application\/pdf/g)?.length).toBe(2);
    expect(record().pdf_budget?.used).toBe(2 * Math.ceil(pdf.length / 3) * 4);
    h.console.command("session.send", { session_id: "s_PDF", msg_id: "m_p2", text: "third pdf", kind: "user", attachments: [att("img_pc")] });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_p2");
    const third = h.log.prompts.find((p) => p.includes("third pdf"))!;
    expect(third).not.toContain("[document");
    expect(third).toContain("未直接附上（超出 Claude 文档上限）");
    h.console.command("session.send", { session_id: "s_PDF", msg_id: "m_p3", text: "autocompact" });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_p3");
    await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true && String(b.text).includes("autocompact"));
    expect(record().pdf_budget?.used).toBe(0);
    h.console.command("session.send", { session_id: "s_PDF", msg_id: "m_p4", text: "again", kind: "user", attachments: [att("img_pc")] });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_p4");
    expect(h.log.prompts.find((p) => p.includes("again"))).toContain("[document application/pdf");
  });

  it("forwards platform tool calls as tool.call and returns tool.result", async () => {
    h = await startHarness();
    await openAndRelease("s_C");
    h.console.command("session.send", { session_id: "s_C", msg_id: "m_2", text: 'use complete_task {"task_id":"t7","summary":"done it"}' });
    const call = await h.console.waitType("tool.call");
    expect(call.body).toMatchObject({ session_id: "s_C", open_gen: 1, tool: "complete_task", args: { task_id: "t7", summary: "done it" }, tool_use_id: "toolu_complete_task" });
    expect(call.body.call_id).toMatch(/^tc_/);
    h.console.command("tool.result", { session_id: "s_C", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "task t7 done" }] });
    const text = await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    expect(text.body.text).toBe("tool ok: task t7 done");
    const started = await h.console.waitType("session.event", (b) => b.kind === "tool_started");
    expect(started.body).toMatchObject({ tool: "mcp__platform__complete_task", category: "platform" });
  });

  it("denies everything but platform tools for the coordinator", async () => {
    h = await startHarness();
    const coord = claudeOpen("s_K", 1, { employee: { name: "coordinator", tier: "coordinator", project_id: "p1", thread_no: null }, cwd: "projects/p1/coordinator" });
    (coord.claude as Record<string, unknown>).tools = [];
    (coord.claude as Record<string, unknown>).deny_non_platform_tools = true;
    h.console.command("session.open", coord);
    await h.console.waitType("session.opened");
    h.console.command("session.release", { session_id: "s_K", open_gen: 1 });
    h.console.command("session.send", { session_id: "s_K", msg_id: "m_k", text: "run ls" });
    const text = await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    expect(text.body.text).toBe("denied by hook: This session may only use platform tools.");
    expect(h.console.ofType("approval.request")).toEqual([]);
  });

  it("replays unacknowledged frames after a reconnect and dedups repeated commands", async () => {
    h = await startHarness();
    await openAndRelease("s_D");
    h.console.autoAck = false;
    const send = h.console.command("session.send", { session_id: "s_D", msg_id: "m_3", text: "first" });
    const delivered = await h.console.waitType("session.delivered", (b) => b.msg_id === "m_3");
    await h.console.waitType("session.event", (b) => b.kind === "turn_ended");
    const promptsBefore = h.log.prompts.length;
    h.console.welcomeAckSeq = delivered.seq! - 1;
    h.console.dropConnection();
    await h.console.waitFor((f) => f.type === "hello" && h.console.connections === 2, 10_000, "second hello");
    const hello2 = h.console.ofType("hello")[1]!;
    expect(hello2.body.last_seq).toBeGreaterThanOrEqual(delivered.seq!);
    expect(hello2.body.acked_cmd_seq).toBe(send.seq);
    await h.console.waitFor((f) => f.type === "session.delivered" && f.seq === delivered.seq && f !== delivered, 10_000, "replayed delivered");
    h.console.autoAck = true;
    h.console.command("session.send", { session_id: "s_D", msg_id: "m_3", text: "first" });
    await h.console.waitFor((f) => f.type === "session.delivered" && f.body.msg_id === "m_3" && f.seq! > delivered.seq! + 3, 10_000, "re-sent reply");
    expect(h.log.prompts.length).toBe(promptsBefore);
  });

  it("parks an idle session and resumes it on the next message", async () => {
    h = await startHarness();
    await openAndRelease("s_E");
    h.console.command("session.send", { session_id: "s_E", msg_id: "m_4", text: "one" });
    await h.console.waitType("session.event", (b) => b.kind === "turn_ended");
    h.console.command("node.config", { park_after_s: 1 });
    await new Promise((r) => setTimeout(r, 1100));
    await (h.daemon.sessions as unknown as { parkIdle(): Promise<void> }).parkIdle();
    await h.console.waitType("session.state", (b) => b.session_id === "s_E" && b.state === "parked");
    expect(h.log.closed).toBe(1);
    h.console.command("session.send", { session_id: "s_E", msg_id: "m_5", text: "two" });
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_5");
    expect(h.log.options.length).toBe(2);
    expect(h.log.options[1]!.resume).toBe(h.log.options[0]!.sessionId);
  });

  it("keeps a session with a running background task, then reports the turn the runtime opens when it ends", async () => {
    h = await startHarness();
    await openAndRelease("s_BG");
    const manager = h.daemon.sessions as unknown as { parkIdle(all?: boolean): Promise<void>; drainBlockers(): number; sessions: Map<string, { idle: boolean }> };
    h.console.command("session.send", { session_id: "s_BG", msg_id: "m_bg", text: "bg 2500" });
    await h.console.waitType("session.event", (b) => b.kind === "turn_ended");
    // The ambient watcher is not activity: one task, not two.
    await h.console.waitType("session.state", (b) => b.session_id === "s_BG" && b.state === "active" && b.background_tasks === 1);
    h.console.command("node.config", { park_after_s: 1 });
    await new Promise((r) => setTimeout(r, 1100));
    await manager.parkIdle();
    await manager.parkIdle(true); // the drain's sweep, and a max_active_sessions eviction, use the same idle check
    expect(manager.sessions.get("s_BG")!.idle).toBe(false);
    expect(manager.drainBlockers()).toBe(1);
    expect(h.log.closed).toBe(0);

    const before = h.console.frames.length;
    await h.console.waitFor((f) => f.type === "session.event" && f.body.kind === "turn_ended" && h.console.frames.indexOf(f) >= before, 10_000, "turn after the task");
    const after = h.console.frames.slice(before);
    const started = after.find((f) => f.type === "session.event" && f.body.kind === "turn_started")!;
    expect(started.body.trigger_msg_ids).toEqual([]);
    expect(after.find((f) => f.type === "session.event" && f.body.kind === "text" && f.body.final)!.body.text).toBe("GOT done");
    const states = after.filter((f) => f.type === "session.state").map((f) => [f.body.state, f.body.background_tasks]);
    expect(states).toEqual([["active", undefined], ["turn_running", undefined], ["active", undefined]]);
    // A background subagent's reply after the turn's result is not the turn's text.
    expect(h.console.ofType("session.event").some((f) => f.body.text === "subagent chatter")).toBe(false);

    expect(manager.sessions.get("s_BG")!.idle).toBe(true);
    expect(manager.drainBlockers()).toBe(0);
    await manager.parkIdle(true);
    await h.console.waitType("session.state", (b) => b.session_id === "s_BG" && b.state === "parked");
    expect(h.log.closed).toBe(1);
  });

  it("queues sessions beyond max_active_sessions by parking the idle one", async () => {
    h = await startHarness();
    h.console.command("node.config", { max_active_sessions: 1 });
    await openAndRelease("s_F");
    h.console.command("session.open", claudeOpen("s_G"));
    await h.console.waitType("session.opened", (b) => b.session_id === "s_G");
    await h.console.waitType("session.state", (b) => b.session_id === "s_F" && b.state === "parked");
    expect(h.daemon.sessions.stats.active).toBe(1);
    const report = h.daemon.sessions.report().sessions.map((s) => [s.session_id, s.state]);
    expect(report).toEqual(expect.arrayContaining([["s_F", "parked"], ["s_G", "active"]]));
  });

  it("starts every session when no limit is set", async () => {
    h = await startHarness({ maxActive: undefined });
    expect(h.console.ofType("hello")[0]!.body.capacity.max_active_sessions).toBeUndefined();
    const ids = ["s_U1", "s_U2", "s_U3", "s_U4", "s_U5", "s_U6"];
    for (const id of ids) await openAndRelease(id);
    expect(h.daemon.sessions.stats).toMatchObject({ active: ids.length, parked: 0, queued: 0 });
    expect(h.console.ofType("session.state").some((f) => f.body.state === "parked" || f.body.state === "queued")).toBe(false);
  });

  it("never parks a session that is still starting to make room for another", async () => {
    // Before: s_K, still waiting for its initialize answer, counted as idle, so opening s_L parked
    // it and closed its query: "Query closed before initialize was sent" → spawn_failed.
    const log: FakeQueryLog = { options: [], prompts: [], closed: 0, interrupts: 0, modes: [] };
    const base = fakeQueryFactory(log);
    let releaseInit!: () => void;
    const initGate = new Promise<void>((r) => (releaseInit = r));
    const queryFn = (p: Parameters<typeof base>[0]): Query => {
      const q = base(p);
      if (log.options.length > 1) return q;
      const init = q.initializationResult.bind(q);
      q.initializationResult = async () => (await initGate, init());
      return q;
    };
    h = await startHarness({ maxActive: 1, queryFn });
    h.console.command("session.open", claudeOpen("s_K"));
    await h.console.waitType("session.state", (b) => b.session_id === "s_K" && b.state === "starting");
    await h.console.waitFor(() => log.options.length === 1, 5000, "s_K query");
    h.console.command("session.open", claudeOpen("s_L"));
    await h.console.waitType("session.state", (b) => b.session_id === "s_L" && b.state === "queued");
    releaseInit();
    await h.console.waitType("session.opened", (b) => b.session_id === "s_K");
    expect(log.closed).toBe(0);
    expect(h.console.ofType("session.event").filter((f) => f.body.code === "spawn_failed")).toEqual([]);
  });

  it("closes a session, cancels its pending tool calls and reports session.closed", async () => {
    h = await startHarness();
    await openAndRelease("s_H");
    h.console.command("session.send", { session_id: "s_H", msg_id: "m_6", text: 'use ask_lead {"question":"which db?"}' });
    const call = await h.console.waitType("tool.call");
    h.console.command("session.close", { session_id: "s_H", open_gen: 1, reason: "thread_done" });
    await h.console.waitType("tool.cancel", (b) => b.call_id === call.body.call_id && b.reason === "session_closed");
    await h.console.waitType("session.closed", (b) => b.session_id === "s_H");
    h.console.command("session.send", { session_id: "s_H", msg_id: "m_7", text: "x" });
    await h.console.waitType("error", (b) => b.code === "unknown_session");
  });

  it("interrupts, changes mode and streams deltas while watched", async () => {
    h = await startHarness();
    await openAndRelease("s_M");
    h.console.command("session.interrupt", { session_id: "s_M", reason: "user_stop" });
    expect((await h.console.waitType("session.interrupted")).body).toEqual({ session_id: "s_M", open_gen: 1, queued_msg_ids: [] });
    expect(h.log.interrupts).toBe(1);
    h.console.command("session.set_mode", { session_id: "s_M", permission_mode: "bypassPermissions" });
    await h.console.waitType("error", (b) => b.code === "unsupported");
    h.console.command("session.set_mode", { session_id: "s_M", permission_mode: "acceptEdits" });
    h.console.command("session.watch", { session_id: "s_M", on: true });
    h.console.command("session.send", { session_id: "s_M", msg_id: "m_w", text: "watch me" });
    await h.console.waitType("session.event", (b) => b.session_id === "s_M" && b.kind === "turn_ended");
    expect(h.console.ofType("stream.delta").map((f) => f.body.text).join("")).toBe("echo: watch me");
    expect(h.log.modes).toEqual(["acceptEdits"]);
  });

  it("streams the reply as session.text_delta under the segment_id of its text events", async () => {
    h = await startHarness();
    await openAndRelease("s_TD");
    h.console.command("session.send", { session_id: "s_TD", msg_id: "m_td", text: "stream me" });
    await h.console.waitType("session.event", (b) => b.session_id === "s_TD" && b.kind === "turn_ended");
    const deltas = h.console.ofType("session.text_delta").map((f) => f.body);
    const texts = h.console.ofType("session.event").map((f) => f.body).filter((b) => b.session_id === "s_TD" && b.kind === "text");
    // each runtime delta goes out at once as its own frame, before the segment's text event
    expect(deltas.map((d) => [d.seq, d.text])).toEqual([[0, "echo: st"], [1, "ream me"]]);
    expect(texts.map((t) => [t.final, t.segment_id])).toEqual([[false, deltas[0].segment_id], [true, deltas[0].segment_id]]);
    expect(deltas[0].segment_id).toMatch(/^t_.+:0$/);
    const frames = h.console.frames;
    const firstText = frames.findIndex((f) => f.type === "session.event" && f.body.session_id === "s_TD" && f.body.kind === "text");
    expect(frames.findLastIndex((f) => f.type === "session.text_delta")).toBeLessThan(firstText);
    // the next turn: a new segment, seq from 0 again
    h.console.command("session.send", { session_id: "s_TD", msg_id: "m_td2", text: "again" });
    await h.console.waitType("session.event", (b) => b.session_id === "s_TD" && b.kind === "turn_ended" && h!.console.ofType("session.text_delta").length > 2);
    const next = h.console.ofType("session.text_delta").slice(2).map((f) => f.body);
    expect(next.map((d) => d.seq)).toEqual([0, 1]);
    expect(next[0].segment_id).not.toBe(deltas[0].segment_id);
  });

  it("sends no session.text_delta to a console without text_delta", async () => {
    h = await startHarness();
    h.console.welcomeDrop.push("text_delta");
    await h.restart();
    await h.console.waitFor(() => h.console.ofType("sessions.report").length >= 2, 5000, "reconnect");
    await openAndRelease("s_TX");
    h.console.command("session.send", { session_id: "s_TX", msg_id: "m_tx", text: "quiet" });
    await h.console.waitType("session.event", (b) => b.session_id === "s_TX" && b.kind === "turn_ended");
    expect(h.console.ofType("session.text_delta")).toEqual([]);
  });

  it("switches the model of a running session (Query.setModel) and reports it with turn_ended", async () => {
    h = await startHarness();
    await openAndRelease("s_MD");
    h.console.command("session.send", { session_id: "s_MD", msg_id: "m_md1", text: "hi" });
    expect((await h.console.waitType("session.event", (b) => b.kind === "turn_ended" && b.session_id === "s_MD")).body.model).toBe("claude-opus-5-5");
    h.console.command("session.set_mode", { session_id: "s_MD", model: "claude-haiku-x" });
    await h.console.waitFor(() => (h.log.models ?? []).length === 1, 5000, "setModel");
    expect(h.log.models).toEqual(["claude-haiku-x"]);
    h.console.command("session.send", { session_id: "s_MD", msg_id: "m_md2", text: "again" });
    await h.console.waitType("session.event", (b) => b.kind === "turn_ended" && b.session_id === "s_MD" && b.model === "claude-haiku-x");
    expect(h.log.modes).toEqual([]);
  });

  it("reports the session's models and switches mode, model and effort at once with session.mode_set (session_controls)", async () => {
    h = await startHarness();
    expect(h.console.ofType("hello")[0]!.body.features).toContain("session_controls");
    const opened = await openAndRelease("s_SC", { claude: { ...claudeOpen("s_SC").claude, effort: "high" } });
    expect(opened.body.init.effort).toBe("high");
    expect(opened.body.init.models).toEqual([
      { id: "claude-opus-5-5", name: "Opus 5.5", description: "For complex work", efforts: ["low", "medium", "high", "xhigh", "max"], supports_auto: true, default: true },
      { id: "claude-haiku-x", name: "Haiku X", efforts: ["low", "medium", "high"], supports_auto: true },
      { id: "claude-haiku-4-5-20251001", name: "Haiku 4.5", efforts: [], supports_auto: false },
    ]);
    h.console.command("session.set_mode", { session_id: "s_SC", permission_mode: "plan", model: "claude-haiku-x", effort: "low", request_id: "r1" });
    const set = await h.console.waitType("session.mode_set", (b) => b.request_id === "r1");
    expect(set.body).toEqual({ session_id: "s_SC", open_gen: 1, request_id: "r1", ok: true, permission_mode: "plan", model: "claude-haiku-x", effort: "low", applies: "now" });
    expect(h.log.modes).toEqual(["plan"]);
    expect(h.log.flags).toEqual([{ effortLevel: "low" }]);
    h.console.command("session.set_mode", { session_id: "s_SC", permission_mode: "bypassPermissions", request_id: "r2" });
    const refused = await h.console.waitType("session.mode_set", (b) => b.request_id === "r2");
    expect(refused.body).toMatchObject({ ok: false, permission_mode: "plan", model: "claude-haiku-x", effort: "low" });
    expect(refused.body.error).toMatch(/allow_dangerously_skip_permissions/);
    // A model without the effort in force (t45): the old level is dropped, not reported.
    h.console.command("session.set_mode", { session_id: "s_SC", model: "claude-haiku-4-5-20251001", request_id: "r4" });
    const dropped = await h.console.waitType("session.mode_set", (b) => b.request_id === "r4");
    expect(dropped.body).toEqual({ session_id: "s_SC", open_gen: 1, request_id: "r4", ok: true, permission_mode: "plan", model: "claude-haiku-4-5-20251001", applies: "now" });
    h.console.command("session.set_mode", { session_id: "s_SC", model: "claude-haiku-x", request_id: "r5" });
    const back = await h.console.waitType("session.mode_set", (b) => b.request_id === "r5");
    expect(back.body).not.toHaveProperty("effort");
  });

  it("opens a prefer_auto session in auto when its model supports it, else stays in default", async () => {
    h = await startHarness();
    const auto = await openAndRelease("s_PA", { claude: { ...claudeOpen("s_PA").claude, prefer_auto: true } });
    expect(auto.body.init.permission_mode).toBe("auto");
    expect(h.log.options[0]!.permissionMode).toBe("default");
    const plain = await openAndRelease("s_PD", { claude: { ...claudeOpen("s_PD").claude, model: "claude-haiku-4-5-20251001", prefer_auto: true } });
    expect(plain.body.init.permission_mode).toBe("default");
    expect(h.log.modes).toEqual(["auto"]);
    h.console.command("session.set_mode", { session_id: "s_PD", permission_mode: "auto", request_id: "r3" });
    expect((await h.console.waitType("session.mode_set", (b) => b.request_id === "r3")).body).toMatchObject({ ok: false, permission_mode: "default", error: expect.stringMatching(/auto mode unavailable/) });
  });

  it("restarts a crashed session by resuming it", async () => {
    h = await startHarness({ crashDelaysMs: [10, 10, 10] });
    await openAndRelease("s_N");
    h.console.command("session.send", { session_id: "s_N", msg_id: "m_n1", text: "hi" });
    await h.console.waitType("session.event", (b) => b.kind === "turn_ended");
    h.console.command("session.send", { session_id: "s_N", msg_id: "m_n2", text: "crash" });
    await h.console.waitType("session.state", (b) => b.state === "starting" && b.detail === "restarting after crash");
    await h.console.waitFor(() => h.log.options.length === 2, 5000, "restart");
    expect(h.log.options[1]!.resume).toBe(h.log.options[0]!.sessionId);
    await h.console.waitType("session.state", (b) => b.state === "active" && h.log.options.length === 2);
  });

  it("refuses a cwd outside the root", async () => {
    h = await startHarness();
    h.console.command("session.open", claudeOpen("s_I", 1, { cwd: "../escape" }));
    const err = await h.console.waitType("session.event", (b) => b.kind === "error");
    expect(err.body).toMatchObject({ code: "spawn_failed", fatal: true });
    expect(err.body.message).toMatch(/outside/);
    await h.console.waitType("session.state", (b) => b.state === "crashed");
    expect(h.console.ofType("session.opened")).toEqual([]);
  });

  describe("while the node drains for an update", () => {
    const sessions = () => (h.daemon as unknown as { sessions: { drain(): void; drainBlockers(): number } }).sessions;
    const delivered = () => h.console.ofType("session.delivered").map((f) => f.body.msg_id);
    const tools = (resumable: boolean) => claudeOpen("x").platform_tools.map((t) => (t.name === "ask_lead" ? { ...t, resumable } : t));
    async function idle(id: string, extra: Record<string, unknown> = {}) {
      await openAndRelease(id, extra);
      h.console.command("session.send", { session_id: id, msg_id: `m_${id}_0`, text: "before" });
      await h.console.waitType("session.event", (b) => b.kind === "turn_ended" && b.session_id === id);
    }
    /** The update's drain (Updater → SessionManager.drain), waiting until it parked the session. */
    async function drainParking(id: string) {
      sessions().drain();
      await h.console.waitType("session.state", (b) => b.session_id === id && b.state === "parked");
    }

    it("delivers a message for an idle session at once while another session's background task holds the drain up", async () => {
      h = await startHarness();
      await openAndRelease("s_BGD");
      h.console.command("session.send", { session_id: "s_BGD", msg_id: "m_bgd", text: "bg 10000" });
      await h.console.waitType("session.state", (b) => b.session_id === "s_BGD" && b.state === "active" && b.background_tasks === 1);
      await idle("s_COORD");
      await drainParking("s_COORD");
      h.console.command("session.send", { session_id: "s_COORD", msg_id: "m_user", text: "are you there?" });
      await h.console.waitType("session.delivered", (b) => b.msg_id === "m_user", 2000);
      await h.console.waitType("session.event", (b) => b.kind === "turn_ended" && b.session_id === "s_COORD" && b.text !== "echo: before");
      expect(h.log.prompts).toContain("are you there?");
      expect(sessions().drainBlockers()).toBe(1); // the background task still runs
    });

    it("starts a session the drain parked again for a message, and its turn holds the drain up until it ends", async () => {
      h = await startHarness();
      await idle("s_PK", { platform_tools: tools(false) });
      await drainParking("s_PK");
      expect(sessions().drainBlockers()).toBe(0);
      h.console.command("session.send", { session_id: "s_PK", msg_id: "m_pk", text: 'use ask_lead {"question":"which db?"}' });
      await h.console.waitType("session.delivered", (b) => b.msg_id === "m_pk", 2000);
      expect(h.log.options).toHaveLength(2);
      expect(h.log.options[1]!.resume).toBe(h.log.options[0]!.sessionId);
      const call = await h.console.waitType("tool.call", (b) => b.session_id === "s_PK");
      expect(sessions().drainBlockers()).toBe(1);
      h.console.command("tool.result", { session_id: "s_PK", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "pg" }] });
      await h.console.waitFor(() => h.console.ofType("session.event").filter((f) => f.body.kind === "turn_ended" && f.body.session_id === "s_PK").length === 2, 5000, "turn end");
      expect(sessions().drainBlockers()).toBe(0);
    });

    it("hands a message to a running turn mid-turn, whether or not the turn holds the drain up", async () => {
      h = await startHarness();
      await openAndRelease("s_RT", { platform_tools: tools(true) });
      await openAndRelease("s_NR", { platform_tools: tools(false) });
      for (const id of ["s_RT", "s_NR"]) h.console.command("session.send", { session_id: id, msg_id: `m_${id}`, text: 'use ask_lead {"question":"which db?"}' });
      await h.console.waitFor(() => h.console.ofType("tool.call").length === 2, 5000, "tool calls");
      // A turn waiting only on a resumable platform tool survives the restart: it does not hold the drain up.
      expect(sessions().drainBlockers()).toBe(1);
      sessions().drain();
      for (const id of ["s_RT", "s_NR"]) h.console.command("session.send", { session_id: id, msg_id: `m_${id}_mid`, text: "while waiting" });
      await h.console.waitFor(() => delivered().includes("m_s_RT_mid") && delivered().includes("m_s_NR_mid"), 2000, "mid-turn deliveries");
      expect(h.console.ofType("error")).toEqual([]);
    });

    it("opens a session at once instead of deferring it", async () => {
      h = await startHarness();
      sessions().drain();
      h.console.command("session.open", claudeOpen("s_NEW", 1, { first_message: { msg_id: "m_new_first", text: "brief" } }));
      await h.console.waitType("session.opened", (b) => b.session_id === "s_NEW", 2000);
      h.console.command("session.release", { session_id: "s_NEW", open_gen: 1 });
      await h.console.waitType("session.delivered", (b) => b.msg_id === "m_new_first", 2000);
      expect(h.console.ofType("session.state").some((f) => f.body.session_id === "s_NEW" && f.body.state === "queued")).toBe(false);
      expect(h.log.prompts).toEqual(["brief"]);
    });
  });

  describe("node.drain (maintenance hold)", () => {
    async function openWhileHeld(id: string) {
      h.console.command("node.drain", { deadline_s: 600 });
      h.console.command("session.open", claudeOpen(id, 1, { first_message: { msg_id: `m_${id}_first`, text: "brief" } }));
      h.console.command("session.send", { session_id: id, msg_id: `m_${id}_held`, text: "held while draining" });
      await h.console.waitType("session.state", (b) => b.session_id === id && b.state === "queued");
      await new Promise((r) => setTimeout(r, 200));
      expect(h.console.ofType("error")).toEqual([]); // neither busy for the open nor unknown_session for the send
      expect(h.console.ofType("session.opened")).toEqual([]);
      expect(h.log.prompts).toEqual([]);
    }

    // The records a hold leaves are the ones an older daemon's update drain left (rec.deferred, rec.held): both still deliver after the restart.
    it("defers an open and holds its messages until the restart, then opens it and delivers them once", async () => {
      h = await startHarness();
      await openWhileHeld("s_DRR");
      await h.restart();
      const report = await h.console.waitFor((f) => f.type === "sessions.report" && f.body.sessions.length > 0);
      expect(report.body.sessions[0]).toMatchObject({ session_id: "s_DRR", open_gen: 1 });
      await h.console.waitType("session.opened", (b) => b.session_id === "s_DRR");
      h.console.command("session.release", { session_id: "s_DRR", open_gen: 1 });
      await h.console.waitType("session.delivered", (b) => b.msg_id === "m_s_DRR_held");
      await new Promise((r) => setTimeout(r, 200));
      expect(h.console.ofType("session.opened").filter((f) => f.body.session_id === "s_DRR")).toHaveLength(1);
      expect(h.console.ofType("session.delivered").map((f) => f.body.msg_id)).toEqual(["m_s_DRR_first", "m_s_DRR_held"]);
    });

    it("holds messages for an idle session across the restart and delivers them in order", async () => {
      h = await startHarness();
      const id = "s_HR";
      await openAndRelease(id);
      h.console.command("session.send", { session_id: id, msg_id: `m_${id}_0`, text: "before" });
      await h.console.waitType("session.event", (b) => b.kind === "turn_ended" && b.session_id === id);
      h.console.command("node.drain", { deadline_s: 600 });
      for (const n of [1, 2]) h.console.command("session.send", { session_id: id, msg_id: `m_${id}_${n}`, text: `held ${n}` });
      await new Promise((r) => setTimeout(r, 200));
      expect(h.console.ofType("error")).toEqual([]);
      expect(h.console.ofType("session.delivered").map((f) => f.body.msg_id)).toEqual([`m_${id}_0`]);
      await h.restart();
      await h.console.waitType("session.delivered", (b) => b.msg_id === `m_${id}_2`);
      expect(h.console.ofType("session.delivered").map((f) => f.body.msg_id)).toEqual([`m_${id}_0`, `m_${id}_1`, `m_${id}_2`]);
      expect(h.log.prompts.slice(-2)).toEqual(["held 1", "held 2"]);
    });
  });

  it("re-runs sends accepted before a restart, skipping each one the transcript already has", async () => {
    h = await startHarness();
    await openAndRelease("s_RS");
    h.console.command("session.send", { session_id: "s_RS", msg_id: "m_rs0", text: "start" });
    await h.console.waitType("session.event", (b) => b.session_id === "s_RS" && b.kind === "turn_ended");
    await h.daemon.stop();
    // Killed mid-delivery: m_rs1 between turns, m_rs2 / m_rs3 absorbed mid-turn, m_rs4 removed from the
    // queue without its attachment (re-delivered rather than lost), m_rs5 never pushed.
    const tdir = join(h.opts.claudeConfigDir, "projects", "fake");
    const transcript = join(tdir, readdirSync(tdir)[0]!);
    const recs = [
      { type: "user", uuid: msgUuid("m_rs1") },
      { type: "attachment", attachment: { type: "queued_command", source_uuid: msgUuid("m_rs2") } },
      { type: "attachment", attachment: { type: "queued_command", source_uuid: msgUuid("m_rs3") } },
      { type: "queue-operation", operation: "remove", reason: "absorbed_mid_turn", commandUuid: msgUuid("m_rs3") },
      { type: "queue-operation", operation: "remove", commandUuid: msgUuid("m_rs4") },
    ];
    appendFileSync(transcript, recs.map((r) => JSON.stringify(r) + "\n").join(""));
    const received = ["m_rs1", "m_rs2", "m_rs3", "m_rs4", "m_rs5"].map((id, i) => ({
      seq: 900 + i, key: `session.send:${id}`, frame: { v: 2, type: "session.send", id: `c_${id}`, seq: 900 + i, ts: new Date().toISOString(), body: { session_id: "s_RS", open_gen: 1, msg_id: id, text: `text ${id}` } },
    }));
    appendFileSync(join(h.opts.stateDir, "received.jsonl"), received.map((r) => JSON.stringify(r) + "\n").join(""));
    const before = h.log.prompts.length;
    h.daemon = new Daemon(h.opts);
    await h.daemon.start();
    await h.console.waitType("session.delivered", (b) => b.msg_id === "m_rs5");
    expect(h.console.ofType("session.delivered").map((f) => f.body.msg_id)).toEqual(["m_rs0", "m_rs1", "m_rs2", "m_rs3", "m_rs4", "m_rs5"]);
    expect(h.log.prompts.slice(before)).toEqual(["text m_rs4", "text m_rs5"]);
  });

  describe("a message pushed into a running turn", () => {
    const ask = 'use ask_lead {"question":"which db?"}';
    const record = (id: string) => join(h.opts.stateDir, "sessions", `${id}.json`);
    /** A turn waiting on a (non-resumable) tool call takes m_<id>_steer: delivered, not consumed yet. */
    async function pushIntoTurn(id: string) {
      await openAndRelease(id);
      h.console.command("session.send", { session_id: id, msg_id: `m_${id}`, text: ask });
      const call = await h.console.waitType("tool.call", (b) => b.session_id === id);
      h.console.command("session.send", { session_id: id, msg_id: `m_${id}_steer`, text: `steer ${id}` });
      await h.console.waitType("session.delivered", (b) => b.msg_id === `m_${id}_steer`);
      expect(h.log.prompts).not.toContain(`steer ${id}`);
      expect((JSON.parse(readFileSync(record(id), "utf8")).held ?? []).map((m: { msg_id: string }) => m.msg_id)).toEqual([`m_${id}_steer`]);
      return call;
    }
    const steers = (id: string) => h.log.prompts.filter((p) => p === `steer ${id}`).length;
    async function restartKilled(id: string, edit?: () => void) {
      const snapshot = readFileSync(record(id), "utf8"); // what a SIGKILL'd daemon leaves behind
      await h.daemon.stop();
      writeFileSync(record(id), snapshot);
      edit?.();
      const before = h.console.frames.length;
      h.daemon = new Daemon(h.opts);
      await h.daemon.start();
      await reportAfter(before);
    }

    it("is delivered again after the turn is cut by a park and restart", async () => {
      h = await startHarness();
      await pushIntoTurn("s_PK");
      await h.restart();
      await h.console.waitFor(() => steers("s_PK") === 1, 5000, "steer re-delivered");
      await new Promise((r) => setTimeout(r, 200));
      expect(steers("s_PK")).toBe(1);
      expect(JSON.parse(readFileSync(record("s_PK"), "utf8")).held).toBeUndefined();
    });

    it("is delivered again from the record a killed daemon left", async () => {
      h = await startHarness();
      await pushIntoTurn("s_PKILL");
      await restartKilled("s_PKILL");
      await h.console.waitFor(() => steers("s_PKILL") === 1, 5000, "steer re-delivered");
    });

    it("is not delivered again when the transcript shows it was absorbed (queued_command)", async () => {
      h = await startHarness();
      await pushIntoTurn("s_PQ");
      await restartKilled("s_PQ", () => {
        const tdir = join(h.opts.claudeConfigDir, "projects", "fake");
        appendFileSync(join(tdir, readdirSync(tdir)[0]!), JSON.stringify({ type: "attachment", attachment: { type: "queued_command", source_uuid: msgUuid("m_s_PQ_steer") } }) + "\n");
      });
      h.console.command("session.send", { session_id: "s_PQ", msg_id: "m_s_PQ_after", text: "after" });
      await h.console.waitFor(() => h.log.prompts.includes("after"), 5000, "later message");
      expect(steers("s_PQ")).toBe(0);
      expect(h.log.prompts.slice(-1)).toEqual(["after"]);
    });

    it("is delivered once by a single new runtime when the runtime exits, even while the slots are full", async () => {
      h = await startHarness({ maxActive: 1, crashDelaysMs: [50, 50, 50] });
      await pushIntoTurn("s_PX");
      h.console.command("session.open", claudeOpen("s_PX2")); // waits for the only slot
      await h.console.waitType("session.state", (b) => b.session_id === "s_PX2" && b.state === "queued");
      const mgr = (h.daemon as unknown as { sessions: { sessions: Map<string, unknown>; onExit(s: unknown, err: Error): void } }).sessions;
      mgr.onExit(mgr.sessions.get("s_PX"), new Error("claude process ended"));
      await h.console.waitType("session.opened", (b) => b.session_id === "s_PX2");
      await new Promise((r) => setTimeout(r, 300)); // both restart paths now wait for the slot s_PX2 holds
      h.console.command("session.close", { session_id: "s_PX2", open_gen: 1 });
      await h.console.waitFor(() => steers("s_PX") === 1, 5000, "steer re-delivered");
      await new Promise((r) => setTimeout(r, 300));
      expect(steers("s_PX")).toBe(1);
      expect(h.log.options.filter((o) => o.cwd!.endsWith("/s_PX")).length).toBe(2); // the first runtime and one restart
    });

    it("leaves the list once the turn ends normally", async () => {
      h = await startHarness();
      const call = await pushIntoTurn("s_PE");
      h.console.command("tool.result", { session_id: "s_PE", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "pg" }] });
      await h.console.waitFor(() => h.console.ofType("session.state").some((f) => f.body.session_id === "s_PE" && f.body.state === "active" && steers("s_PE") === 1), 5000, "turn end");
      expect(JSON.parse(readFileSync(record("s_PE"), "utf8")).held).toBeUndefined();
      await h.restart();
      await new Promise((r) => setTimeout(r, 300));
      expect(steers("s_PE")).toBe(1);
    });

    it("pushes a priority=next event into the SDK streaming prompt queue with priority=next while busy", async () => {
      h = await startHarness();
      await openAndRelease("s_PN");
      h.console.command("session.send", { session_id: "s_PN", msg_id: "m_pn0", text: ask });
      const started = await h.console.waitType("session.event", (b) => b.session_id === "s_PN" && b.kind === "turn_started");
      const call = await h.console.waitType("tool.call", (b) => b.session_id === "s_PN");
      h.console.command("session.send", { session_id: "s_PN", msg_id: "m_pn_res", text: "[Agent a3 · completed] done", priority: "next", kind: "system" });
      const d1 = await h.console.waitType("session.delivered", (b) => b.msg_id === "m_pn_res");
      expect(d1.body.turn_id).toBe(started.body.turn_id);
      expect((JSON.parse(readFileSync(record("s_PN"), "utf8")).held ?? []).map((m: { msg_id: string }) => m.msg_id)).toEqual(["m_pn_res"]);
      h.console.command("tool.result", { session_id: "s_PN", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "pg" }] });
      await h.console.waitFor(() => (h.log.userMessages ?? []).some((m) => m.text === "[Agent a3 · completed] done"), 5000, "queued next message");
      expect(h.log.userMessages?.find((m) => m.text === "[Agent a3 · completed] done")).toEqual({
        text: "[Agent a3 · completed] done",
        priority: "next",
        uuid: msgUuid("m_pn_res"),
      });
    });
  });

  it("turns orphaned approval requests into cancels after a daemon restart", async () => {
    h = await startHarness();
    await openAndRelease("s_J");
    h.console.autoAck = false;
    h.console.command("session.send", { session_id: "s_J", msg_id: "m_8", text: "run make deploy" });
    const req = await h.console.waitType("approval.request");
    const before = h.console.frames.length;
    await h.restart();
    const cancel = await h.console.waitType("approval.cancel", (b) => b.approval_id === req.body.approval_id);
    expect(cancel.body.reason).toBe("process_restarted");
    const report = await reportAfter(before);
    expect(report.body.sessions[0]).toMatchObject({ session_id: "s_J", state: "parked", pending_approvals: [] });
    const replayed = h.console.frames.filter((f) => f.type === "approval.request" && f.body.approval_id === req.body.approval_id);
    expect(replayed.length).toBe(1);
  });

  it("parks a cut turn with its last tool call, persisted while the turn runs", async () => {
    h = await startHarness();
    await openAndRelease("s_CUT");
    h.console.command("session.send", { session_id: "s_CUT", msg_id: "m_cut", text: "run make deploy" });
    await h.console.waitType("approval.request");
    const cut = { tool: "Bash", input_digest: '{"command":"make deploy"}' };
    const record = join(h.opts.stateDir, "sessions", "s_CUT.json");
    expect(JSON.parse(readFileSync(record, "utf8")).cut).toEqual(cut);
    const before = h.console.frames.length;
    await h.restart();
    expect(h.log.permissions).toEqual([{ behavior: "deny", message: RESTART_DENY, interrupt: false }]); // not "the user doesn't want…"
    await reportAfter(before);
    const parked = h.console.ofType("session.state").filter((f) => f.body.session_id === "s_CUT" && f.body.state === "parked");
    expect(parked.map((f) => f.body.cut)).toEqual([cut]); // the reload does not report it again
    expect(JSON.parse(readFileSync(record, "utf8")).cut).toBeUndefined();
  });

  it("reports the cut of a turn a killed daemon left in its record, ahead of sessions.report", async () => {
    h = await startHarness();
    await openAndRelease("s_KILL");
    await h.daemon.stop();
    const record = join(h.opts.stateDir, "sessions", "s_KILL.json");
    const cut = { tool: "mcp__platform__send_message", input_digest: '{"to":"lead","text":"done"}' };
    writeFileSync(record, JSON.stringify({ ...JSON.parse(readFileSync(record, "utf8")), cut }));
    const before = h.console.frames.length;
    h.daemon = new Daemon(h.opts);
    await h.daemon.start();
    await reportAfter(before);
    const after = h.console.frames.slice(before);
    const parked = after.findIndex((f) => f.type === "session.state" && f.body.session_id === "s_KILL" && f.body.cut);
    expect(after[parked]!.body.cut).toEqual(cut);
    expect(parked).toBeLessThan(after.findIndex((f) => f.type === "sessions.report"));
    expect(JSON.parse(readFileSync(record, "utf8")).cut).toBeUndefined();
  });

  it("clears the last tool call when the turn ends normally", async () => {
    h = await startHarness();
    await openAndRelease("s_NOCUT");
    h.console.command("session.send", { session_id: "s_NOCUT", msg_id: "m_nc", text: "run ls" });
    const req = await h.console.waitType("approval.request");
    h.console.command("approval.resolve", { approval_id: req.body.approval_id, decision: "allow", decided_by: "user:1" });
    await h.console.waitType("session.event", (b) => b.session_id === "s_NOCUT" && b.kind === "turn_ended");
    expect(JSON.parse(readFileSync(join(h.opts.stateDir, "sessions", "s_NOCUT.json"), "utf8")).cut).toBeUndefined();
    const before = h.console.frames.length;
    await h.restart();
    await reportAfter(before);
    expect(h.console.ofType("session.state").some((f) => f.body.session_id === "s_NOCUT" && f.body.cut)).toBe(false);
  });

  it("routes Claude's AskUserQuestion to a blocking ask_user and hands the answers back as the tool input", async () => {
    h = await startHarness();
    await openAndRelease("s_Q");
    const ask = { questions: [{ question: "Switch sessions too?", header: "Sessions", multiSelect: false, options: [{ label: "Switch", description: "Drop JWT" }, { label: "Keep", description: "Keep JWT" }] }] };
    h.console.command("session.send", { session_id: "s_Q", msg_id: "m_q", text: `builtin AskUserQuestion ${JSON.stringify(ask)}` });
    const call = await h.console.waitType("tool.call", (b) => b.tool === "ask_user");
    expect(call.body.args).toEqual({ via: "AskUserQuestion", questions: [{ question: "Switch sessions too?", header: "Sessions", options: [{ label: "Switch", description: "Drop JWT" }, { label: "Keep", description: "Keep JWT" }] }] });
    expect(String(call.body.tool_use_id)).toMatch(/^toolu_AskUserQuestion_/);
    h.console.command("tool.result", { session_id: "s_Q", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "Switch" }],
      structured: { question_id: "q4", answer: "Switch", answers: [{ question: "Switch sessions too?", header: "Sessions", selected: ["Switch"], other: "after the release" }] } });
    const text = await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    expect(text.body.text).toBe('AskUserQuestion ran with {"Switch sessions too?":"Switch, after the release"}');
  });

  it("refuses AskUserQuestion with the reason when the platform call fails", async () => {
    h = await startHarness();
    await openAndRelease("s_Q2");
    h.console.command("session.send", { session_id: "s_Q2", msg_id: "m_q2", text: 'builtin AskUserQuestion {"questions":[{"question":"A?","header":"A","options":[{"label":"x"},{"label":"y"}]}]}' });
    const call = await h.console.waitType("tool.call", (b) => b.tool === "ask_user");
    h.console.command("tool.result", { session_id: "s_Q2", call_id: call.body.call_id, ok: false, content: [{ type: "text", text: "thread archived" }] });
    const text = await h.console.waitType("session.event", (b) => b.kind === "text" && b.final === true);
    expect(text.body.text).toBe("denied: The user did not answer on the platform: thread archived");
  });

  it("reports TodoWrite as a todos event and ExitPlanMode as a plan event", async () => {
    h = await startHarness();
    await openAndRelease("s_T");
    const todos = { todos: [{ content: "Write tests", status: "completed", activeForm: "Writing tests" }, { content: "Fix bug", status: "in_progress", activeForm: "Fixing bug" }, { content: "Ship", status: "pending", activeForm: "Shipping" }] };
    h.console.command("session.send", { session_id: "s_T", msg_id: "m_t", text: `builtin TodoWrite ${JSON.stringify(todos)}` });
    const ev = await h.console.waitType("session.event", (b) => b.kind === "todos");
    expect(ev.body.todos).toEqual([{ content: "Write tests", status: "completed", active_form: "Writing tests" }, { content: "Fix bug", status: "in_progress", active_form: "Fixing bug" }, { content: "Ship", status: "pending", active_form: "Shipping" }]);
    const plans = join(h.opts.claudeConfigDir, "plans");
    mkdirSync(plans, { recursive: true });
    writeFileSync(join(plans, "p.md"), "# Plan\n\n1. Do it");
    h.console.command("session.send", { session_id: "s_T", msg_id: "m_p", text: `builtin ExitPlanMode ${JSON.stringify({ planFile: join(plans, "p.md") })}` });
    const plan = await h.console.waitType("session.event", (b) => b.kind === "plan");
    expect(plan.body.plan).toBe("# Plan\n\n1. Do it");
    const tools = h.console.ofType("session.event").map((f) => f.body).filter((b) => b.kind === "tool_started" || b.kind === "tool_ended");
    expect(tools[0]).toMatchObject({ kind: "tool_started", tool: "TodoWrite", input: expect.stringContaining('"content": "Write tests"') });
    expect(tools[1]).toMatchObject({ kind: "tool_ended", ok: true });
    expect(tools[1]).not.toHaveProperty("output"); // an empty response carries no output
    await h.console.waitFor(() => h!.console.ofType("session.event").filter((f) => f.body.kind === "tool_ended").length >= 2);
    const ended = h.console.ofType("session.event").map((f) => f.body).filter((b) => b.kind === "tool_ended");
    expect(ended[1]!.output).toContain('"filePath"');
  });

  it("answers resume_failed when a parked session's transcript is gone, without a closed state first", async () => {
    h = await startHarness();
    await openAndRelease("s_R");
    h.console.command("session.send", { session_id: "s_R", msg_id: "m_r1", text: "remember the word heron" });
    await h.console.waitType("session.event", (b) => b.kind === "turn_ended");
    await (h.daemon.sessions as unknown as { park(s: unknown): Promise<void>; sessions: Map<string, unknown> }).park((h.daemon.sessions as unknown as { sessions: Map<string, unknown> }).sessions.get("s_R"));
    await h.console.waitType("session.state", (b) => b.session_id === "s_R" && b.state === "parked");
    rmSync(join(h.opts.claudeConfigDir, "projects"), { recursive: true, force: true });
    h.console.command("session.send", { session_id: "s_R", msg_id: "m_r2", text: "what was the word?" });
    const opened = await h.console.waitType("session.opened", (b) => b.session_id === "s_R" && b.resume_failed === true);
    expect(opened.body.error).toMatch(/not found/);
    expect(h.console.ofType("session.state").some((f) => f.body.session_id === "s_R" && f.body.state === "closed")).toBe(false);
    expect(h.daemon.sessions.report().sessions.map((x) => x.session_id)).not.toContain("s_R");
  });

  it("answers resume_failed when a crashed session cannot be resumed", async () => {
    h = await startHarness({ crashDelaysMs: [10, 10, 10] });
    await openAndRelease("s_X");
    h.console.command("session.send", { session_id: "s_X", msg_id: "m_x1", text: "hi" });
    await h.console.waitType("session.event", (b) => b.kind === "turn_ended");
    rmSync(join(h.opts.claudeConfigDir, "projects"), { recursive: true, force: true });
    h.console.command("session.send", { session_id: "s_X", msg_id: "m_x2", text: "crash" });
    const opened = await h.console.waitType("session.opened", (b) => b.session_id === "s_X" && b.resume_failed === true);
    expect(opened.body.open_gen).toBe(1);
    expect(h.log.options.length).toBe(1);
  });
});
