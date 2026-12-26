// @vitest-environment jsdom
// Getting to the cards waiting for the user: which cards count, the 待处理 button's order (newest
// first, then up, wrapping), a card on screen only flashing, the 回到底部 button and its dot (both
// on useChatScroll's following state, FOLLOW_PX), ?card= links handled only by the chat holding
// the card (answered and cancelled told apart), credential confirmations drawn in the chat, the
// sidebar badge going straight to a card, and the thread row's 去处理 outside the row's button.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, nextTick, onScopeDispose, ref } from "vue";
import { createMemoryHistory, createRouter, useRoute, type Router } from "vue-router";
import { keys } from "@/api/queries";
import type { MessageView, ProjectView, QuestionView } from "@/api/views";
import WaitingCard from "@/components/app/cards/WaitingCard.vue";
import ChatViewport from "@/components/app/outline/ChatViewport.vue";
import { isFollowing, setFollowing } from "@/components/app/outline/state";
import ThreadRow from "@/components/app/ThreadRow.vue";
import { useChatScroll } from "@/components/app/useChatScroll";
import ProjectRow from "@/components/shell/ProjectRow.vue";
import { waitingLanding } from "@/lib/inbox";
import { isJumping, loadingOlder, onConversationJump, useJumpQuery, useJumpToMessage } from "@/lib/jump";
import { cardLabel, cardLink, cardsByThread, landingCard, nextUp, pendingCards } from "@/lib/pending";
import { usePendingSteps } from "@/lib/pendingSteps";
import { FOLLOW_PX } from "@/lib/persist";
import { toast } from "@/lib/toast";
import { message, question, resizeWindow, thread } from "./fixtures";

const ask = (id: string, at: string, patch: Partial<QuestionView> = {}) => question(id, { created_at: at, text: `问题 ${id}`, options: ["好", "不好"], ...patch });
const approval = (id: string, at: string, patch: Partial<QuestionView> = {}) =>
  question(id, { created_at: at, kind: "approval", detail: { tool_name: "Bash", input: { command: "ls" } }, ...patch });
const serverGit = (id: string, at: string, patch: Partial<QuestionView> = {}) =>
  question(id, { created_at: at, audience: "lead", detail: { server_git: { repo: "a/b", server: "ovh", write: false, minutes: 30 } }, ...patch });
const ids = (list: QuestionView[]) => list.map((q) => q.id);

