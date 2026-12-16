// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import AgentOutput from "@/components/app/agents/AgentOutput.vue";
import AgentsPill from "@/components/app/agents/AgentsPill.vue";
import AgentsView from "@/components/app/agents/AgentsView.vue";
import {
  appendTail,
  countsLine,
  defLine,
  errorKindLabel,
  resultFacts,
  runCounts,
  runDuration,
  runMessageable,
  sortRuns,
  type AgentRun,
  type AgentRunDetail,
  type AgentRunEntry,
} from "@/components/app/agents/agents";
import { thread } from "./fixtures";

const run = (handle: string, status: AgentRun["status"], extra: Partial<AgentRun> = {}): AgentRun => ({
  id: `ar_${handle}`,
  thread_id: "th12",
  thread_no: 12,
  thread_title: "T12",
  handle,
  title: `T ${handle}`,
  def_kind: "role",
  def_name: "dev",
  runtime: "claude",
  model: "claude-opus-5-5",
  node_id: null,
  node_name: "",
  status,
  queue_reason: "",
  group: "",
  branch: `thread/1/agent/${handle}`,
  merged: false,
  read_only: false,
  progress: "",
  session_id: null,
  timeout_min: 120,
  timeout_at: null,
  warned_at: null,
  attempts: 0,
  error_kind: "",
  created_at: "2026-12-05T10:00:00Z",
  started_at: null,
  finished_at: null,
  usage: { input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cost_usd: 0, turns: 0 },
  result: undefined,
  ...extra,
});

describe("agents logic", () => {
  it("counts, orders and summarises runs", () => {
    const runs = [run("a1", "completed"), run("a10", "running"), run("a2", "queued"), run("a3", "interrupted"), run("a4", "failed")];
    expect(runCounts(runs)).toEqual({ running: 2, queued: 1, done: 2 });
    expect(countsLine(runCounts(runs))).toBe("运行中 2 · 排队 1 · 已结束 2");
    expect(countsLine({ running: 0, queued: 3, done: 0 })).toBe("排队 3");
    expect(sortRuns(runs).map((r) => r.handle)).toEqual(["a3", "a10", "a2", "a4", "a1"]);
  });

  it("measures the duration from start to end or now", () => {
    const now = Date.parse("2026-12-05T10:05:00Z");
    expect(runDuration(run("a1", "queued"), now)).toBe("");
    expect(runDuration(run("a1", "running", { started_at: "2026-12-05T10:00:00Z" }), now)).toBe("5 分");
    expect(runDuration(run("a1", "completed", { started_at: "2026-12-05T10:00:00Z", finished_at: "2026-12-05T10:00:30Z" }), now)).toBe("30 秒");
  });

  it("names the definition and the result facts", () => {
    expect(defLine(run("a1", "running"))).toBe("dev · Claude Code · claude-opus-5-5");
    expect(resultFacts(null)).toBeNull();
    const f = resultFacts({ handle: "a1", status: "completed", commits: { "o/agent-teams": "abcdef1234" }, checks: [{ command: "go test", ok: true }, { command: "npm test", ok: false }] });
    expect(f).toEqual({ shas: ["agent-teams abcdef1"], checks: "检查 1/2 通过", checksOk: false });
  });

  it("takes messages only while going or completed; names why a run ended", () => {
    expect(["queued", "running", "interrupted", "completed"].every((st) => runMessageable({ status: st as AgentRun["status"] }))).toBe(true);
    expect(["failed", "cancelled", "timed_out"].some((st) => runMessageable({ status: st as AgentRun["status"] }))).toBe(false);
    expect(errorKindLabel("node_lost")).toBe("节点掉线");
    expect(errorKindLabel("from_a_newer_server")).toBe("from_a_newer_server");
  });

  it("keeps the tail of the live output", () => {
    expect(appendTail("abc", "def", 4)).toBe("cdef");
    expect(appendTail("", "x")).toBe("x");
  });
});

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

