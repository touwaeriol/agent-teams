// @vitest-environment jsdom
// Keys pressed in the employees' browser are the page's: none of the app's shortcuts answers them, whichever phase it
// listens in.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { appKey, threadShortcut } from "@/lib/shortcuts";

function pressIn(html: string, init: KeyboardEventInit): KeyboardEvent {
  document.body.innerHTML = html;
  const e = new KeyboardEvent("keydown", { bubbles: true, ...init });
  document.querySelector("textarea")!.dispatchEvent(e);
  return e;
}
const PICTURE = "<div data-browser-layer><textarea></textarea></div>";
afterEach(() => void (document.body.innerHTML = ""));

describe("keys in the picture", () => {
  it.each([
    ["prev", { key: "ArrowUp", altKey: true }],
    ["next", { key: "ArrowDown", altKey: true }],
    ["resolve", { key: "Enter", altKey: true, ctrlKey: true }],
    ["resolve", { key: "Enter", altKey: true, metaKey: true }],
  ] as const)("%s is the app's only outside it", (which, init) => {
    expect(threadShortcut(pressIn("<textarea></textarea>", init))).toBe(which);
    expect(threadShortcut(pressIn(PICTURE, init))).toBeNull();
  });
  it("tells the app's keys from the page's", () => {
    expect(appKey(pressIn("<textarea></textarea>", { key: "1" }))).toBe(true);
    expect(appKey(pressIn(PICTURE, { key: "1" }))).toBe(false);
    expect(appKey(new KeyboardEvent("keydown", { key: "1" }))).toBe(true);
  });
  it("every listener on the window or the document asks whose the key is", () => {
    const src = join(__dirname, "..");
    const files = (readdirSync(src, { recursive: true }) as string[]).filter((f) => /\.(ts|vue)$/.test(f) && !/\.test\.ts$/.test(f));
    const listening = files.filter((f) => /(window|document)\??\.addEventListener\(\s*"key(down|up|press)"/.test(readFileSync(join(src, f), "utf8")));
    expect(listening.length).toBeGreaterThan(5);
    expect(listening.filter((f) => !/\b(appKey|threadShortcut|inFreeLayer)\(/.test(readFileSync(join(src, f), "utf8")))).toEqual([]);
  });
});
