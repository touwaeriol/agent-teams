// @vitest-environment jsdom
// Mobile list left-swipe actions (#161): status → action table, gesture thresholds and direction
// lock, left-edge back avoidance, full-swipe vs non-full-swipe (review / waiting / failed), 5s undo,
// single open row + close on scroll, BottomSheet drag coexistence, ProjectList swipe, text-only buttons (no 更多, no icons), and delete
// confirmation on deliverables and schedules.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi, type MockInstance } from "vitest";
import { h, ref, type Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import type { DeliverableView, ProjectView, ScheduleView, ThreadStatus } from "@/api/views";
import ItemMenu from "@/components/app/deliverables/ItemMenu.vue";
import ProjectList from "@/components/app/projects/ProjectList.vue";
import ScheduleRow from "@/components/app/schedules/ScheduleRow.vue";
import ThreadList from "@/components/app/ThreadList.vue";
import { SWIPE_BY_KIND, threadSwipeActions, threadSwipeKind } from "@/components/app/threadSwipe";
import BottomSheet from "@/components/common/BottomSheet.vue";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import SwipeRow from "@/components/common/SwipeRow.vue";
import { ACTION_DURATION } from "@/lib/toast";
import { question, resizeWindow, thread } from "./fixtures";

const platform = vi.hoisted(() => ({ value: "ios" as "ios" | "android" | "desktop" }));
vi.mock("@/lib/platform", async (orig) => ({ ...(await orig<typeof import("@/lib/platform")>()), usePlatform: () => ({ platform: platform.value, shell: "browser" }) }));

const mounted: { unmount: () => void }[] = [];
function mountWith(c: Component, props: Record<string, unknown> = {}, qc = new QueryClient()) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  const w = mount(c, { props, global: { plugins: [router, ElementPlus, [VueQueryPlugin, { queryClient: qc }]] as never[] }, attachTo: document.body });
  mounted.push(w);
  return w;
}

function pointer(type: string, x: number, y = 0, pointerType = "touch") {
  const e = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 0 });
  Object.assign(e, { pointerId: 1, pointerType, isPrimary: true });
  return e;
}

const ok = (body: unknown = {}) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
type FetchSpy = MockInstance<typeof globalThis.fetch>;
const calls = (spy: FetchSpy) => spy.mock.calls.map((c) => `${(c[0] as Request).method} ${new URL((c[0] as Request).url).pathname}`);

