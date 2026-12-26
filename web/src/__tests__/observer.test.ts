// @vitest-environment jsdom
import { flushPromises } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { keys } from "@/api/queries";
import type { ObserverView } from "@/api/views";
import Observer from "@/pages/Observer.vue";
import { checkLine, goalLook, isMissing, retryLine } from "@/pages/overview/observer";
import { clock } from "@/lib/utils";
import { finding, project, thread } from "./fixtures";
import { mountPage, serve, writes } from "./mountPage";

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

const view = (patch: Partial<ObserverView> = {}): ObserverView => ({ enabled: true, running: false, check: null, latest: null, findings: [], digests: [], ...patch }) as ObserverView;
const open = (o: ObserverView) =>
  mountPage(Observer, "/projects/p1/observer", "/projects/:pid/observer", (qc) => {
    qc.setQueryData(keys.observer("p1"), o);
    qc.setQueryData(keys.project("p1"), project("p1", { goal: "记账又快又准" }));
    qc.setQueryData(keys.threads("p1"), [thread(3, { title: "记一笔" })]);
  });

it("a point without a task is missing whatever the check called it", () => {
  expect(isMissing({ title: "x", status: "todo", threads: [] })).toBe(true);
  expect(goalLook({ title: "x", status: "active", threads: [] }).label).toBe("没排进计划");
  expect(goalLook({ title: "x", status: "active", threads: [3] }).label).toBe("进行中");
  expect(goalLook({ title: "x", status: "todo", threads: [3] }).label).toBe("未完成");
});

it("checkLine: a check that found nothing changed counts as looked, a failed one does not", () => {
  const at = (status: string, minutes: number) => ({ status, finished_at: new Date(Date.now() - minutes * 60_000).toISOString() }) as never;
  expect(checkLine({ running: false, check: at("completed", 120), latest: at("skipped", 5) })).toBe("上次检查：5 分钟前，和之前相比没有变化，已跳过");
  expect(checkLine({ running: false, check: at("completed", 120), latest: at("failed", 5) })).toBe("上次检查：2 小时前");
  expect(checkLine({ running: true, check: null, latest: null })).toBe("正在检查，最多 15 分钟");
});

it("retryLine: the server's time, today or tomorrow, and nothing when it gives none", () => {
  const now = new Date(2026, 10, 14, 9, 0).getTime();
  const today = new Date(2026, 10, 14, 10, 5).toISOString();
  const tomorrow = new Date(2026, 10, 15, 8, 0).toISOString();
  expect(retryLine(today, now)).toBe(`大约 ${clock(today)} 自动再试一次。`);
  expect(retryLine(today, Date.parse(today))).toBe("很快会自动再试一次。");
  expect(retryLine(tomorrow, now)).toBe(`明天 ${clock(tomorrow)} 左右再检查。`);
  expect(retryLine(undefined, now)).toBe("");
});

describe("the observer's page", () => {
  it("shows each point of the goal with its tasks, and counts the ones nobody does", async () => {
    serve({});
    const check = { id: "c", started_at: "2026-11-14T10:00:00Z", finished_at: "2026-11-14T10:01:00Z", summary: "大体对得上", items: [{ title: "能记账", status: "active", threads: [3] }, { title: "能导出", status: "missing", threads: [] }] };
    const { w } = await open(view({ check: check as never }));
    expect(w.text()).toContain("记账又快又准");
    expect(w.text()).toContain("1 项没有任务负责");
    expect(w.get("[data-goal-items] a").text()).toBe("#3记一笔");
    expect(w.findAll("[data-goal-missing]")).toHaveLength(1);
  });

  it("hands a finding to the coordinator, ignores one, and raises an ignored one again", async () => {
    const calls = serve(Object.fromEntries(["f1", "f2", "f3"].map((id) => [`PATCH /api/projects/p1/observer/findings/${id}`, finding(id)])));
    const { w } = await open(view({ findings: [finding("f1"), finding("f2"), finding("f3", { status: "ignored" }), finding("f4", { status: "handed" })] }));
    for (const button of ["[data-finding=f1] [data-finding-hand]", "[data-finding=f2] [data-finding-ignore]", "[data-findings-handled] button"]) {
      await w.get(button).trigger("click");
      await flushPromises();
    }
    expect(writes(calls).map((c) => [c.path.slice(-2), (c.body as { status: string }).status])).toEqual([["f1", "handed"], ["f2", "ignored"], ["f3", "open"]]);
    expect(w.findAll("[data-findings-handled] button")).toHaveLength(1); // a handed one cannot be taken back
  });

  it("marks the serious findings with a word, open or handled", async () => {
    serve({});
    const { w } = await open(view({ findings: [finding("f1", { severity: "serious" }), finding("f2"), finding("f3", { severity: "serious", status: "handed" })] }));
    expect(w.get("[data-finding=f1]").text()).toContain("严重");
    expect(w.get("[data-finding=f2]").text()).not.toContain("严重");
    expect(w.get("[data-findings-handled]").text()).toContain("严重");
  });

  it("off: says it uses the model quota and switches it on here", async () => {
    const calls = serve({ "PATCH /api/projects/p1": project("p1") });
    const failed = { status: "failed", error: "检查已停止", created_at: "2026-11-14T00:00:00Z", finished_at: "2026-11-14T00:01:00Z" } as never;
    const { w } = await open(view({ enabled: false, latest: failed }));
    expect(w.get("[data-observer-off]").text()).toContain("会用你的模型额度");
    expect(w.find("[data-observer-failed]").exists()).toBe(false); // nothing is tried again while it is off
    await w.get("[data-observer-enable]").trigger("click");
    await flushPromises();
    expect(writes(calls)).toEqual([{ method: "PATCH", path: "/api/projects/p1", body: { observer: true } }]);
  });

  it("failed: says why and when it is tried again, the result before it still shown", async () => {
    serve({});
    const finished = new Date(Date.now() - 60_000).toISOString();
    const check = { status: "completed", finished_at: "2026-11-13T00:01:00Z", summary: "", items: [{ title: "能记账", status: "active", threads: [3] }] } as never;
    const latest = { status: "failed", error: "检查超时", created_at: finished, finished_at: finished };
    const { w } = await open(view({ check, latest: { ...latest, next_try_at: new Date(Date.now() + 60_000).toISOString() } as never }));
    expect(w.get("[data-observer-failed]").text()).toMatch(/检查超时.*(大约 .* 自动再试一次|明天 .* 左右再检查)/);
    expect(w.find("[data-goal-items]").exists()).toBe(true);
    const old = await open(view({ check, latest: latest as never })); // a server that gives no time
    expect(old.w.get("[data-observer-failed]").text()).toContain("检查超时");
    expect(old.w.find("[data-observer-retry]").exists()).toBe(false);
  });

  it("running: says so, also over a failed try before it", async () => {
    serve({});
    const { w } = await open(view({ running: true, latest: { status: "running", error: "", created_at: "", finished_at: null } as never }));
    expect(w.get("[data-observer-state]").text()).toContain("正在检查");
    expect(w.find("[data-observer-off]").exists() || w.find("[data-observer-failed]").exists()).toBe(false);
  });
});
