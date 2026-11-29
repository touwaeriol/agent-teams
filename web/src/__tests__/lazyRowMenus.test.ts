// @vitest-environment jsdom
// The thread list's ⋯ menus cost nothing until used (#75): each row shows a plain stand-in button,
// the real tooltip + dropdown replace it on first hover / focus / click, and a menu's items exist
// only while it is open. Every row is still rendered, folding and search work as before.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import ThreadList from "@/components/app/ThreadList.vue";
import { NO_FILTER } from "@/lib/threadList";
import { thread } from "./fixtures";

function mountList(props: Record<string, unknown> = {}) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  const threads = [
    ...Array.from({ length: 20 }, (_, i) => thread(100 - i, { status: "running" })),
    ...Array.from({ length: 40 }, (_, i) => thread(70 - i, { status: "done" })),
  ];
  return mount(ThreadList, {
    props: { threads, menus: true, folded: {}, ...props },
    global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], router] as never[] },
    attachTo: document.body,
  });
}
const menuButtons = () => document.body.querySelectorAll("[data-row] button[aria-label^='讨论串']");
const items = () => document.body.querySelectorAll(".el-dropdown-menu__item");
/** jsdom has no PointerEvent: a plain event carrying pointerType. */
const pointer = (type: string, pointerType: string) => Object.assign(new Event(type, { bubbles: type !== "pointerenter" }), { pointerType });
const dropdowns = () => document.body.querySelectorAll("[data-row] .el-dropdown");

afterEach(() => {
  document.body.innerHTML = "";
});

describe("lazy row menus", () => {
  it("renders every row with a menu button but no dropdown (nor its tooltip), menu items or confirm dialogs", () => {
    const w = mountList();
    expect(w.findAll("[data-row]")).toHaveLength(60);
    expect(menuButtons()).toHaveLength(60);
    expect(dropdowns()).toHaveLength(0);
    expect(items()).toHaveLength(0);
    expect(w.findAllComponents({ name: "ConfirmAction" })).toHaveLength(0);
  });

  it("hovering a row's button swaps in the real menu for that row only", async () => {
    mountList();
    menuButtons()[3].parentElement!.dispatchEvent(pointer("pointerenter", "mouse"));
    await nextTick();
    expect(dropdowns()).toHaveLength(1);
    expect(menuButtons()).toHaveLength(60);
    expect(items()).toHaveLength(0);
  });

  it("focus moves to the real button; a click without hover opens the menu", async () => {
    mountList();
    (menuButtons()[0] as HTMLElement).focus();
    await nextTick();
    await nextTick();
    expect(document.activeElement?.getAttribute("aria-label")).toBe("讨论串 #100 的操作");
    expect(document.activeElement?.closest(".el-dropdown")).not.toBeNull();

    (menuButtons()[25] as HTMLElement).click();
    await vi.waitFor(() => expect(items().length).toBeGreaterThan(0));
    expect([...items()].some((e) => e.textContent?.includes("复制链接"))).toBe(true);
  });

  it("a tap opens the menu on the first try: touch never swaps early, the tap's click swaps and opens", async () => {
    mountList();
    const stand = menuButtons()[7] as HTMLElement;
    stand.parentElement!.dispatchEvent(pointer("pointerenter", "touch"));
    stand.dispatchEvent(pointer("pointerdown", "touch"));
    stand.dispatchEvent(pointer("pointerup", "touch"));
    await nextTick();
    expect(dropdowns()).toHaveLength(0);
    expect(stand.isConnected).toBe(true);
    stand.click();
    await vi.waitFor(() => expect(items().length).toBeGreaterThan(0));
    expect(dropdowns()).toHaveLength(1);
    expect(document.activeElement?.getAttribute("aria-label")).toBe("讨论串 #93 的操作");
  });

  it("folding hides a group's rows and unfolding shows them all; a search reaches rows of a folded group", async () => {
    const w = mountList({ folded: { done: true } });
    expect(w.findAll("[data-group=done] [data-row]")).toHaveLength(0);
    await w.setProps({ folded: {} });
    expect(w.findAll("[data-group=done] [data-row]")).toHaveLength(40);
    await w.setProps({ folded: { done: true }, filter: { ...NO_FILTER, q: "T50" } });
    expect(w.findAll("[data-row]").map((r) => r.text())).toEqual([expect.stringContaining("#50 T50")]);
  });
});
