// Pure logic of the ported screens: thread panel / page, its views (任务 / 交付物 / 成员), project
// home, library, deliverable viewer and office page. Mirrors web/src/__tests__ (threads, logic, design).
import { describe, expect, it } from "vitest";
import type { EmployeeBrief, ThreadView } from "@/api/views";
import { saveView, storedView, typeName } from "@/components/app/deliverables/browser";
import { closedBar, detailViewOf, reopenHint, typingLine } from "@/components/app/thread/detail";
import { openPrMode, prLines, queueLines } from "@/components/app/threadviews/delivery";
import { memberStatusLine } from "@/components/app/threadviews/members";
import { fileUrl, frameSandbox, hasPicture, isHosted, markdownUrl, renderLabel } from "@/lib/artifacts";
import { formatBytes } from "@/lib/bytes";
import { deliverableHref } from "@/lib/library";
import { approvalText, pickedVersion, shortVersionLabel, versionLabel, viewerSubtitle } from "@/pages/design/viewer";
import { threadPath } from "@/pages/main/logic";
import { cardLook, filterThreads, prText, reviewText, teamSummary, waitingFrom, waitingText } from "@/pages/overview/logic";
import { isWorking, queueReason, stateLabel } from "@/lib/live";
import { memberDoing } from "@/lib/present";
import { question, thread } from "./fixtures";

function member(name: string, state: string | null, patch: Partial<EmployeeBrief> = {}): EmployeeBrief {
  return {
    id: `e-${name}`, name, tier: name.startsWith("lead") ? "lead" : "member", role: "dev", title: "", runtime: "claude", node: null,
    look: { color: "#000", outfit: "tee", accessory: "none", hair: null }, status: state ? { state, bubble: "", since: "2026-11-14T10:00:00Z" } : null, ...patch,
  } as EmployeeBrief;
}

describe("thread panel", () => {
  it("deep links threads and the views over the chat", () => {
    expect(threadPath("p1", 12, "deliverables")).toBe("/projects/p1/threads/12/deliverables");
    expect(detailViewOf("members")).toBe("members");
    expect(detailViewOf("tasks")).toBe("agents");
    expect(detailViewOf("progress")).toBeNull();
    expect(detailViewOf("full")).toBeNull();
    expect(detailViewOf(undefined)).toBeNull();
  });
  it("shows one quiet line while the thread is going", () => {
    const t = (status: ThreadView["status"], lead: string | null, patch: Partial<ThreadView> = {}) => thread(1, { status, members: [member("lead-1", lead)], ...patch });
    const open = { counts: { ...thread(1).counts, tasks_open: 2 }, phase: { id: "tasks", group: "active" as const, label: "进行中", note: "等成员处理旧任务" } };
    expect(typingLine(t("running", "typing"))).toEqual({ text: "组长正在回复…", spin: true });
    // The lead stopped and nothing else is going: awaits wrap-up, no spinner.
    expect(typingLine(t("running", "idle", { lead_last: { text: "好了", at: "" }, phase: { id: "idle", group: "active", label: "等组长收尾", note: "组长这一轮做完了，等它收尾" } }))).toEqual({ text: "组长这一轮做完了，等它收尾", spin: false });
    // Before the lead's first word it is reading the brief.
    expect(typingLine(t("running", "idle", { phase: { id: "reading", group: "active", label: "进行中", note: "组长正在阅读任务…" } }))).toEqual({ text: "组长正在阅读任务…", spin: true });
    // Small tasks still open (queued for members, or a member busy in another thread).
    expect(typingLine(t("running", "idle", open))).toEqual({ text: "等成员处理旧任务", spin: true });
    expect(typingLine(thread(1, { members: [member("lead-1", "idle"), member("dev-1", "typing")] }))).toEqual({ text: "成员正在干活…", spin: true });
    expect(typingLine(t("paused", "idle"))).toEqual({ text: "任务已暂停", spin: false });
    expect(typingLine(t("queued", null))).toEqual({ text: "排队中，等节点空出来", spin: true });
    expect(typingLine(t("waiting", "idle"))).toBeNull();
    expect(typingLine(t("review", "idle", { merge_policy: "pr", pr_number: 7 }))).toEqual({ text: "PR #7 等检查通过", spin: true });
    expect(typingLine(t("review", "idle", { merge_policy: "auto" }))).toEqual({ text: "检查通过后自动合并", spin: true });
    expect(typingLine(t("review", "idle", { merge_policy: "manual" }))).toBeNull();
    expect(typingLine(t("done", null))).toBeNull();
  });
  it("shows the closed bar for resolved and archived threads (a session's done keeps its hint); failed ones reopen with a message", () => {
    expect(closedBar({ status: "archived" })).toEqual({ kind: "archived", title: "此任务已归档", sub: null, step: "unarchive", action: "取消归档" });
    expect(closedBar({ status: "done" })).toEqual({ kind: "done", title: "此任务已解决。", sub: "发送一条消息即可重新打开。", step: "reopen", action: "重新打开" });
    expect(closedBar({ status: "done" }, true)).toBeNull();
    expect(closedBar({ status: "archived" }, true)?.kind).toBe("archived");
    for (const status of ["running", "failed", "paused", "review"] as const) expect(closedBar({ status })).toBeNull();
    expect(reopenHint({ status: "done" })).toBe("发送消息会重新打开任务");
    expect(reopenHint({ status: "failed" })).toBe("发送消息会重新打开任务");
    expect(reopenHint({ status: "archived" })).toBeNull();
    expect(reopenHint({ status: "running" })).toBeNull();
  });
  it("shows a lead whose parked session is waking as busy", () => {
    const waking = member("lead-1", "thinking");
    waking.status = { ...waking.status!, substate: "waking" };
    expect(typingLine(thread(1, { status: "running", members: [waking] }))).toEqual({ text: "正在唤醒组长…", spin: true });
    expect(stateLabel(waking)).toBe("唤醒中");
    expect(isWorking(waking)).toBe(true);
    expect(memberDoing(waking)).toBe("唤醒中");
  });
  it("a member queued for a logged-in node shows the server's reason (#42)", () => {
    const q = member("dev-1", "queued");
    expect(stateLabel(q)).toBe("排队等工位");
    expect(queueReason(q)).toBe("");
    q.status = { ...q.status!, substate: "no_runtime", bubble: "没有已登录 Codex 的节点" };
    expect(stateLabel(q)).toBe("排队等节点");
    expect(queueReason(q)).toBe("没有已登录 Codex 的节点");
    expect(memberDoing(q)).toBe("没有已登录 Codex 的节点");
  });
});

