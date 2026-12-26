import { describe, expect, it } from "vitest";
import {
  ACCEPTANCE_LABEL, approvalCardStatus, approvalCommand, busyElsewhereText, reviewNote, checkLook, deliverableKind, mainProgress, markTone, memberDoing, memberTone, mergeLook, openForUser,
  projectTint, onePRLook, prLook, questionLine, taskLook, taskTitle, threadBases, threadKind, threadLine, threadLook, threadPRs, INK,
} from "@/lib/present";
import { WAITING_KINDS } from "@/components/app/cards/waiting";
import { taskState } from "@/components/app/thread/task";
import { question, task, thread } from "./fixtures";

const counts = (c: Partial<ReturnType<typeof thread>["counts"]>) => ({ ...thread(1).counts, ...c });

describe("threadKind / markTone", () => {
  it("review and finished states win", () => {
    expect(threadKind(thread(1, { status: "review", counts: counts({ questions_open: 2 }) }))).toBe("review");
    expect(threadKind(thread(1, { status: "done" }))).toBe("done");
  });
  it("an open card (question or approval) makes it 等你处理, as in the list", () => {
    expect(threadKind(thread(1, { counts: counts({ questions_open: 1, waiting: 1 }) }))).toBe("wait");
    expect(threadKind(thread(1, { counts: counts({ approvals_open: 1, waiting: 1 }) }))).toBe("wait");
    expect(markTone(thread(1, { counts: counts({ approvals_open: 1, waiting: 1 }) }))).toBe(INK.wait);
  });
  it("paused and queued", () => {
    expect(threadKind(thread(1, { status: "paused" }))).toBe("paused");
    expect(threadKind(thread(1, { status: "queued" }))).toBe("queued");
    expect(markTone(thread(1, { status: "done" }))).toBe(INK.gray);
  });
});

describe("lines", () => {
  it("threadLine prefers the waiting question, then PR state, then the lead", () => {
    expect(threadLine(thread(1), question("q", { kind: "approval", detail: { input: { command: "ls" } } }))).toBe("dev-2 请求执行 ls");
    expect(threadLine(thread(1, { status: "review", pr_number: 41 }))).toBe("PR #41 等你验收");
    expect(threadLine(thread(1, { status: "done", pr_number: 39 }))).toBe("PR #39 已合并到 main");
    expect(threadLine(thread(1, { lead_last: { text: "进展", at: "" } }))).toBe("进展");
    expect(threadLine(thread(1, { status: "queued", queue_position: 2 }))).toContain("2");
  });
  it("questionLine names the lead as 组长", () => {
    expect(questionLine(question("q", { asker: "lead-13", text: "选哪个" }))).toBe("组长问：选哪个");
  });
  it("approvalCommand falls back through command, title, tool + input, text", () => {
    expect(approvalCommand({ detail: { input: { file_path: "/a" } }, text: "" })).toBe("/a");
    expect(approvalCommand({ detail: { title: "写文件" }, text: "" })).toBe("写文件");
    expect(approvalCommand({ detail: { tool_name: "Edit", input: { x: 1 } }, text: "" })).toBe('Edit {"x":1}');
    expect(approvalCommand({ detail: {}, text: "原文" })).toBe("原文");
  });
});

describe("progress and lists", () => {
  it("mainProgress uses counts or the list", () => {
    expect(mainProgress(thread(1, { counts: counts({ main_total: 4, main_done: 2 }) })).pct).toBe("50%");
    const t = thread(1, { main_tasks: [{ id: "a", pos: 1, title: "", status: "done", auto_done: true, tasks_total: 0, tasks_done: 0 }] });
    expect(mainProgress(t).text).toBe("1 / 1");
  });
  it("openForUser keeps open user questions, oldest first", () => {
    const list = [question("b", { created_at: "2026-01-02T00:00:00Z" }), question("a", { created_at: "2026-01-01T00:00:00Z" }), question("c", { audience: "lead" }), question("d", { status: "answered" })];
    expect(openForUser(list).map((q) => q.id)).toEqual(["a", "b"]);
  });
});

describe("tasks", () => {
  it("taskLook marks pending tasks with unfinished dependencies as 等依赖", () => {
    const all = [task("t1", { status: "running" }), task("t2", { depends_on: ["t1"] })];
    expect(taskLook(all[1], all).label).toBe("等依赖");
    expect(taskLook(task("t3"), all).label).toBe("待领取");
  });
  it("taskTitle takes the first line", () => expect(taskTitle(task("x"))).toBe("do x"));
});