describe("pending helpers", () => {
  const [a, b, c] = [ask("a", "1"), approval("b", "2"), serverGit("c", "3")];

  it("counts only the open cards drawn in the chat, oldest first", () => {
    const list = [c, ask("gone", "0", { status: "cancelled" }), a, ask("done", "0", { status: "answered" }), approval("closed", "0", { status: "answered" }), b, ask("lead", "0", { audience: "lead" })];
    expect(ids(pendingCards(list))).toEqual(["a", "b", "c"]);
    expect(pendingCards(undefined)).toEqual([]);
  });

  it("names who asks", () => {
    expect(cardLabel(c)).toBe("dev-2 凭据确认");
    expect(cardLabel(b)).toBe("dev-2 请求权限");
    expect(cardLabel(approval("p", "", { detail: { tool_name: "ExitPlanMode", input: { plan: "1. x" } } }))).toBe("dev-2 的计划");
    expect(cardLabel(ask("x", "", { asker: "lead-1" }), "lead-1")).toBe("组长提问");
    expect(cardLabel(ask("x", "", { asker: "lead-1" }), "lead-1", "员工")).toBe("员工提问");
    expect(cardLabel(serverGit("s", "", { asker: "coordinator" }))).toBe("统筹凭据确认");
  });

  it("steps newest first, then up, wrapping back to the newest", () => {
    const cards = [a, b, c];
    expect(nextUp(cards)).toBe(2);
    expect(nextUp(cards, "c")).toBe(1);
    expect(nextUp(cards, "b")).toBe(0);
    expect(nextUp(cards, "a")).toBe(2);
    expect(nextUp(cards, "gone")).toBe(2);
    expect(nextUp([])).toBe(-1);
  });

  it("lands entries on the newest card, per thread too, and links to it", () => {
    const list = [ask("x", "1", { thread_no: 7 }), ask("y", "2", { thread_no: 7 }), ask("z", "3", { thread_no: null, conversation_id: "boss" })];
    expect(landingCard(list)?.id).toBe("z");
    expect([...cardsByThread(list)].map(([no, cards]) => [no, ids(cards)])).toEqual([[7, ["x", "y"]]]);
    expect(cardLink(list[1], { id: "p1" })).toEqual({ path: "/projects/p1/threads/7", query: { card: "y" } });
    expect(cardLink(list[2], { id: "p1", kind: "project" })).toEqual({ path: "/projects/p1", query: { card: "z" } });
    expect(cardLink(list[0], { id: "s1", kind: "session" })).toEqual({ path: "/sessions/s1", query: { card: "x" } });
  });

  it("sends the sidebar badge to the newest card, else the thread to accept, else the project's home", () => {
    const project = { id: "p1", kind: "project" } as ProjectView;
    expect(waitingLanding(project, { questions: [ask("x", "1"), ask("y", "2")], reviews: [] })).toEqual({ path: "/projects/p1/threads/12", query: { card: "y" } });
    expect(waitingLanding(project, { questions: [], reviews: [thread(5)] })).toBe("/projects/p1/threads/5");
    expect(waitingLanding(project, undefined)).toBe("/projects/p1/overview");
  });
});

/** A fake fetch: questions, messages and the waiting list per test. */
function serve(state: { questions: QuestionView[]; messages: MessageView[]; waiting?: unknown }) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input instanceof Request ? input : new Request(String(input));
    const path = new URL(req.url, "http://x").pathname;
    if (path.endsWith("/questions")) return Response.json(state.questions);
    if (path.endsWith("/messages")) return Response.json({ items: state.messages, next_cursor: null });
    if (path.endsWith("/waiting")) return Response.json(state.waiting ?? { questions: [], reviews: [] });
    if (path === "/api/me") return Response.json({ id: "u1" });
    return Response.json([]);
  });
}

const router = () => createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });

describe("the chat's floating buttons", () => {
  let state: { questions: QuestionView[]; messages: MessageView[] };
  beforeEach(() => {
    state = { questions: [], messages: [message("1")] };
    serve(state);
    Element.prototype.scrollIntoView = vi.fn();
    Element.prototype.scrollTo = vi.fn() as never;
  });
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
  });

  /** The viewport over a chat holding an anchor per card (all off screen unless `shown`). */
  async function mountViewport(cards: QuestionView[], shown: string[] = []) {
    state.questions = cards;
    const qc = new QueryClient();
    const w = mount(ChatViewport, {
      props: { cid: "c1", lead: "lead-1" },
      slots: { default: () => cards.map((q) => h("div", { id: `q-${q.id}` })) },
      global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router()] as never[] },
      attachTo: document.body,
    });
    for (const q of cards) {
      const top = shown.includes(q.id) ? 100 : -500;
      document.getElementById(`q-${q.id}`)!.getBoundingClientRect = () => ({ top, bottom: top + 80 }) as DOMRect;
    }
    await flushPromises();
    await new Promise((r) => requestAnimationFrame(r));
    return Object.assign(w, { qc });
  }
  const scrolledTo = () => (Element.prototype.scrollIntoView as ReturnType<typeof vi.fn>).mock.contexts.map((el) => (el as HTMLElement).id);

  it("counts only the cards it can go to, and shows nothing without them", async () => {
    let w = await mountViewport([ask("a", "1"), approval("b", "2", { status: "answered" }), ask("c", "3", { audience: "lead" })]);
    expect(w.get("[data-fab-count]").text()).toBe("1");
    w.unmount();
    w = await mountViewport([ask("a", "1", { status: "answered" })]);
    expect(w.find("[data-fab-pending]").exists()).toBe(false);
    expect(w.find("[data-fab-space]").exists()).toBe(false);
  });

  it("goes to the newest card first, then up, and back to the newest; keeps the chat's end clear", async () => {
    const w = await mountViewport([ask("a", "1"), approval("b", "2"), serverGit("c", "3")]);
    expect(w.get("[data-fab-count]").text()).toBe("3");
    expect(w.get("[data-fab-space]").attributes("style")).toContain("height: 90px");
    for (let i = 0; i < 4; i += 1) {
      await w.get("[data-fab-pending]").trigger("click");
      await flushPromises();
    }
    expect(scrolledTo()).toEqual(["q-c", "q-b", "q-a", "q-c"]);
    expect(w.get("[data-fab-tip]").text()).toBe("3/3 · dev-2 凭据确认");
  });

  it("in one column: touch-sized, riding up with the keyboard (not hidden while it is up), the chat's end kept clear for both", async () => {
    resizeWindow(390, 844);
    const w = await mountViewport([ask("a", "1")]);
    expect(w.get("[data-chat-fab]").classes()).not.toContain("hide-on-keyboard");
    expect(w.get("[data-fab-pending]").classes()).toContain("size-[--fab]");
    expect(w.get("[data-fab-space]").attributes("style")).toContain("var(--fab-space)");
    w.unmount();
    resizeWindow(1440, 900);
  });

  it("only flashes a card already on screen", async () => {
    const w = await mountViewport([ask("a", "1"), ask("b", "2")], ["b"]);
    expect(w.get("[data-fab-pending]").attributes("data-state")).toBe("here");
    await w.get("[data-fab-pending]").trigger("click");
    await flushPromises();
    expect(scrolledTo()).toEqual([]);
    expect(document.getElementById("q-b")!.classList.contains("at-flash")).toBe(true);
    expect(w.get("[data-fab-tip]").text()).toBe("2/2 · 在屏幕上");
  });

  it("shows 回到底部 only while not following the bottom, with a dot once something new came in", async () => {
    const w = await mountViewport([]);
    const bottom = () => w.get("[data-fab-bottom]");
    expect(bottom().attributes("aria-hidden")).toBe("true");
    setFollowing("c1", false);
    await nextTick();
    expect(bottom().attributes("aria-hidden")).toBe("false");
    expect(w.find("[data-fab-dot]").exists()).toBe(false);
    state.messages = [message("1"), message("2")];
    await w.qc.invalidateQueries({ queryKey: keys.messages("c1") });
    await flushPromises();
    expect(w.find("[data-fab-dot]").exists()).toBe(true);
    await bottom().trigger("click");
    expect(Element.prototype.scrollTo).toHaveBeenCalled();
    setFollowing("c1", true);
    await nextTick();
    expect(bottom().attributes("aria-hidden")).toBe("true");
    expect(w.find("[data-fab-dot]").exists()).toBe(false);
  });

  it("回到底部 cancels a jump from elsewhere still loading older pages", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(input instanceof Request ? input.url : String(input), "http://x");
      if (!url.pathname.endsWith("/messages")) return Response.json([]);
      return url.searchParams.has("before") ? new Promise<Response>(() => {}) : Response.json({ items: [message("9")], next_cursor: "c" });
    });
    let jump!: ReturnType<typeof useJumpToMessage>["jump"];
    const Rail = defineComponent({
      setup() {
        jump = useJumpToMessage("c1").jump;
        return () => null;
      },
    });
    const w = mount(ChatViewport, {
      props: { cid: "c1" },
      slots: { default: () => h(Rail) },
      global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], router()] as never[] },
      attachTo: document.body,
    });
    await flushPromises();
    setFollowing("c1", false);
    void jump({ message: "1" });
    await flushPromises();
    expect([isJumping("c1"), Boolean(loadingOlder("c1"))]).toEqual([true, true]);
    await w.get("[data-fab-bottom]").trigger("click");
    expect([isJumping("c1"), Boolean(loadingOlder("c1"))]).toEqual([false, false]);
    setFollowing("c1", true);
    w.unmount();
  });
});

