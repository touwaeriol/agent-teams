// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { h, nextTick, ref } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import type { ProjectView, WaitingItem } from "@/api/views";
import InboxList from "@/components/app/inbox/InboxList.vue";
import ProjectList from "@/components/app/projects/ProjectList.vue";
import GroupedList from "@/components/common/GroupedList.vue";
import ListRow from "@/components/common/ListRow.vue";
import PullToRefresh from "@/components/common/PullToRefresh.vue";
import SwipeRow from "@/components/common/SwipeRow.vue";
import { useDragSort } from "@/lib/dragSort";
import { PHONE_RECENT_THREADS, recentPreview } from "@/pages/projects";
import { thread } from "./fixtures";

// The platform each test runs as (usePlatform is read once per component).
const platform = vi.hoisted(() => ({ value: "ios" as "ios" | "android" | "desktop" }));
vi.mock("@/lib/platform", async (orig) => ({ ...(await orig<typeof import("@/lib/platform")>()), usePlatform: () => ({ platform: platform.value, shell: "browser" }) }));

const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
const plugins = () => [router, ElementPlus, [VueQueryPlugin, { queryClient: new QueryClient() }] as never];

beforeAll(() => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "content-type": "application/json" } })));
  Object.defineProperty(HTMLElement.prototype, "offsetWidth", { configurable: true, get: () => 400 });
});
afterEach(() => {
  platform.value = "ios";
  vi.useRealTimers();
  document.body.innerHTML = "";
});

/** jsdom has no PointerEvent: a MouseEvent of that name with the fields the code reads. */
function pointer(type: string, x: number, y = 0, pointerType = "touch") {
  const e = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 0 });
  Object.assign(e, { pointerId: 1, pointerType, isPrimary: true });
  return e;
}
function touch(type: string, y: number) {
  const e = new Event(type, { bubbles: true, cancelable: true });
  Object.assign(e, { touches: type === "touchend" ? [] : [{ clientX: 0, clientY: y }] });
  return e;
}

describe("GroupedList / ListRow", () => {
  it("draws a header, rows with title, subtitle, value and the iOS › on links", async () => {
    const w = mount(
      { render: () => h(GroupedList, { header: "偏好", footer: "说明" }, () => [h(ListRow, { to: "/me/a", title: "外观", subtitle: "跟随系统", value: "浅色" }), h(ListRow, { title: "退出", danger: true, center: true })]) },
      { global: { plugins: plugins() } },
    );
    await flushPromises();
    expect(w.get(".at-glist-head").text()).toBe("偏好");
    expect(w.get(".at-glist-foot").text()).toBe("说明");
    const [link, button] = w.findAll(".at-row");
    expect(link.element.tagName).toBe("A");
    expect(link.text()).toContain("外观");
    expect(link.get(".at-row-value").text()).toBe("浅色");
    expect(link.find(".at-row-chev").exists()).toBe(true);
    expect(button.element.tagName).toBe("BUTTON");
    expect(button.classes()).toEqual(expect.arrayContaining(["is-danger", "is-center"]));
    expect(button.find(".at-row-chev").exists()).toBe(false);
  });
});

describe("GroupedList separators", () => {
  it("draw above every row after another, also when rows are wrapped (SwipeRow in a drag group)", () => {
    const css = readFileSync(resolve(__dirname, "../components/common/GroupedList.vue"), "utf8");
    expect(css).toContain(".at-glist-body .at-row + .at-row .at-row-body::before");
    expect(css).toContain(".at-glist-body .at-swipe + .at-swipe .at-row-body::before");
    expect(css).not.toContain("> * + *");
  });
  it("adds no safe area of its own (the shell and the sheet body already do), so it lines up with the title and search", () => {
    const css = readFileSync(resolve(__dirname, "../components/common/GroupedList.vue"), "utf8");
    expect(css).not.toMatch(/--safe-(left|right)/);
  });
  it("gives the moving Android row a solid background, so the actions underneath do not show through its text", () => {
    const css = readFileSync(resolve(__dirname, "../components/common/SwipeRow.vue"), "utf8");
    expect(css).toContain('[data-platform="android"] .at-swipe-row { background: hsl(var(--background)); }');
  });
});