let fetchSpy: FetchSpy;
beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, "offsetWidth", { configurable: true, get: () => 390 });
});
beforeEach(() => {
  platform.value = "ios";
  resizeWindow(390, 844);
  document.cookie = "agent_teams_csrf=tok";
  fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(async () => ok());
});
afterEach(() => {
  mounted.splice(0).forEach((w) => {
    try {
      w.unmount();
    } catch {
      /* already unmounted */
    }
  });
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("threadSwipe status → actions table", () => {
  it("maps active, review, waiting/failed, done and archived statuses without delete anywhere", () => {
    for (const status of ["running", "queued", "paused"] as ThreadStatus[]) {
      const acts = threadSwipeActions(thread(1, { status }));
      expect(threadSwipeKind(thread(1, { status }))).toBe("active");
      expect(acts.map((a) => a.key)).toEqual(["resolve", "archive", "pin"]);
      expect(acts.map((a) => a.label)).toEqual(["已解决", "归档", "置顶"]);
      expect(acts[0].fullSwipe).toBe(true);
    }

    const pinned = threadSwipeActions(thread(2, { status: "running", pinned_at: "2026-12-01T00:00:00Z" }));
    expect(pinned.find((a) => a.key === "pin")?.label).toBe("取消置顶");

    const review = threadSwipeActions(thread(3, { status: "review", pr_number: 8, pr_state: "open" }));
    expect(threadSwipeKind(thread(3, { status: "review", pr_state: "open" }))).toBe("review");
    expect(review.map((a) => a.key)).toEqual(["accept", "archive", "pin"]);
    expect(review[0].label).toBe("验收通过");
    expect(review[0].fullSwipe).toBe(false);

    // Accepting PR already in flight: no second accept button, still non-full-swipe.
    expect(threadSwipeKind(thread(3, { status: "review", pr_state: "accepting" }))).toBe("waiting");

    for (const t of [
      thread(4, { status: "waiting" }),
      thread(5, { status: "failed" }),
      thread(6, { status: "running", counts: { ...thread(6).counts, waiting: 1 } }),
      thread(7, { status: "running" }),
    ]) {
      const map = t.no === 7 ? new Map([[7, question("q1", { thread_no: 7 })]]) : undefined;
      const acts = threadSwipeActions(t, map);
      expect(acts.map((a) => a.key)).toEqual(["archive", "pin"]);
      expect(acts[0].fullSwipe).toBe(false);
    }

    const done = threadSwipeActions(thread(8, { status: "done" }));
    expect(done.map((a) => a.key)).toEqual(["archive", "reopen", "pin"]);
    expect(done.map((a) => a.label)).toEqual(["归档", "重新打开", "置顶"]);
    expect(done[0].fullSwipe).toBe(true);

    const archived = threadSwipeActions(thread(9, { status: "archived" }));
    expect(archived.map((a) => a.key)).toEqual(["unarchive"]);
    expect(archived.map((a) => a.label)).toEqual(["取消归档"]);
    expect(archived[0].fullSwipe).toBe(true);

    for (const spec of Object.values(SWIPE_BY_KIND)) {
      expect(spec.keys).not.toContain("delete");
      expect(spec.keys).not.toContain("more");
      expect(spec.keys.length).toBeLessThanOrEqual(3);
    }
    // Only the first (rightmost) action may run on a full swipe; actions carry no icon.
    for (const status of ["running", "review", "waiting", "done", "archived"] as ThreadStatus[]) {
      const acts = threadSwipeActions(thread(10, { status, pr_state: status === "review" ? "open" : null }));
      expect(acts.slice(1).every((a) => !a.fullSwipe)).toBe(true);
      expect(acts.every((a) => !("icon" in a))).toBe(true);
    }
  });
});

describe("SwipeRow gestures, edge avoidance, single-open-row and accessibility", () => {
  const actions = [
    { key: "resolve", label: "已解决", color: "#2E7D50", fullSwipe: true },
    { key: "archive", label: "归档", color: "#8E8E93" },
    { key: "pin", label: "置顶", color: "#C8622A" },
  ];

  it("locks direction at 8px, ignores left-edge touches (<= 20px), and resists right swipes when leading is empty", async () => {
    const w = mountWith(SwipeRow, { trailing: actions });
    const el = w.element as HTMLElement;

    // Left edge (x <= 20): reserved for iOS / Android back gesture.
    el.dispatchEvent(pointer("pointerdown", 18, 10));
    el.dispatchEvent(pointer("pointermove", 200, 10));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
    el.dispatchEvent(pointer("pointerup", 200, 10));

    // Sub-slop move (<= 8px): row stays put.
    el.dispatchEvent(pointer("pointerdown", 300, 10));
    el.dispatchEvent(pointer("pointermove", 293, 10));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");

    // Past 8px horizontally: row follows finger; dragging right resists at 15% and springs closed.
    el.dispatchEvent(pointer("pointermove", 200, 10));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("translateX(-100px)");
    el.dispatchEvent(pointer("pointermove", 400, 10));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("translateX(15px)");
    el.dispatchEvent(pointer("pointerup", 400, 10));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
  });

  it("keeps only one row open at a time and closes the open row when the list scrolls", async () => {
    const scroller = document.createElement("div");
    document.body.append(scroller);
    const Host = {
      render: () =>
        h("div", [
          h(SwipeRow, { trailing: actions, "data-r": "1" }, () => h("span", "one")),
          h(SwipeRow, { trailing: actions, "data-r": "2" }, () => h("span", "two")),
        ]),
    };
    const w = mount(Host, { attachTo: scroller });
    mounted.push(w);
    const [r1, r2] = w.findAll(".at-swipe");

    // Open row 1.
    r1.element.dispatchEvent(pointer("pointerdown", 350));
    r1.element.dispatchEvent(pointer("pointermove", 200));
    r1.element.dispatchEvent(pointer("pointerup", 200));
    await flushPromises();
    expect(r1.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("translateX(-228px)");

    // Starting a swipe on row 2 closes row 1 immediately.
    r2.element.dispatchEvent(pointer("pointerdown", 350));
    r2.element.dispatchEvent(pointer("pointermove", 200));
    r2.element.dispatchEvent(pointer("pointerup", 200));
    await flushPromises();
    expect(r1.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
    expect(r2.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("translateX(-228px)");

    // Scrolling the ancestor list closes row 2.
    scroller.dispatchEvent(new Event("scroll"));
    await flushPromises();
    expect(r2.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
  });

  it("does not trigger BottomSheet pull-to-close while horizontally swiping a row", async () => {
    const open = ref(true);
    const w = mount(
      {
        setup: () => () =>
          h(
            BottomSheet,
            { open: open.value, "onUpdate:open": (v: boolean) => (open.value = v), title: "讨论串" },
            { default: () => h(SwipeRow, { trailing: actions }, () => h("div", { class: "row-body" }, "row")) },
          ),
      },
      { attachTo: document.body, global: { plugins: [ElementPlus] } },
    );
    mounted.push(w);
    await flushPromises();
    const swipeEl = document.querySelector<HTMLElement>(".at-swipe")!;
    const sheetEl = document.querySelector<HTMLElement>(".at-sheet")!;

    // Horizontal swipe begins, then finger arcs downward during the swipe.
    swipeEl.dispatchEvent(pointer("pointerdown", 340, 200));
    const tStart = new Event("touchstart", { bubbles: true, cancelable: true });
    Object.assign(tStart, { touches: [{ clientX: 340, clientY: 200 }] });
    swipeEl.dispatchEvent(tStart);

    swipeEl.dispatchEvent(pointer("pointermove", 260, 205));
    const tMove1 = new Event("touchmove", { bubbles: true, cancelable: true });
    Object.assign(tMove1, { touches: [{ clientX: 260, clientY: 205 }] });
    swipeEl.dispatchEvent(tMove1);

    const tMove2 = new Event("touchmove", { bubbles: true, cancelable: true });
    Object.assign(tMove2, { touches: [{ clientX: 240, clientY: 360 }] });
    swipeEl.dispatchEvent(tMove2);

    expect(sheetEl.classList.contains("is-dragging")).toBe(false);
    expect(open.value).toBe(true);
  });

  it("sets aria-label on every swipe action button and hides closed actions from screen readers", async () => {
    const w = mountWith(SwipeRow, { trailing: actions });
    const acts = w.findAll(".at-swipe-acts")[1];
    expect(acts.attributes("aria-hidden")).toBe("true");
    expect(acts.findAll("button").map((b) => b.attributes("aria-label"))).toEqual(["已解决", "归档", "置顶"]);
  });
});

describe("ThreadList swipe actions, full-swipe 5s undo, review confirm and on-screen order", () => {
  it("uses a 5-second undo window for action toasts", () => {
    expect(ACTION_DURATION).toBe(5000);
  });

  it("full-swiping an active thread resolves it immediately and 撤销 reopens it", async () => {
    const w = mountWith(ThreadList, { threads: [thread(40, { id: "th_40", status: "running" })], menus: true });
    const swipe = w.get(".at-swipe");
    swipe.element.dispatchEvent(pointer("pointerdown", 360));
    swipe.element.dispatchEvent(pointer("pointermove", 280));
    swipe.element.dispatchEvent(pointer("pointermove", 80));
    await flushPromises();
    expect(swipe.classes()).toContain("is-armed");
    swipe.element.dispatchEvent(pointer("pointerup", 80));
    await new Promise((r) => setTimeout(r, 250));
    await flushPromises();

    expect(calls(fetchSpy)).toEqual(["POST /api/threads/th_40/complete"]);
    await vi.waitFor(() => expect(document.body.querySelector(".el-message")?.textContent).toContain("#40 已标记为已解决"));
    document.body.querySelector<HTMLButtonElement>(".el-message [data-toast-action]")!.click();
    await flushPromises();
    expect(calls(fetchSpy)).toEqual(["POST /api/threads/th_40/complete", "POST /api/threads/th_40/reopen"]);
  });

  it("does not allow full-swipe on review or waiting threads; tapping 验收通过 asks confirmation first", async () => {
    const w = mountWith(ThreadList, {
      threads: [
        thread(51, { id: "th_51", status: "review", pr_number: 88, pr_state: "open" }),
        thread(52, { id: "th_52", status: "waiting" }),
      ],
      menus: true,
    });
    // Equal updated_at sorts higher thread no (#52) before #51.
    const [waitingSwipe, reviewSwipe] = w.findAll(".at-swipe");

    // Full-swiping waiting row settles open at -152px (2 * 76px) and runs nothing.
    waitingSwipe.element.dispatchEvent(pointer("pointerdown", 360));
    waitingSwipe.element.dispatchEvent(pointer("pointermove", 40));
    await flushPromises();
    expect(waitingSwipe.classes()).not.toContain("is-armed");
    waitingSwipe.element.dispatchEvent(pointer("pointerup", 40));
    await new Promise((r) => setTimeout(r, 250));
    expect(waitingSwipe.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("translateX(-152px)");
    expect(fetchSpy).not.toHaveBeenCalled();

    // Full-swiping review row settles open at -228px (3 * 76px) and runs nothing (and closes waitingSwipe).
    reviewSwipe.element.dispatchEvent(pointer("pointerdown", 360));
    reviewSwipe.element.dispatchEvent(pointer("pointermove", 40));
    await flushPromises();
    expect(waitingSwipe.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
    expect(reviewSwipe.classes()).not.toContain("is-armed");
    reviewSwipe.element.dispatchEvent(pointer("pointerup", 40));
    await flushPromises();
    expect(reviewSwipe.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("translateX(-228px)");
    expect(fetchSpy).not.toHaveBeenCalled();

    // Tapping 验收通过 opens ConfirmAction instead of calling /accept right away.
    const acceptBtn = reviewSwipe.findAll(".at-swipe-acts.is-trailing button")[0];
    expect(acceptBtn.attributes("aria-label")).toBe("验收通过");
    await acceptBtn.trigger("click");
    await flushPromises();
    expect(fetchSpy).not.toHaveBeenCalled();

    const confirmBtn = [...document.body.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("验收通过并合并"))!;
    expect(confirmBtn).toBeDefined();
    confirmBtn.click();
    await flushPromises();
    expect(calls(fetchSpy)).toEqual(["POST /api/threads/th_51/accept"]);
  });

  it("full-swiping archived unarchives with 撤销, and pin action toggles pin with 撤销", async () => {
    const w = mountWith(ThreadList, {
      threads: [
        thread(30, { id: "th_30", status: "done" }),
        thread(31, { id: "th_31", status: "archived" }),
      ],
      folded: { archived: false },
      menus: true,
    });
    const [doneSwipe, archivedSwipe] = w.findAll(".at-swipe");

    // Full-swipe archived -> unarchive, then 撤销 -> archive.
    archivedSwipe.element.dispatchEvent(pointer("pointerdown", 360));
    archivedSwipe.element.dispatchEvent(pointer("pointermove", 60));
    archivedSwipe.element.dispatchEvent(pointer("pointerup", 60));
    await new Promise((r) => setTimeout(r, 250));
    await flushPromises();
    expect(calls(fetchSpy)).toEqual(["POST /api/threads/th_31/unarchive"]);
    await vi.waitFor(() => expect(document.body.querySelector(".el-message")?.textContent).toContain("#31 已取消归档"));
    document.body.querySelector<HTMLButtonElement>(".el-message [data-toast-action]")!.click();
    await flushPromises();
    expect(calls(fetchSpy)).toEqual(["POST /api/threads/th_31/unarchive", "POST /api/threads/th_31/archive"]);

    // Pin button on done thread -> PATCH pinned: true, then 撤销 -> PATCH pinned: false.
    fetchSpy.mockClear();
    document.body.querySelectorAll(".el-message").forEach((el) => el.remove());
    doneSwipe.element.dispatchEvent(pointer("pointerdown", 360));
    doneSwipe.element.dispatchEvent(pointer("pointermove", 180));
    doneSwipe.element.dispatchEvent(pointer("pointerup", 180));
    await flushPromises();
    const pinBtn = doneSwipe.findAll(".at-swipe-acts.is-trailing button").find((b) => b.attributes("aria-label") === "置顶")!;
    await pinBtn.trigger("click");
    await flushPromises();
    expect(calls(fetchSpy)).toEqual(["PATCH /api/threads/th_30"]);
    expect(await (fetchSpy.mock.calls[0][0] as Request).json()).toEqual({ pinned: true });
    await vi.waitFor(() => expect(document.body.querySelector(".el-message")?.textContent).toContain("#30 已置顶"));
    document.body.querySelector<HTMLButtonElement>(".el-message [data-toast-action]")!.click();
    await flushPromises();
    expect(calls(fetchSpy)).toEqual(["PATCH /api/threads/th_30", "PATCH /api/threads/th_30"]);
    expect(await (fetchSpy.mock.calls[1][0] as Request).json()).toEqual({ pinned: false });
  });

  it("lays buttons out left to right with the main action rightmost, text only, at 76px each", async () => {
    const w = mountWith(ThreadList, {
      threads: [thread(10, { id: "th_10", status: "done" }), thread(11, { id: "th_11", status: "running" })],
      menus: true,
      folded: {},
    });
    // The row's own ⋯ menu stays (VoiceOver still reaches it).
    expect(w.find("[data-row] button[aria-label='讨论串 #10 的操作']").exists()).toBe(true);
    const onScreen = (no: number) => {
      const swipe = w.findAll(".at-swipe").find((s) => s.text().includes(`#${no}`) || s.find(`[href*='/${no}']`).exists())!;
      const acts = swipe.get(".at-swipe-acts.is-trailing");
      const buttons = acts.findAll("button");
      for (const b of buttons) {
        expect(b.find("svg").exists()).toBe(false);
        expect((b.element as HTMLElement).style.width).toBe("76px");
      }
      return buttons.map((b) => b.text()).reverse();
    };
    expect(onScreen(11)).toEqual(["置顶", "归档", "已解决"]);
    expect(onScreen(10)).toEqual(["置顶", "重新打开", "归档"]);
    expect(w.text()).not.toContain("更多");
    // The trailing side is laid out right to left: the first key sits at the right edge, and the buttons fill the row's height.
    const css = readFileSync(resolve(__dirname, "../components/common/SwipeRow.vue"), "utf8");
    expect(css).toContain(".at-swipe-acts.is-trailing { right: 0; flex-direction: row-reverse; }");
    expect(css).toMatch(/\.at-swipe-acts \{ position: absolute; inset-block: 0;/);
    expect(css).toMatch(/\.at-swipe-acts button \{[^}]*align-items: center;[^}]*height: 100%;/);
  });
});

describe("ProjectList left-only swipe", () => {
  const proj = (id: string, extra: Partial<ProjectView> = {}) =>
    ({ id, name: id, description: "", repos: [], kind: "project", pinned: false, archived: false, waiting: 0, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z", ...extra }) as ProjectView;

  it("shows [置顶, 归档] on screen (归档 rightmost, full swipe), no 更多, no right swipe; full swipe archives with 撤销", async () => {
    const w = mountWith(ProjectList, { projects: [proj("demo")] });
    await flushPromises();
    const swipe = w.getComponent(SwipeRow);
    expect(swipe.props("leading")).toEqual([]);
    const trailing = swipe.props("trailing") ?? [];
    expect(trailing.map((a) => a.key)).toEqual(["archive", "pin"]);
    expect(trailing.map((a) => a.fullSwipe)).toEqual([true, undefined]);
    expect(trailing.every((a) => !("icon" in a))).toBe(true);

    swipe.vm.$emit("action", "archive");
    await flushPromises();
    expect(calls(fetchSpy).filter((c) => c.startsWith("PATCH"))).toEqual(["PATCH /api/projects/demo"]);
    await vi.waitFor(() => expect(document.body.querySelector(".el-message [data-toast-action]")).not.toBeNull());
  });
});

describe("delete confirmation on deliverables and schedules", () => {
  it("ItemMenu asks for confirmation before deleting a deliverable", async () => {
    const item = { id: "dl_1", project_id: "p1", thread_no: 1, kind: "doc", title: "架构说明", url: "", detail: {}, published_by: "dev", created_at: "", updated_at: "" } as DeliverableView;
    const w = mountWith(ItemMenu, { pid: "p1", item });
    w.findComponent(DropdownMenu).vm.$emit("command", "delete");
    await flushPromises();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain("删除交付物「架构说明」？");

    const confirmBtn = [...document.body.querySelectorAll<HTMLButtonElement>(".at-asheet button, .at-msheet-row, .el-dialog button")].find(
      (b) => b.textContent?.trim() === "删除",
    )!;
    confirmBtn.click();
    await flushPromises();
    expect(calls(fetchSpy)).toEqual(["DELETE /api/deliverables/dl_1"]);
  });

  it("ScheduleRow asks for confirmation before deleting a schedule", async () => {
    const item = {
      id: "sc_9",
      project_id: "p1",
      name: "每日巡检",
      kind: "cron",
      cron: "0 9 * * *",
      timezone: "Asia/Shanghai",
      target_tier: "coordinator",
      message: "检查服务",
      enabled: true,
      status: "active",
      created_by: "user",
      run_count: 0,
      created_at: "2026-12-01T00:00:00Z",
    } as unknown as ScheduleView;
    const w = mountWith(ScheduleRow, { pid: "p1", item });
    await w.get("button[aria-label=删除]").trigger("click");
    await flushPromises();
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(document.body.textContent).toContain("删除定时任务「每日巡检」？");

    const confirmBtn = [...document.body.querySelectorAll<HTMLButtonElement>(".at-asheet button, .at-msheet-row, .el-dialog button")].find(
      (b) => b.textContent?.trim() === "删除",
    )!;
    confirmBtn.click();
    await flushPromises();
    expect(calls(fetchSpy)).toEqual(["DELETE /api/schedules/sc_9"]);
  });
});