describe("the 待处理 button's order as cards come and go (usePendingSteps)", () => {
  beforeEach(() => {
    serve({ questions: [], messages: [message("1")] });
    Element.prototype.scrollIntoView = vi.fn();
  });
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  /** The steps over `cards` (a ref the test changes), every card an anchor off screen. */
  async function mountSteps(list: QuestionView[]) {
    const cards = ref(list);
    let steps!: ReturnType<typeof usePendingSteps>;
    const Host = defineComponent({
      setup() {
        steps = usePendingSteps("c1", cards);
        return () => h("div", ["a", "b", "c", "d"].map((id) => h("div", { id: `q-${id}` })));
      },
    });
    mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }]] as never[] }, attachTo: document.body });
    await flushPromises();
    const click = async () => {
      const q = steps.step();
      await flushPromises();
      return (await q)?.id;
    };
    return { cards, click };
  }
  const [a, b, c, d] = [ask("a", "1"), ask("b", "2"), ask("c", "3"), ask("d", "4")];

  it("goes on up from the card that moved into an answered one's place", async () => {
    const { cards, click } = await mountSteps([a, b, c]);
    expect([await click(), await click()]).toEqual(["c", "b"]);
    cards.value = [a, c];
    await nextTick();
    expect([await click(), await click()]).toEqual(["a", "c"]);
  });

  it("goes to the newest first once a newer card came in", async () => {
    const { cards, click } = await mountSteps([a, b, c]);
    expect(await click()).toBe("c");
    cards.value = [a, b, c, d];
    await nextTick();
    cards.value = [a, b, d];
    await nextTick();
    expect([await click(), await click()]).toEqual(["d", "b"]);
  });

  it("starts again from the newest once the newest card it stood on is answered", async () => {
    const { cards, click } = await mountSteps([a, b, c]);
    expect(await click()).toBe("c");
    cards.value = [a, b];
    await nextTick();
    expect(await click()).toBe("b");
  });
});

describe("following the bottom (useChatScroll)", () => {
  it("stops following FOLLOW_PX from the bottom, which is when 回到底部 shows", async () => {
    serve({ questions: [], messages: [] });
    const box = document.createElement("div");
    box.style.overflowY = "auto";
    document.body.appendChild(box);
    const metrics = { scrollHeight: 2000, clientHeight: 500, scrollTop: 1500 };
    for (const k of Object.keys(metrics) as (keyof typeof metrics)[]) Object.defineProperty(box, k, { get: () => metrics[k], set: (v) => (metrics[k] = v), configurable: true });
    const Host = defineComponent({
      setup() {
        const end = ref<HTMLElement | null>(null);
        useChatScroll(() => "c9", end, () => 1, () => true);
        return () => h("div", [h("div", { ref: end })]);
      },
    });
    const w = mount(Host, { attachTo: box, global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }]] as never[] } });
    await flushPromises();
    metrics.scrollTop = 1500 - FOLLOW_PX;
    box.dispatchEvent(new Event("scroll"));
    expect(isFollowing("c9")).toBe(false);
    metrics.scrollTop = 1500 - FOLLOW_PX + 1;
    box.dispatchEvent(new Event("scroll"));
    expect(isFollowing("c9")).toBe(true);
    w.unmount();
    vi.restoreAllMocks();
  });
});