describe("SwipeRow", () => {
  const actions = [
    { key: "archive", label: "归档", color: "#888" },
    { key: "pin", label: "置顶", color: "#c62" },
  ];
  it("a full left swipe runs the first trailing action", async () => {
    const w = mount(SwipeRow, { props: { trailing: actions }, slots: { default: "<button>row</button>" }, attachTo: document.body });
    const el = w.element as HTMLElement;
    el.dispatchEvent(pointer("pointerdown", 380));
    el.dispatchEvent(pointer("pointermove", 300));
    el.dispatchEvent(pointer("pointermove", 100));
    await flushPromises();
    expect(w.classes()).toContain("is-armed");
    el.dispatchEvent(pointer("pointerup", 100));
    await new Promise((r) => setTimeout(r, 260));
    expect(w.emitted("action")).toEqual([["archive"]]);
  });
  it("a short swipe opens the buttons; a tap on one runs it, a tap on the row only closes it", async () => {
    const w = mount(SwipeRow, { props: { trailing: actions }, slots: { default: "<button class='row'>row</button>" }, attachTo: document.body });
    const el = w.element as HTMLElement;
    el.dispatchEvent(pointer("pointerdown", 380));
    el.dispatchEvent(pointer("pointermove", 290));
    el.dispatchEvent(pointer("pointerup", 290));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("translateX(-152px)");
    await w.get(".row").trigger("click");
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
    expect(w.emitted("action")).toBeUndefined();
    el.dispatchEvent(pointer("pointerdown", 380));
    el.dispatchEvent(pointer("pointermove", 290));
    el.dispatchEvent(pointer("pointerup", 290));
    await flushPromises();
    await w.findAll(".at-swipe-acts button")[1].trigger("click");
    expect(w.emitted("action")).toEqual([["pin"]]);
  });
  it("an open row closes on a press anywhere else (the search field, blank space)", async () => {
    const search = document.createElement("input");
    document.body.append(search);
    const w = mount(SwipeRow, { props: { trailing: actions }, slots: { default: "<span>row</span>" }, attachTo: document.body });
    const el = w.element as HTMLElement;
    el.dispatchEvent(pointer("pointerdown", 380));
    el.dispatchEvent(pointer("pointermove", 290));
    el.dispatchEvent(pointer("pointerup", 290));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("translateX(-152px)");
    search.dispatchEvent(pointer("pointerdown", 10));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
  });
  it("disabled mid-swipe (a row drag began) puts the row back and runs nothing", async () => {
    const w = mount(SwipeRow, { props: { trailing: actions }, slots: { default: "<span>row</span>" }, attachTo: document.body });
    const el = w.element as HTMLElement;
    el.dispatchEvent(pointer("pointerdown", 380));
    el.dispatchEvent(pointer("pointermove", 300));
    await w.setProps({ disabled: true });
    el.dispatchEvent(pointer("pointermove", 100));
    el.dispatchEvent(pointer("pointerup", 100));
    await new Promise((r) => setTimeout(r, 260));
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
    expect(w.emitted("action")).toBeUndefined();
  });
  it("ignores the mouse and vertical moves (scrolling)", async () => {
    const w = mount(SwipeRow, { props: { trailing: actions }, slots: { default: "<span>row</span>" } });
    const el = w.element as HTMLElement;
    el.dispatchEvent(pointer("pointerdown", 380, 0, "mouse"));
    el.dispatchEvent(pointer("pointermove", 100, 0, "mouse"));
    el.dispatchEvent(pointer("pointerdown", 380, 0));
    el.dispatchEvent(pointer("pointermove", 376, 60));
    el.dispatchEvent(pointer("pointermove", 200, 60));
    await flushPromises();
    expect(w.get<HTMLElement>(".at-swipe-row").element.style.transform).toBe("");
  });
});

