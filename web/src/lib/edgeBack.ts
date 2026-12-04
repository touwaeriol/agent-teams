// Going back without a back button (#107 design §4, §5):
// - iOS app and home-screen web app: a swipe from the left edge (first 20 px) drags the page along with the finger;
//   past a third of the width, or flung right, it goes back, otherwise it springs back. Safari has its own edge swipe
//   (history back), so in the browser we leave it alone. A touch on something already scrolled sideways (a code
//   block, a table) scrolls it instead. With reduced motion the drag still follows the finger (the user moves it) but
//   the release switches straight away, without the closing animation.
// - Android (the app's back button and back gesture, through @capacitor/app): the menu or sheet on top closes first,
//   then the keyboard, then one page back, then the 项目 tab, and only then "press again to exit".
// The decisions are pure (edgeBack.test.ts); installEdgeSwipe and installBackButton wire them to the page.
import { nativeHost } from "./host";
import { closeTopOverlay, overlayCount } from "./overlay";
import type { PlatformInfo } from "./platform";

export const EDGE_PX = 20;
/** Movement before a touch counts as a swipe one way or the other. */
export const SLOP_PX = 10;
/** A flick to the right this fast (px/ms) goes back however short. */
export const FLING_PX_MS = 0.45;
export const SETTLE_MS = 260;
/** "Press again to exit" stays armed this long. */
export const EXIT_WINDOW_MS = 2000;

/** We draw the edge swipe only where nothing else does: an iOS app or home-screen web app, not Safari. */
export const ownsEdgeSwipe = ({ platform, shell }: PlatformInfo) => platform === "ios" && shell !== "browser";

/** Whether `el` or an ancestor is scrolled sideways (a swipe right there scrolls it back, not the page). */
export function scrolledSideways(el: Element | null): boolean {
  for (let n = el; n; n = n.parentElement) if (n.scrollLeft > 0 && n.scrollWidth > n.clientWidth) return true;
  return false;
}

/** A touch at `x` (from the window's left; `inset` = the left safe area) on `target` may start a back swipe. */
export function edgeStart(x: number, target: Element | null, inset = 0): boolean {
  if (x > inset + EDGE_PX) return false;
  if (target?.closest("[data-no-edge-back], input[type=range]")) return false;
  return !scrolledSideways(target);
}

export type Intent = "pending" | "swipe" | "cancel";

/** After moving (dx, dy): still undecided, a swipe right (ours), or anything else (the page's own scroll). */
export function intentOf(dx: number, dy: number): Intent {
  if (Math.abs(dx) < SLOP_PX && Math.abs(dy) < SLOP_PX) return "pending";
  return dx > 0 && dx > Math.abs(dy) ? "swipe" : "cancel";
}

/** On release: back when dragged past a third of the width or flung right. */
export const releaseGoesBack = (dx: number, width: number, velocity: number) => dx > width / 3 || velocity > FLING_PX_MS;

export interface BackState {
  /** A menu, sheet or dialog is open. */
  layer: boolean;
  keyboard: boolean;
  /** The page has a page above it (navigation.parentOf). */
  canGoBack: boolean;
  /** On the 项目 tab's first page. */
  home: boolean;
  /** Back was pressed at home within EXIT_WINDOW_MS. */
  armed: boolean;
}

export type BackStep = "layer" | "keyboard" | "page" | "home" | "arm-exit" | "exit";

/** What Android's back does now, in the design's order. */
export function backStep(s: BackState): BackStep {
  if (s.layer) return "layer";
  if (s.keyboard) return "keyboard";
  if (s.canGoBack) return "page";
  if (!s.home) return "home";
  return s.armed ? "exit" : "arm-exit";
}

// ---- Layers: things back closes before leaving the page -------------------------------------------------------

/** Element Plus dialogs, drawers, message boxes and dropdowns still on screen (ours are in lib/overlay.ts's stack). */
const OPEN_POPUPS = ".el-overlay:not([style*='display: none']), .el-popper[aria-hidden='false'], .el-dropdown__popper[aria-hidden='false']";

const popupOpen = (doc: Document) => doc.querySelector(OPEN_POPUPS) !== null;

export const layerOpen = (doc: Document = document) => overlayCount() > 0 || popupOpen(doc);

/**
 * Closes the top layer: our sheets and menus first (lib/overlay.ts), else Element's own (Escape closes dialogs and
 * menus, a press outside closes poppers). False when nothing could be closed, so back moves on to the next step.
 */
export function closeLayer(doc: Document = document): boolean {
  if (closeTopOverlay()) return true;
  if (!popupOpen(doc)) return false;
  (doc.activeElement ?? doc.body).dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", bubbles: true }));
  if (!popupOpen(doc)) return true;
  for (const type of ["mousedown", "mouseup", "click"]) doc.body.dispatchEvent(new MouseEvent(type, { bubbles: true }));
  return !popupOpen(doc);
}

// ---- iOS edge swipe -------------------------------------------------------------------------------------------

