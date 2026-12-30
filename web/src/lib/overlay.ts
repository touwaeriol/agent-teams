// What every modal layer of ours (BottomSheet, ActionSheet) shares: the stack of open layers that the
// Android back button and Esc close from the top (closeTopOverlay, for the back order of #107 t6),
// a background the user cannot reach while a layer is open (inert; aria-hidden + no pointer events
// where inert is missing: iOS 15.4 and older, inert ships in Safari 15.5) and Tab kept inside the panel. Haptics: lib/haptics.ts.

interface Layer {
  close: () => void;
}
const layers: Layer[] = [];

/** Registers an open layer; returns the function that removes it. */
export function pushOverlay(close: () => void): () => void {
  const layer: Layer = { close };
  layers.push(layer);
  return () => {
    const i = layers.indexOf(layer);
    if (i >= 0) layers.splice(i, 1);
  };
}

export const overlayCount = (): number => layers.length;
/** True when `close` belongs to the layer on top (only that one answers Esc). */
export const isTopOverlay = (close: () => void): boolean => layers.at(-1)?.close === close;

/** Closes the top layer; false when none is open (the back button then goes back a page). */
export function closeTopOverlay(): boolean {
  const top = layers.at(-1);
  top?.close();
  return Boolean(top);
}

/** The employees' browser floats over every modal layer and stays usable: an employee may ask for help while one is open. */
const FREE = "[data-browser-layer]";
export const inFreeLayer = (target: EventTarget | null): boolean => target instanceof Element && target.closest(FREE) !== null;

/** Body children that must stay reachable: Element's poppers (selects, date pickers), toasts and the free layer. */
const KEEP = '[data-browser-layer], [id^="el-popper-container"], .el-popper, .el-message, .el-notification, script, style, link';

const supportsInert = (): boolean => typeof HTMLElement !== "undefined" && "inert" in HTMLElement.prototype;

/** Makes everything in <body> but `layer` (a direct child) unreachable; returns the undo. */
export function isolate(layer: HTMLElement, inert = supportsInert()): () => void {
  const parent = layer.parentElement;
  if (!parent) return () => {};
  const touched = [...parent.children].filter(
    (el): el is HTMLElement => el instanceof HTMLElement && el !== layer && !el.matches(KEEP) && !el.inert && el.getAttribute("aria-hidden") !== "true",
  );
  for (const el of touched) {
    if (inert) el.inert = true;
    else {
      el.setAttribute("aria-hidden", "true");
      el.style.pointerEvents = "none";
    }
  }
  return () => {
    for (const el of touched) {
      if (inert) el.inert = false;
      else {
        el.removeAttribute("aria-hidden");
        el.style.pointerEvents = "";
      }
    }
  };
}

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

export const focusables = (root: HTMLElement): HTMLElement[] => [...root.querySelectorAll<HTMLElement>(FOCUSABLE)].filter((el) => el.offsetParent !== null || el === document.activeElement);

/** Tab / Shift+Tab wrap around inside `root` (inert already keeps focus in; this covers the fallback). */
export function trapTab(e: KeyboardEvent, root: HTMLElement): void {
  if (e.key !== "Tab") return;
  const list = focusables(root);
  if (!list.length) return e.preventDefault();
  const first = list[0];
  const last = list[list.length - 1];
  const active = document.activeElement;
  if (e.shiftKey && (active === first || !root.contains(active))) {
    e.preventDefault();
    last.focus();
  } else if (!e.shiftKey && (active === last || !root.contains(active))) {
    e.preventDefault();
    first.focus();
  }
}
