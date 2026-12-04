// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { h, ref } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import type { ProjectView } from "@/api/views";
import ProjectList from "@/components/app/projects/ProjectList.vue";
import GroupedList from "@/components/common/GroupedList.vue";
import ListRow from "@/components/common/ListRow.vue";
import PullToRefresh from "@/components/common/PullToRefresh.vue";
import SwipeRow from "@/components/common/SwipeRow.vue";
import { useDragSort } from "@/lib/dragSort";

const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
const plugins = () => [router, ElementPlus, [VueQueryPlugin, { queryClient: new QueryClient() }] as never];

beforeAll(() => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "content-type": "application/json" } })));
  Object.defineProperty(HTMLElement.prototype, "offsetWidth", { configurable: true, get: () => 400 });
});
afterEach(() => {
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
    expect(w.findAll(".at-glist-head").map((x) => x.text())).toEqual(["已置顶", "其他项目", "普通会话"]);
    const rows = w.findAll("[data-testid=project-row]");
    expect(rows.map((r) => r.get(".at-row-title").text())).toEqual(["web", "api", "old", "fix"]);
    expect(rows[1].text()).toContain("2");
    expect(rows[2].classes()).toContain("is-dim");
    await w.get("input[type=search]").setValue("ap");
    expect(w.findAll("[data-testid=project-row]").map((r) => r.get(".at-row-title").text())).toEqual(["api"]);
  });
});