function mountView(routes: Record<string, unknown>, comp: unknown = AgentsView, props: Record<string, unknown> = { thread: thread(12) }) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = input instanceof Request ? input.url : String(input);
    const hit = Object.keys(routes).find((k) => url.includes(k));
    return json(hit ? routes[hit] : {});
  });
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return mount(comp as typeof AgentsView, { props: props as never, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] }, attachTo: document.body });
}

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("AgentsView", () => {
  it("lists the runs with their counts, queue reason and result; cancel only on active runs", async () => {
    const done = run("a1", "completed", { merged: true, result: { handle: "a1", status: "completed", checks: [{ command: "go test", ok: true }] } });
    const queued = run("a2", "queued", { queue_reason: "项目并发已满 6/6" });
    const w = mountView({ "/agents": { items: [done, queued] } });
    await flushPromises();
    expect(w.get("[data-agent-counts]").text()).toBe("排队 1 · 已结束 1");
    const cards = w.findAll("[data-agent]");
    expect(cards.map((c) => c.attributes("data-agent"))).toEqual(["a2", "a1"]);
    expect(cards[0].get("[data-queue-reason]").text()).toBe("项目并发已满 6/6");
    expect(cards[1].text()).toContain("检查 1/1 通过");
    expect(cards[1].text()).toContain("已合并");
    expect(cards[0].findAll("button").map((b) => b.text())).toEqual(["查看输出", "发消息", "取消"]);
    expect(cards[1].findAll("button").map((b) => b.text())).toEqual(["查看输出", "发消息"]);
  });

  it("a failed run shows why in words and takes no message", async () => {
    const w = mountView({ "/agents": { items: [run("a5", "failed", { error_kind: "node_lost" })] } });
    await flushPromises();
    expect(w.get("[data-error-kind]").text()).toBe("节点掉线");
    expect(w.get("[data-agent=a5]").findAll("button").map((b) => b.text())).toEqual(["查看输出"]);
  });

  it("shows an old thread's tasks read only when it has no runs", async () => {
    const task = { id: "t1", thread_no: 12, main_task_id: null, assignee: "", role: "dev", claimed_by: "dev-1", kind: "work", instruction: "Old work", status: "failed", depends_on: [] };
    const w = mountView({ "/agents": { items: [] }, "/tasks": [task] });
    await flushPromises();
    expect(w.text()).toContain("Old work");
    expect(w.findAll("button").filter((b) => b.text().includes("重试"))).toHaveLength(0);
    expect(w.find("[data-agent]").exists()).toBe(false);
  });
});

describe("AgentsPill", () => {
  it("counts running and queued runs in the header, and is gone when none is going", async () => {
    const w = mountView({ "/agents": { items: [run("a1", "running"), run("a2", "queued"), run("a3", "completed")] } }, AgentsPill, { tid: "th12", place: "header" });
    await flushPromises();
    expect(w.get("[data-agents-pill]").text()).toBe("1·排队 1");
    await w.get("[data-agents-pill]").trigger("click");
    expect(w.emitted("open")).toHaveLength(1);
    await w.setProps({ compact: true } as never);
    expect(w.get("[data-agents-pill]").text()).toBe("1");
    vi.restoreAllMocks();
    const idle = mountView({ "/agents": { items: [run("a3", "completed")] } }, AgentsPill, { tid: "th13", place: "header" });
    await flushPromises();
    expect(idle.find("[data-agents-pill]").exists()).toBe(false);
  });
});

const detail = (status: AgentRun["status"], extra: Partial<AgentRunDetail> & { entries?: AgentRunEntry[] } = {}) => ({
  ...run("a1", status, { started_at: "2026-12-05T10:00:05Z", session_id: "s1" }),
  instruction: "改造会话详情",
  inputs: {},
  repos: null,
  output_tail: "",
  timeline: null,
  ...extra,
});
let eid = 0;
const ent = (e: Partial<AgentRunEntry>): AgentRunEntry => ({ id: ++eid, kind: "message", role: "assistant", author: "a1", content: "", created_at: "2026-12-05T10:01:00Z", ...e });
const readTool = (path: string) => ent({ kind: "tool", tool: "Read", category: "read", summary: path, ok: true, duration_ms: 300, output: `contents of ${path}` });

function mountOutput(body: unknown, props: Record<string, unknown> = {}) {
  return mountView({ "/agents/a1": body, "/activity": { items: [] } }, AgentOutput, { tid: "th12", handle: "a1", title: "T a1", threadNo: 12, inline: true, ...props });
}

class FakeSource {
  static last: FakeSource | null = null;
  listeners: Record<string, ((e: MessageEvent) => void)[]> = {};
  constructor(public url: string) {
    FakeSource.last = this;
  }
  addEventListener(type: string, fn: (e: MessageEvent) => void) {
    (this.listeners[type] ??= []).push(fn);
  }
  removeEventListener() {}
  close() {}
  emit(type: string, data: unknown) {
    for (const fn of this.listeners[type] ?? []) fn(new MessageEvent(type, { data: JSON.stringify(data), lastEventId: "1" }));
  }
}

