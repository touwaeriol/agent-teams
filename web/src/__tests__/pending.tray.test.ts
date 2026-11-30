// @vitest-environment jsdom
// The pending-cards tray above a chat's message box (#83 B3): which cards it holds, the ‹ i/N ›
// pager, answering steps to the next card, the plan summary, the phone row with the outline button,
// and the coordinator's per-thread counts of the other threads' cards.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys } from "@/api/queries";
import type { QuestionView } from "@/api/views";
import AskBlock from "@/components/app/chatcards/AskBlock.vue";
import OthersWaiting from "@/components/app/pending/OthersWaiting.vue";
import PendingDock from "@/components/app/pending/PendingDock.vue";
import { followIndex, othersByThread, pendingCards, planSummary, trayKind, trayLabel } from "@/lib/pending";
import { question } from "./fixtures";

const ask = (id: string, at: string, patch: Partial<QuestionView> = {}) =>
  question(id, { created_at: at, text: `问题 ${id}`, options: ["好", "不好"], ...patch });
const approval = (id: string, at: string, tool = "Bash") =>
  question(id, { created_at: at, kind: "approval", detail: { tool_name: tool, input: tool === "ExitPlanMode" ? { plan: "# 计划\n1. 建表\n2. 写接口\n3. 补测试" } : { command: "ls" } } });
const serverGit = (id: string, at: string) => question(id, { created_at: at, audience: "lead", detail: { server_git: { repo: "a/b", server: "ovh", write: false, minutes: 30 } } });

describe("pending helpers", () => {
  it("keeps the open cards for the user and the credential confirmations, oldest first", () => {
    const list = [
      ask("b", "2026-11-14T10:02:00Z"),
      ask("a", "2026-11-14T10:01:00Z"),
      ask("lead", "2026-11-14T10:00:00Z", { audience: "lead" }),
      ask("done", "2026-11-14T10:00:00Z", { status: "answered" }),
      serverGit("g", "2026-11-14T10:03:00Z"),
    ];
    expect(pendingCards(list).map((q) => q.id)).toEqual(["a", "b", "g"]);
    expect(pendingCards(undefined)).toEqual([]);
  });

  it("tells the kinds and labels them", () => {
    expect(trayKind(ask("a", ""))).toBe("ask");
    expect(trayKind(approval("p", "", "ExitPlanMode"))).toBe("plan");
    expect(trayKind(approval("x", ""))).toBe("approval");
    expect(trayKind(serverGit("g", ""))).toBe("server_git");
    expect(trayLabel(serverGit("g", ""))).toBe("dev-2 凭据确认");
    expect(trayLabel(approval("x", ""))).toBe("dev-2 请求权限");
    expect(trayLabel(approval("p", "", "ExitPlanMode"))).toBe("dev-2 的计划");
    expect(trayLabel(ask("a", "", { asker: "lead-1" }), "lead-1")).toBe("组长提问");
    expect(trayLabel(ask("a", "", { asker: "lead-1" }), "lead-1", "员工")).toBe("员工 提问");
  });

  it("follows the shown card, and steps to the next one once it is gone", () => {
    const [a, b, c] = [ask("a", "1"), ask("b", "2"), ask("c", "3")];
    expect(followIndex([a, b, c], "b", 1)).toBe(1);
    expect(followIndex([a, c], "b", 1)).toBe(1);
    expect(followIndex([a, b], "c", 2)).toBe(1);
    expect(followIndex([b, c], "b", 1)).toBe(0);
    expect(followIndex([], "a", 3)).toBe(0);
  });

  it("summarises a plan by its top-level list", () => {
    expect(planSummary("# 计划\n1. 建表\n   - 细节\n2. 写接口")).toEqual({ steps: 2, first: "建表" });
    expect(planSummary("- [ ] 第一件\n- [x] 第二件")).toEqual({ steps: 2, first: "第一件" });
    expect(planSummary("\n## 只改文案\n正文")).toEqual({ steps: 0, first: "只改文案" });
  });

  it("counts the other threads' open cards per thread, without the coordinator's own", () => {
    const list = [
      ask("1", "", { conversation_id: "t82", thread_no: 82 }),
      ask("2", "", { conversation_id: "t82", thread_no: 82 }),
      ask("3", "", { conversation_id: "t79", thread_no: 79 }),
      ask("4", "", { conversation_id: "boss", thread_no: null }),
      ask("5", "", { conversation_id: "t79", thread_no: 79, status: "answered" }),
      ask("6", "", { conversation_id: "t80", thread_no: 80, audience: "lead" }),
    ];
    expect(othersByThread(list, "boss").map(({ no, count, card }) => ({ no, count, card: card?.id }))).toEqual([
      { no: 82, count: 2, card: "2" },
      { no: 79, count: 1, card: "3" },
    ]);
  });
});