describe("PullToRefresh", () => {
  it("refreshes after a pull past 60 px, not after a short one", async () => {
    const refresh = vi.fn(async () => {});
    const w = mount(PullToRefresh, { props: { refresh }, slots: { default: "<p>list</p>" }, attachTo: document.body });
    const el = w.element as HTMLElement;
    el.dispatchEvent(touch("touchstart", 0));
    el.dispatchEvent(touch("touchmove", 80));
    el.dispatchEvent(touch("touchend", 80));
    await flushPromises();
    expect(refresh).not.toHaveBeenCalled();
    el.dispatchEvent(touch("touchstart", 0));
    const move = touch("touchmove", 160);
    el.dispatchEvent(move);
    expect(move.defaultPrevented).toBe(true);
    await flushPromises();
    expect(w.classes()).toContain("is-armed");
    el.dispatchEvent(touch("touchend", 160));
    await flushPromises();
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(w.classes()).toContain("is-busy");
  });
});

describe("PullToRefresh while a row is dragged", () => {
  it("disabled mid-pull lets go without refreshing", async () => {
    const refresh = vi.fn(async () => {});
    const w = mount(PullToRefresh, { props: { refresh }, slots: { default: "<p>list</p>" }, attachTo: document.body });
    const el = w.element as HTMLElement;
    el.dispatchEvent(touch("touchstart", 0));
    el.dispatchEvent(touch("touchmove", 100));
    await w.setProps({ disabled: true });
    el.dispatchEvent(touch("touchmove", 200));
    el.dispatchEvent(touch("touchend", 200));
    await flushPromises();
    expect(refresh).not.toHaveBeenCalled();
    expect(w.classes()).not.toContain("is-pulling");
  });
});

describe("dragSort", () => {
  it("a touch long press released in place opens the menu, a tap does nothing", async () => {
    vi.useFakeTimers();
    const held: string[] = [];
    const dropped: string[][] = [];
    let sorter!: ReturnType<typeof useDragSort>;
    mount({ setup: () => ((sorter = useDragSort({ enabled: () => true, onDrop: (_g, ids) => dropped.push(ids), onHold: (_g, id) => held.push(id) })), () => null) });
    const group = document.createElement("div");
    group.dataset.dragGroup = "g";
    const row = document.createElement("a");
    group.append(row);
    document.body.append(group);
    const press = () => {
      const e = pointer("pointerdown", 10, 10);
      Object.defineProperty(e, "currentTarget", { value: row });
      sorter.press(e as PointerEvent, "g", "a", ["a", "b"]);
    };
    press();
    vi.advanceTimersByTime(450);
    window.dispatchEvent(pointer("pointerup", 10, 10));
    expect(held).toEqual(["a"]);
    press();
    window.dispatchEvent(pointer("pointerup", 10, 10)); // a tap: neither
    expect(held).toEqual(["a"]);
    expect(dropped).toEqual([]);
  });
});

