// @vitest-environment jsdom
import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import { computed, defineComponent, h, nextTick, ref } from "vue";
import { useStatusTone, type StatusTone } from "./statusTone";

const Bar = defineComponent({
  props: { tone: { type: String, required: true }, active: { type: Boolean, default: true } },
  setup(props) {
    const el = ref<HTMLElement | null>(null);
    useStatusTone(el, computed(() => props.tone as StatusTone), computed(() => props.active));
    return () => h("header", { ref: el });
  },
});

describe("useStatusTone", () => {
  it("writes the shown bar's tone on its page column and follows it", async () => {
    const main = document.createElement("div");
    main.dataset.main = "";
    document.body.append(main);
    const w = mount(Bar, { props: { tone: "panel" }, attachTo: main });
    await nextTick();
    expect(main.dataset.statusTone).toBe("panel");
    await w.setProps({ tone: "frost" });
    expect(main.dataset.statusTone).toBe("frost");
    w.unmount();
    expect(main.dataset.statusTone).toBeUndefined();
    main.remove();
  });

  it("a page going inactive underneath leaves the tone of the page shown over it", async () => {
    const main = document.createElement("div");
    main.dataset.main = "";
    document.body.append(main);
    const under = mount(Bar, { props: { tone: "background" }, attachTo: main });
    await nextTick();
    const over = mount(Bar, { props: { tone: "panel" }, attachTo: main });
    await nextTick();
    await under.setProps({ active: false });
    expect(main.dataset.statusTone).toBe("panel");
    over.unmount();
    await under.setProps({ active: true });
    expect(main.dataset.statusTone).toBe("background");
    under.unmount();
    main.remove();
  });
});