describe("?card= links", () => {
  let info: ReturnType<typeof vi.spyOn>;
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn();
    info = vi.spyOn(toast, "info").mockImplementation(() => undefined as never);
  });
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  async function arrive(cid: string, cards: QuestionView[]): Promise<Router> {
    serve({ questions: cards, messages: [message("1")] });
    const r = router();
    await r.push("/projects/p1/threads/12?card=a");
    const Host = defineComponent({
      setup() {
        useJumpQuery(() => cid);
        return () => h("div", cards.map((q) => h("div", { id: `q-${q.id}` })));
      },
    });
    mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], r] as never[] }, attachTo: document.body });
    await flushPromises();
    await flushPromises();
    return r;
  }

  it("is left alone by a chat without the card (the address stays for the one holding it)", async () => {
    const r = await arrive("c2", [ask("other", "1")]);
    expect(r.currentRoute.value.query.card).toBe("a");
    expect(info).not.toHaveBeenCalled();
  });

  it("scrolls to an open card and drops the query", async () => {
    const r = await arrive("c1", [ask("a", "1")]);
    expect(r.currentRoute.value.query.card).toBeUndefined();
    expect(Element.prototype.scrollIntoView).toHaveBeenCalled();
    expect(info).not.toHaveBeenCalled();
  });

  it("says an answered card was answered elsewhere, and only that", async () => {
    await arrive("c1", [ask("a", "1", { status: "answered" })]);
    expect(info.mock.calls.map((c) => c[0])).toEqual(["这张卡片已在别处作答"]);
  });

  it("says a withdrawn card is not found, and only that", async () => {
    await arrive("c1", [ask("a", "1", { status: "cancelled" })]);
    expect(info.mock.calls.map((c) => c[0])).toEqual(["对话里找不到这张卡片了"]);
    expect(Element.prototype.scrollIntoView).not.toHaveBeenCalled();
  });
});

describe("?card=review links (a 待验收 notification)", () => {
  let info: ReturnType<typeof vi.spyOn>;
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn();
    info = vi.spyOn(toast, "info").mockImplementation(() => undefined as never);
  });
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  async function arrive(drawn: boolean, review = true): Promise<{ r: Router; el: () => HTMLElement | null }> {
    serve({ questions: [], messages: [message("1")] });
    const r = router();
    await r.push("/projects/p1/threads/12?card=review");
    const Host = defineComponent({
      setup() {
        useJumpQuery(() => "c1", { review });
        return () => h("div", drawn ? [h("section", { id: "q-review" })] : []);
      },
    });
    mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], r] as never[] }, attachTo: document.body });
    await flushPromises();
    await flushPromises();
    return { r, el: () => document.getElementById("q-review") };
  }

  it("scrolls to the acceptance card, flashes it and drops the query", async () => {
    const { r, el } = await arrive(true);
    expect(r.currentRoute.value.query.card).toBeUndefined();
    expect(Element.prototype.scrollIntoView).toHaveBeenCalledWith({ block: "center", behavior: "smooth" });
    expect(el()!.classList.contains("at-flash")).toBe(true);
    expect(info).not.toHaveBeenCalled();
  });

  it("says nothing waits for acceptance when the thread left review", async () => {
    const { r } = await arrive(false);
    expect(r.currentRoute.value.query.card).toBeUndefined();
    expect(info.mock.calls.map((c) => c[0])).toEqual(["当前没有待验收项"]);
  });

  it("is left to the thread's chat (the coordinator beside it keeps the address)", async () => {
    const { r } = await arrive(true, false);
    expect(r.currentRoute.value.query.card).toBe("review");
    expect(info).not.toHaveBeenCalled();
  });
});

