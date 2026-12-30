import { describe, expect, it } from "vitest";
import { buttonOf, keyboard, modifiersOf, pasted, PRESS, TYPE_PAD, typedInBar, type KeyAction } from "./keys";

type Key = Parameters<ReturnType<typeof keyboard>["down"]>[0];
const key = (k: string, own: Partial<Key> = {}): Key => ({ key: k, code: /^[a-z]$/i.test(k) ? `Key${k.toUpperCase()}` : k, keyCode: k.toUpperCase().charCodeAt(0), isComposing: false, altKey: false, ctrlKey: false, metaKey: false, shiftKey: false, ...own });
const sent = (a: KeyAction) => (a.local ? "local" : a.send);

describe("keys in the picture", () => {
  it("go down and up with the names of the event", () => {
    const k = keyboard(false);
    expect(sent(k.down(key("a")))).toEqual([{ type: "key", action: "down", key: "a", code: "KeyA", key_code: 65, modifiers: 0 }]);
    expect(sent(k.up(key("a")))).toEqual([{ type: "key", action: "up", key: "a", code: "KeyA", key_code: 65, modifiers: 0 }]);
  });

  it("carry the held keys: Alt 1, Ctrl 2, Meta 4, Shift 8", () => {
    const all = { altKey: true, ctrlKey: true, metaKey: true, shiftKey: true };
    expect(modifiersOf(all, false)).toBe(15);
    expect(sent(keyboard(false).down(key("a", { ctrlKey: true })))).toMatchObject([{ key: "a", modifiers: 2 }]);
  });

  it("are the page's Ctrl for a Mac's ⌘, and let go with it", () => {
    const k = keyboard(true);
    expect(sent(k.down(key("Meta", { code: "MetaLeft", metaKey: true })))).toMatchObject([{ key: "Control", code: "ControlLeft", key_code: 17, modifiers: 2 }]);
    expect(sent(k.down(key("a", { metaKey: true })))).toMatchObject([{ key: "a", modifiers: 2 }]);
    // macOS sends no keyup of A while ⌘ is down.
    expect(sent(k.up(key("Meta", { code: "MetaLeft" })))).toMatchObject([{ key: "a", action: "up" }, { key: "Control", action: "up" }]);
    expect(k.release()).toEqual([]);
  });

  it("write characters with AltGr and a Mac's ⌥ instead of being a shortcut", () => {
    expect(sent(keyboard(false).down(key("@", { code: "KeyQ", ctrlKey: true, altKey: true, getModifierState: (m) => m === "AltGraph" })))).toMatchObject([{ key: "@", modifiers: 0 }]);
    expect(sent(keyboard(true).down(key("å", { code: "KeyA", altKey: true })))).toMatchObject([{ key: "å", modifiers: 0 }]);
    expect(sent(keyboard(false).down(key("a", { altKey: true })))).toMatchObject([{ modifiers: 1 }]);
  });

  it("stay with an input method while it composes", () => {
    const k = keyboard(false);
    for (const own of [{ isComposing: true }, { keyCode: 229 }, { key: "Dead" }, { key: "Process" }]) {
      expect(sent(k.down({ ...key("n"), ...own }))).toBe("local");
      expect(sent(k.up({ ...key("n"), ...own }))).toBe("local");
    }
  });

  it("leave a paste and the developer tools to the user's browser", () => {
    expect(sent(keyboard(false).down(key("v", { ctrlKey: true })))).toBe("local");
    expect(sent(keyboard(true).down(key("v", { metaKey: true })))).toBe("local");
    expect(sent(keyboard(true).down(key("v", { ctrlKey: true })))).toMatchObject([{ key: "v" }]);
    expect(sent(keyboard(false).down(key("F12")))).toBe("local");
  });

  it("reload and go back in the picture, not in the app", () => {
    expect(sent(keyboard(false).down(key("r", { ctrlKey: true })))).toEqual([{ type: "reload" }]);
    expect(sent(keyboard(true).down(key("r", { metaKey: true })))).toEqual([{ type: "reload" }]);
    expect(sent(keyboard(false).down(key("F5")))).toEqual([{ type: "reload" }]);
    expect(sent(keyboard(false).down(key("ArrowLeft", { altKey: true })))).toEqual([{ type: "back" }]);
    expect(sent(keyboard(true).down(key("ArrowLeft", { altKey: true })))).toMatchObject([{ key: "ArrowLeft" }]);
  });

  it("are let go when the picture loses them", () => {
    const k = keyboard(false);
    k.down(key("Shift", { code: "ShiftLeft", shiftKey: true }));
    k.down(key("A", { shiftKey: true }));
    expect(k.release()).toMatchObject([{ key: "Shift", action: "up", modifiers: 0 }, { key: "A", action: "up", modifiers: 0 }]);
    expect(sent(k.up(key("A")))).toBe("local");
  });
});

it("knows the mouse's three buttons", () => {
  expect([0, 1, 2, 3].map(buttonOf)).toEqual(["left", "middle", "right", undefined]);
});

describe("text", () => {
  it("in a phone's bar is what stands beside its unseen character; that one gone is a backspace", () => {
    expect(typedInBar(TYPE_PAD)).toEqual([]);
    expect(typedInBar(`${TYPE_PAD}你好`)).toEqual([{ type: "text", text: "你好" }]);
    expect(typedInBar(`a${TYPE_PAD}`)).toEqual([{ type: "text", text: "a" }]);
    expect(typedInBar("")).toEqual([...PRESS.backspace]);
    expect(typedInBar("x")).toEqual([...PRESS.backspace, { type: "text", text: "x" }]);
  });

  it("⌘V and ⌘R go by the letter, by the place only where the layout has other letters", () => {
    const k = keyboard(false);
    expect(k.down(key("v", { code: "Period", ctrlKey: true })).local).toBe(true);
    expect(k.down(key("k", { code: "KeyV", ctrlKey: true })).local).toBe(false);
    expect(k.down(key("м", { code: "KeyV", ctrlKey: true })).local).toBe(true);
    expect(k.down(key("r", { code: "KeyO", ctrlKey: true }))).toEqual({ local: false, send: [{ type: "reload" }] });
    expect(k.down(key("p", { code: "KeyR", ctrlKey: true }))).not.toEqual({ local: false, send: [{ type: "reload" }] });
  });

  it("pasted goes in whole, in parts when it is long", () => {
    expect(pasted("a\r\nb")).toEqual([{ type: "text", text: "a\nb" }]);
    expect(pasted("")).toEqual([]);
    const long = "👍".repeat(50_001);
    const parts = pasted(long).map((m) => (m.type === "text" ? m.text : ""));
    expect(parts.length).toBe(2);
    expect(parts.join("")).toBe(long);
  });
});
