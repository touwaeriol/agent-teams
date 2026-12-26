// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import type { QuestionView, ThreadView, WaitingItem } from "@/api/views";
import WaitingCards from "@/components/app/cards/WaitingCards.vue";
import {
  coordinatorTrailingItems,
  fabCards,
  TASK_CARD,
  threadWaitingItems,
  WAITING_KINDS,
  waitingWhatOf,
  type WaitingKind,
} from "@/components/app/cards/waiting";
import { question, thread } from "./fixtures";

const makeItem = (kind: WaitingKind, patch: Partial<WaitingItem> = {}): WaitingItem => ({
  id: `${kind}:1`,
  kind,
  project_id: "p1",
  project_name: "小队指挥台",
  thread_no: 12,
  thread_title: "员工通信与审批",
  conversation_id: "t12",
  question_id: kind === "question" || kind === "approval" ? `q-${kind}` : null,
  title: `${kind} 标题`,
  detail: `${kind} 说明`,
  url: `/projects/p1/threads/12?card=${kind}`,
  at: "2026-12-26T04:00:00Z",
  ...patch,
});

const ALL_KINDS: WaitingKind[] = [
  "question",
  "approval",
  "acceptance",
  "ai_request",
  "milestones",
  "reminder",
  "stalled",
  "failed",
  "lead_down",
];

describe("waiting helpers", () => {
  it("covers all 9 WaitingItem kinds: question/approval/acceptance inline, the rest direct actions", () => {
    for (const k of ALL_KINDS) {
      expect(WAITING_KINDS[k]).toBeDefined();
      expect(WAITING_KINDS[k].inline).toBe(["question", "approval", "acceptance"].includes(k));
      expect(WAITING_KINDS[k].actionLabel.length).toBeGreaterThan(0);
    }
  });

  it("deduplicates open right-panel task cards from CoordinatorChat trailing cards while keeping fab count identical", () => {
    const ownQ = question("q-boss", { thread_no: null, conversation_id: "c0", created_at: "2026-12-26T04:03:00Z" });
    const items: WaitingItem[] = [
      makeItem("question", { id: "q:c0:q-boss", thread_no: null, conversation_id: "c0", question_id: "q-boss", at: "2026-12-26T04:03:00Z" }),
      makeItem("approval", { id: "q:t12:q-a2", thread_no: 12, conversation_id: "t12", question_id: "q-a2", at: "2026-12-26T04:02:00Z" }),
      makeItem("acceptance", { id: "review:t11", thread_no: 11, conversation_id: "t11", question_id: null, at: "2026-12-26T04:01:00Z" }),
      makeItem("milestones", { id: "ms:p1", thread_no: null, conversation_id: "c0", question_id: null, url: "/projects/p1/overview", at: "2026-12-26T04:00:00Z" }),
    ];

    // Panel closed: all 3 non-inline-coordinator items appear at the end of CoordinatorChat (oldest first).
    expect(coordinatorTrailingItems(items, null).map((i) => i.id)).toEqual(["ms:p1", "review:t11", "q:t12:q-a2"]);
    // Panel open to #12: #12 disappears from CoordinatorChat trailing cards so it isn't shown twice on screen.
    expect(coordinatorTrailingItems(items, 12).map((i) => i.id)).toEqual(["ms:p1", "review:t11"]);

    // Fab count stays 4 (1 ownQ + 3 more) in both states, and #12 points to the right panel's own anchor when #12 is open.
    const fabClosed = fabCards(items, [ownQ], null);
    const fabOpen12 = fabCards(items, [ownQ], 12);
    expect(1 + fabClosed.length).toBe(items.length);
    expect(1 + fabOpen12.length).toBe(items.length);
    expect(fabClosed.find((f) => f.card.thread_no === 12)?.card.id).toBe(`${TASK_CARD}q:t12:q-a2`);
    expect(fabOpen12.find((f) => f.card.thread_no === 12)?.card.id).toBe("q-a2");
  });

  it("keeps an accepting review card in threadWaitingItems until merge settles", () => {
    const t = thread(11, { id: "t11", status: "review", merge_policy: "manual", pr_state: "accepting" });
    expect(threadWaitingItems([], t).map((i) => i.kind)).toEqual(["acceptance"]);
  });

  it("normalizes raw server/mock detail strings into 统筹提问 / 组长提问 / a2 请求权限 / 等你验收 via people.ts", () => {
    expect(waitingWhatOf(makeItem("question", { thread_no: null, detail: "统筹 提问" }))).toBe("统筹提问");
    expect(waitingWhatOf(makeItem("question", { thread_no: null, detail: "coordinator 提问" }))).toBe("统筹提问");
    expect(waitingWhatOf(makeItem("question", { thread_no: 13, detail: "lead-13 提问" }))).toBe("组长提问");
    expect(waitingWhatOf(makeItem("approval", { thread_no: 12, detail: "a2 请求确认" }))).toBe("a2 请求权限");
    expect(waitingWhatOf(makeItem("acceptance", { thread_no: 11, detail: "PR 已就绪，等你验收合并" }))).toBe("等你验收");
    expect(waitingWhatOf(makeItem("acceptance", { thread_no: 11, detail: "合并未完成，等你处理：冲突" }))).toBe("合并未完成，等你处理：冲突");
  });
});