describe("PendingDock", () => {
  let open: QuestionView[] = [];
  let answered: string[] = [];

  beforeEach(() => {
    answered = [];
    Element.prototype.scrollIntoView = vi.fn();
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input instanceof Request ? input : new Request(String(input));
      const path = new URL(req.url, "http://x").pathname;
      const hit = /\/questions\/([^/]+)\/answer$/.exec(path);
      if (req.method === "POST" && hit) {
        answered.push(hit[1]);
        open = open.filter((q) => q.id !== hit[1]);
        return Response.json({});
      }
      if (path.endsWith("/questions")) return Response.json(open);
      return Response.json([]);
    });
  });
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
  });

  function mountDock(cards: QuestionView[], phone = false) {
    open = cards;
    if (phone) vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("max-width"), addEventListener() {}, removeEventListener() {} }));
    const qc = new QueryClient();
    qc.setQueryData(keys.questions("c1"), cards);
    qc.setQueryData(keys.questions("c2"), cards.map((q) => ({ ...q, conversation_id: "c2" })));
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    return mount(PendingDock, { props: { pid: "p1", cid: "c1" }, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] }, attachTo: document.body });
  }

  it("shows nothing without open cards", async () => {
    const w = mountDock([ask("a", "1", { status: "answered" })]);
    await flushPromises();
    expect(w.find("[data-pending-tray]").exists()).toBe(false);
    // From md up the row above the message box takes no height then.
    expect(w.find("[data-composer-top]").exists()).toBe(false);
  });

  it("counts, pages through the cards, and steps to the next card after an answer", async () => {
    const w = mountDock([ask("a", "1"), approval("x", "2"), approval("p", "3", "ExitPlanMode")]);
    await flushPromises();
    const tray = () => w.get("[data-pending-tray]");
    expect(tray().text()).toContain("有 3 个待你处理");
    expect(tray().text()).toContain("dev-2 请求权限");
    // 作答 opens on the arrow's card: the newest before it has been anywhere.
    await tray().findAll("button").find((b) => b.text() === "作答")!.trigger("click");
    expect(w.get("[data-pager]").text()).toContain("3/3");
    expect(w.find("[data-plan-summary]").text()).toContain("共 3 步");
    expect(w.find("[data-plan-summary]").text()).toContain("第一步：建表");

    await w.get("[aria-label='下一张']").trigger("click");
    expect(w.get("[data-pager]").text()).toContain("1/3");
    expect(tray().text()).toContain("问题 a");
    await w.get("[aria-label='下一张']").trigger("click");
    expect(w.get("[data-pager]").text()).toContain("2/3");
    expect(tray().text()).toContain("放行");
    await w.get("[aria-label='上一张']").trigger("click");
    expect(w.get("[data-pager]").text()).toContain("1/3");

    // A one-click question answers on pick; the tray then shows the card that took its place.
    await w.findAll("[role='radio']")[0].trigger("click");
    await flushPromises();
    expect(answered).toEqual(["a"]);
    expect(w.get("[data-pager]").text()).toContain("1/2");
    expect(tray().text()).toContain("放行");
    expect(tray().text()).toContain("有 2 个待你处理");
  });

  it("locates a plan card with the arrow while collapsed, and with the summary's 定位到计划 once open", async () => {
    const w = mountDock([approval("p", "1", "ExitPlanMode")]);
    await flushPromises();
    const goto = () => w.findAll("button").filter((b) => b.text() === "定位到计划");
    expect(w.findAll("[data-locate-arrow]")).toHaveLength(1);
    expect(goto()).toHaveLength(0);
    await w.get("[data-pending-tray] button[aria-expanded]").trigger("click");
    expect(w.findAll("[data-locate-arrow]")).toHaveLength(0);
    expect(goto()).toHaveLength(1);
    expect(w.find("[data-plan-summary]").exists()).toBe(true);
  });

  it("starts collapsed on the newest card again when the chat changes", async () => {
    const w = mountDock([ask("a", "1"), ask("b", "2")]);
    await flushPromises();
    await w.get("[data-pending-tray] button[aria-expanded]").trigger("click");
    await w.get("[aria-label='下一张']").trigger("click");
    expect(w.get("[data-pager]").text()).toContain("1/2");
    await w.setProps({ cid: "c2" });
    await flushPromises();
    expect(w.get("[data-pending-tray] button[aria-expanded]").attributes("aria-expanded")).toBe("false");
    await w.get("[data-pending-tray] button[aria-expanded]").trigger("click");
    expect(w.get("[data-pager]").text()).toContain("2/2");
  });

  it("holds the credential confirmations, without 定位", async () => {
    const w = mountDock([serverGit("g", "1")]);
    await flushPromises();
    await w.findAll("[data-pending-tray] button").find((b) => b.text() === "作答")!.trigger("click");
    expect(w.text()).toContain("想把仓库 a/b 的凭据装到服务器 ovh");
    expect(w.findAll("button").some((b) => b.text() === "定位")).toBe(false);
    await w.findAll("button").find((b) => b.text() === "允许")!.trigger("click");
    await flushPromises();
    expect(answered).toEqual(["g"]);
    expect(w.find("[data-pending-tray]").exists()).toBe(false);
  });

  it("is one row with the outline button on phones, opening a sheet of every card", async () => {
    const w = mountDock([ask("a", "1"), serverGit("g", "2")], true);
    await flushPromises();
    const row = w.get("[data-pending-tray]");
    expect(row.element.tagName).toBe("BUTTON");
    expect(row.element.parentElement!.querySelector("[data-outline-button]")).not.toBeNull();
    await row.trigger("click");
    await flushPromises();
    const sheet = document.querySelector("[data-pending-sheet]")!;
    expect(sheet.querySelectorAll("li")).toHaveLength(2);
    // Only the question can be found in the chat.
    expect([...sheet.querySelectorAll("button")].filter((b) => b.textContent === "在对话中查看")).toHaveLength(1);
  });

  it("leaves only the outline button on phones when nothing waits", async () => {
    const w = mountDock([], true);
    await flushPromises();
    expect(w.find("[data-pending-tray]").exists()).toBe(false);
    expect(w.find("[data-outline-button]").exists()).toBe(true);
  });
});

