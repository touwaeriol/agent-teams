// @vitest-environment jsdom
// #107 P3: an AdaptiveSheet open while the window crosses 1024 (rotating an iPad, unfolding, resizing a Stage Manager
// window) switches between the desktop dialog and the sheet without remounting its content.
import AdaptiveSheet from "@/components/common/AdaptiveSheet.vue";
import { trackPane } from "@/lib/layout";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it } from "vitest";
import { defineComponent, h, onMounted, onUnmounted, ref } from "vue";

function resize(width: number, height = 900) {
  Object.assign(window, { innerWidth: width, innerHeight: height });
  trackPane(window);
  window.dispatchEvent(new Event("resize"));
}

let mounts = 0;
let unmounts = 0;
const Form = defineComponent(() => {
  const text = ref("");
  onMounted(() => mounts++);
  onUnmounted(() => unmounts++);
  return () => h("input", { id: "field", value: text.value, onInput: (e: Event) => (text.value = (e.target as HTMLInputElement).value) });
});

afterEach(() => {
  document.body.innerHTML = "";
  resize(1024, 768);
});

async function setup(width: number) {
  resize(width);
  mounts = unmounts = 0;
  const open = ref(true);
  const w = mount(
    () => h(AdaptiveSheet, { open: open.value, "onUpdate:open": (v: boolean) => (open.value = v), title: "新建" }, { default: () => h(Form) }),
    { attachTo: document.body, global: { plugins: [ElementPlus] } },
  );
  await flushPromises();
  return { w, open };
}

const field = () => document.querySelector<HTMLInputElement>("#field");

describe("AdaptiveSheet across 1024", () => {
  it("moves the open content between the sheet and the dialog, keeping its state", async () => {
    const { w } = await setup(390);
    expect(document.querySelector(".at-sheet-body #field")).not.toBeNull();
    const input = field()!;
    input.value = "half typed";
    input.dispatchEvent(new Event("input"));
    for (const width of [1280, 820, 1366, 390]) {
      resize(width);
      await flushPromises();
      expect(field()).toBe(input);
    }
    resize(1280);
    await flushPromises();
    expect(document.querySelector(".el-dialog #field")).toBe(input);
    expect(input.value).toBe("half typed");
    expect([mounts, unmounts]).toEqual([1, 0]);
    w.unmount();
  });

  it("still drops the sheet's content once closed", async () => {
    const { w, open } = await setup(390);
    open.value = false;
    await flushPromises();
    await new Promise((r) => setTimeout(r, 700));
    await flushPromises();
    expect(field()).toBeNull();
    expect(unmounts).toBe(1);
    w.unmount();
  });
});
