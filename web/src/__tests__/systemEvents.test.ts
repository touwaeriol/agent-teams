// @vitest-environment jsdom
// #105 system events: platform messages (meta.event) drawn as compact foldable lines, grouped
// when three or more come in a row, filtered per page; old messages without meta.event unchanged.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, provide, type Component } from "vue";
import { OPEN_AGENT } from "@/components/app/agents/agents";
import { createMemoryHistory, createRouter } from "vue-router";
import type { EventMeta, MessageView } from "@/api/views";
import SystemEvent from "@/components/app/SystemEvent.vue";
import SystemEventGroup from "@/components/app/SystemEventGroup.vue";
import ChatBlockView from "@/components/app/ChatBlockView.vue";
import { chatBlocks, coordinatorShows, finalReport, GROUP_MIN, platformCheck, sessionChat, threadChat, TRIVIAL_REPLY } from "@/lib/chat";
import { eventKind, eventLinks, eventOf, eventShown, eventStatus, eventType, EVENT_KINDS, groupIcons, PAGE_EVENTS } from "@/lib/events";
import { releaseAnchor, seekAnchor, useJumpToMessage } from "@/lib/jump";
import { message } from "./fixtures";

const ev = (id: string, event: Partial<EventMeta> & Pick<EventMeta, "type">, patch: Partial<MessageView> = {}) =>
  message(id, { role: "system", author: "platform", kind: "event", content: `【${event.type}】完整原文 ${id}`, ...patch, meta: { ...patch.meta, event: { title: `标题 ${id}`, ...event } } });

const plugins = () => [
  [VueQueryPlugin, { queryClient: new QueryClient() }],
  createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { template: "<div />" } }] }),
] as never[];
const mountWith = (c: Component, props: Record<string, unknown>) => mount(c, { props, global: { plugins: plugins() }, attachTo: document.body });
afterEach(() => {
  document.body.innerHTML = "";
});

describe("eventOf", () => {
  it("reads meta.event only; a message without it is not an event", () => {
    expect(eventOf(ev("1", { type: "wake" }))?.type).toBe("wake");
    expect(eventOf(message("2", { role: "system", content: "【定时唤醒：x】…", meta: { schedule_id: "sc_1" } }))).toBeNull();
    expect(eventOf(message("3", { role: "user", content: "[Thread #3 · x · done]" }))).toBeNull();
  });
  it("every type has a row in the table; an unknown type draws as a platform notice", () => {
    for (const k of Object.values(EVENT_KINDS)) expect(k.label).toBeTruthy();
    expect(eventKind("from-a-newer-server")).toBe(EVENT_KINDS.notice);
    expect(eventType("constructor")).toBe("notice");
    expect(eventType("toString")).toBe("notice");
    expect(eventType("wake")).toBe("wake");
  });
  it("links to the thread and the deliverable it refers to", () => {
    expect(eventLinks({ type: "comment", title: "x", ref: { deliverable_id: "dl_1", thread_no: 4 } }, "p1").map((l) => l.to)).toEqual(["/projects/p1/threads/4", "/projects/p1/deliverables/dl_1"]);
    expect(eventLinks({ type: "wake", title: "x" }, "p1")).toEqual([]);
  });
});

describe("which events a page shows", () => {
  it("follows the display matrix", () => {
    expect([...PAGE_EVENTS.coordinator].sort()).toEqual(["check", "comment", "notice", "schedule", "thread_status", "wake"]);
    expect([...PAGE_EVENTS.thread].sort()).toEqual(["agent", "check", "comment", "notice", "schedule", "thread_status", "wake"]);
    expect([...PAGE_EVENTS.session].sort()).toEqual(["notice", "schedule", "wake"]);
  });
  it("the project chat drops [Answer to qN] (the card shows it) and keeps everything else", () => {
    expect(coordinatorShows(ev("1", { type: "answer" }))).toBe(false);
    expect(coordinatorShows(ev("2", { type: "thread_status", status: "done" }))).toBe(true);
    expect(coordinatorShows(message("3", { role: "system", content: "旧的灰字" }))).toBe(true);
    expect(eventShown(message("4"), "session")).toBe(true);
  });
  it("an unknown type from a newer server counts as a notice: every page shows it", () => {
    const m = ev("1", { type: "from_a_newer_server" as never });
    expect(coordinatorShows(m)).toBe(true);
    expect(threadChat([m])).toEqual([m]);
    expect(sessionChat([m])).toEqual([m]);
  });
  it("the thread chat hides what a card or panel already shows; a session shows only its notices and wake-ups", () => {
    const all = (["wake", "schedule", "thread_status", "answer", "task", "check", "comment", "brief", "question", "permission", "notice"] as const).map((type, i) => ev(String(i), { type }));
    const types = (ms: MessageView[]) => ms.map((m) => eventOf(m)!.type);
    expect(types(threadChat(all))).toEqual(["wake", "schedule", "thread_status", "check", "comment", "notice"]);
    expect(types(sessionChat(all))).toEqual(["wake", "schedule", "notice"]);
  });
});

