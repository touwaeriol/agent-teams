// @vitest-environment jsdom
// Phone push drawer (ShellFrame + NavButton): the ☰ button opens it, a path change or a drawer item's navigate closes it,
// a query-only change keeps it open, the peek strip closes it, and the content is only transformed, never remounted.
import { flushPromises, mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import { defineComponent, h, onMounted } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import NavButton from "@/components/shell/NavButton.vue";
import ShellFrame from "@/components/shell/ShellFrame.vue";

let mounts = 0;
const Page = defineComponent({
  setup: () => {
    onMounted(() => mounts++);
    return () => h("div", { "data-page": "" }, [h(NavButton)]);
  },
});
const Nav = defineComponent({
  emits: ["navigate"],
  setup: (_, { emit }) => () => h("button", { "data-item": "", onClick: () => emit("navigate") }, ["item"]),
});

async function setup() {
  mounts = 0;
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:any(.*)", component: Page }] });
  await router.push("/a");
  const Host = defineComponent(() => () =>
    h(ShellFrame, null, { nav: ({ close }: { close?: () => void }) => h(Nav, { onNavigate: () => close?.() }) }),
  );
  const w = mount(Host, { global: { plugins: [router] }, attachTo: document.body });
  await flushPromises();
  const drawer = () => w.get("[data-drawer]");
  const isOpen = () => drawer().attributes("aria-hidden") === "false";
  const openNav = async () => {
    await w.get("[data-page] button").trigger("click");
    expect(isOpen()).toBe(true);
  };
  return { w, router, drawer, isOpen, openNav };
}

describe("ShellFrame push drawer", () => {
  it("opens from the ☰ button and pushes the content aside", async () => {
    const { w, isOpen, openNav } = await setup();
    expect(isOpen()).toBe(false);
    expect(w.find("[data-peek]").exists()).toBe(false);
    await openNav();
    expect(w.get("[data-main]").classes()).toContain("max-md:translate-x-[min(312px,82vw)]");
    expect(w.find("[data-peek]").exists()).toBe(true);
    w.unmount();
  });

  it("closes on a path change but not on a query-only change", async () => {
    const { w, router, isOpen, openNav } = await setup();
    await openNav();
    await router.push("/a?panel=none");
    await flushPromises();
    expect(isOpen()).toBe(true);
    await router.push("/b");
    await flushPromises();
    expect(isOpen()).toBe(false);
    w.unmount();
  });

  it("closes when a drawer item navigates and when the peek strip is tapped", async () => {
    const { w, drawer, isOpen, openNav } = await setup();
    await openNav();
    await drawer().get("[data-item]").trigger("click");
    expect(isOpen()).toBe(false);
    await openNav();
    await w.get("[data-peek]").trigger("click");
    expect(isOpen()).toBe(false);
    w.unmount();
  });

  it("keeps the content mounted and its scroll position while open", async () => {
    const { w, openNav } = await setup();
    const page = w.get("[data-page]").element;
    const scroller = page.parentElement!;
    scroller.scrollTop = 120;
    await openNav();
    await w.get("[data-peek]").trigger("click");
    expect(w.get("[data-page]").element).toBe(page);
    expect(scroller.scrollTop).toBe(120);
    expect(mounts).toBe(1);
    w.unmount();
  });

  it("shows the ☰ button and the drawer on phones only", async () => {
    const { w, drawer } = await setup();
    expect(w.get("[data-page] button").classes()).toContain("md:hidden");
    expect(drawer().classes()).toContain("md:hidden");
    w.unmount();
  });
});
