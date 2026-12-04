// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { haptic, installSelectionHaptics, VIBRATION } from "./haptics";

afterEach(() => {
  delete document.documentElement.dataset.platform;
  delete (window as Window & { agentTeamsHost?: unknown }).agentTeamsHost;
});

describe("haptic", () => {
  it("goes to the app shell", () => {
    const fn = vi.fn();
    haptic("success", { agentTeamsHost: { haptic: fn } } as unknown as Window);
    expect(fn).toHaveBeenCalledWith("success");
  });
  it("does nothing outside the app or with an older shell", () => {
    expect(() => haptic("light", {} as Window)).not.toThrow();
    expect(() => haptic("light", { agentTeamsHost: {} } as unknown as Window)).not.toThrow();
  });
  it("vibrates in Android's browser only", () => {
    const vibrate = vi.fn();
    const win = { document, navigator: { vibrate } } as unknown as Window;
    haptic("warning", win);
    expect(vibrate).not.toHaveBeenCalled();
    document.documentElement.dataset.platform = "android";
    haptic("warning", win);
    expect(vibrate).toHaveBeenCalledWith(VIBRATION.warning);
  });
});

describe("installSelectionHaptics", () => {
  it("ticks once per switch tap or checkbox / radio change, not for a disabled switch or a plain button", () => {
    const fn = vi.fn();
    (window as Window & { agentTeamsHost?: unknown }).agentTeamsHost = { haptic: fn };
    document.body.innerHTML =
      '<div class="el-switch"><span id="core"></span></div><div class="el-switch is-disabled"><span id="off"></span></div><button id="b"></button><label id="l"><input type="checkbox" /></label>';
    const stop = installSelectionHaptics(window);
    for (const id of ["core", "off", "b", "l"]) document.getElementById(id)!.click();
    expect(fn).toHaveBeenCalledTimes(2);
    stop();
    document.getElementById("core")!.click();
    expect(fn).toHaveBeenCalledTimes(2);
  });
});
