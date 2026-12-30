import { useIsFetching } from "@tanstack/vue-query";
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { avoid, clampIcon, clampRect, homeIcon, homeRect, resized, type Rect, type Room, type Spot } from "@/lib/browser/floating";

const room = (): Room => ({ width: innerWidth, height: innerHeight });
const visible = (e: HTMLElement) => e.offsetParent !== null && !e.closest("[inert]");
const boxOf = (e: HTMLElement) => e.getBoundingClientRect();

/** The message boxes on screen (and a task page's bar that opens one). */
function messageBoxes(): DOMRect[] {
  const forms = [...document.querySelectorAll<HTMLElement>("[data-main] form textarea")].map((t) => t.closest("form")!);
  return [...forms, ...document.querySelectorAll<HTMLElement>("[data-main] [data-open-chat]")].filter(visible).map(boxOf);
}
/** The column to rest in: left of an open task when the chat beside it is wide enough, else the page's right end. */
function column(): { left: number; right: number } {
  const left = document.querySelector("[data-main]")?.getBoundingClientRect().left ?? 0;
  const task = [...document.querySelectorAll<HTMLElement>("[data-main] aside")].filter(visible).map(boxOf)[0];
  return { left, right: task && task.left - left > 480 ? task.left : innerWidth };
}

/** Follows the pointer from a pointerdown until it is let go, also when the window under it is gone by then. Returns what stops it. */
function dragging(e: PointerEvent, onMove: (dx: number, dy: number) => void, onEnd: () => void): () => void {
  const move = (m: PointerEvent) => onMove(m.clientX - e.clientX, m.clientY - e.clientY);
  const stop = () => {
    window.removeEventListener("pointermove", move);
    window.removeEventListener("pointerup", end);
    window.removeEventListener("pointercancel", end);
  };
  const end = () => {
    stop();
    onEnd();
  };
  (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
  window.addEventListener("pointermove", move);
  window.addEventListener("pointerup", end);
  window.addEventListener("pointercancel", end);
  return stop;
}

export interface Left {
  window?: Rect;
  icon?: Spot;
}
/** After the page has laid itself out. */
const SETTLE_MS = 80;

/** Where the window and its icon are: where the user left them, moved off the message boxes, else the place the page has room for. */
export function useFloating(left: () => Left, keep: (at: Left) => void) {
  const rect = ref<Rect>({ x: 0, y: 0, w: 0 });
  const icon = ref<Spot>({ x: 0, y: 0 });
  /** Stops the drag under way. */
  let held: (() => void) | null = null;
  function drag(e: PointerEvent, onMove: (dx: number, dy: number) => void, onEnd: () => void) {
    if (e.button !== 0) return;
    held?.();
    held = dragging(e, onMove, () => {
      held = null;
      onEnd();
    });
  }
  function settle() {
    if (held) return;
    const { window: at, icon: spot } = left();
    const boxes = messageBoxes();
    rect.value = avoid(at ? clampRect(at, room()) : homeRect(column(), room()), boxes, room());
    icon.value = spot ? clampIcon(spot, room()) : homeIcon(column().right, Math.min(innerHeight, ...boxes.map((b) => b.top)), room());
  }
  settle();
  const later = () => void nextTick(() => setTimeout(settle, SETTLE_MS));
  // It can come up before the page under it has its columns and message boxes.
  const loading = useIsFetching();
  watch(loading, (n) => n || later());
  onMounted(() => {
    window.addEventListener("resize", settle);
    // A message box grows while the user types in it.
    document.addEventListener("input", later);
  });
  onBeforeUnmount(() => {
    held?.();
    window.removeEventListener("resize", settle);
    document.removeEventListener("input", later);
  });

  const drop = () => {
    rect.value = avoid(rect.value, messageBoxes(), room());
    keep({ window: { ...rect.value } });
  };
  let moved = false;
  return {
    rect,
    icon,
    later,
    move(e: PointerEvent) {
      const from = { ...rect.value };
      drag(e, (dx, dy) => (rect.value = clampRect({ ...from, x: from.x + dx, y: from.y + dy }, room())), drop);
    },
    resize(e: PointerEvent, side: "l" | "r") {
      const from = { ...rect.value };
      drag(e, (dx) => (rect.value = resized(from, dx, side, room())), drop);
    },
    moveIcon(e: PointerEvent) {
      moved = false;
      const from = { ...icon.value };
      drag(
        e,
        (dx, dy) => {
          moved ||= Math.hypot(dx, dy) > 4;
          if (moved) icon.value = clampIcon({ x: from.x + dx, y: from.y + dy }, room());
        },
        () => moved && keep({ icon: { ...icon.value } }),
      );
    },
    /** The click that ends a drag of the icon opens nothing. */
    clicked: () => !moved,
  };
}
