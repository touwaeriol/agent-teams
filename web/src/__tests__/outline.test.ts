// @vitest-environment jsdom
// The user-message rail and the outline: laying turns out on the rail (merged below 7px), the
// turn index kept current from message events, the outline's filters, and jumping to a message
// or a card that is only on an older page (with the loading progress shown on the way).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { computed, defineComponent, h, ref } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys } from "@/api/queries";
import type { MessageView, TurnView } from "@/api/views";
import Chat from "@/components/app/Chat.vue";
import ComposerTop from "@/components/app/outline/ComposerTop.vue";
import OutlineButton from "@/components/app/outline/OutlineButton.vue";
import { outlineOpen, setOutlineOpen, turnsOnScreen } from "@/components/app/outline/state";
import { anchorOf, isJumping, loadingOlder, onConversationJump, pagesToLoad, useJumpToMessage, type JumpTarget } from "@/lib/jump";
import { firstLine, highlight, outlineRows, pendingTurns, RAIL_MAX_GAP, RAIL_MIN_GAP, railTicks, turnAt, withMessage } from "@/lib/turns";
import { toast } from "@/lib/toast";
import { message, question } from "./fixtures";

const turn = (id: number, patch: Partial<TurnView> = {}): TurnView => ({
  id,
  created_at: `2026-11-14T10:${String(id).padStart(2, "0")}:00Z`,
  preview: `turn ${id}`,
  attachments: 0,
  interrupt: false,
  reply_preview: "",
  ...patch,
});

describe("railTicks", () => {
  it("spaces turns evenly, at most 16px apart", () => {
    expect(railTicks(3, 600).map((t) => t.y)).toEqual([0, RAIL_MAX_GAP, 2 * RAIL_MAX_GAP]);
    const tight = railTicks(10, 80);
    expect(tight).toHaveLength(10);
    expect(tight[1].y - tight[0].y).toBe(8);
    expect(tight.every((t) => t.from === t.to)).toBe(true);
  });
  it("merges neighbouring turns once ticks would be closer than 7px, covering every turn once", () => {
    const ticks = railTicks(100, 140);
    expect(ticks).toHaveLength(Math.floor(140 / RAIL_MIN_GAP));
    expect(ticks[0].from).toBe(0);
    expect(ticks[ticks.length - 1].to).toBe(99);
    ticks.slice(1).forEach((t, i) => {
      expect(t.from).toBe(ticks[i].to + 1);
      expect(t.y - ticks[i].y).toBeGreaterThanOrEqual(RAIL_MIN_GAP);
    });
  });
  it("draws nothing without turns or room", () => {
    expect(railTicks(0, 500)).toEqual([]);
    expect(railTicks(5, 0)).toEqual([]);
  });
});

describe("turn index", () => {
  it("appends a new user message and fills the turn's reply from the leader's first answer only", () => {
    const list = [turn(1)];
    const asked = withMessage(list, message("5", { role: "user", content: "x".repeat(200), kind: "interrupt", meta: { attachments: [{ id: "a" } as never] } }));
    expect(asked?.map((t) => [t.id, [...t.preview].length, t.interrupt, t.attachments])).toEqual([
      [1, 6, false, 0],
      [5, 120, true, 1],
    ]);
    expect(withMessage(asked, message("5", { role: "user" }))).toBe(asked);
    const answered = withMessage(asked, message("6", { content: "\n## 好的\n第二行" }));
    expect(answered?.[1].reply_preview).toBe("好的");
    expect(answered?.[0].reply_preview).toBe("");
    expect(withMessage(answered, message("7", { content: "later" }))).toBe(answered);
    expect(withMessage(answered, message("8", { role: "system", content: "note" }))).toBe(answered);
    expect(withMessage(undefined, message("9", { role: "user" }))).toBeUndefined();
  });
  it("reads the first line like the server", () => {
    expect(firstLine("\n> quoted\nmore")).toBe("quoted");
    expect(firstLine("- item")).toBe("item");
    expect(firstLine("**bold**")).toBe("**bold**");
    expect(firstLine("字".repeat(130))).toHaveLength(120);
  });
  it("puts an open card of the user on the turn it was asked after", () => {
    const turns = [turn(1), turn(5), turn(9)];
    expect(turnAt(turns, "2026-11-14T10:06:00Z")).toBe(1);
    expect(turnAt(turns, "2026-11-14T09:00:00Z")).toBe(-1);
    const qs = [
      question("q1", { created_at: "2026-11-14T10:06:00Z" }),
      question("q2", { created_at: "2026-11-14T10:10:00Z", status: "answered" }),
      question("q3", { created_at: "2026-11-14T10:10:00Z", audience: "lead" }),
    ];
    expect([...pendingTurns(turns, qs)]).toEqual([5]);
  });
  it("filters the outline by text (replies optional), pending cards and attachments", () => {
    const turns = [turn(1, { preview: "部署 ovh", reply_preview: "好的" }), turn(2, { attachments: 2, reply_preview: "看到截图了" }), turn(3)];
    const q = { text: "", filter: "all" as const, replies: true, pending: new Set([3]) };
    expect(outlineRows(turns, q).map((r) => r.no)).toEqual([1, 2, 3]);
    expect(outlineRows(turns, { ...q, text: "截图" }).map((r) => r.no)).toEqual([2]);
    expect(outlineRows(turns, { ...q, text: "截图", replies: false })).toEqual([]);
    expect(outlineRows(turns, { ...q, filter: "pending" }).map((r) => r.no)).toEqual([3]);
    expect(outlineRows(turns, { ...q, filter: "attach" }).map((r) => r.no)).toEqual([2]);
    expect(highlight("部署 OVH 节点", "ovh")).toEqual([
      { text: "部署 ", hit: false },
      { text: "OVH", hit: true },
      { text: " 节点", hit: false },
    ]);
  });
});

