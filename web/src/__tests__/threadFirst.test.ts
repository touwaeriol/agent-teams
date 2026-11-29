// @vitest-environment jsdom
// A thread opened at its address does not wait for the project's whole thread list (#75 t18): the panel fetches the
// thread by number beside the list and its own requests (messages…) start at once; a deliverable preview fetches its
// signed URL only once the card is on screen.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys, useMessages } from "@/api/queries";
import type { DeliverableView, ThreadView } from "@/api/views";
import DeliverablePreview from "@/components/app/DeliverablePreview.vue";
import PanelDetail from "@/pages/main/PanelDetail.vue";

// The detail's own requests stand for all its tid-keyed ones.
vi.mock("@/components/app/thread/ThreadDetail.vue", () => ({
  default: defineComponent({
    props: { thread: { type: Object, required: true } },
    setup(p) {
      useMessages(() => (p.thread as ThreadView).id);
      return () => h("div", { "data-detail": (p.thread as ThreadView).id });
    },
  }),
}));

const t12 = { id: "th12", no: 12, title: "十二", status: "running", project_id: "p1" } as unknown as ThreadView;

/** A fake fetch that logs request paths in order; the thread list answers only when released. */
function server() {
  const log: string[] = [];
  let release = () => {};
  const listed = new Promise<void>((r) => (release = r));
  const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL((input as Request).url);
    log.push(url.pathname + url.search);
    if (url.pathname === "/api/projects/p1/threads") return listed.then(() => json([t12]));
    if (url.pathname === "/api/projects/p1/threads/12") return json(t12);
    if (url.pathname.endsWith("/messages")) return json({ items: [], next_cursor: null });
    return json({});
  });
  return { log, release };
}

function mountPanel(qc: QueryClient) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  return mount(PanelDetail, { props: { pid: "p1", no: 12, view: null, threads: [], userId: "u1" }, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router] as never[] } });
}

const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } });

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("thread opened at its address", () => {
  it("fetches the thread by number and its messages before the list arrives", async () => {
    const { log, release } = server();
    const qc = client();
    const w = mountPanel(qc);
    await flushPromises();
    expect(w.find("[data-detail]").attributes("data-detail")).toBe("th12");
    const list = log.indexOf("/api/projects/p1/threads");
    expect(list).toBeGreaterThanOrEqual(0);
    expect(log).toContain("/api/projects/p1/threads/12");
    expect(log.some((p) => p.startsWith("/api/conversations/th12/messages"))).toBe(true);
    // The view is cached under the thread's id, where events keep it current.
    expect(qc.getQueryData<ThreadView>(keys.thread("th12"))?.no).toBe(12);
    release();
    await flushPromises();
    expect(log.filter((p) => p === "/api/projects/p1/threads/12")).toHaveLength(1);
    expect(log.filter((p) => p.startsWith("/api/threads/"))).toEqual([]);
    expect(w.find("[data-detail]").exists()).toBe(true);
  });

  it("takes the thread from a cached list without fetching it alone", async () => {
    const { log } = server();
    const qc = client();
    qc.setQueryData(keys.threads("p1"), [t12]);
    const w = mountPanel(qc);
    await flushPromises();
    expect(w.find("[data-detail]").attributes("data-detail")).toBe("th12");
    expect(log).not.toContain("/api/projects/p1/threads/12");
  });
});

describe("deliverable preview", () => {
  it("fetches its signed URL only once the card is on screen", async () => {
    const observers: { cb: IntersectionObserverCallback; el?: Element }[] = [];
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        o: { cb: IntersectionObserverCallback; el?: Element };
        constructor(cb: IntersectionObserverCallback) {
          this.o = { cb };
          observers.push(this.o);
        }
        observe(el: Element) {
          this.o.el = el;
        }
        disconnect() {}
      },
    );
    const { log } = server();
    const item = { id: "dl_1", project_id: "p1", kind: "doc", title: "报告", url: "", detail: { hosted: true, render: "markdown", entry: "a.md" }, updated_at: "2026-11-29T00:00:00Z" } as unknown as DeliverableView;
    mount(DeliverablePreview, { props: { item }, global: { plugins: [[VueQueryPlugin, { queryClient: client() }]] as never[] } });
    await flushPromises();
    expect(log.filter((p) => p.includes("/files"))).toEqual([]);
    expect(observers).toHaveLength(1);
    observers[0].cb([{ isIntersecting: true, target: observers[0].el! } as IntersectionObserverEntry], {} as IntersectionObserver);
    await flushPromises();
    expect(log.filter((p) => p.includes("/files"))).toEqual(["/api/deliverables/dl_1/files"]);
  });
});
