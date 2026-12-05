// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import AgentsPill from "@/components/app/agents/AgentsPill.vue";
import AgentsView from "@/components/app/agents/AgentsView.vue";
import { appendTail, countsLine, defLine, errorKindLabel, resultFacts, runCounts, runDuration, runMessageable, sortRuns, type AgentRun } from "@/components/app/agents/agents";
import { runTags } from "@/lib/office";
import { thread } from "./fixtures";

const run = (handle: string, status: AgentRun["status"], extra: Partial<AgentRun> = {}): AgentRun => ({
  id: `ar_${handle}`,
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
  attempts: 0,
  error_kind: "",
  created_at: "2026-12-05T10:00:00Z",
  started_at: null,
  finished_at: null,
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

  it("puts run tags on desks: an employee's own, a role's spread over its members", () => {
    const emps = [
      { id: "e1", name: "dev-2", role: "dev", tier: "member" },
      { id: "e2", name: "dev-1", role: "dev", tier: "member" },
      { id: "e3", name: "lead", role: "lead", tier: "lead" },
    ];
    const office = (handle: string, def_kind: "employee" | "role", def_name: string) => ({ handle, def_kind, def_name, thread_no: 7, status: "running" });
    const tags = runTags(emps, [office("a1", "role", "dev"), office("a2", "role", "dev"), office("a3", "employee", "dev-2"), office("a4", "role", "qa")]);
    expect(tags.get("e2")).toEqual([{ thread_no: 7, label: "dev · a1" }]);
    expect(tags.get("e1")).toEqual([
      { thread_no: 7, label: "dev · a2" },
      { thread_no: 7, label: "dev-2 · a3" },
    ]);
    expect(tags.has("e3")).toBe(false);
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