describe("AgentOutput chat (对话)", () => {
  it("renders inline without a drawer, in order, with reads folded and other tools on their own rows", async () => {
    const entries = [
      ent({ kind: "message", role: "lead", content: "改造会话详情" }),
      ent({ kind: "thinking", content: "先看看现有组件" }),
      readTool("web/src/a.ts"),
      readTool("web/src/b.ts"),
      readTool("web/src/a.ts"),
      ent({ kind: "tool", tool: "Bash", category: "shell", summary: "npm test", input: "npm test", output: "ok", ok: true, duration_ms: 1200 }),
      ent({ kind: "tool", tool: "mcp__platform__report_progress", ok: false, summary: "进度" }),
      ent({ kind: "message", role: "user", content: "加个截图" }),
      ent({ content: "好的，**已完成**" }),
    ];
    const w = mountOutput(detail("completed", { entries, finished_at: "2026-12-05T10:05:00Z" }));
    await flushPromises();
    expect(w.find("[data-agent-output-inline]").exists()).toBe(true);
    expect(document.querySelector(".el-drawer")).toBeNull();
    expect(w.get("[data-drawer-tab=timeline]").text()).toBe("对话");
    expect(w.find("[data-open-transcript]").exists()).toBe(false);
    const chat = w.get("[data-agent-chat]");
    const order = chat.findAll("[data-inbound], [data-thinking], [data-explore], [data-tool-row], [data-reply]").map((n) => n.attributes("data-role") ?? n.attributes("data-tool") ?? Object.keys(n.attributes()).find((k) => k.startsWith("data-")));
    expect(order).toEqual(["lead", "data-thinking", "data-explore", "Bash", "report_progress", "user", "data-reply"]);
    expect(chat.get("[data-explore]").text()).toContain("a.ts, b.ts");
    expect(chat.get("[data-reply]").html()).toContain("<strong>已完成</strong>");
    // Folded by default; the explore row opens onto its reads, a read onto its output.
    expect(chat.find("[data-tool-body]").exists()).toBe(false);
    await chat.get("[data-explore] button").trigger("click");
    const reads = chat.get("[data-explore]").findAll("[data-tool-row]");
    expect(reads).toHaveLength(3);
    await reads[0].get("button").trigger("click");
    expect(chat.get("[data-tool-output]").text()).toBe("contents of web/src/a.ts");
    const bash = chat.get("[data-tool=Bash]");
    expect(bash.get("[data-tool-status]").text()).toBe("✓1.2s");
    await bash.get("button").trigger("click");
    expect(bash.get("[data-tool-body] pre").text()).toBe("$ npm test");
    expect(chat.get("[data-tool=report_progress] [data-tool-status]").text()).toBe("✕");
    // Thinking folds, then shows its text.
    expect(chat.get("[data-thinking]").findAll("p")).toHaveLength(0);
    await chat.get("[data-thinking] button").trigger("click");
    expect(chat.get("[data-thinking]").findAll("p").at(-1)?.text()).toBe("先看看现有组件");
    expect(w.get("[data-result-bar]").text()).toContain("已完成");
    await w.get("[data-agent-output-close]").trigger("click");
    expect(w.emitted("close")).toHaveLength(1);
    expect(w.find("[data-agent-chat]").exists()).toBe(true);
  });

  it("synthesizes the chat for an older server: instruction, output tail, summary and result facts", async () => {
    const long = Array.from({ length: 9 }, (_, i) => `第 ${i + 1} 步`).join("\n");
    const w = mountOutput(
      detail("completed", {
        instruction: long,
        output_tail: "测试全绿",
        finished_at: "2026-12-05T10:05:00Z",
        timeline: [{ actor: "", at: "2026-12-05T10:01:00Z", kind: "tool", text: "Bash npm test" }],
        result: { handle: "a1", status: "completed", summary: "交付完成", commits: { "o/agent-teams": "abcdef1234" }, checks: [{ command: "npm test", ok: true }] },
      }),
    );
    await flushPromises();
    const bubble = w.get("[data-inbound]");
    expect(bubble.get("[data-inbound-text]").classes()).toContain("line-clamp-4");
    await bubble.get("[data-inbound-toggle]").trigger("click");
    expect(bubble.get("[data-inbound-text]").classes()).not.toContain("line-clamp-4");
    expect(w.find("[data-tool=Bash]").exists()).toBe(true);
    const replies = w.findAll("[data-reply]");
    expect(replies.map((r) => r.find(".prose").text())).toEqual(["测试全绿", "交付完成"]);
    expect(replies[1].attributes()).toHaveProperty("data-summary");
    expect(w.get("[data-result-bar]").text()).toContain("agent-teams abcdef1");
    expect(w.get("[data-result-bar]").text()).toContain("检查 1/1 通过");
  });

  it("streams live text below the saved entries and drops it once a saved reply holds it", async () => {
    vi.stubGlobal("EventSource", FakeSource);
    const saved = [ent({ kind: "message", role: "lead", content: "开工" })];
    const w = mountOutput(detail("running", { entries: saved }));
    await flushPromises();
    expect(w.find("[data-live-reply]").exists()).toBe(false);
    expect(w.find("[data-working-line]").exists()).toBe(true);
    expect(FakeSource.last?.url).toContain("/api/sessions/s1/stream");
    FakeSource.last?.emit("delta", { text: "正在修改 Agent" });
    FakeSource.last?.emit("delta", { text: "Output.vue" });
    await flushPromises();
    expect(w.get("[data-live-reply]").text()).toContain("正在修改 AgentOutput.vue");
    // The server saved the reply: the live copy goes away (no double).
    vi.mocked(globalThis.fetch).mockImplementation(async (input) => {
      const url = input instanceof Request ? input.url : String(input);
      if (url.includes("/agents/a1")) return json(detail("running", { entries: [...saved, ent({ content: "正在修改 AgentOutput.vue" })] }));
      return json({ items: [] });
    });
    await w.get("[data-agent-composer] textarea").setValue("再加测试");
    await w.get("[data-agent-composer]").trigger("submit");
    await flushPromises();
    expect(w.findAll("[data-reply]")).toHaveLength(1);
    expect(w.find("[data-live-reply]").exists()).toBe(false);
    vi.unstubAllGlobals();
  });

  it("takes the running chat from the stream's entries frames, showing the saved entries until the first one", async () => {
    vi.stubGlobal("EventSource", FakeSource);
    const w = mountOutput(detail("running", { entries: [ent({ kind: "message", role: "lead", content: "开工" })] }));
    await flushPromises();
    expect(w.get("[data-inbound]").text()).toContain("开工");
    const src = FakeSource.last!;
    src.emit("entries", { snapshot: true, entries: [ent({ id: 1, kind: "message", role: "lead", content: "开工（流）" }), ent({ id: 2, kind: "tool", tool: "Bash", summary: "npm test", tool_use_id: "tu1" })] });
    await flushPromises();
    expect(w.get("[data-inbound]").text()).toContain("开工（流）");
    expect(w.get("[data-tool=Bash] [data-tool-status]").text()).toBe("");
    src.emit("entries", { snapshot: false, entries: [ent({ id: 3, kind: "tool", tool: "Bash", summary: "npm test", tool_use_id: "tu1", ok: true, duration_ms: 1500 }), ent({ id: 4, content: "测试通过" })] });
    await flushPromises();
    expect(w.findAll("[data-tool=Bash]")).toHaveLength(1);
    expect(w.get("[data-tool=Bash] [data-tool-status]").text()).toBe("✓1.5s");
    expect(w.get("[data-reply]").text()).toContain("测试通过");
    expect(w.find("[data-legacy-notice]").exists()).toBe(false);
    vi.unstubAllGlobals();
  });

  it("tells a finished run read from the legacy fields that the full record is gone", async () => {
    const w = mountOutput({ ...detail("completed", { entries: [ent({ kind: "message", role: "lead", content: "开工" })], finished_at: "2026-12-05T10:05:00Z" }), entries_source: "legacy" });
    await flushPromises();
    expect(w.get("[data-legacy-notice]").text()).toContain("完整过程记录不可用或已过期");
  });

  it("sends with Enter but not while composing or with Shift", async () => {
    const w = mountOutput(detail("running", { entries: [] }));
    await flushPromises();
    const box = w.get("[data-agent-composer] textarea");
    await box.setValue("你好");
    await box.trigger("keydown", { key: "Enter", shiftKey: true });
    await box.trigger("keydown", { key: "Enter", isComposing: true });
    await flushPromises();
    const posts = () => vi.mocked(globalThis.fetch).mock.calls.filter(([i, init]) => (i instanceof Request ? i.method : init?.method) === "POST");
    expect(posts()).toHaveLength(0);
    await box.trigger("keydown", { key: "Enter" });
    await flushPromises();
    expect(posts()).toHaveLength(1);
  });
});