describe("ProjectList", () => {
  const p = (id: string, extra: Partial<ProjectView> = {}) =>
    ({ id, name: id, description: "", repos: [], kind: "project", pinned: false, archived: false, waiting: 0, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z", ...extra }) as ProjectView;
  it("groups pinned, projects and sessions, shows the waiting count, filters by the search", async () => {
    const list = ref([p("web", { pinned: true }), p("api", { waiting: 2 }), p("old", { archived: true }), p("fix", { kind: "session" })]);
    const w = mount({ render: () => h(ProjectList, { projects: list.value }) }, { global: { plugins: plugins() }, attachTo: document.body });
    await flushPromises();
    expect(w.findAll(".at-glist-head").map((x) => x.text())).toEqual(["已置顶", "会话", "其他项目"]);
    const rows = w.findAll("[data-testid=project-row]");
    expect(rows.map((r) => r.get(".at-row-title").text())).toEqual(["web", "fix", "api", "old"]);
    expect(rows[2].text()).toContain("2");
    expect(rows[3].classes()).toContain("is-dim");
    await w.get("input[type=search]").setValue("ap");
    expect(w.findAll("[data-testid=project-row]").map((r) => r.get(".at-row-title").text())).toEqual(["api"]);
  });

  it("long press opens the menu, and picking an item does it (项目设置)", async () => {
    vi.useFakeTimers();
    const w = mount({ render: () => h(ProjectList, { projects: [p("web")] }) }, { global: { plugins: plugins() }, attachTo: document.body });
    await flushPromises();
    w.get("[data-testid=project-row]").element.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, button: 0, pointerType: "touch", pointerId: 1, clientX: 5, clientY: 5 }));
    vi.advanceTimersByTime(1000);
    window.dispatchEvent(new PointerEvent("pointerup", { bubbles: true, pointerType: "touch", pointerId: 1, clientX: 5, clientY: 5 }));
    await flushPromises();
    const item = [...document.querySelectorAll<HTMLButtonElement>(".at-asheet button")].find((b) => b.textContent === "项目设置")!;
    item.click();
    vi.useRealTimers();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects/web/settings");
  });

  it("opens a project at its home and shows how far its milestones are; a session shows neither", async () => {
    const milestones = { state: "ready" as const, total: 3, done: 1, current: "能记一笔" };
    const w = mount({ render: () => h(ProjectList, { projects: [p("api", { milestones }), p("fix", { kind: "session" })] }) }, { global: { plugins: plugins() }, attachTo: document.body });
    await flushPromises();
    const [fix, api] = w.findAll("[data-testid=project-row]");
    expect(api.attributes("href") ?? api.get("a").attributes("href")).toBe("/projects/api/overview");
    expect(api.text()).toContain("里程碑 1/3 · 能记一笔");
    expect(fix.text()).not.toContain("里程碑");
  });

  it("puts the projects first, then three recent threads and 查看全部, which shows the rest in place (#116)", async () => {
    const qc = new QueryClient();
    qc.setQueryData(["p", "web", "threads"], [1, 2, 3, 4, 5].map((no) => thread(no, { project_id: "web", updated_at: `2026-11-1${no}T00:00:00Z` })));
    const w = mount({ render: () => h(ProjectList, { projects: [p("web")] }) }, { global: { plugins: [router, ElementPlus, [VueQueryPlugin, { queryClient: qc }] as never] }, attachTo: document.body });
    await flushPromises();
    expect(w.findAll(".at-glist-head").map((x) => x.text())).toEqual(["其他项目", "最近任务"]);
    const titles = () => w.findAll("[data-testid=recent-threads] a .at-row-title").map((x) => x.text());
    expect(titles()).toEqual(["#5 T5", "#4 T4", "#3 T3"]);
    await w.get("[data-testid=recent-threads-more]").trigger("click");
    expect(titles()).toHaveLength(5);
    expect(w.find("[data-testid=recent-threads-more]").exists()).toBe(false);
  });
});

describe("recentPreview", () => {
  const items = [1, 2, 3, 4, 5];
  it("shows the first three and counts the rest", () => expect(recentPreview(items, false)).toEqual({ shown: [1, 2, 3], hidden: 2 }));
  it("shows everything when expanded, when searching, or when there are few", () => {
    expect(recentPreview(items, true)).toEqual({ shown: items, hidden: 0 });
    expect(recentPreview(items, false, " 3 ")).toEqual({ shown: items, hidden: 0 });
    expect(recentPreview(items, false, "  ").hidden).toBe(2);
    expect(recentPreview(items.slice(0, PHONE_RECENT_THREADS), false).hidden).toBe(0);
  });
});

