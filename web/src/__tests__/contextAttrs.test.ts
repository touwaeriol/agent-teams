// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import type { DeliverableView } from "@/api/views";
import ChatBlockView from "@/components/app/ChatBlockView.vue";
import DeliverableChip from "@/components/app/DeliverableChip.vue";
import ThreadChip from "@/components/app/ThreadChip.vue";
import ThreadRow from "@/components/app/ThreadRow.vue";
import ArtifactCard from "@/components/app/chatcards/ArtifactCard.vue";
import LibraryGrid from "@/components/app/deliverables/LibraryGrid.vue";
import LibraryTable from "@/components/app/deliverables/LibraryTable.vue";
import DetailHeader from "@/components/app/thread/DetailHeader.vue";
import { chatBlocks } from "@/lib/chat";
import { ctxDeliverable, ctxMessage, ctxThread, projectMessagePath } from "@/lib/contextAttrs";
import { message, thread } from "./fixtures";

const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { template: "<div/>" } }] });
const mountWith = (c: Component, props: Record<string, unknown>) =>
  mount(c, { props, global: { plugins: [router, [VueQueryPlugin, { queryClient: new QueryClient() }]] as never[] } });

const deliverable = (id = "dl_1"): DeliverableView => ({
  id,
  project_id: "p1",
  thread_no: 80,
  kind: "doc",
  title: "实测报告",
  url: "",
  published_by: "dev-1",
  detail: { hosted: true, entry: "report.md", version: 1 },
  created_at: "2026-11-30T09:00:00Z",
  updated_at: "2026-11-30T09:00:00Z",
});

describe("contextAttrs helpers", () => {
  it("builds message, thread and deliverable data-ctx attributes", () => {
    expect(ctxMessage()).toEqual({ "data-ctx": "message" });
    expect(ctxMessage({ id: 42, url: projectMessagePath("p1", 42) })).toEqual({
      "data-ctx": "message",
      "data-ctx-id": "42",
      "data-ctx-url": "/projects/p1?msg=42",
    });
    expect(ctxThread({ project_id: "p1", no: 80 })).toEqual({
      "data-ctx": "thread",
      "data-ctx-url": "/projects/p1/threads/80",
      "data-ctx-open-url": "/projects/p1/threads/80/full",
    });
    expect(ctxThread({ project_id: "", no: 80 })).toEqual({});
    expect(ctxDeliverable("p1", "dl_1")).toEqual({
      "data-ctx": "deliverable",
      "data-ctx-url": "/projects/p1/deliverables/dl_1",
    });
    expect(ctxDeliverable("", "dl_1")).toEqual({});
  });
});

