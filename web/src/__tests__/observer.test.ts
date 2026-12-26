// @vitest-environment jsdom
import { flushPromises } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { keys } from "@/api/queries";
import type { ObserverView } from "@/api/views";
import Observer from "@/pages/Observer.vue";
import { checkLine, goalLook, isMissing } from "@/pages/overview/observer";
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
});

it("checkLine: a check that found nothing changed counts as looked, a failed one does not", () => {
  const at = (status: string, minutes: number) => ({ status, finished_at: new Date(Date.now() - minutes * 60_000).toISOString() }) as never;
  expect(checkLine({ running: false, check: at("completed", 120), latest: at("skipped", 5) })).toBe("上次检查：5 分钟前");
  expect(checkLine({ running: false, check: at("completed", 120), latest: at("failed", 5) })).toBe("上次检查：2 小时前");
  expect(checkLine({ running: true, check: null, latest: null })).toBe("正在检查");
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

  it("says when it is off, running, or has never looked", async () => {
    serve({});
    const off = await open(view({ enabled: false }));
    expect(off.w.get("[data-observer-off] a").attributes("href")).toBe("/projects/p1/settings");
    expect(off.w.text()).toContain("还没有检查过");
    const failed = await open(view({ latest: { status: "failed", error: "没有可用节点" } as never }));
    expect(failed.w.get("[data-observer-failed]").text()).toContain("没有可用节点");
    const running = await open(view({ running: true }));
    expect(running.w.text()).toContain("正在检查");
    expect(running.w.find("[data-observer-off]").exists()).toBe(false);
  });
});
