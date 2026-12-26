// @vitest-environment jsdom
// What a model writes in Markdown: plain words in one-line places, rendered (never as HTML) as a task's result.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { h, type Component } from "vue";
import { keys } from "@/api/queries";
import type { AgentRunView, ObserverView } from "@/api/views";
import AgentCard from "@/components/app/agents/AgentCard.vue";
import ThreadList from "@/components/app/ThreadList.vue";
import ReviewCard from "@/components/app/cards/ReviewCard.vue";
import ActivityFeed from "@/components/app/inbox/ActivityFeed.vue";
import MilestoneList from "@/components/app/milestones/MilestoneList.vue";
import { taskLine } from "@/components/app/milestones/milestones";
import { taskState } from "@/components/app/thread/task";
import TaskFacts from "@/components/app/thread/TaskFacts.vue";
import { setLocale, type Locale } from "@/i18n";
import { markdownText } from "@/lib/markdown";
import ChangesBox from "@/pages/overview/ChangesBox.vue";
import FindingList from "@/pages/overview/FindingList.vue";
import Observer from "@/pages/Observer.vue";
import { feedEntry, finding, milestone, milestones, project, question, resizeWindow, thread } from "./fixtures";
import { mountPage, serve } from "./mountPage";
import { serverPhase } from "./server/words.mjs";