describe("looks", () => {
  it("members", () => {
    expect(memberTone({ status: null, node: null })).toBe(INK.idle);
    expect(memberTone({ status: { state: "raising_hand" }, node: null })).toBe(INK.wait);
    expect(memberTone({ status: { state: "typing" }, node: null, busy_elsewhere: true })).toBe(INK.gray);
    expect(busyElsewhereText({ busy_elsewhere: true, thread_no: 12 })).toBe("在 #12 忙");
    expect(busyElsewhereText({ busy_elsewhere: false, thread_no: 12 })).toBe("");
    expect(memberDoing({ status: { state: "typing" } })).toBe("写代码");
    expect(memberDoing({ status: { state: "typing", bubble: "改 A" } })).toBe("改 A");
  });
  it("merge, checks, PR, deliverable kinds, tints", () => {
    expect(mergeLook("merged").label).toBe("已合并");
    expect(mergeLook("weird").label).toBe("weird");
    expect(checkLook({ status: "completed", conclusion: "success" }).label).toBe("通过");
    expect(checkLook({ status: "completed", conclusion: "failure" }).tone).toBe(INK.bad);
    expect(checkLook({ status: "in_progress", conclusion: null }).label).toBe("运行中");
    expect(prLook({ pr_number: null, pr_state: null, status: "running" }).label).toContain("全部步骤");
    expect(prLook({ pr_number: 3, pr_state: "merged", status: "done" }).label).toBe("PR #3 已合并");
    const repos = [
      { repo: "o/web", base_branch: "dev", branch_created: true, pr_number: 7, pr_url: "https://github.com/o/web/pull/7", pr_state: "open" },
      { repo: "o/api", base_branch: "main", branch_created: true, pr_number: 8, pr_url: "https://github.com/o/api/pull/8", pr_state: "open" },
      { repo: "o/docs", base_branch: "", branch_created: false, pr_number: null, pr_url: null, pr_state: "" },
    ];
    expect(prLook({ pr_number: 7, pr_state: "open", status: "review", repos }).label).toBe("2 个 PR 等你验收");
    expect(threadPRs({ pr_number: 7, pr_url: null, pr_state: "open", repos }).map((p) => `${p.repo}#${p.number}→${p.base}`)).toEqual(["o/web#7→dev", "o/api#8→main"]);
    expect(threadPRs({ pr_number: 5, pr_url: "u", pr_state: "open", base_branch: "main" })).toEqual([{ repo: "", number: 5, url: "u", base: "main", state: "open" }]);
    expect(threadBases({ base_branch: "", repos })).toBe("o/web → dev、o/api → main");
    expect(threadBases({ base_branch: "main" })).toBe("main");
    expect(onePRLook({ state: "merged" }).label).toBe("已合并");
    expect(onePRLook({ state: "accepting" }).label).toBe("合并中");
    expect(onePRLook({ state: "open" }).label).toBe("等你验收");
    expect(ACCEPTANCE_LABEL).toBe("等你验收");
    expect(threadLook(thread(1, { status: "review" })).label).toBe(ACCEPTANCE_LABEL);
    expect(WAITING_KINDS.acceptance.label).toBe(ACCEPTANCE_LABEL);
    expect(taskState(thread(1, { status: "review" })).label).toBe(ACCEPTANCE_LABEL);
    expect(onePRLook({ state: "closed" }).tone).toBe(INK.bad);
    expect(threadLine(thread(1, { status: "done", pr_number: 7, repos }))).toBe("2 个 PR 已合并");
    expect(deliverableKind("slides").label).toBe("幻灯片");
    expect(deliverableKind("figma").label).toBe("链接");
    expect(projectTint("agent team")).toEqual(projectTint("agent team"));
  });
});

describe("approval decisions", () => {
  const bash = { tool_name: "Bash", input: { command: "npm test" }, reviewer: "lead-1" };
  it("explains why a card reached the user", () => {
    const asked = question("q4", { kind: "approval", detail: { ...bash, review: { by: "lead:lead-1", decision: "ask_user", reason: "会改线上" } } });
    expect(reviewNote(asked)).toBe("组长 lead-1 拿不准：会改线上");
    expect(reviewNote(question("q5", { kind: "approval", detail: { ...bash, review: { by: "policy:lead_timeout", decision: "ask_user", reason: "" } } }))).toBe("组长 lead-1 没有及时判断，转给你");
    expect(reviewNote(question("q5b", { kind: "approval", detail: { tool_name: "Bash", input: { command: "ls" }, review: { by: "policy:lead_timeout", decision: "ask_user", reason: "" } } }))).toBe("组长没有及时判断，转给你");
    expect(reviewNote(question("q4b", { kind: "approval", detail: { tool_name: "Bash", input: { command: "ls" }, review: { by: "lead:", decision: "ask_user", reason: "请确认" } } }))).toBe("组长拿不准：请确认");
    expect(reviewNote(question("q6", { kind: "approval", detail: bash }))).toBeNull();
    expect(approvalCardStatus(asked)).toBe("组长转给你");
    expect(approvalCardStatus(question("q6", { kind: "approval", detail: bash }))).toBe("等你处理");
  });
});
