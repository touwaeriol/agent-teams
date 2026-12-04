// @vitest-environment jsdom
// Chat pages follow the shell's columns (#107 t26), not the window width: one column puts the header in NavBar and the
// header buttons above the message box; a window spanning a hinge keeps the list (and the wide header) however narrow.
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it } from "vitest";
import { defineComponent, h } from "vue";
import { useSingleColumn } from "@/components/shell/nav";
import { resizeWindow } from "./fixtures";

const Probe = defineComponent({
  setup() {
    const single = useSingleColumn();
    return () => h("i", { "data-single": String(single.value) });
  },
});
const single = () => mount(Probe).get("i").attributes("data-single");

describe("useSingleColumn", () => {
  afterEach(() => delete (window as { agentTeamsHost?: unknown }).agentTeamsHost);

  it("is one column on a phone and in a narrow window, not from 700 up", () => {
    resizeWindow(390, 844);
    expect(single()).toBe("true");
    resizeWindow(820, 1180);
    expect(single()).toBe("false");
    resizeWindow(1440, 900);
    expect(single()).toBe("false");
  });

  it("keeps the list in a window spanning a vertical hinge, however narrow", () => {
    const segments = [
      { x: 0, y: 0, width: 290, height: 720 },
      { x: 310, y: 0, width: 290, height: 720 },
    ];
    Object.assign(window, { agentTeamsHost: { display: () => ({ segments, posture: "continuous" }) } });
    resizeWindow(600, 720);
    expect(single()).toBe("false");
  });
});