export interface EdgeSwipeOptions {
  /** The element dragged along (the shell's page column). */
  page: () => HTMLElement | null;
  /** Only while this holds (the one-column layout, a page above the current one). */
  canGoBack: () => boolean;
  /** Resolves once the previous page is on screen, so the offset is dropped under it and not over the old page. */
  goBack: () => void | Promise<void>;
  reducedMotion: () => boolean;
  /** The left safe-area inset in px. */
  inset?: () => number;
}

const EASE = "cubic-bezier(.2,.8,.2,1)";

/** Wires the edge swipe to `win`; returns the cleanup. */
export function installEdgeSwipe(win: Window, o: EdgeSwipeOptions): () => void {
  let start: { x: number; y: number } | null = null;
  let intent: Intent = "pending";
  let last = { x: 0, t: 0, v: 0 };
  let el: HTMLElement | null = null;

  const paint = (dx: number, ms = 0) => {
    if (!el) return;
    el.style.transition = ms ? `transform ${ms}ms ${EASE}, box-shadow ${ms}ms ${EASE}` : "none";
    el.style.transform = dx ? `translate3d(${dx}px,0,0)` : "";
    el.style.boxShadow = dx ? "-12px 0 24px rgba(0,0,0,.12)" : "";
  };
  const reset = (node: HTMLElement | null) => {
    if (!node) return;
    node.style.transition = node.style.transform = node.style.boxShadow = "";
  };

  const onStart = (e: TouchEvent) => {
    start = null;
    if (e.touches.length !== 1 || layerOpen(win.document) || !o.canGoBack()) return;
    const t = e.touches[0];
    if (!edgeStart(t.clientX, e.target as Element | null, o.inset?.() ?? 0)) return;
    start = { x: t.clientX, y: t.clientY };
    intent = "pending";
    last = { x: t.clientX, t: e.timeStamp, v: 0 };
  };

  const onMove = (e: TouchEvent) => {
    if (!start) return;
    const t = e.touches[0];
    const dx = t.clientX - start.x;
    if (intent === "pending") {
      intent = intentOf(dx, t.clientY - start.y);
      if (intent === "cancel") return void (start = null);
      if (intent === "pending") return;
      el = o.page();
    }
    e.preventDefault();
    const dt = Math.max(1, e.timeStamp - last.t);
    last = { x: t.clientX, t: e.timeStamp, v: (t.clientX - last.x) / dt };
    paint(Math.max(0, dx));
  };

  const onEnd = () => {
    if (!start || intent !== "swipe") return void (start = null);
    const dx = Math.max(0, last.x - start.x);
    const width = win.innerWidth;
    const back = releaseGoesBack(dx, width, last.v);
    const node = el;
    start = null;
    if (o.reducedMotion()) {
      reset(node);
      if (back) o.goBack();
      return;
    }
    paint(back ? width : 0, SETTLE_MS);
    win.setTimeout(async () => {
      if (back) await o.goBack();
      // The previous page is in place now; drop the offset after it has had a frame.
      win.requestAnimationFrame(() => reset(node));
    }, SETTLE_MS);
  };

  const opts: AddEventListenerOptions = { passive: false };
  win.addEventListener("touchstart", onStart, { passive: true });
  win.addEventListener("touchmove", onMove, opts);
  win.addEventListener("touchend", onEnd);
  win.addEventListener("touchcancel", onEnd);
  return () => {
    win.removeEventListener("touchstart", onStart);
    win.removeEventListener("touchmove", onMove);
    win.removeEventListener("touchend", onEnd);
    win.removeEventListener("touchcancel", onEnd);
  };
}

// ---- Android back button --------------------------------------------------------------------------------------

export interface BackButtonOptions {
  canGoBack: () => boolean;
  goBack: () => void;
  home: () => boolean;
  goHome: () => void;
  /** Shown on the first press at home ("press again to exit"). */
  armExit: () => void;
}

/** One back press: the step to take and taking it; a layer that will not close moves on to the next step. */
export function pressBack(o: BackButtonOptions, armedAt: number, now: number, exit: () => void, doc: Document = document): BackStep {
  const state: BackState = {
    layer: layerOpen(doc),
    keyboard: doc.documentElement.hasAttribute("data-keyboard"),
    canGoBack: o.canGoBack(),
    home: o.home(),
    armed: now - armedAt < EXIT_WINDOW_MS,
  };
  if (state.layer && closeLayer(doc)) return "layer";
  const step = backStep({ ...state, layer: false });
  const ACT: Record<Exclude<BackStep, "layer">, () => void> = {
    keyboard: () => (doc.activeElement as HTMLElement | null)?.blur?.(),
    page: o.goBack,
    home: o.goHome,
    "arm-exit": o.armExit,
    exit,
  };
  ACT[step as Exclude<BackStep, "layer">]();
  return step;
}

/** Takes over Android's back button inside the app (agentTeamsHost.onBackButton, mobile/host.js); returns the
 * cleanup. No-op in a browser, on iOS and in an older shell without it. */
export function installBackButton(win: Window, o: BackButtonOptions): () => void {
  const host = nativeHost(win);
  if (!host?.onBackButton) return () => undefined;
  let armedAt = -Infinity;
  return host.onBackButton(() => {
    const now = Date.now();
    if (pressBack(o, armedAt, now, () => host.exitApp?.()) === "arm-exit") armedAt = now;
  });
}
