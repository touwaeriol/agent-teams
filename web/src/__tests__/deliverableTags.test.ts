// @vitest-environment jsdom
// Compact deliverable tags: one per kind with its count, a PR tag to GitHub, a kind's list of five
// with 查看全部; messages citing more than two deliverables use the tags instead of cards.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { computed, defineComponent } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import type { DeliverableView } from "@/api/views";
import DeliverableKindList from "@/components/app/DeliverableKindList.vue";
import DeliverableTags from "@/components/app/DeliverableTags.vue";
import ThreadDeliverables from "@/components/app/thread/ThreadDeliverables.vue";
import BottomSheet from "@/components/common/BottomSheet.vue";
import { thread } from "./fixtures";

const byIds = vi.hoisted(() => ({ items: [] as unknown[] }));
vi.mock("@/api/queries", async (orig) => ({
  ...(await orig<typeof import("@/api/queries")>()),
  useDeliverablesByIds: () => ({ data: { value: { items: byIds.items } } }),
  useThreadDeliverables: () => ({ data: { value: { items: byIds.items } } }),
}));

// Phones by default: a tag opens a bottom sheet (Element's click popover does not run in jsdom).
const nav = vi.hoisted(() => ({ phone: true }));
vi.mock("@/components/shell/nav", async (orig) => ({ ...(await orig<typeof import("@/components/shell/nav")>()), useSingleColumn: () => computed(() => nav.phone) }));
beforeEach(() => (nav.phone = true));

const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { template: "<div/>" } }] });
const global = { plugins: [router, [VueQueryPlugin, { queryClient: new QueryClient() }]] as never[] };

const dl = (id: string, kind = "doc"): DeliverableView => ({
  id,
  project_id: "p1",
  thread_no: 80,
  kind,
  title: `报告 ${id}`,
  url: "",
  published_by: "dev-1",
  detail: { hosted: true, entry: "report.md", version: 1 },
  created_at: "2026-11-30T09:00:00Z",
  updated_at: "2026-11-30T09:00:00Z",
});
const docs = Array.from({ length: 8 }, (_, i) => dl(`dl_${i}`));

describe("DeliverableTags", () => {
  it("shows one tag per kind with its count and one per PR", () => {
    const w = mount(DeliverableTags, {
      props: { pid: "p1", items: [...docs, dl("dl_d", "design")], prs: [{ repo: "o/r", number: 91, url: "https://github.com/o/r/pull/91", base: "develop", state: "merged" }] },
      global,
    });
    expect(w.findAll("[data-kind-tag]").map((t) => t.text())).toEqual(["1 个设计稿", "8 个文档"]);
    const pr = w.get("[data-pr-tag]");
    expect(pr.element.tagName).toBe("A");
    expect(pr.attributes()).toMatchObject({ href: "https://github.com/o/r/pull/91", target: "_blank" });
    expect(pr.text()).toBe("#91");
  });

  it("renders a PR without a safe link as plain text", () => {
    const w = mount(DeliverableTags, { props: { pid: "p1", items: [], prs: [{ repo: "", number: 7, url: "javascript:alert(1)", base: "", state: "" }] }, global });
    expect(w.get("[data-pr-tag]").element.tagName).toBe("SPAN");
  });

  it("marks the tag whose list is open", async () => {
    const w = mount(DeliverableTags, { props: { pid: "p1", items: docs }, global });
    const tag = w.get("[data-kind-tag]");
    expect(tag.classes()).not.toContain("bg-raised");
    await tag.trigger("click");
    expect(tag.classes()).toContain("bg-raised");
  });

  it("uses popovers and no bottom sheet off phones", () => {
    nav.phone = false;
    const w = mount(DeliverableTags, { props: { pid: "p1", items: [...docs, dl("dl_d", "design")] }, global });
    expect(w.findAllComponents({ name: "ElPopover" })).toHaveLength(2);
    expect(w.findComponent(BottomSheet).exists()).toBe(false);
  });

  it("keeps the last list in the sheet while it closes", async () => {
    // A plain stand-in renders the sheet's content in jsdom (the real one waits for its transition).
    const SheetStub = defineComponent({ name: "BottomSheet", props: ["open", "title"], template: "<div><slot /></div>" });
    const w = mount(DeliverableTags, { props: { pid: "p1", items: docs }, global: { ...global, stubs: { BottomSheet: SheetStub } } });
    await w.get("[data-kind-tag]").trigger("click");
    const sheet = w.getComponent(SheetStub);
    sheet.vm.$emit("update:open", false);
    await w.vm.$nextTick();
    expect(sheet.props("open")).toBe(false);
    expect(sheet.props("title")).toBe("8 个文档");
    expect(sheet.findComponent(DeliverableKindList).props("items")).toHaveLength(8);
  });
});

describe("ThreadDeliverables", () => {
  const pr = { pr_number: 91, pr_url: "https://github.com/o/r/pull/91", pr_state: "merged" };
  it.each([
    ["review", "manual", false],
    ["review", "pr", true],
    ["done", "manual", true],
    ["failed", "manual", true],
    ["archived", "manual", true],
  ] as const)("in %s (%s) shows the PR tag: %s", (status, mode, shown) => {
    byIds.items = [dl("dl_1")];
    const oppositePolicy = mode === "manual" ? "pr" : "manual";
    const w = mount(ThreadDeliverables, { props: { pid: "p1", thread: thread(12, { status, merge_policy: oppositePolicy, delivery: { value: mode, source: "flow" }, ...pr }) }, global });
    expect(w.find("[data-pr-tag]").exists()).toBe(shown);
    expect(w.find("[data-kind-tag]").exists()).toBe(true);
  });
});

describe("DeliverableKindList", () => {
  it("shows five rows, the rest behind 查看全部, and closes on a pick", async () => {
    const w = mount(DeliverableKindList, { props: { pid: "p1", items: docs }, global });
    expect(w.findAll("[data-deliverable-chip]")).toHaveLength(5);
    expect(w.get("[data-show-all]").text()).toContain("还有 3 个");
    await w.get("[data-show-all]").trigger("click");
    expect(w.findAll("[data-deliverable-chip]")).toHaveLength(8);
    expect(w.find("[data-show-all]").exists()).toBe(false);
    await w.get("[data-deliverable-chip]").trigger("click");
    expect(w.emitted("pick")).toHaveLength(1);
  });
});

describe("MessageDeliverables", () => {
  const source = (n: number) => Array.from({ length: n }, (_, i) => `交付物 dl_0${i}aaaaaaaaaaaaaaaaaaaaaaaa`).join(" ");
  const mountFor = async (n: number) => {
    const ids = Array.from({ length: n }, (_, i) => `dl_0${i}aaaaaaaaaaaaaaaaaaaaaaaa`);
    byIds.items = ids.map((id) => dl(id));
    const { default: MessageDeliverables } = await import("@/components/app/MessageDeliverables.vue");
    return mount(MessageDeliverables, { props: { pid: "p1", source: source(n) }, global });
  };
  it("keeps cards for up to two deliverables", async () => {
    const w = await mountFor(2);
    expect(w.findAll("[data-deliverable-chip]")).toHaveLength(2);
    expect(w.find("[data-deliverable-tags]").exists()).toBe(false);
  });
  it("folds three or more into tags", async () => {
    const w = await mountFor(3);
    expect(w.find("[data-deliverable-chip]").exists()).toBe(false);
    expect(w.get("[data-kind-tag]").text()).toBe("3 个文档");
  });
});