describe("pagesToLoad", () => {
  const turns = [turn(1), turn(3), turn(50), turn(60), turn(70)];
  const loaded = Array.from({ length: 50 }, (_, i) => ({ id: 45 + i }));
  it("estimates the pages between the oldest loaded message and the target", () => {
    // 3 turns loaded in 50 messages; 2 turns missing → about 34 messages → 1 page.
    expect(pagesToLoad(turns, loaded, { message: 1 })).toBe(1);
    expect(pagesToLoad(turns, loaded, { message: 60 })).toBe(0);
    expect(pagesToLoad(turns, loaded, { question: "q", at: "2026-11-14T10:02:00Z" })).toBe(1);
    expect(pagesToLoad(undefined, loaded, { message: 1 })).toBe(0);
  });
});

describe("useJumpToMessage", () => {
  const user = (id: number, at: string): MessageView => message(String(id), { role: "user", content: `u${id}`, created_at: at });
  const newer = [user(20, "2026-11-14T11:00:00Z"), message("21", { created_at: "2026-11-14T11:01:00Z" })];
  const older = [user(10, "2026-11-14T10:00:00Z"), message("11", { created_at: "2026-11-14T10:01:00Z" })];
  let pages: string[] = [];
  let waiting: (() => void)[] = [];
  /** Older pages answer 500. */
  let failOlder = false;
  /** Answers the oldest older-page request still waiting. */
  const release = () => waiting.shift()?.();

  beforeEach(() => {
    pages = [];
    waiting = [];
    failOlder = false;
    Element.prototype.scrollIntoView = vi.fn();
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input instanceof Request ? input : new Request(String(input));
      const url = new URL(req.url, "http://x");
      if (url.pathname.endsWith("/messages")) {
        const before = url.searchParams.get("before");
        pages.push(before ?? "");
        if (before) await new Promise<void>((r) => waiting.push(r));
        if (before && failOlder) return Response.json({ detail: "boom" }, { status: 500 });
        return Response.json(before ? { items: older, next_cursor: null } : { items: newer, next_cursor: "20" });
      }
      return Response.json([]);
    });
  });
  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  function mountChat(opts: { select?: (m: MessageView[]) => MessageView[]; cardAt?: string; outline?: boolean } = {}) {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(keys.turns("c1"), [turn(10), turn(20)]);
    const card = question("q7", { conversation_id: "c1", created_at: opts.cardAt ?? "2026-11-14T10:00:30Z" });
    let jump!: (t: JumpTarget) => Promise<boolean>;
    const Host = defineComponent({
      setup() {
        jump = useJumpToMessage("c1").jump;
        const inserts = computed(() => [{ key: card.id, at: card.created_at, question: card }]);
        return () => [
          opts.outline ? h(OutlineButton, { cid: "c1" }) : null,
          h(Chat as never, { cid: "c1", inserts: inserts.value, select: opts.select }, { insert: () => h("p", "card") }),
        ];
      },
    });
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const w = mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] }, attachTo: document.body });
    return { w, jump: (t: JumpTarget) => jump(t) };
  }

  it("loads older pages until the message is there, showing the progress, then scrolls to it and flashes it", async () => {
    const { w, jump } = mountChat();
    await flushPromises();
    expect(document.getElementById(anchorOf({ message: 10 }))).toBeNull();
    const done = jump({ message: 10 });
    await flushPromises();
    expect(pages).toEqual(["", "20"]);
    expect(loadingOlder("c1")).toEqual({ page: 1, total: 1 });
    expect(w.find("[data-loading-older]").text()).toContain("1/1");
    release();
    expect(await done).toBe(true);
    const el = document.getElementById("msg-10")!;
    expect(el.scrollIntoView).toHaveBeenCalledWith({ block: "center", behavior: "smooth" });
    expect(el.classList.contains("at-flash")).toBe(true);
    expect(loadingOlder("c1")).toBeUndefined();
    await flushPromises();
    expect(w.find("[data-loading-older]").exists()).toBe(false);
  });

  it("finds a card by its q-<id> anchor on an older page", async () => {
    const { jump } = mountChat();
    await flushPromises();
    const done = jump({ question: "q7", at: "2026-11-14T10:00:30Z" });
    await flushPromises();
    release();
    expect(await done).toBe(true);
    expect(document.getElementById("q-q7")?.classList.contains("at-flash")).toBe(true);
  });

  it("gives up when the target is not in the conversation, and says so", async () => {
    const info = vi.spyOn(toast, "info").mockImplementation(() => {});
    const { jump } = mountChat();
    await flushPromises();
    const done = jump({ message: 999 });
    await flushPromises();
    release();
    expect(await done).toBe(false);
    expect(info).toHaveBeenCalledWith("没找到要跳转的消息，它可能已被删除");
  });

  it("lets a newer jump take over: the older one stops quietly and leaves the newer one's progress", async () => {
    const info = vi.spyOn(toast, "info").mockImplementation(() => {});
    const { jump } = mountChat();
    await flushPromises();
    const first = jump({ message: 999 });
    await flushPromises();
    expect(loadingOlder("c1")?.page).toBe(1);
    const second = jump({ message: 10 });
    await flushPromises();
    // The newer jump's page request replaced the older one's: answering that one settles nothing yet.
    release();
    await flushPromises();
    expect(loadingOlder("c1")).toEqual({ page: 1, total: 1 });
    release();
    expect(await first).toBe(false);
    expect(await second).toBe(true);
    expect(info).not.toHaveBeenCalled();
    expect(loadingOlder("c1")).toBeUndefined();
  });

  it("stops and says the page failed when an older page does not load (not that the message is gone)", async () => {
    const info = vi.spyOn(toast, "info").mockImplementation(() => {});
    const error = vi.spyOn(toast, "error").mockImplementation(() => {});
    failOlder = true;
    const { jump } = mountChat();
    await flushPromises();
    const done = jump({ message: 10 });
    await flushPromises();
    release();
    expect(await done).toBe(false);
    expect(error).toHaveBeenCalledWith("加载更早的消息失败，请稍后再试");
    expect(info).not.toHaveBeenCalled();
    expect(loadingOlder("c1")).toBeUndefined();
  });

  it("drops the jump quietly when the component that started it goes away", async () => {
    const info = vi.spyOn(toast, "info").mockImplementation(() => {});
    const { w, jump } = mountChat();
    await flushPromises();
    const done = jump({ message: 999 });
    await flushPromises();
    expect(loadingOlder("c1")).toBeDefined();
    w.unmount();
    expect(loadingOlder("c1")).toBeUndefined();
    release();
    expect(await done).toBe(false);
    expect(info).not.toHaveBeenCalled();
  });

  it("jumps from the outline even though the outline closes (and unmounts) as it jumps", async () => {
    const info = vi.spyOn(toast, "info").mockImplementation(() => {});
    mountChat({ outline: true });
    await flushPromises();
    setOutlineOpen("c1", true);
    await flushPromises();
    const row = document.querySelector<HTMLButtonElement>("[data-outline] [role=option]");
    expect(row?.textContent).toContain("turn 10");
    row!.click();
    await flushPromises();
    expect(outlineOpen("c1")).toBe(false);
    expect(loadingOlder("c1")?.page).toBe(1);
    release();
    await flushPromises();
    await flushPromises();
    expect(document.getElementById("msg-10")?.classList.contains("at-flash")).toBe(true);
    expect(loadingOlder("c1")).toBeUndefined();
    expect(info).not.toHaveBeenCalled();
  });

  it("names a missing card, not a message, when a card jump finds nothing", async () => {
    const info = vi.spyOn(toast, "info").mockImplementation(() => {});
    const { jump } = mountChat();
    await flushPromises();
    const done = jump({ question: "gone", at: "2026-11-14T10:00:30Z" });
    await flushPromises();
    release();
    expect(await done).toBe(false);
    expect(info).toHaveBeenCalledWith("对话里找不到这张卡片了");
  });

  it("draws a card inside the loaded page even when the chat hides that page's first message", async () => {
    // A thread chat drops its opening notes (threadChat): the card after them, still on this page, stays drawn.
    mountChat({ select: (all) => all.filter((m) => m.id !== "20"), cardAt: "2026-11-14T11:00:30Z" });
    await flushPromises();
    expect(document.getElementById("msg-20")).toBeNull();
    expect(document.getElementById("q-q7")).not.toBeNull();
  });

  it("drops an in-flight jump quietly when cid switches without unmounting the component", async () => {
    const info = vi.spyOn(toast, "info").mockImplementation(() => {});
    const error = vi.spyOn(toast, "error").mockImplementation(() => {});
    const requestedUrls: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input instanceof Request ? input : new Request(String(input));
      const url = new URL(req.url, "http://x");
      requestedUrls.push(url.pathname + url.search);
      if (url.pathname.endsWith("/c1/messages")) {
        const before = url.searchParams.get("before");
        if (before) await new Promise<void>((r) => waiting.push(r));
        return Response.json(before ? { items: older, next_cursor: null } : { items: newer, next_cursor: "20" });
      }
      if (url.pathname.endsWith("/c2/messages")) {
        return Response.json({ items: newer, next_cursor: null });
      }
      return Response.json([]);
    });

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const cid = ref("c1");
    let jump!: (t: JumpTarget) => Promise<boolean>;
    const Host = defineComponent({
      setup() {
        jump = useJumpToMessage(cid).jump;
        return () => h(Chat as never, { cid: cid.value });
      },
    });
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    let misses = 0;
    const stopListen = onConversationJump(
      "c1",
      () => {},
      () => misses++,
    );
    const w = mount(Host, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] }, attachTo: document.body });
    await flushPromises();

    const done = jump({ message: 999 });
    await flushPromises();
    expect(loadingOlder("c1")).toBeDefined();
    expect(isJumping("c1")).toBe(true);

    // Switch conversation while the component stays mounted and c1's older page is still loading.
    cid.value = "c2";
    expect(loadingOlder("c1")).toBeUndefined();
    expect(isJumping("c1")).toBe(false);
    expect(misses).toBe(1);
    await flushPromises();

    release();
    expect(await done).toBe(false);
    expect(info).not.toHaveBeenCalled();
    expect(error).not.toHaveBeenCalled();
    expect(misses).toBe(1);
    expect(requestedUrls.some((u) => u.includes("/c2/messages?before="))).toBe(false);

    stopListen();
    w.unmount();
  });
});