describe("chat blocks for events", () => {
  it(`folds ${GROUP_MIN} or more events in a row into a group, keeps 2 as single lines`, () => {
    const two = chatBlocks([message("1"), ev("2", { type: "wake" }), ev("3", { type: "thread_status" }), message("4")]);
    expect(two.map((b) => b.kind)).toEqual(["speaker", "event", "event", "speaker"]);
    const three = chatBlocks([message("1"), ev("2", { type: "wake" }), ev("3", { type: "thread_status" }), ev("4", { type: "check" }), message("5")]);
    expect(three.map((b) => b.kind)).toEqual(["speaker", "events", "speaker"]);
    const group = three[1];
    expect(group.kind === "events" && group.messages.map((m) => m.id)).toEqual(["2", "3", "4"]);
    expect(group.message.id).toBe("2");
  });
  it("a run at the very end is flushed too; something else in between breaks the run", () => {
    expect(chatBlocks([ev("1", { type: "wake" }), ev("2", { type: "wake" }), ev("3", { type: "wake" })]).map((b) => b.kind)).toEqual(["events"]);
    expect(chatBlocks([ev("1", { type: "wake" }), ev("2", { type: "wake" }), message("x", { role: "user" }), ev("3", { type: "wake" })]).map((b) => b.kind)).toEqual(["event", "event", "user", "event"]);
  });
  it("old messages without meta.event draw as they always did", () => {
    const old = [
      message("1", { role: "user", content: "【定时任务：日报】…", meta: {} }),
      message("2", { role: "system", content: "[Thread #3 · x · done]" }),
      message("3", { role: "system", content: "[Thread #4 · y · done]" }),
      message("4", { role: "system", content: "[Thread #5 · z · done]" }),
    ];
    expect(chatBlocks(old).map((b) => b.kind)).toEqual(["user", "line", "line", "line"]);
  });
  it("group icons: each type once, at most four", () => {
    const ms = (["wake", "wake", "check", "notice", "comment", "task"] as const).map((type, i) => ev(String(i), { type }));
    expect(groupIcons(ms)).toEqual([EVENT_KINDS.wake.icon, EVENT_KINDS.check.icon, EVENT_KINDS.notice.icon, EVENT_KINDS.comment.icon]);
  });
});

describe("platform check → wake-up → the lead's short reply", () => {
  const check = ev("2", { type: "check" }, { meta: { stalled: true } });
  it("a check is an event of type check with meta.stalled", () => {
    expect(platformCheck(check)).toBe(true);
    expect(platformCheck(ev("x", { type: "check" }))).toBe(false);
    expect(platformCheck(ev("y", { type: "wake" }, { meta: { stalled: true } }))).toBe(false);
  });
  it("a reply right after the check stays hidden; after a wake-up in between it shows", () => {
    const reply = message("4", { content: "收到" });
    expect(threadChat([message("1", { role: "user" }), check, reply]).map((m) => m.id)).toEqual(["1", "2"]);
    const wake = ev("3", { type: "wake" });
    expect(threadChat([message("1", { role: "user" }), check, wake, reply]).map((m) => m.id)).toEqual(["1", "2", "3", "4"]);
  });
});

describe("the lead's final report → its short closing reply", () => {
  const report = message("2", { content: "## 总结\n- 改了什么", meta: { final_report: true } });
  const ids = (ms: MessageView[]) => threadChat(ms).map((m) => m.id);
  it("the report shows as a lead turn tagged 最终汇报", () => {
    expect(finalReport(report)).toBe(true);
    expect(finalReport(message("x"))).toBe(false);
    expect(ids([message("1", { role: "user" }), report])).toEqual(["1", "2"]);
    const [block] = chatBlocks([report]);
    expect(block.kind).toBe("speaker");
    const w = mountWith(ChatBlockView, { block, threads: [], speakerColor: "#000", pid: "p1" });
    expect(w.get("[data-final-report]").text()).toBe("最终汇报");
    expect(mountWith(ChatBlockView, { block: chatBlocks([message("3")])[0], threads: [], speakerColor: "#000", pid: "p1" }).find("[data-final-report]").exists()).toBe(false);
  });
  it("hides the first short lead reply after it; a long one shows", () => {
    expect(ids([report, message("3", { content: "已收尾。" })])).toEqual(["2"]);
    expect(ids([report, message("3", { content: "x".repeat(TRIVIAL_REPLY + 1) })])).toEqual(["2", "3"]);
    expect(ids([report, message("3", { content: "好" }), message("4", { content: "好" })])).toEqual(["2", "4"]);
  });
  it("a user message in between resets it", () => {
    expect(ids([report, message("3", { role: "user" }), message("4", { content: "好的" })])).toEqual(["2", "3", "4"]);
  });
});