describe("交付物 view", () => {
  const main = (status: "todo" | "doing" | "done") => ({ id: "m", title: "x", status, pos: 0 }) as ThreadView["main_tasks"][number];
  it("offers 开 PR directly only when every main task is done", () => {
    expect(openPrMode(thread(1, { main_tasks: [main("done")] }))).toBe("open");
    expect(openPrMode(thread(1, { main_tasks: [main("done"), main("doing")] }))).toBe("confirm");
    expect(openPrMode(thread(1, { main_tasks: [] }))).toBe("confirm");
    expect(openPrMode(thread(1, { pr_url: "https://x/pull/1" }))).toBe("none");
    expect(openPrMode(thread(1, { status: "done" }))).toBe("none");
  });
  it("lists the merge queue and a placeholder PR line", () => {
    const t = thread(12, { branch: "thread/12" });
    const q = queueLines(t, [{ id: "mq", head_branch: "thread/12/dev-1", employee: "dev-1", task_id: "t1", error: "conflict", status: "merged", repo: "a/b" }]);
    expect(q[0]).toMatchObject({ branch: "a/b · thread/12/dev-1 → thread/12", what: "dev-1 · t1 · conflict" });
    expect(prLines(t)).toEqual([expect.objectContaining({ branch: "thread/12 → 基准分支", what: "任务 PR" })]);
    expect(prLines(thread(12, { branch: "", })).at(0)?.branch).toBe("任务分支 → 基准分支");
    const opened = prLines(thread(12, { pr_number: 41, pr_url: "https://github.com/a/b/pull/41", pr_state: "open" }));
    expect(opened[0]).toMatchObject({ what: "PR #41", href: "https://github.com/a/b/pull/41" });
  });
  it("member status line", () => {
    expect(memberStatusLine("在跑", { state: "running", bubble: "", since: "s", task_id: "t5" } as never, () => "2 分")).toBe("在跑 · 2 分 · 旧任务 t5");
    expect(memberStatusLine("空闲", null, () => "x")).toBe("空闲");
  });
});

