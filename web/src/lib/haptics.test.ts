import { describe, expect, it, vi } from "vitest";
import { haptic } from "./haptics";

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
});
