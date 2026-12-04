// Window size classes. The layout only follows the window the app gets (and the hinge, if any),
// never the device model or the platform:
//   compact   < 700        one column (phones, narrow split windows, a folded foldable)
//   medium    700 – 1023   two columns: list + detail (small tablets, unfolded foldables)
//   expanded  ≥ 1024       the desktop layout
// Two viewport segments win over the width: side by side (a vertical hinge: dual screens, a
// foldable in book posture) puts the list in the left segment and the page in the right one; stacked
// (a horizontal fold: tabletop posture) the page above the fold and the list with the tab bar below it.
// Either way nothing sits in the hinge (foldBoxes places the shell's columns, sheetBox the sheets).
// usePane() is live (resize, segment and posture changes; folding a phone does not always fire
// orientationchange); the same state is mirrored to <html data-pane data-fold data-posture> for CSS.
// In the Android app the shell's fold (Jetpack WindowManager, lib/host.ts) wins over the browser
// APIs, which a WebView may not have.
import { readonly, ref, type CSSProperties, type Ref } from "vue";
import { HOST_DISPLAY_EVENT, hostDisplay } from "./host";

export type Pane = "compact" | "medium" | "expanded";
/** The hinge between two viewport segments, if the window spans one. */
export type Fold = "none" | "side-by-side" | "stacked";
/** Device Posture API: a foldable half open is "folded". */
export type Posture = "continuous" | "folded";

export const PANE_MEDIUM = 700;
export const PANE_EXPANDED = 1024;
/** Below this height (a phone in landscape) bars get shorter. */
export const SHORT_HEIGHT = 480;

export interface Segment {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface ViewportInfo {
  width: number;
  height: number;
  segments?: readonly Segment[] | null;
  posture?: string;
}

export interface PaneInfo {
  pane: Pane;
  fold: Fold;
  posture: Posture;
  /** Window lower than SHORT_HEIGHT. */
  short: boolean;
  /** The two segments when fold ≠ "none" (first: left / top). */
  segments: readonly Segment[];
}

export function foldOf(segments: readonly Segment[] | null | undefined): Fold {
  if (!segments || segments.length !== 2) return "none";
  const [a, b] = segments;
  return a.x !== b.x ? "side-by-side" : a.y !== b.y ? "stacked" : "none";
}

export function paneByWidth(width: number): Pane {
  return width >= PANE_EXPANDED ? "expanded" : width >= PANE_MEDIUM ? "medium" : "compact";
}

const PANE_OF_FOLD: Record<Exclude<Fold, "none">, Pane> = { "side-by-side": "medium", stacked: "compact" };

export function paneOf(v: ViewportInfo): PaneInfo {
  const fold = foldOf(v.segments);
  return {
    pane: fold === "none" ? paneByWidth(v.width) : PANE_OF_FOLD[fold],
    fold,
    posture: v.posture === "folded" ? "folded" : "continuous",
    short: v.height < SHORT_HEIGHT,
    segments: fold === "none" ? [] : (v.segments ?? []),
  };
}

type SegmentWindow = Window & {
  viewport?: { segments?: readonly Segment[] | null };
  visualViewport: (VisualViewport & { segments?: readonly Segment[] | null }) | null;
  navigator: Navigator & { devicePosture?: { type?: string } & EventTarget };
};

/** The window as layout sees it (the app shell, then the Viewport Segments API: window.viewport, older Chromium visualViewport). */
export function readViewport(win: Window = window): ViewportInfo {
  const w = win as SegmentWindow;
  const host = hostDisplay(win);
  return {
    width: w.innerWidth,
    height: w.innerHeight,
    segments: host.segments ?? w.viewport?.segments ?? w.visualViewport?.segments ?? null,
    posture: host.posture ?? w.navigator.devicePosture?.type,
  };
}

export function applyPane(root: HTMLElement, info: PaneInfo): void {
  root.dataset.pane = info.pane;
  root.dataset.fold = info.fold;
  root.dataset.posture = info.posture;
}

const state = ref<PaneInfo>(paneOf({ width: PANE_EXPANDED, height: 800 }));
let stop: (() => void) | null = null;

/** Keeps the pane state (and <html>) in step with the window; returns the cleanup. Idempotent. */
export function trackPane(win: Window = window): () => void {
  if (stop) return stop;
  const w = win as SegmentWindow;
  const update = () => {
    state.value = paneOf(readViewport(win));
    applyPane(win.document.documentElement, state.value);
  };
  const segmentQueries = ["(horizontal-viewport-segments: 2)", "(vertical-viewport-segments: 2)"]
    .filter(() => typeof w.matchMedia === "function")
    .map((q) => w.matchMedia(q));
  w.addEventListener("resize", update);
  w.addEventListener(HOST_DISPLAY_EVENT, update);
  segmentQueries.forEach((mq) => mq.addEventListener?.("change", update));
  w.navigator.devicePosture?.addEventListener("change", update);
  update();
  stop = () => {
    w.removeEventListener("resize", update);
    w.removeEventListener(HOST_DISPLAY_EVENT, update);
    segmentQueries.forEach((mq) => mq.removeEventListener?.("change", update));
    w.navigator.devicePosture?.removeEventListener("change", update);
    stop = null;
  };
  return stop;
}

/** The live pane state (starts tracking on first use). */
export function usePane(): Readonly<Ref<PaneInfo>> {
  if (!stop && typeof window !== "undefined") trackPane(window);
  return readonly(state) as Readonly<Ref<PaneInfo>>;
}

/** Across a hinge, where the shell's columns go (#107 §3): side by side the list fills the first segment and the page
 * the second; stacked the page is on top and the list (with the tab bar) below. The hinge between them stays empty.
 * The DOM order never changes (only `order`), so the page is not remounted when the device folds. */
export function foldBoxes(info: Pick<PaneInfo, "fold" | "segments">): { frame: CSSProperties; list: CSSProperties; page: CSSProperties } | null {
  const [a, b] = info.segments;
  if (info.fold === "none" || !a || !b) return null;
  if (info.fold === "side-by-side") {
    return { frame: {}, list: { width: `${a.width}px` }, page: { flex: "none", width: `${b.width}px`, marginLeft: `${b.x - a.x - a.width}px` } };
  }
  return {
    frame: { flexDirection: "column" },
    list: { width: "100%", height: `${b.height}px`, marginTop: `${b.y - a.y - a.height}px` },
    page: { flex: "none", order: -1, height: `${a.height}px` },
  };
}