describe("turnsOnScreen", () => {
  it("lists the user turns in view, or the last one above it", () => {
    const box = document.createElement("div");
    box.innerHTML = `<div id="msg-1"></div><div id="msg-2"></div><div id="msg-x"></div>`;
    const rect = (top: number, bottom: number) => ({ top, bottom }) as DOMRect;
    box.getBoundingClientRect = () => rect(100, 300);
    const [a, b] = box.querySelectorAll<HTMLElement>("[id^=msg-]");
    a.getBoundingClientRect = () => rect(0, 50);
    b.getBoundingClientRect = () => rect(150, 200);
    expect(turnsOnScreen(box)).toEqual([2]);
    b.getBoundingClientRect = () => rect(400, 450);
    expect(turnsOnScreen(box)).toEqual([1]);
  });
});

describe("where the outline button sits", () => {
  const phoneScreen = (phone: boolean) =>
    vi.stubGlobal("matchMedia", (q: string) => ({ matches: q === "(max-width: 767px)" ? phone : !phone, addEventListener() {}, removeEventListener() {} }));
  const mountIt = (c: unknown, props: Record<string, unknown>, slot?: () => unknown) => {
    const qc = new QueryClient();
    qc.setQueryData(keys.turns("c1"), [turn(1), turn(2)]);
    return mount(c as never, { props: props as never, slots: slot ? { default: slot } : {}, global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
  };
  afterEach(() => vi.unstubAllGlobals());

  it("is in the header from md up and above the message box on phones", () => {
    phoneScreen(false);
    expect(mountIt(OutlineButton, { cid: "c1" }).find("[data-outline-button]").text()).toContain("2");
    expect(mountIt(ComposerTop, { cid: "c1" }).find("[data-composer-top]").exists()).toBe(false);
    phoneScreen(true);
    expect(mountIt(OutlineButton, { cid: "c1" }).find("[data-outline-button]").exists()).toBe(false);
    expect(mountIt(ComposerTop, { cid: "c1" }).find("[data-composer-top] [data-outline-button]").exists()).toBe(true);
  });
  it("keeps the row for what the host puts in it, next to the button", () => {
    phoneScreen(false);
    const w = mountIt(ComposerTop, { cid: "c1" }, () => h("span", { "data-tray": "" }, "tray"));
    expect(w.find("[data-composer-top] [data-tray]").exists()).toBe(true);
    phoneScreen(true);
    const p = mountIt(ComposerTop, { cid: "c1" }, () => h("span", { "data-tray": "" }, "tray"));
    expect(p.findAll("[data-composer-top] > *").map((e) => e.attributes("data-tray") ?? e.attributes("data-outline-button"))).toEqual(["", ""]);
  });
});
