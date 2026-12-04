// Page push / pop in the one-column layout of a phone or tablet (#107 design §4). A deeper page slides in from the
// right (iOS: over the old one, which shifts a third left; Android: the M3 shared axis, 15% and a fade); back reverses it.
// With View Transitions (Safari 18, Chromium 111) both pages move: the page column's scroller is captured as `at-page`
// and the keyframes are in styles/index.css. Elsewhere (iOS 15–17) only the incoming page moves (Web Animations).
// Reduced motion fades instead. Durations and curves are base.css's --motion-* tokens, read from there.
// Not on the desktop, not between tabs or sibling pages, not after the edge swipe (that already moved the page), and
// not for a history move Safari started itself (its own edge swipes animate, back and forward).
import { nextTick } from "vue";
import type { Router } from "vue-router";
import { isTabRoot, parentOf, tabOf } from "./navigation";

export type NavDirection = "push" | "pop";
export type Traversal = "back" | "forward";

const depth = (path: string) => {
  let n = 0;
  for (let p = parentOf(path); p !== null; p = parentOf(p)) n++;
  return n;
};

/** Deeper is a push, shallower a pop; the same depth (a sibling) or another tab's first page (the tab bar) nothing. A
 * history move goes its own way. */
export function directionOf(from: string, to: string, traversal?: Traversal): NavDirection | null {
  if (from === to) return null;
  if (traversal) return traversal === "back" ? "pop" : "push";
  if (isTabRoot(to) && tabOf(to) !== tabOf(from)) return null;
  const d = depth(to) - depth(from);
  return d > 0 ? "push" : d < 0 ? "pop" : null;
}

let skip = false;
let ownBack = false;
/** The next move is already on screen (the edge swipe dragged the page away). */
export const skipNextTransition = () => void (skip = true);
/** The next history back is ours (a back button), not the browser's own swipe. */
export const expectBack = () => void (ownBack = true);

export interface PageTransitionOptions {
  /** The element that moves: the page column's scroller. */
  target: () => HTMLElement | null;
  /** Only while this holds (the one-column layout on a phone or tablet). */
  enabled: () => boolean;
  /** The browser animates its own history moves (Safari's edge swipes, back and forward): leave a traversal we did not
   * start alone. */
  browserAnimatesHistory: boolean;
}

type ViewTransitionDoc = Document & { startViewTransition?: (update: () => Promise<void>) => { finished: Promise<void> } };
const NAME = "at-page";
/** The view transition waits this long at most for the old page's snapshot before the move goes ahead anyway. */
const SNAPSHOT_WAIT_MS = 500;

/** The incoming page alone (no View Transitions): slides in a little and fades in, or only fades with reduced motion. */
export function slideIn(el: HTMLElement | null, dir: NavDirection, doc: Document = document): void {
  if (!el || typeof el.animate !== "function") return;
  const root = doc.documentElement;
  const css = getComputedStyle(root);
  const ms = (name: string) => parseFloat(css.getPropertyValue(name)) || 0;
  if (root.dataset.motion === "reduce") return void el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: ms(dir === "push" ? "--motion-fade" : "--motion-fade-out"), easing: "ease-out" });
  const shift = root.dataset.platform === "android" ? 15 : 30;
  const from = `translateX(${dir === "push" ? shift : -shift}%)`;
  el.animate([{ transform: from, opacity: 0 }, { transform: "none", opacity: 1 }], { duration: ms("--motion-push"), easing: css.getPropertyValue("--ease-push").trim() || "ease-out" });
}

/** One move played as a view transition: its direction mark and named elements are its own, so a later move's survive. */
interface Move {
  /** The router has finished the move: an update callback the browser calls late has nothing left to wait for. */
  done: boolean;
  settle?: () => void;
  named: HTMLElement[];
}

/** Plays the transitions on `router`'s moves; returns the cleanup. */
export function installPageTransitions(router: Router, o: PageTransitionOptions, doc: Document = document): () => void {
  const root = doc.documentElement;
  let traversal: Traversal | undefined;
  // Each move under way, by its target location (the same object reaches the guard and afterEach), so a cancelled
  // move's afterEach ends that move and never the one that replaced it. `vt` is unset when only the new page slides in.
  const pending = new Map<object, { dir: NavDirection; vt?: Move }>();
  let latest: Move | null = null;
  const name = (move: Move, el: HTMLElement | null) => {
    if (!el || move.named.includes(el)) return;
    el.style.setProperty("view-transition-name", NAME);
    move.named.push(el);
  };
  const finish = (move: Move) => {
    move.done = true;
    move.settle?.();
  };
  const clear = (move: Move) => {
    const kept = latest === move ? [] : (latest?.named ?? []);
    move.named.filter((el) => !kept.includes(el)).forEach((el) => el.style.removeProperty("view-transition-name"));
    if (latest !== move) return;
    latest = null;
    delete root.dataset.nav;
  };

  const stopListen = router.options.history.listen((_to, _from, info) => {
    traversal = info.direction === "back" || info.direction === "forward" ? info.direction : undefined;
  });

  function directionFor(from: string, to: string): NavDirection | null {
    const t = traversal;
    const ours = t === "back" && ownBack;
    const skipped = skip;
    traversal = undefined;
    ownBack = skip = false;
    if (skipped || !o.enabled() || (t && !ours && o.browserAnimatesHistory)) return null;
    return directionOf(from, to, t);
  }

  const stopGuard = router.beforeResolve((to, from) => {
    const dir = directionFor(from.path, to.path);
    if (!dir) return;
    const start = (doc as ViewTransitionDoc).startViewTransition;
    if (!start) return void pending.set(to, { dir });
    const move: Move = { done: false, named: [] };
    pending.set(to, { dir, vt: move });
    latest = move;
    return new Promise<void>((ready) => {
      root.dataset.nav = dir;
      name(move, o.target());
      setTimeout(ready, SNAPSHOT_WAIT_MS);
      const update = () => (move.done ? Promise.resolve() : new Promise<void>((done) => ((move.settle = done), ready())));
      void start.call(doc, update).finished.finally(() => clear(move));
    });
  });

  const stopAfter = router.afterEach(async (to, _from, failure) => {
    const entry = pending.get(to);
    if (!entry) return;
    pending.delete(to);
    await nextTick();
    if (entry.vt) {
      if (!failure) name(entry.vt, o.target()); // a page under another shell has a new scroller
      finish(entry.vt);
    } else if (!failure) slideIn(o.target(), entry.dir, doc);
  });

  return () => {
    stopListen();
    stopGuard();
    stopAfter();
    pending.forEach((entry) => entry.vt && finish(entry.vt));
    pending.clear();
    if (latest) clear(latest);
  };
}