describe("ProjectList on Android", () => {
  it("with no projects shows the empty state pointing at the FAB, and the FAB", async () => {
    platform.value = "android";
    const w = mount({ render: () => h(ProjectList, { projects: [] }) }, { global: { plugins: plugins() }, attachTo: document.body });
    await flushPromises();
    expect(w.get("[data-testid=projects-empty]").text()).toContain("右下角");
    expect(w.find("[data-new-menu]").exists()).toBe(true);
  });
  it("keeps the FAB above the rows (their badges and links) while its empty box lets taps through", async () => {
    platform.value = "android";
    const w = mount({ render: () => h(ProjectList, { projects: [] }) }, { global: { plugins: plugins() }, attachTo: document.body });
    await flushPromises();
    const box = w.get("[data-new-menu]").element.closest(".sticky")!;
    expect(box.classList).toContain("z-10");
    expect(box.classList).toContain("pointer-events-none");
    const css = readFileSync(resolve(__dirname, "../components/app/projects/ProjectList.vue"), "utf8");
    expect(css).toMatch(/\.at-fab \{[^}]*pointer-events: auto/);
  });
  it("on iOS the empty state points at the + (the FAB is Android only)", async () => {
    const w = mount({ render: () => h(ProjectList, { projects: [] }) }, { global: { plugins: plugins() }, attachTo: document.body });
    await flushPromises();
    expect(w.get("[data-testid=projects-empty]").text()).toContain("右上角");
    expect(w.find("[data-new-menu]").exists()).toBe(false);
  });
});

describe("InboxList", () => {
  const items: WaitingItem[] = [
    {
      id: "q:a",
      kind: "approval",
      project_id: "p1",
      project_name: "agent team",
      thread_no: 12,
      thread_title: "权限",
      conversation_id: "c1",
      question_id: "a",
      title: "问题 a",
      detail: "请求权限",
      url: "/projects/p1/threads/12?card=a",
      at: "2026-12-04T07:00:00Z",
    },
    {
      id: "r:t",
      kind: "acceptance",
      project_id: "p1",
      project_name: "agent team",
      thread_no: 13,
      thread_title: "验收我",
      conversation_id: "t13",
      question_id: null,
      title: "验收我",
      detail: "等你验收",
      url: "/projects/p1/threads/13?card=review",
      at: "2026-12-04T06:00:00Z",
    },
    {
      id: "s:15",
      kind: "stalled",
      project_id: "p1",
      project_name: "agent team",
      thread_no: 15,
      thread_title: "卡住任务",
      conversation_id: "t15",
      question_id: null,
      title: "任务停住",
      detail: "组长停下了",
      url: "/projects/p1/threads/15",
      at: "2026-12-04T05:00:00Z",
    },
  ];
  const mountList = (list: WaitingItem[]) =>
    mount(
      { render: () => h(InboxList, { items: list, loading: false, refresh: async () => {} }) },
      {
        global: {
          plugins: plugins(),
          stubs: { WaitingItemBody: { props: ["item"], template: "<div data-card>{{ item.title }}</div>" } },
        },
        attachTo: document.body,
      },
    );

  it("opens inline items (question/approval/acceptance) in a sheet and navigates directly for non-inline items", async () => {
    const w = mountList(items);
    await flushPromises();
    const rows = w.findAll("[data-testid=inbox-row]");
    expect(rows.map((r) => r.get(".at-row-title").text())).toEqual(["问题 a", "验收我", "任务停住"]);
    expect(rows[0].text()).toContain("审批 · agent team · #12");
    expect(rows[1].text()).toContain("等你验收 · agent team · #13");
    await rows[0].trigger("click");
    await flushPromises();
    expect(document.querySelector("[data-card]")?.textContent).toBe("问题 a");
    await rows[1].trigger("click");
    await flushPromises();
    expect(document.querySelector("[data-card]")?.textContent).toBe("验收我");
    await rows[2].trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects/p1/threads/15");
    w.unmount();
  });
  it("says so when nothing waits", async () => {
    const w = mountList([]);
    await nextTick();
    expect(w.text()).toContain("都处理完了");
    w.unmount();
  });
});