describe("OthersWaiting", () => {
  afterEach(() => vi.restoreAllMocks());

  it("lists the other threads' counts, each a link to its newest card, and links to the inbox", async () => {
    const waiting = {
      questions: [ask("1", "", { conversation_id: "t82", thread_no: 82 }), ask("2", "", { conversation_id: "t82", thread_no: 82 }), ask("3", "", { conversation_id: "boss", thread_no: null })],
      reviews: [],
    };
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => Response.json(waiting));
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const v = mount(OthersWaiting, { props: { pid: "p1", cid: "boss" }, global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], router] as never[] } });
    await flushPromises();
    expect(v.text()).toContain("#82 ×2");
    expect(v.text()).not.toContain("#null");
    expect(v.get("[data-others-link]").attributes("href")).toBe("/projects/p1/threads/82?card=2");
    expect(v.findAll("a").at(-1)!.attributes("href")).toBe("/inbox");
  });
});

describe("AskBlock 其他", () => {
  it("submits on Enter, but not while an input method is composing", async () => {
    const w = mount(AskBlock, { props: { item: { question: "?", header: "", options: [{ label: "好" }] }, choice: { selected: [], other: "自己写" }, busy: false } });
    const input = w.get("input");
    await input.trigger("keydown", { key: "Enter", isComposing: true });
    expect(w.emitted("submit")).toBeUndefined();
    await input.trigger("keydown", { key: "Enter" });
    expect(w.emitted("submit")).toHaveLength(1);
  });
});
