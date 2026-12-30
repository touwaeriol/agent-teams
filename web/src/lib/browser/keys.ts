// The user's keys as the page's browser takes them. It runs on Linux: a Mac's ⌘ is its Ctrl.
import type { KeyInput, MouseButton, ViewInput } from "./wire";

const MOD = { alt: 1, ctrl: 2, meta: 4, shift: 8 } as const;
type Mods = Pick<KeyboardEvent, "altKey" | "ctrlKey" | "metaKey" | "shiftKey">;

export const modifiersOf = (e: Mods, mac: boolean): number =>
  (e.altKey ? MOD.alt : 0) | (e.ctrlKey || (mac && e.metaKey) ? MOD.ctrl : 0) | (!mac && e.metaKey ? MOD.meta : 0) | (e.shiftKey ? MOD.shift : 0);

export const buttonOf = (n: number): MouseButton | undefined => (["left", "middle", "right"] as const)[n];

type Key = Mods & Pick<KeyboardEvent, "key" | "code" | "keyCode" | "isComposing"> & { getModifierState?: (k: string) => boolean };

/** An input method is at work (a dead key too): its text comes when it is done. */
const composing = (e: Key): boolean => e.isComposing || e.keyCode === 229 || e.key === "Dead" || e.key === "Process";

const MAC_META: Pick<KeyInput, "key" | "code" | "key_code"> = { key: "Control", code: "ControlLeft", key_code: 17 };

function keyInput(e: Key, action: KeyInput["action"], mac: boolean): KeyInput {
  const own = mac && e.key === "Meta" ? MAC_META : { key: e.key, code: e.code, key_code: e.keyCode };
  // AltGr (Ctrl + Alt on Windows) and a Mac's ⌥ write a character: the held keys are not a shortcut then.
  const writes = [...e.key].length === 1 && (e.getModifierState?.("AltGraph") === true || (mac && e.altKey && !e.ctrlKey && !e.metaKey));
  return { type: "key", action, ...own, modifiers: modifiersOf(e, mac) & (writes ? MOD.shift : ~0) };
}

/** Shortcuts go by the letter on the key; by its place where the layout has no Latin letters. */
const isLetter = (e: Key, letter: string): boolean => (/^[a-z]$/i.test(e.key) ? e.key.toLowerCase() === letter : e.code === `Key${letter.toUpperCase()}`);

/** Keys of the browser around the picture, as what they do to the page in it. */
function pageCommand(e: Key, mac: boolean): ViewInput | null {
  const mod = mac ? e.metaKey : e.ctrlKey;
  if (e.key === "F5" || (mod && !e.altKey && isLetter(e, "r"))) return { type: "reload" };
  if (e.altKey && !mac && e.key === "ArrowLeft") return { type: "back" };
  if (e.altKey && !mac && e.key === "ArrowRight") return { type: "forward" };
  return null;
}

/** local: the user's own browser keeps the key (a paste, developer tools, an input method). */
export type KeyAction = { local: true } | { local: false; send: ViewInput[] };
const LOCAL: KeyAction = { local: true };

/** Follows the keys held in the picture, so that none stays down when the picture loses them. */
export function keyboard(mac: boolean) {
  const held = new Map<string, KeyInput>();
  const release = (): ViewInput[] => {
    const ups = [...held.values()].map((k): ViewInput => ({ ...k, action: "up", modifiers: 0 }));
    held.clear();
    return ups;
  };
  return {
    down(e: Key): KeyAction {
      const mod = mac ? e.metaKey : e.ctrlKey;
      // The paste event that follows carries the text.
      if (composing(e) || (mod && !e.altKey && isLetter(e, "v")) || e.key === "F11" || e.key === "F12") return LOCAL;
      const command = pageCommand(e, mac);
      if (command) return { local: false, send: [command] };
      const key = keyInput(e, "down", mac);
      held.set(e.code || e.key, key);
      return { local: false, send: [key] };
    },
    up(e: Key): KeyAction {
      const id = e.code || e.key;
      if (!held.has(id)) return LOCAL;
      held.delete(id);
      const up = keyInput(e, "up", mac);
      // A Mac tells of no key let go while ⌘ is down.
      return { local: false, send: mac && e.key === "Meta" ? [...release(), up] : [up] };
    },
    release,
  };
}

const press = (key: string, code: string, key_code: number): ViewInput[] => (["down", "up"] as const).map((action) => ({ type: "key", action, key, code, key_code, modifiers: 0 }));
export const PRESS = { enter: press("Enter", "Enter", 13), tab: press("Tab", "Tab", 9), backspace: press("Backspace", "Backspace", 8) } as const;

/** Stands unseen in the empty bar of a phone, whose keyboard tells of a backspace only where there is something to delete. */
export const TYPE_PAD = "\u200b";
/** What the bar's text says was typed since it was last emptied. */
export function typedInBar(value: string): ViewInput[] {
  const text = value.replaceAll(TYPE_PAD, "");
  return [...(value.includes(TYPE_PAD) ? [] : PRESS.backspace), ...(text ? [{ type: "text", text } as const] : [])];
}

/** Well under the server's limit of one message (1 MiB), whatever the text needs in JSON. */
const PASTE_PART = 50_000;
/** A pasted text, in parts when it is long. */
export function pasted(text: string): ViewInput[] {
  const chars = [...text.replace(/\r\n?/g, "\n")];
  return Array.from({ length: Math.ceil(chars.length / PASTE_PART) }, (_, i) => ({ type: "text", text: chars.slice(i * PASTE_PART, (i + 1) * PASTE_PART).join("") }));
}
