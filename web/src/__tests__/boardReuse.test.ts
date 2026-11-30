// @vitest-environment jsdom
// The project board's addresses (list, threads, settings) share one route component (router.ts `board`), so opening
// and closing threads keeps the mounted board and its queries instead of remounting and refetching everything.
import { QueryClient, useQuery, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { computed, defineComponent, h, onMounted } from "vue";
import { createMemoryHistory, createRouter, RouterView, useRoute } from "vue-router";
import { keys } from "@/api/queries";
import { projectRoutes } from "@/router";

const seen = vi.hoisted(() => ({ mounts: 0, fetches: 0, threadMounts: [] as string[] }));
vi.mock("@/pages/Main.vue", () => ({
  default: defineComponent({
    props: { openNo: Number, view: String, active: Boolean },
    setup(p) {
      onMounted(() => seen.mounts++);
      const route = useRoute();
      const pid = computed(() => String(route.params.pid));
      // A query observed by the board: a remount would fetch it again (staleTime 0).
      useQuery({ queryKey: computed(() => ["probe", pid.value]), queryFn: () => ++seen.fetches, staleTime: 0 });
      return () => h("div", { "data-main": p.openNo ?? "", "data-active": String(p.active ?? true) });
    },
  }),
}));
vi.mock("@/pages/ThreadPage.vue", () => ({
  default: defineComponent({
    props: { pid: String, no: Number },
    setup(p) {
      onMounted(() => seen.threadMounts.push(`${p.pid}:${p.no}`));
      return () => h("div", { "data-thread-page": `${p.pid}:${p.no}` });
    },
  }),
}));

function screen(wide: boolean) {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("min-width") ? wide : !wide, addEventListener() {}, removeEventListener() {} }));
}

async function board(wide: boolean) {
  screen(wide);
  seen.mounts = 0;
  seen.fetches = 0;
  seen.threadMounts = [];
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  qc.setQueryData(keys.threads("p1"), [{ no: 3, status: "running" }, { no: 4, status: "running" }]);
  const router = createRouter({ history: createMemoryHistory(), routes: projectRoutes });
  await router.push("/projects/p1");
  const w = mount(RouterView, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] } });
  await flushPromises();
  const go = async (to: string) => {
    await router.push(to);
    await flushPromises();
  };
  return { w, go };
}

afterEach(() => vi.unstubAllGlobals());

describe("project board reuse", () => {
  it("keeps one board across the list, threads and settings on wide screens", async () => {
    const { w, go } = await board(true);
    expect(seen).toEqual({ mounts: 1, fetches: 1, threadMounts: [] });
    for (const to of ["/projects/p1/threads/3", "/projects/p1/threads/4/tasks", "/projects/p1", "/projects/p1/settings/memory", "/projects/p1/threads/3", "/projects/p1"]) {
      await go(to);
      expect(w.find("[data-main]").attributes("data-main"), to).toBe(/threads\/(\d+)/.exec(to)?.[1] ?? "");
    }
    expect(seen).toEqual({ mounts: 1, fetches: 1, threadMounts: [] });
  }, 20_000);
  it("keeps the board mounted with v-show and caches recent ThreadPage instances on narrow screens", async () => {
    const { w, go } = await board(false);
    const box = () => w.get("[data-main]").element.parentElement as HTMLElement;
    expect(box().style.display).toBe("");
    await go("/projects/p1/threads/3");
    expect(w.find("[data-main]").exists()).toBe(true);
    expect(box().style.display).toBe("none");
    expect(w.find("[data-thread-page]").attributes("data-thread-page")).toBe("p1:3");
    await go("/projects/p1?sheet=threads");
    expect(box().style.display).toBe("");
    expect(w.find("[data-thread-page]").exists()).toBe(false);
    await go("/projects/p1/threads/3");
    await go("/projects/p1/settings");
    expect(box().style.display).toBe("");
    expect(seen.mounts).toBe(1);
    expect(seen.fetches).toBe(1);
    expect(seen.threadMounts).toEqual(["p1:3"]);
  }, 20_000);
});