describe("SystemEvent", () => {
  it("is one folded line: type · title, status tag and time; unfolding shows the full text", async () => {
    const m = ev("7", { type: "thread_status", title: "#104 修复定时器时区", status: "done", ref: { thread_no: 104 } });
    const w = mountWith(SystemEvent, { message: m, pid: "p1" });
    expect(w.attributes("data-event")).toBe("thread_status");
    expect(w.text()).toContain("讨论串");
    expect(w.text()).toContain("#104 修复定时器时区");
    expect(w.text()).toContain("已完成");
    expect(w.text()).not.toContain("完整原文");
    const row = w.get("button");
    expect(row.attributes("aria-expanded")).toBe("false");
    await row.trigger("click");
    expect(row.attributes("aria-expanded")).toBe("true");
    expect(w.text()).toContain("完整原文 7");
    expect(w.get("a").attributes("href")).toBe("/projects/p1/threads/104");
  });
  it("a sub-agent result: unfolding offers 查看 aN, which opens the run where the thread provides it", async () => {
    const opened: string[] = [];
    const m = ev("10", { type: "agent", title: "[Agent a17 · completed] 后端接口", status: "completed", ref: { agent: "a17" } });
    const Host = defineComponent({ setup: () => (provide(OPEN_AGENT, (h: string) => opened.push(h)), () => h(SystemEvent, { message: m, pid: "p1" })) });
    const w = mountWith(Host, {});
    expect(w.text()).toContain("子代理");
    expect(w.text()).toContain("已完成");
    await w.get("button").trigger("click");
    await w.get("[data-event-agent]").trigger("click");
    expect(opened).toEqual(["a17"]);
    const bare = mountWith(SystemEvent, { message: m, pid: "p1" });
    await bare.get("button").trigger("click");
    expect(bare.find("[data-event-agent]").exists()).toBe(false);
  });
  it("an unknown status (a label like 等组长收尾) shows as it is, in the neutral tag", () => {
    expect(eventStatus("等组长收尾")).toEqual({ label: "等组长收尾", cls: "text-muted-foreground bg-raised" });
    const w = mountWith(SystemEvent, { message: ev("9", { type: "thread_status", title: "#103 节点日志轮转", status: "等组长收尾" }), pid: "p1" });
    const tag = w.findAll("span").find((s) => s.text() === "等组长收尾");
    expect(tag?.classes()).toEqual(expect.arrayContaining(["text-muted-foreground", "bg-raised"]));
  });
  it("a deliverable comment shows the user's words in a quote while folded", () => {
    const m = ev("8", { type: "comment", title: "「设计」第 1 版", quote: "图标颜色太跳了", ref: { deliverable_id: "dl_1" } });
    const w = mountWith(SystemEvent, { message: m, pid: "p1" });
    expect(w.get("[data-event-quote]").text()).toBe("图标颜色太跳了");
    expect(w.text()).not.toContain("完整原文");
  });
});

