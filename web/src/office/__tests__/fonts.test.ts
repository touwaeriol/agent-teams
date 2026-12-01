import { describe, expect, it, vi } from "vitest";
import { loadLayoutFonts } from "../fonts";

const loaded = vi.hoisted(() => ({ silkscreen: 0 }));
vi.mock("@fontsource/silkscreen/400.css", () => {
  loaded.silkscreen++;
  return {};
});

describe("loadLayoutFonts", () => {
  it("loads a bundled font", async () => {
    loadLayoutFonts(["Silkscreen"]);
    await vi.waitFor(() => expect(loaded.silkscreen).toBe(1));
  });

  it("ignores unknown names, including Object.prototype keys", () => {
    expect(() => loadLayoutFonts(["Comic Neue", "constructor", "toString", "hasOwnProperty"])).not.toThrow();
    expect(() => loadLayoutFonts(undefined)).not.toThrow();
  });
});