describe("component annotations", () => {
  it("marks user and speaker messages, adding url only when messageUrl is given and confirmed", () => {
    const [userBlock] = chatBlocks([message("101", { role: "user", author: "user", content: "你好" })]);
    const userWrap = mountWith(ChatBlockView, {
      block: userBlock!,
      threads: [],
      speakerColor: "#C8622A",
      pid: "p1",
      messageUrl: (id: number | string) => projectMessagePath("p1", id),
    });
    expect(userWrap.attributes("data-ctx")).toBe("message");
    expect(userWrap.attributes("data-ctx-id")).toBe("101");
    expect(userWrap.attributes("data-ctx-url")).toBe("/projects/p1?msg=101");
    expect(userWrap.find("[data-ctx-body]").text()).toBe("你好");

    const [speakerBlock] = chatBlocks([message("102", { role: "leader", author: "leader", content: "已安排" })]);
    const speakerWrap = mountWith(ChatBlockView, {
      block: speakerBlock!,
      threads: [],
      speakerColor: "#C8622A",
      pid: "p1",
      messageUrl: (id: number | string) => projectMessagePath("p1", id),
    });
    expect(speakerWrap.attributes("id")).toBe("msg-102");
    expect(speakerWrap.attributes("data-ctx")).toBe("message");
    expect(speakerWrap.attributes("data-ctx-url")).toBe("/projects/p1?msg=102");
    expect(speakerWrap.find("[data-ctx-body]").text()).toContain("已安排");

    // Thread messages without messageUrl omit data-ctx-url; pending messages also omit data-ctx-id
    const threadMsg = mountWith(ChatBlockView, { block: speakerBlock!, threads: [], speakerColor: "#2F6FDB", pid: "p1" });
    expect(threadMsg.attributes("data-ctx")).toBe("message");
    expect(threadMsg.attributes("data-ctx-id")).toBe("102");
    expect(threadMsg.attributes("data-ctx-url")).toBeUndefined();

    const [pendingBlock] = chatBlocks([
      { ...message("-1", { role: "user", author: "user", content: "发送中" }), local: { key: "k1", status: "sending" } },
    ]);
    const pendingWrap = mountWith(ChatBlockView, {
      block: pendingBlock!,
      threads: [],
      speakerColor: "#C8622A",
      pid: "p1",
      messageUrl: (id: number | string) => projectMessagePath("p1", id),
    });
    expect(pendingWrap.attributes("data-ctx")).toBe("message");
    expect(pendingWrap.attributes("data-ctx-id")).toBeUndefined();
    expect(pendingWrap.attributes("data-ctx-url")).toBeUndefined();

    // Image-only user bubble without content has no [data-ctx-body], so preload will not copy wrapper chrome
    const [imgOnlyBlock] = chatBlocks([message("103", { role: "user", author: "user", content: "" })]);
    const imgOnlyWrap = mountWith(ChatBlockView, { block: imgOnlyBlock!, threads: [], speakerColor: "#C8622A", pid: "p1" });
    expect(imgOnlyWrap.attributes("data-ctx")).toBe("message");
    expect(imgOnlyWrap.find("[data-ctx-body]").exists()).toBe(false);
  });

  it("marks ThreadRow, DetailHeader title capsule and ThreadChip", () => {
    const t = thread(80);
    const row = mountWith(ThreadRow, { thread: t, line: "", menu: false, mark: "working", now: Date.parse("2026-11-30T09:00:00Z") });
    expect(row.attributes("data-ctx")).toBe("thread");
    expect(row.attributes("data-ctx-url")).toBe("/projects/p1/threads/80");
    expect(row.attributes("data-ctx-open-url")).toBe("/projects/p1/threads/80/full");

    const header = mountWith(DetailHeader, { thread: t });
    const capsule = header.get("[data-capsule='title']");
    expect(capsule.attributes("data-ctx")).toBe("thread");
    expect(capsule.attributes("data-ctx-url")).toBe("/projects/p1/threads/80");
    expect(capsule.attributes("data-ctx-open-url")).toBe("/projects/p1/threads/80/full");

    const chip = mountWith(ThreadChip, { no: 80, pid: "p1" });
    expect(chip.attributes("data-ctx")).toBe("thread");
    expect(chip.attributes("data-ctx-open-url")).toBe("/projects/p1/threads/80/full");
  });

  it("marks DeliverableChip, LibraryGrid, LibraryTable and ArtifactCard", () => {
    const d = deliverable("dl_99");
    const chip = mountWith(DeliverableChip, { pid: "p1", item: d });
    expect(chip.attributes("data-ctx")).toBe("deliverable");
    expect(chip.attributes("data-ctx-url")).toBe("/projects/p1/deliverables/dl_99");

    const grid = mountWith(LibraryGrid, { pid: "p1", items: [d] });
    expect(grid.get("[data-ctx='deliverable']").attributes("data-ctx-url")).toBe("/projects/p1/deliverables/dl_99");

    const table = mountWith(LibraryTable, { pid: "p1", items: [d], sort: { key: "modified", dir: "desc" } });
    expect(table.get("[role='row'][data-ctx='deliverable']").attributes("data-ctx-url")).toBe("/projects/p1/deliverables/dl_99");

    const card = mountWith(ArtifactCard, {
      pid: "p1",
      message: message("200", { kind: "artifact", meta: { deliverable: { id: "dl_99", kind: "doc", title: "报告", url: "", hosted: true, entry: "a.md", version: 1 } } }),
    });
    expect(card.attributes("data-ctx")).toBe("deliverable");
    expect(card.attributes("data-ctx-url")).toBe("/projects/p1/deliverables/dl_99");
  });
});
