// @vitest-environment jsdom
import ActionSheet from "@/components/common/ActionSheet.vue";
import BottomSheet from "@/components/common/BottomSheet.vue";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import { closeTopOverlay, isolate, overlayCount, pushOverlay } from "@/lib/overlay";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeAll, describe, expect, it } from "vitest";
import { h, nextTick, ref } from "vue";

beforeAll(() => {
  // A phone-sized window: usePane() reads it on first use.
  Object.defineProperty(window, "innerWidth", { configurable: true, value: 390 });
  Object.defineProperty(window, "innerHeight", { configurable: true, value: 844 });
});
afterEach(() => {
  document.body.innerHTML = "";
});

function mountSheet(open = ref(true)) {
  const app = document.createElement("div");
  app.id = "app";
  document.body.append(app);
  const w = mount(
    { setup: () => () => h(BottomSheet, { open: open.value, "onUpdate:open": (v: boolean) => (open.value = v), title: "定时任务" }, { default: () => h("button", { id: "inside" }, "x") }) },
    { attachTo: app, global: { plugins: [ElementPlus] } },
  );
  return { w, open, app };
}

describe("overlay stack", () => {
  it("closes from the top and says when nothing was open", () => {
    const closed: string[] = [];
    const a = pushOverlay(() => closed.push("a"));
    const b = pushOverlay(() => closed.push("b"));
    expect(closeTopOverlay()).toBe(true);
    expect(closed).toEqual(["b"]);
    b();
    a();
    expect(overlayCount()).toBe(0);
    expect(closeTopOverlay()).toBe(false);
  });
  it("isolates the page: inert, or aria-hidden without pointer events where inert is missing", () => {
    const page = document.createElement("div");
    const toast = Object.assign(document.createElement("div"), { className: "el-message" });
    const layer = document.createElement("div");
    document.body.append(page, toast, layer);
    const undo = isolate(layer, true);
    expect([page, toast, layer].map((el) => Boolean(el.inert))).toEqual([true, false, false]);
    undo();
    expect(page.inert).toBe(false);
    const undo2 = isolate(layer, false);
    expect(page.getAttribute("aria-hidden")).toBe("true");
    expect(page.style.pointerEvents).toBe("none");
    undo2();
    expect(page.hasAttribute("aria-hidden")).toBe(false);
    expect(page.style.pointerEvents).toBe("");
  });
});

describe("BottomSheet", () => {
  it("opens in <body> as a modal dialog, hides the page, takes focus and closes on Esc", async () => {
    const { open, app } = mountSheet();
    await flushPromises();
    const dialog = document.querySelector<HTMLElement>(".at-sheet")!;
    expect(dialog.getAttribute("role")).toBe("dialog");
    expect(dialog.getAttribute("aria-modal")).toBe("true");
    expect(document.querySelector(".at-sheet h2")?.textContent).toBe("定时任务");
    expect(app.inert || app.getAttribute("aria-hidden") === "true").toBe(true);
    expect(document.activeElement).toBe(dialog);
    expect(overlayCount()).toBe(1);
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    await nextTick();
    expect(open.value).toBe(false);
    expect(overlayCount()).toBe(0);
    expect(app.inert || app.getAttribute("aria-hidden") === "true").toBe(false);
  });
  it("closes from the Android back button (closeTopOverlay) and from the scrim", async () => {
    const { open } = mountSheet();
    await flushPromises();
    expect(closeTopOverlay()).toBe(true);
    expect(open.value).toBe(false);
    open.value = true;
    await flushPromises();
    document.querySelector<HTMLElement>(".at-sheet-scrim")!.click();
    expect(open.value).toBe(false);
  });
});

describe("ActionSheet and ConfirmAction on a phone", () => {
  it("picks an action: closes and emits it", async () => {
    const open = ref(true);
    const picked: string[] = [];
    mount(
      { setup: () => () => h(ActionSheet, { open: open.value, "onUpdate:open": (v: boolean) => (open.value = v), title: "删除？", actions: [{ key: "del", label: "删除", danger: true }], onSelect: (k: string) => picked.push(k) }) },
      { attachTo: document.body, global: { plugins: [ElementPlus] } },
    );
    await flushPromises();
    expect(document.querySelector(".at-sheet")?.getAttribute("role")).toBe("alertdialog");
    const del = [...document.querySelectorAll<HTMLButtonElement>(".at-sheet button")].find((b) => b.textContent?.includes("删除") && b.classList.contains("is-danger"))!;
    del.click();
    expect(picked).toEqual(["del"]);
    expect(open.value).toBe(false);
  });
  it("ConfirmAction asks with an action sheet instead of a dialog", async () => {
    const confirmed: number[] = [];
    const w = mount(ConfirmAction, { props: { title: "删除记忆？", onConfirm: () => confirmed.push(1) }, attachTo: document.body, global: { plugins: [ElementPlus] } });
    await w.get("button").trigger("click");
    await flushPromises();
    expect(document.querySelector(".el-dialog")).toBeNull();
    const del = document.querySelector<HTMLButtonElement>(".at-msheet-row.is-danger")!;
    expect(del.textContent).toContain("删除");
    del.click();
    expect(confirmed).toEqual([1]);
  });
});
