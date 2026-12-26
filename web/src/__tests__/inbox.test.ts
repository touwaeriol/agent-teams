import { describe, expect, it } from "vitest";
import type { ProjectView, WaitingItem } from "@/api/views";
import { waitingCount, waitingItemsOf, waitingLanding } from "@/lib/inbox";

const project = (id: string, waiting: number, archived = false) => ({ id, name: id, waiting, archived, kind: "project" }) as ProjectView;

describe("inbox server waiting helpers", () => {
  it("reads server WaitingView.items directly for counts, landing and lists across all kinds", () => {
    const serverItems: WaitingItem[] = [
      {
        id: "stalled:t16",
        kind: "stalled",
        project_id: "p1",
        project_name: "小队指挥台",
        thread_no: 16,
        thread_title: "部署流水线",
        conversation_id: "t16",
        question_id: null,
        title: "部署流水线",
        detail: "组长停住了",
        url: "/projects/p1/threads/16?chat=1",
        at: "2026-12-26T04:05:00Z",
      },
      {
        id: "ms:p1",
        kind: "milestones",
        project_id: "p1",
        project_name: "小队指挥台",
        thread_no: null,
        thread_title: "",
        conversation_id: "c0",
        question_id: null,
        title: "里程碑草稿待确认",
        detail: "统筹拆好了 3 个里程碑",
        url: "/projects/p1/overview",
        at: "2026-12-26T04:00:00Z",
      },
    ];
    const w = { questions: [], reviews: [], items: serverItems };
    expect(waitingCount(w)).toBe(2);
    expect(waitingCount(undefined)).toBe(0);
    expect(waitingItemsOf(w)).toEqual(serverItems);
    expect(waitingLanding(project("p1", 2), w)).toEqual({ path: "/projects/p1/threads/16", query: { chat: "1" } });
  });
});