beforeEach(() => resizeWindow(1440));
afterEach(async () => {
  await setLocale("zh-CN");
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

const RESULT = "### 改动\n\n**结果：**已完成 `登录` 页\n\n- 见 [说明](https://x.dev/a)\n- 测试 **12** 项通过";
const MARKS = /\*\*|###|`|\]\(/;

describe("markdownText", () => {
  it.each([
    [RESULT, "改动\n结果：已完成 登录 页\n见 说明\n测试 12 项通过"],
    ["1. 建表\n2. **接口**", "1. 建表\n2. 接口"],
    ["发版到 <sha> 后 <b>回滚</b>", "发版到 <sha> 后 <b>回滚</b>"],
    ["2**3，`a**b`，snake_case_name", "2**3，a**b，snake_case_name"],
    ["改了 src/**/*.ts", "改了 src/**/*.ts"],
    ["已修复，**改动包括登录…", "已修复，改动包括登录…"], // the server cut it before the closing marks
    ["![图](https://x.dev/a.png)做完了", "做完了"],
    ["", ""],
  ])("%j", (source, want) => expect(markdownText(source)).toBe(want));
});

describe("one-line places show no marks", () => {
  it("the line of a task on the home", () => {
    expect(taskLine(thread(1, { status: "done", pr_number: 4, pr_state: "merged", summary: "**结果：**已完成" })).text).toBe("已合并 PR #4 · 结果：已完成");
    expect(taskLine(thread(1, { status: "failed", summary: "**没跑通**" })).text).toBe("没跑通");
  });

  it("the line of a task in the task list, but not a command to approve", async () => {
    serve({});
    const said = thread(1, { status: "waiting", lead_last: { text: "**进展：**在写测试", at: "" } });
    const asks = question("q", { kind: "approval", text: "Bash", detail: { input: { command: "ls **/*.ts" } } } as never);
    const { w } = await mountPage({ render: () => h(ThreadList, { threads: [said, thread(2, { status: "waiting" })], waitingByThread: new Map([[2, asks]]) }) }, "/", "/");
    expect(w.text()).toContain("进展：在写测试");
    expect(w.text()).toContain("**/*.ts");
  });

  const items = [feedEntry(2, { detail: "**结果：**能记账了" }), feedEntry(1, { kind: "observer_finding", title: "**导出**没人做", detail: "目标里写了 `导出`" })];
  it("你上次看过之后 and 动态", async () => {
    serve({ "POST /api/me/feed/seen": {} });
    const changes = await mountPage({ render: () => h(ChangesBox, { visit: { seenAt: null, items, at: 0 } }) }, "/", "/");
    const feed = await mountPage(ActivityFeed, "/", "/", (qc) => qc.setQueryData(keys.myFeed, { pages: [{ items, next_cursor: null, seen_at: null, unseen: 0 }], pageParams: [undefined] }));
    for (const { w } of [changes, feed]) {
      expect(w.text()).toContain("结果：能记账了");
      expect(w.text()).toContain("导出没人做");
      expect(w.text()).not.toMatch(MARKS);
    }
  });

  it("milestones and the observer", async () => {
    serve({});
    const list = await mountPage({ render: () => h(MilestoneList, { pid: "p1", threads: [] }) }, "/projects/p1/overview", "/projects/:pid/overview", (qc) => {
      qc.setQueryData(keys.milestones("p1"), milestones([milestone("a", { status: "doing", done_when: "**能记账**\n能导出" })]));
      qc.setQueryData(keys.project("p1"), project("p1"));
    });
    expect(list.w.text()).toContain("能记账\n能导出");

    const bad = finding("f1", { title: "**导出**没人做", detail: "目标里写了 `导出`" });
    const check = { id: "c", finished_at: "2026-11-14T10:01:00Z", summary: "**大体**对得上", items: [{ title: "`能记账`", status: "active", threads: [3] }] };
    const view = { enabled: true, running: false, check, latest: null, findings: [bad, { ...bad, id: "f2", status: "handed" }], digests: [{ at: "2026-11-14T10:00:00Z", text: "完成 **2** 个任务" }] } as unknown as ObserverView;
    const page = await mountPage(Observer, "/projects/p1/observer", "/projects/:pid/observer", (qc) => {
      qc.setQueryData(keys.observer("p1"), view);
      qc.setQueryData(keys.project("p1"), project("p1"));
      qc.setQueryData(keys.threads("p1"), []);
    });
    for (const words of ["大体对得上", "能记账", "完成 2 个任务", "目标里写了 导出"]) expect(page.w.text()).toContain(words);
    expect(page.w.text()).not.toMatch(MARKS);
    const findings = await mountPage({ render: () => h(FindingList, { pid: "p1", findings: [bad] }) }, "/", "/");
    expect(findings.w.text()).toContain("导出没人做");
  });

  it("the acceptance card and a run's card", async () => {
    serve({});
    const review = await mountPage({ render: () => h(ReviewCard, { thread: thread(1, { status: "review", pr_number: 4, summary: RESULT }) }) }, "/", "/");
    const run = { id: "r1", handle: "a1", status: "completed", result: { status: "completed", summary: RESULT, deliverables: [], checks: [] } } as unknown as AgentRunView;
    const card = await mountPage({ render: () => h(AgentCard as Component, { run }) }, "/", "/");
    for (const { w } of [review, card]) {
      expect(w.text()).toContain("结果：已完成 登录 页");
      expect(w.text()).not.toMatch(MARKS);
    }
  });
});

describe("a task's result", () => {
  const facts = (summary: string, patch = {}) => {
    serve({});
    return mountPage({ render: () => h(TaskFacts, { pid: "p1", thread: thread(1, { status: "done", summary, ...patch }) }) }, "/projects/p1/threads/1", "/projects/:pid/threads/:no", (qc) => qc.setQueryData(keys.project("p1"), project("p1")));
  };

  it("is rendered as Markdown", async () => {
    const { w } = await facts(RESULT);
    expect(w.get("h3").text()).toBe("改动");
    expect(w.findAll("strong").map((x) => x.text())).toEqual(["结果：", "12"]);
    expect(w.get("li a").attributes("href")).toBe("https://x.dev/a");
    expect(w.text()).not.toMatch(MARKS);
  });

  it("never becomes HTML or an unsafe link", async () => {
    const { w } = await facts('<img src=x onerror="alert(1)"> <script>alert(1)</script> [点我](javascript:alert(1))');
    expect(w.find("img").exists()).toBe(false);
    expect(w.find("script").exists()).toBe(false);
    expect(w.text()).toContain('<img src=x onerror="alert(1)">');
    expect(w.findAll("a").some((a) => /javascript/i.test(a.attributes("href") ?? ""))).toBe(false);
  });

  it("is the pull request when the lead wrote none", async () => {
    expect((await facts("", { pr_number: 9, pr_state: "merged" })).w.text()).toContain("PR #9 已合并");
  });
});

const MERGED: Record<Locale, string> = { "zh-CN": "PR 已合并，等收尾", en: "PR merged; waiting to wrap up", ja: "PR をマージ済み、仕上げ待ち", ko: "PR 병합됨, 마무리 대기" };
it.each(Object.entries(MERGED) as [Locale, string][])("正在做 names the PR once: %s", async (locale, text) => {
  await setLocale(locale);
  const state = taskState(thread(1, { status: "review", pr_number: 240, pr_state: "merged", phase: serverPhase("review merged") }));
  expect(state.text).toBe(text);
  expect(state.note).toBeUndefined(); // no checks to wait for any more
  const checking = taskState(thread(1, { status: "review", pr_number: 240, pr_state: "open", phase: serverPhase("checks auto") }));
  expect(checking.text.match(/PR/g)).toHaveLength(1);
  expect(checking.note).toBeTruthy();
});
