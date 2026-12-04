// @vitest-environment jsdom
import { flushPromises, mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import { defineComponent } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { useColumnTab } from "./overviewTab";

async function setup() {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid", component: { render: () => null } }] });
  await router.push("/projects/p1");
  let col!: ReturnType<typeof useColumnTab>;
  mount(defineComponent({ setup: () => void (col = useColumnTab()), render: () => null }), { global: { plugins: [router] } });
  return { router, col };
}

describe("useColumnTab", () => {
  it("another project opens on the default tab, coming back keeps the one picked there", async () => {
    const { router, col } = await setup();
    col.set("library");
    expect(col.tab.value).toBe("library");
    await router.push("/projects/p2");
    expect(col.tab.value).toBe("threads");
    await router.push("/projects/p1");
    expect(col.tab.value).toBe("library");
  });

  it("a new router starts on the default tab", async () => {
    const first = await setup();
    first.col.set("schedules");
    const { col } = await setup();
    expect(col.tab.value).toBe("threads");
  });

  it("follows ?sheet= once it is in the address", async () => {
    const { router, col } = await setup();
    await router.replace({ query: { sheet: "threads" } });
    col.set("library");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ sheet: "library" });
  });
});