describe("WaitingCards component", () => {
  const qAsk: QuestionView = question("q-question", {
    id: "q-question",
    conversation_id: "t12",
    thread_no: 12,
    kind: "question",
    text: "旧的登录令牌要不要一次切掉？",
    options: ["一次切掉", "先留着"],
  });
  const qApp: QuestionView = question("q-approval", {
    id: "q-approval",
    conversation_id: "t12",
    thread_no: 12,
    kind: "approval",
    asker: "a2",
    detail: { tool_name: "Bash", input: { command: "npm test" } },
  });
  const tReview: ThreadView = thread(11, {
    id: "t11",
    status: "review",
    merge_policy: "manual",
    pr_number: 41,
    pr_url: "https://github.com/acme/repo/pull/41",
    pr_state: "open",
    summary: "全部完成，等你验收。",
  });

  beforeEach(() => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(input instanceof Request ? input.url : String(input), "http://localhost");
      if (url.pathname === "/api/conversations/t12/questions") return Response.json([qAsk, qApp]);
      if (url.pathname === "/api/threads/t11") return Response.json(tReview);
      return Response.json({});
    });
  });
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  function mountCards(props: { items: WaitingItem[]; collapsed?: boolean; showProject?: boolean; hideSource?: boolean }) {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return mount(WaitingCards, {
      props,
      global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] },
      attachTo: document.body,
    });
  }

  it("renders nothing when items is empty and carries no demo data-home-waiting attribute", () => {
    const empty = mountCards({ items: [], collapsed: true });
    expect(empty.find("[data-waiting-cards]").exists()).toBe(false);
    empty.unmount();

    const filled = mountCards({ items: [makeItem("question")], collapsed: true });
    expect(filled.find("[data-waiting-cards]").exists()).toBe(true);
    expect(filled.find("h2").text()).toContain("等你处理");
    expect(filled.find("h2").text()).toContain("1");
    expect(filled.find("[data-home-waiting]").exists()).toBe(false);
    filled.unmount();
  });

  it("renders all 9 kinds in collapsed mode: inline ones expand on click, others offer a direct link button", async () => {
    const items = ALL_KINDS.map((k) =>
      k === "acceptance"
        ? makeItem(k, { thread_no: 11, conversation_id: "t11" })
        : makeItem(k),
    );
    const w = mountCards({ items, collapsed: true });
    expect(w.findAll("[data-waiting-row]")).toHaveLength(9);
    // 6 non-inline kinds render direct action buttons right away.
    expect(w.findAll("[data-waiting-direct]")).toHaveLength(6);

    // Click the question row to expand inline AskCard.
    const rows = w.findAll("button[data-waiting-row]");
    expect(rows).toHaveLength(3);
    await rows[0].trigger("click");
    await flushPromises();
    expect(w.text()).toContain("一次切掉");

    // Click the acceptance row to expand inline ReviewCard.
    await rows[2].trigger("click");
    await flushPromises();
    expect(w.text()).toContain("通过并合并");
    w.unmount();
  });

  it("renders per-kind leading icons, semantic colors (orange/blue/purple) and normalized people labels in collapsed mode", () => {
    const items: WaitingItem[] = [
      makeItem("question", { id: "q:c0:q8", thread_no: null, detail: "统筹 提问" }),
      makeItem("approval", { id: "q:t12:q1", thread_no: 12, detail: "a2 请求确认" }),
      makeItem("question", { id: "q:t13:q2", thread_no: 13, detail: "lead-13 提问" }),
      makeItem("acceptance", { id: "review:t11", thread_no: 11, detail: "PR 已就绪，等你验收合并" }),
    ];
    const w = mountCards({ items, collapsed: true });
    const rows = w.findAll("[data-waiting-row]");
    expect(rows).toHaveLength(4);
    expect(rows[0].find("svg.text-warn").exists()).toBe(true);
    expect(rows[0].text()).toContain("统筹提问");
    expect(rows[1].find("svg.text-info").exists()).toBe(true);
    expect(rows[1].text()).toContain("a2 请求权限");
    expect(rows[2].find("svg.text-warn").exists()).toBe(true);
    expect(rows[2].text()).toContain("组长提问");
    expect(rows[3].find("svg").classes()).toContain("text-[#7A4FD1]");
    expect(rows[3].text()).toContain("等你验收");
    w.unmount();
  });

  it("renders expanded cards in-place for question/approval/acceptance and direct buttons for other kinds", async () => {
    const items = [
      makeItem("question"),
      makeItem("approval"),
      makeItem("acceptance", { thread_no: 11, conversation_id: "t11" }),
      makeItem("stalled", { url: "/projects/p1/threads/16" }),
    ];
    const w = mountCards({ items, showProject: true });
    await flushPromises();
    expect(w.text()).toContain("一次切掉");
    expect(w.text()).toContain("放行");
    expect(w.text()).toContain("通过并合并");
    const direct = w.get("[data-waiting-direct]");
    expect(direct.text()).toBe("去推一下");
    expect(direct.attributes("href")).toBe("/projects/p1/threads/16");
    w.unmount();
  });
});
