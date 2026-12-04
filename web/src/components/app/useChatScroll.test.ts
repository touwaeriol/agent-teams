// @vitest-environment jsdom
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, nextTick, ref } from "vue";
import { useChatScroll } from "./useChatScroll";

describe("useChatScroll when the box resizes (the on-screen keyboard)", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("keeps a reader at the bottom there, and leaves one who scrolled up alone", async () => {
    const observers: (() => void)[] = [];
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(cb: () => void) {
          observers.push(cb);
        }
        observe() {}
        disconnect() {}
      },
    );
    const ChatBox = defineComponent({
      setup() {
        const end = ref<HTMLElement | null>(null);
        useChatScroll(() => "c_resize", end, () => 10, () => true);
        return () => h("div", { style: "overflow-y: auto", "data-box": "" }, [h("div", { ref: end })]);
      },
    });
    const w = mount(ChatBox, { attachTo: document.body });
    await nextTick();
    const box = w.get("[data-box]").element as HTMLElement;
    Object.defineProperty(box, "scrollHeight", { configurable: true, value: 1200 });
    Object.defineProperty(box, "clientHeight", { configurable: true, value: 400 });
    const resized = () => observers.forEach((cb) => cb());
    const end = box.firstElementChild as HTMLElement;
    const pinned = vi.fn();
    end.scrollIntoView = pinned;

    box.scrollTop = 800; // at the bottom
    box.dispatchEvent(new Event("scroll"));
    Object.defineProperty(box, "clientHeight", { configurable: true, value: 300 }); // the keyboard came up
    resized();
    expect(pinned).toHaveBeenCalledWith({ block: "end" });
    pinned.mockClear();

    box.scrollTop = 200; // reading further up
    box.dispatchEvent(new Event("scroll"));
    resized();
    expect(pinned).not.toHaveBeenCalled();
    w.unmount();
  });
});