describe("project home", () => {
  const list = [thread(1), thread(2, { status: "review" }), thread(3, { status: "done" }), thread(4, { status: "failed" }), thread(5, { status: "archived" })];
  it("filters by kind and hides archived", () => {
    expect(filterThreads(list, "all").map((t) => t.no)).toEqual([1, 2, 3, 4]);
    expect(filterThreads(list, "done").map((t) => t.no)).toEqual([3, 4]);
    expect(filterThreads(list, "review").map((t) => t.no)).toEqual([2]);
  });
  it("cards and the waiting box", () => {
    expect(teamSummary([{ tier: "lead", title: "组长", role: "lead" }, { tier: "member", title: "开发", role: "dev" }] as never)).toBe("组长 + 开发");
    expect(prText(thread(1))).toBe("PR 未创建");
    expect(prText(thread(1, { pr_number: 4, status: "done" }))).toBe("PR #4 已合并");
    expect(cardLook(thread(3, { status: "done" }))).toEqual({ tone: "#2E7D4F", label: "已完成" });
    expect(cardLook(thread(4, { status: "failed" })).label).toBe("失败");
    expect(waitingFrom(question("q", { kind: "approval" }))).toBe("#12 · 权限请求");
    expect(waitingFrom(question("q", { thread_no: null, asker: "lead-1" }))).toBe("统筹 · 组长提问");
    expect(waitingFrom(question("q", { asker: "dev-2" }))).toBe("#12 · dev-2 提问");
    expect(waitingText(question("q", { text: "选哪个？" }))).toBe("选哪个？");
    expect(reviewText({ pr_number: 41, title: "菜单" })).toBe("PR #41 菜单，等你验收");
  });
});

describe("library and viewer", () => {
  it("remembers list or grid", () => {
    expect(storedView()).toBe("list");
    expect(typeName("doc")).toBe("文档");
    expect(typeName("??")).toBe("全部类型");
    expect(() => saveView("grid")).not.toThrow();
  });
  it("never lets a page served from the console keep its origin", () => {
    expect(frameSandbox(false)).not.toContain("allow-same-origin");
    expect(frameSandbox(true)).toContain("allow-same-origin");
    const hosted = { id: "d", kind: "doc", url: "", detail: { hosted: true } };
    expect(isHosted(hosted)).toBe(true);
    expect(hasPicture(hosted)).toBe(false);
    expect(hasPicture({ detail: { hosted: true, render: "html" } })).toBe(true);
    expect(hasPicture({ detail: { hosted: true, render: "image" } })).toBe(true);
    expect(hasPicture({ detail: { render: "image" } })).toBe(false);
    expect(deliverableHref("p", hosted)).toEqual({ to: "/projects/p/deliverables/d" });
    expect(deliverableHref("p", { id: "d", kind: "doc", url: "https://x.test/a", detail: {} })).toEqual({ href: "https://x.test/a" });
  });
  it("builds file URLs and rewrites Markdown links safely", () => {
    const base = "/files/dl_1.2.99.abc/";
    expect(fileUrl(base, "assets/my logo.svg")).toBe("/files/dl_1.2.99.abc/assets/my%20logo.svg");
    const md = markdownUrl(base);
    expect(md("img/a.png")).toBe("/files/dl_1.2.99.abc/img/a.png");
    expect(md("../../api/me")).toBe("");
    expect(md("javascript:alert(1)")).toBe("");
    expect(formatBytes(2048)).toBe("2 KB");
    expect(renderLabel("markdown")).toBe("Markdown 文档");
  });
  it("versions, subtitle and the approval message", () => {
    const files = { version: 2, versions: [{ version: 3 }, { version: 2 }] } as never;
    expect(pickedVersion(files, 3)).toBe(0);
    expect(pickedVersion(files, 2)).toBe(2);
    const now = new Date().toISOString();
    expect(versionLabel({ version: 3, published_by: "dev-2", created_at: now }, 3)).toMatch(/^v3（最新） · dev-2 修改 · /);
    expect(versionLabel({ version: 1, published_by: "designer-1", created_at: now, publisher_thread_no: 1 }, 3, 1)).toMatch(/^v1 · designer-1 发布 · /);
    expect(versionLabel({ version: 2, published_by: "dev-1", created_at: now, publisher_thread_no: 2 }, 3, 1)).toMatch(/^v2 · dev-1 修改（#2） · /);
    expect(versionLabel({ version: 1, published_by: "user", created_at: now }, 1)).toMatch(/^v1（最新） · 你 发布 · /);
    expect(shortVersionLabel(6, 6)).toBe("v6（最新）");
    expect(shortVersionLabel(3, 6)).toBe("v3");
    expect(viewerSubtitle(undefined, "", new Date().toISOString())).not.toContain("做的");
    expect(viewerSubtitle({ no: 12, title: "T" }, "dev-2", new Date().toISOString())).toMatch(/^#12 T · dev-2 做的 · /);
    expect(approvalText("设计稿", "卡片", 3)).toBe("设计稿「卡片」第 3 版通过，按这个做。");
    expect(approvalText("文档", "说明", undefined)).toBe("文档「说明」通过，按这个做。");
  });
});
