// @vitest-environment jsdom
// #160: a deliverable's newest files follow its version. With v4's files cached for "the newest",
// publishing v6 (the item now says version 6, or a deliverable frame arrives) refetches, so the
// viewer shows v6 and not the cached v4.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref } from "vue";
import { applyProjectEvent } from "@/api/events";
import { keys, useDeliverableFiles } from "@/api/queries";
import type { DeliverableView } from "@/api/views";

const item = (version: number) =>
  ({ id: "dl_1", project_id: "p1", kind: "design", title: "落地页", url: "", detail: { hosted: true, render: "html", entry: "index.html", version } }) as unknown as DeliverableView;

/** The server's newest version is `newest.v`; GET .../files answers with its signed entry. */
function fakeServer(newest: { v: number }) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async () => {
    const v = newest.v;
    const body = { version: v, render: "html", entry: "index.html", base_url: `/files/dl_1/v${v}/`, entry_url: `/files/dl_1/v${v}/index.html`, files: [], versions: [] };
    return new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
  });
}

function mountFiles(qc: QueryClient, shown: { value: DeliverableView }) {
  let files!: ReturnType<typeof useDeliverableFiles>;
  const Probe = defineComponent(() => {
    files = useDeliverableFiles(() => shown.value);
    return () => h("span");
  });
  mount(Probe, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
  return () => files.data.value?.entry_url ?? "";
}

afterEach(() => vi.restoreAllMocks());

describe("newest deliverable files", () => {
  it("refetch when the item's version moves past the cached one", async () => {
    const newest = { v: 4 };
    fakeServer(newest);
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const shown = ref(item(4));
    const entry = mountFiles(qc, shown);
    await flushPromises();
    expect(entry()).toContain("/v4/index.html");

    newest.v = 6;
    shown.value = item(6); // the list cache took the new version (deliverable frame or a list refetch)
    await flushPromises();
    expect(entry()).toContain("/v6/index.html");
  });

  it("are invalidated by a deliverable frame (also a delete)", () => {
    for (const op of [undefined, "delete"] as const) {
      const qc = new QueryClient();
      qc.setQueryData(keys.deliverableFiles("dl_1", 0, 4), { version: 4 });
      qc.setQueryData(keys.deliverableFiles("dl_1", 3), { version: 3 });
      applyProjectEvent(qc, "p1", "deliverable", { deliverable: item(6), op });
      expect(qc.getQueryState(keys.deliverableFiles("dl_1", 0, 4))?.isInvalidated).toBe(true);
      expect(qc.getQueryState(keys.deliverableFiles("dl_1", 3))?.isInvalidated).toBe(true);
    }
  });
});
