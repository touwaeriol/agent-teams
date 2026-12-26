// A finger held still on a row for LONG_PRESS_MS (#176): `run` once, and the click its release would make is swallowed.
// Moving (a scroll, a swipe) or a second finger calls it off. A mouse never long-presses.
export const LONG_PRESS_MS = 500;
const SLOP = 8;
const CLICK_GRACE_MS = 300;

export function longPress(e: PointerEvent, run: () => void): void {
  if (e.pointerType === "mouse" || !e.isPrimary) return;
  const row = e.currentTarget as Element;
  let held = false;
  const timer = setTimeout(() => {
    held = true;
    run();
  }, LONG_PRESS_MS);
  const stop = () => {
    clearTimeout(timer);
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", end);
    window.removeEventListener("pointercancel", end);
  };
  const move = (ev: PointerEvent) => {
    if (!held && (ev.pointerId !== e.pointerId || Math.hypot(ev.clientX - e.clientX, ev.clientY - e.clientY) > SLOP)) stop();
  };
  const end = () => {
    stop();
    if (!held) return;
    const swallow = (ev: Event) => row.contains(ev.target as Node) && (ev.preventDefault(), ev.stopPropagation());
    window.addEventListener("click", swallow, { capture: true, once: true });
    setTimeout(() => window.removeEventListener("click", swallow, { capture: true }), CLICK_GRACE_MS);
  };
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", end);
  window.addEventListener("pointercancel", end);
}
