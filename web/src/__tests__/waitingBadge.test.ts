// @vitest-environment jsdom
// The sidebar's waiting badge follows what waits on the user (#92): the user stream's waiting
// signal refetches the project list (throttled), and answering a card clears the badge without a reload.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { applyUserEvent, WAITING_REFRESH_MS } from "@/api/events";
import { keys, useProjects } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import OpenAsk from "@/components/app/chatcards/OpenAsk.vue";
import ProjectRow from "@/components/shell/ProjectRow.vue";
import { question } from "./fixtures";

const project = (waiting: number) => ({ id: "p1", kind: "project", name: "sup2api", archived: false, pinned: false, waiting, repos: [] }) as unknown as ProjectView;
const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } });

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("the user stream's waiting signal", () => {
  it("refetches the project list once per window, and nothing else", () => {
    vi.useFakeTimers();
    const qc = client();
    qc.setQueryData(keys.projects, [project(1)]);
    qc.setQueryData(keys.project("p1"), project(1));
    const signal = { project_id: "p1", op: "waiting" };
    expect(applyUserEvent(qc, "project", signal)).toBeUndefined();
    applyUserEvent(qc, "project", signal);
    expect(qc.getQueryState(keys.projects)?.isInvalidated).toBe(false);
    vi.advanceTimersByTime(WAITING_REFRESH_MS);
    expect(qc.getQueryState(keys.projects)?.isInvalidated).toBe(true);
    expect(qc.getQueryState(keys.project("p1"))?.isInvalidated).toBe(false);
  });

  it("leaves other project frames as they were: the list and the project at once", () => {
    const qc = client();
    qc.setQueryData(keys.projects, [project(0)]);
    qc.setQueryData(keys.project("p1"), project(0));
    applyUserEvent(qc, "project", { project_id: "p1", op: "update" });
    expect(qc.getQueryState(keys.projects)?.isInvalidated).toBe(true);
    expect(qc.getQueryState(keys.project("p1"))?.isInvalidated).toBe(true);
  });
});

describe("the sidebar badge", () => {
  it("goes away once the card is answered, without a reload", async () => {
    let waiting = 1;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const req = input instanceof Request ? input : new Request(String(input));
      const path = new URL(req.url, "http://x").pathname;
      if (path === "/api/projects") return Response.json([project(waiting)]);
      if (path.endsWith("/answer")) {
        waiting = 0;
        return Response.json(question("q1", { status: "answered" }));
      }
      return Response.json({});
    });
    const items = [{ question: "选哪个？", header: "方案", options: [{ label: "A" }, { label: "B" }] }];
    const Sidebar = defineComponent({
      setup() {
        const projects = useProjects();
        return () =>
          h("div", [
            ...(projects.data.value ?? []).map((p) => h(ProjectRow, { project: p, current: false })),
            h(OpenAsk, { cid: "th12", pid: "p1", question: question("q1"), items }),
          ]);
      },
    });
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const w = mount(Sidebar, { global: { plugins: [[VueQueryPlugin, { queryClient: client() }], router] as never[], stubs: { ProjectMenu: true } } });
    await flushPromises();
    expect(w.get("[data-waiting-badge-button]").text()).toBe("1");
    await w.findAll("button").find((b) => b.text().includes("A"))!.trigger("click");
    await flushPromises();
    expect(w.find("[data-waiting-badge-button]").exists()).toBe(false);
  });

  it("refetches the count when clicked", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => Response.json({ questions: [], reviews: [] }));
    const qc = client();
    const spy = vi.spyOn(qc, "invalidateQueries");
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const w = mount(ProjectRow, { props: { project: project(1), current: false }, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[], stubs: { ProjectMenu: true } } });
    await w.get("[data-waiting-badge-button]").trigger("click");
    await flushPromises();
    expect(spy.mock.calls.map(([f]) => JSON.stringify((f as { queryKey: unknown }).queryKey))).toContain(JSON.stringify(keys.projects));
  });
});
