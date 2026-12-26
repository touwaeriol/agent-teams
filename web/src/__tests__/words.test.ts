// @vitest-environment jsdom
// What the platform words itself (changes, 动态, a rule's findings) shows in the interface language;
// somebody's own words and records without a message stay as they were written.
import { flushPromises } from "@vue/test-utils";
import { afterEach, expect, it, vi } from "vitest";
import { h } from "vue";
import { keys } from "@/api/queries";
import ActivityFeed from "@/components/app/inbox/ActivityFeed.vue";
import { setLocale, type Locale } from "@/i18n";
import ChangesBox from "@/pages/overview/ChangesBox.vue";
import FindingList from "@/pages/overview/FindingList.vue";
import { feedEntry, finding } from "./fixtures";
import { mountPage, serve } from "./mountPage";
import { said } from "./server/words.mjs";

afterEach(async () => {
  await setLocale("zh-CN");
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

const items = [
  feedEntry(3, { kind: "step_done", ...said("title", "#{no} {title}：完成「{step}」等 {n} 个步骤", { no: 12, title: "记账", step: "建表", n: 3 }), ...said("detail", "进度 {done}/{total}", { done: 4, total: 5 }) }),
  feedEntry(2, { title: "#12 记账 已完成", detail: "能记账了" }), // an older record
  feedEntry(1, { kind: "milestone_done", title: "已完成", detail: "任务" }), // a user's words that are also keys
];
const task = { key: "#{no}「{title}」", params: { no: "12", title: "记账" } };
const rule = finding("f1", { source: "rule", thread_no: 12, title: "任务 #12「记账」很久没有推进", title_text: { key: "任务 {task}很久没有推进", params: { task: "#12「记账」" }, nested: { task } }, ...said("detail", "进行中，但一直没有新的动静") });
const goal = finding("f2", { title: "手机没人做", detail: "目标里写了手机" });

const WANT: Record<Locale, [string, string, string, string]> = {
  "zh-CN": ["#12 记账：完成「建表」等 3 个步骤", "进度 4/5", "任务 #12「记账」很久没有推进", "进行中，但一直没有新的动静"],
  en: ['#12 记账: 3 steps done, incl. "建表"', "Progress 4/5", 'Task #12 "记账" has not moved for a long time', "In progress, but nothing new has happened"],
  ja: ["#12 记账：「建表」など 3 ステップ完了", "進捗 4/5", "タスク #12「记账」が長く進んでいません", "進行中ですが、新しい動きがありません"],
  ko: ['#12 记账: "建表" 등 3개 단계 완료', "진척 4/5", '작업 #12 "记账"이(가) 오래 진척이 없습니다', "진행 중이지만 새로운 움직임이 없습니다"],
};

it.each(Object.entries(WANT) as [Locale, (typeof WANT)[Locale]][])("%s", async (locale, [title, detail, alert, why]) => {
  await setLocale(locale);
  serve({ "POST /api/me/feed/seen": {} });
  const changes = await mountPage({ render: () => h(ChangesBox, { visit: { seenAt: null, items, at: 0 } }) }, "/", "/");
  expect(changes.w.findAll("[data-change] > span:first-child").map((x) => x.text())).toEqual([title, "#12 记账 已完成", "已完成"]);
  expect(changes.w.get("[data-change='3']").text()).toContain(detail);

  const feed = await mountPage(ActivityFeed, "/", "/", (qc) => qc.setQueryData(keys.myFeed, { pages: [{ items, next_cursor: null, seen_at: null, unseen: 0 }], pageParams: [undefined] }));
  await flushPromises();
  const rows = feed.w.findAll("[data-activity]").map((x) => x.text());
  expect(rows[0]).toContain(title);
  expect(rows[0]).toContain(detail);
  expect(rows[1]).toContain("能记账了");
  expect(rows[2]).toContain("任务");

  const findings = await mountPage({ render: () => h(FindingList, { pid: "p1", findings: [rule, goal] }) }, "/", "/");
  expect(findings.w.get("[data-finding=f1]").text()).toContain(alert);
  expect(findings.w.get("[data-finding=f1] p").text()).toBe(why);
  expect(findings.w.get("[data-finding=f2]").text()).toContain("手机没人做");
});
