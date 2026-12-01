// @vitest-environment jsdom
// #87: the deliverable viewer keeps its header (back, title, version, 新窗口打开, 通过) in place while scrolling. The
// page fills the shell's scroller instead of growing it; only the body under the header scrolls (as one below lg,
// content and comments apart from lg up), and the comments' head and composer stay out of the comment list's scroll.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import type { DeliverableView } from "@/api/views";
import HostedContent from "@/pages/design/HostedContent.vue";
import Viewer from "@/pages/design/Viewer.vue";

const item = { id: "d1", project_id: "p1", thread_no: null, kind: "doc", title: "设计", url: "https://example.com/x", detail: {}, published_by: "dev-2", created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z" } as unknown as DeliverableView;

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("deliverable viewer layout", () => {
  it("keeps the header and the comments' head and composer out of the scrolling areas", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({ items: [] }), { headers: { "Content-Type": "application/json" } }));
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const w = mount(Viewer, { props: { pid: "p1", item }, global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], router] as never[] }, attachTo: document.body });
    await flushPromises();
    const cls = (sel: string) => w.get(sel).classes();

    // the page fills the shell's flex-column scroller rather than growing it
    expect(w.classes()).toEqual(expect.arrayContaining(["flex-1", "min-h-0", "flex-col"]));
    expect(w.classes()).not.toContain("min-h-full");
    // header: a fixed row, not inside the scrolling body
    const header = w.get("header");
    expect(header.classes()).toContain("shrink-0");
    expect(header.element.closest("[data-viewer-body]")).toBeNull();
    // body scrolls as one when stacked; from lg the content and the comment list scroll on their own
    expect(cls("[data-viewer-body]")).toEqual(expect.arrayContaining(["min-h-0", "flex-1", "overflow-y-auto", "lg:flex-row", "lg:overflow-hidden"]));
    expect(cls("section")).toEqual(expect.arrayContaining(["lg:min-h-0", "lg:flex-1", "lg:overflow-auto"]));
    expect(cls("[data-comment-list]")).toEqual(expect.arrayContaining(["lg:min-h-0", "lg:flex-1", "lg:overflow-y-auto"]));
    expect(cls("aside")).toEqual(expect.arrayContaining(["grow", "lg:grow-0", "lg:min-h-0"]));
    const aside = w.get("aside").element;
    const list = w.get("[data-comment-list]").element;
    expect(aside.firstElementChild!.textContent).toContain("批注 · 0");
    expect(list.contains(aside.firstElementChild)).toBe(false);
    expect(list.contains(aside.querySelector("textarea"))).toBe(false);
  });

  it("lets cards in the content area keep their own height instead of stretching to the scroller's", () => {
    // from lg the section has a fixed height; a stretched card would cut off at one screen and spill text onto the page
    const files = { render: "other", files: [{ path: "a.txt", size: 1 }], base_url: "https://f.example/", entry_url: "" };
    const w = mount(HostedContent, { props: { title: "x", files: files as never, loading: false, failed: false } });
    expect(w.classes()).toContain("self-start");
  });
});