describe("SystemEventGroup", () => {
  it("reads N 条系统事件 and unfolds to the event lines, each folded", async () => {
    const ms = [ev("1", { type: "wake" }), ev("2", { type: "thread_status" }), ev("3", { type: "check" })];
    const w = mountWith(SystemEventGroup, { messages: ms, pid: "p1" });
    expect(w.text()).toContain("3 条系统事件");
    expect(w.findAll("[data-event]")).toHaveLength(0);
    await w.get("button").trigger("click");
    expect(w.findAll("[data-event]").map((e) => e.attributes("data-event"))).toEqual(["wake", "thread_status", "check"]);
    expect(w.text()).not.toContain("完整原文");
  });
  it("a folded group still names what needs the user: failed and in-review counts", () => {
    const ms = [ev("1", { type: "thread_status", status: "done" }), ev("2", { type: "thread_status", status: "failed" }), ev("3", { type: "thread_status", status: "review" }), ev("4", { type: "wake" })];
    const w = mountWith(SystemEventGroup, { messages: ms, pid: "p1" });
    expect(w.findAll("[data-group-attention]").map((e) => e.text())).toEqual(["1 条失败", "1 条待验收"]);
    expect(mountWith(SystemEventGroup, { messages: ms.slice(0, 1).concat(ms.slice(3)), pid: "p1" }).find("[data-group-attention]").exists()).toBe(false);
  });
  it("unfolds when a jump looks for an event inside it", async () => {
    const ms = [ev("1", { type: "wake" }), ev("2", { type: "thread_status" }), ev("3", { type: "check" })];
    const w = mountWith(SystemEventGroup, { messages: ms, pid: "p1" });
    releaseAnchor(seekAnchor("msg-9"));
    await w.vm.$nextTick();
    expect(w.find("#msg-2").exists()).toBe(false);
    const token = seekAnchor("msg-2");
    await w.vm.$nextTick();
    expect(w.find("#msg-2").exists()).toBe(true);
    releaseAnchor(token);
  });
  it("?msg=<id> into a folded group: the jump unfolds it, then finds and scrolls to the event", async () => {
    const ms = [ev("1", { type: "wake" }), ev("2", { type: "thread_status" }), ev("3", { type: "check" })];
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => Response.json({ items: ms, next_cursor: null }));
    const scroll = (Element.prototype.scrollIntoView = vi.fn());
    let jump!: ReturnType<typeof useJumpToMessage>["jump"];
    const Harness = defineComponent({
      setup() {
        jump = useJumpToMessage(() => "c9").jump;
        return () => h(SystemEventGroup, { messages: ms, pid: "p1" });
      },
    });
    const w = mountWith(Harness, {});
    expect(w.find("#msg-2").exists()).toBe(false);
    expect(await jump({ message: "2" }, { quiet: true })).toBe(true);
    expect(w.find("#msg-2").exists()).toBe(true);
    expect(scroll).toHaveBeenCalled();
    vi.restoreAllMocks();
  });
  it("a cancelled jump leaves no anchor behind: a group mounted afterwards stays folded", async () => {
    const ms = [ev("1", { type: "wake" }), ev("2", { type: "thread_status" }), ev("3", { type: "check" })];
    let release!: () => void;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(input instanceof Request ? input.url : String(input), "http://x");
      if (url.searchParams.get("before")) await new Promise<void>((r) => (release = r));
      return Response.json({ items: [message("50")], next_cursor: url.searchParams.get("before") ? null : "50" });
    });
    Element.prototype.scrollIntoView = vi.fn();
    let api!: ReturnType<typeof useJumpToMessage>;
    const Harness = defineComponent({
      setup() {
        api = useJumpToMessage(() => "c8");
        return () => h("div");
      },
    });
    mountWith(Harness, {});
    await vi.waitFor(() => expect(globalThis.fetch).toHaveBeenCalled());
    const pending = api.jump({ message: "2" }, { quiet: true });
    await vi.waitFor(() => expect(release).toBeTypeOf("function"));
    api.cancel();
    release();
    expect(await pending).toBe(false);
    const w = mountWith(SystemEventGroup, { messages: ms, pid: "p1" });
    await w.vm.$nextTick();
    expect(w.find("#msg-2").exists()).toBe(false);
    vi.restoreAllMocks();
  });
  it("the same target jumped to twice: the first jump, replaced, leaves the second's anchor, so a group loaded later unfolds", async () => {
    const ms = [ev("1", { type: "wake" }), ev("2", { type: "thread_status" }), ev("3", { type: "check" })];
    const releases: (() => void)[] = [];
    let hold = true;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(input instanceof Request ? input.url : String(input), "http://x");
      if (hold && url.searchParams.get("before")) await new Promise<void>((r) => releases.push(r));
      return Response.json({ items: [message("50")], next_cursor: "50" });
    });
    Element.prototype.scrollIntoView = vi.fn();
    let api!: ReturnType<typeof useJumpToMessage>;
    const Harness = defineComponent({
      setup() {
        api = useJumpToMessage(() => "c7");
        return () => h("div");
      },
    });
    mountWith(Harness, {});
    await vi.waitFor(() => expect(globalThis.fetch).toHaveBeenCalled());
    const first = api.jump({ message: "2" }, { quiet: true });
    await vi.waitFor(() => expect(releases).toHaveLength(1));
    const second = api.jump({ message: "2" }, { quiet: true });
    await new Promise((r) => setTimeout(r, 20));
    hold = false;
    releases.splice(0).forEach((r) => r());
    expect(await first).toBe(false);
    // The group arrives with an older page while the second jump is still looking.
    const w = mountWith(SystemEventGroup, { messages: ms, pid: "p1" });
    await w.vm.$nextTick();
    expect(w.find("#msg-2").exists()).toBe(true);
    expect(await second).toBe(true);
    vi.restoreAllMocks();
  });
});