describe("?msg= links (a notify_user notification)", () => {
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn();
    vi.spyOn(toast, "info").mockImplementation(() => undefined as never);
  });
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  /** The coordinator column and, on a thread address, the thread's chat beside it, wired as CoordinatorChat / ThreadChat do. */
  async function arrive(path: string) {
    serve({ questions: [], messages: [message("1")] });
    const blank = { render: () => null };
    const r = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid", component: blank }, { path: "/projects/:pid/threads/:no", component: blank }] });
    await r.push(path);
    const hits: string[] = [];
    const Coordinator = defineComponent({
      setup() {
        const route = useRoute();
        useJumpQuery(() => "boss", { messages: () => !route.params.no });
        onScopeDispose(onConversationJump("boss", () => hits.push("boss")));
        return () => h("div", [h("div", { id: "msg-7" })]);
      },
    });
    const Thread = defineComponent({
      setup() {
        useJumpQuery(() => "t12", { messages: true, review: true });
        onScopeDispose(onConversationJump("t12", () => hits.push("t12")));
        return () => h("div", [h("div", { id: "msg-123" })]);
      },
    });
    const Page = defineComponent({ setup: () => () => h("div", [h(Coordinator), r.currentRoute.value.params.no ? h(Thread) : null]) });
    mount(Page, { global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], r] as never[] }, attachTo: document.body });
    await flushPromises();
    await flushPromises();
    return { r, hits };
  }

  it("on a thread page goes to the thread's chat, not the coordinator beside it", async () => {
    const { r, hits } = await arrive("/projects/p1/threads/12?msg=123");
    expect(r.currentRoute.value.query.msg).toBeUndefined();
    expect(hits).toEqual(["t12"]);
    const el = document.getElementById("msg-123")!;
    expect((Element.prototype.scrollIntoView as ReturnType<typeof vi.fn>).mock.contexts).toEqual([el]);
    expect(el.classList.contains("at-flash")).toBe(true);
    expect(toast.info).not.toHaveBeenCalled();
  });

  it("on the project page goes to the coordinator's chat", async () => {
    const { r, hits } = await arrive("/projects/p1?msg=7");
    expect(r.currentRoute.value.query.msg).toBeUndefined();
    expect(hits).toEqual(["boss"]);
    expect(document.getElementById("msg-7")!.classList.contains("at-flash")).toBe(true);
  });
});

describe("credential confirmations in the chat", () => {
  it("draws one as a card with 允许 / 拒绝", () => {
    const w = mount(WaitingCard, { props: { cid: "c1", pid: "p1", question: serverGit("g", "1") }, global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }]] as never[] } });
    expect(w.get("section[role='alertdialog']").text()).toContain("想把仓库 a/b 的凭据装到服务器 ovh");
    expect(w.findAll("button").map((b) => b.text())).toEqual(["允许", "拒绝"]);
  });
});

describe("entries", () => {
  afterEach(() => vi.restoreAllMocks());

  it("sends the sidebar badge straight to the newest card, outside the row's link", async () => {
    serve({ questions: [], messages: [], waiting: { questions: [ask("x", "1"), ask("y", "2")], reviews: [] } });
    const r = router();
    const project = { id: "p1", kind: "project", name: "agent team", archived: false, pinned: false, waiting: 2, repos: [] } as unknown as ProjectView;
    const w = mount(ProjectRow, { props: { project, current: false }, global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], r] as never[], stubs: { ProjectMenu: true } } });
    const badge = w.get("[data-waiting-badge-button]");
    expect(badge.element.closest("a")).toBeNull();
    expect(badge.text()).toBe("2");
    await badge.trigger("click");
    await flushPromises();
    expect(r.currentRoute.value.fullPath).toBe("/projects/p1/threads/12?card=y");
  });

  it("puts the thread row's 去处理 beside the tags, not inside the row's button", () => {
    const w = mount(ThreadRow, {
      props: { thread: thread(12), line: "", menu: false, mark: "wait", now: Date.parse("2026-11-14T11:00:00Z"), cards: [ask("x", "1"), ask("y", "2")] },
      global: { plugins: [router(), [VueQueryPlugin, { queryClient: new QueryClient() }]] as never[] },
    });
    const go = w.get("[data-go-card]");
    expect(go.element.closest("button")).toBeNull();
    expect(go.element.closest("[data-tags]")).not.toBeNull();
    expect(go.text()).toContain("去处理 · 2");
    expect(go.attributes("href")).toBe("/projects/p1/threads/12?card=y");
  });
});
