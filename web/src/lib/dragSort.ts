// Reordering a list by dragging its rows, with plain pointer events (no library):
// a mouse drags after moving a few pixels; touch and pen drag after a long press, so a swipe still scrolls.
// Rows carry data-drag-id inside a data-drag-group container; while dragging, `order` gives the
// previewed order and the list re-renders live. On release a changed order goes to `onDrop`; a touch long press
// released without moving goes to `onHold` (the row's menu, #107: one gesture for both, as on iOS).
import { computed, onScopeDispose, ref } from "vue";
import { haptic } from "./haptics";

const MOUSE_SLOP = 4;
const TOUCH_SLOP = 8;
const LONG_PRESS_MS = 400;
const CLICK_GRACE_MS = 300;

/** Moves `id` to index `to` (counted in the list without it). */
export function moveId(ids: readonly string[], id: string, to: number): string[] {
  const rest = ids.filter((x) => x !== id);
  rest.splice(Math.max(0, Math.min(to, rest.length)), 0, id);
  return rest;
}

/** Where the dragged row lands: the number of other rows whose middle is above the pointer. */
export const dropIndex = (mids: readonly number[], y: number): number => mids.filter((m) => m < y).length;

interface Drag {
  container: Element;
  group: string;
  id: string;
  start: readonly string[];
  ids: string[];
  /** A touch long press: no pointer move yet past the slop since it began. */
  held: boolean;
}

export interface DragSortOptions {
  /** False while dragging must not start (e.g. the list is filtered). */
  enabled: () => boolean;
  onDrop: (group: string, ids: string[], before: readonly string[]) => void;
  /** A touch long press released where it began (no drag): open the row's menu. */
  onHold?: (group: string, id: string) => void;
}

export function useDragSort(opts: DragSortOptions) {
  const drag = ref<Drag | null>(null);
  let teardown: (() => void) | null = null;

  /** `items` in the previewed order while one of them is being dragged. */
  function order<T extends { id: string }>(group: string, items: readonly T[]): readonly T[] {
    const d = drag.value;
    if (d?.group !== group) return items;
    const byId = new Map(items.map((i) => [i.id, i]));
    return d.ids.flatMap((id) => byId.get(id) ?? []);
  }

  function follow(y: number) {
    const d = drag.value!;
    const mids = [...d.container.querySelectorAll<HTMLElement>("[data-drag-id]")]
      .filter((el) => el.dataset.dragId !== d.id)
      .map((el) => {
        const r = el.getBoundingClientRect();
        return r.top + r.height / 2;
      });
    const ids = moveId(d.ids, d.id, dropIndex(mids, y));
    if (ids.join() !== d.ids.join()) d.ids = ids;
  }

  function finish(commit: boolean) {
    teardown?.();
    teardown = null;
    const d = drag.value;
    drag.value = null;
    if (!d) return;
    // The release would also click the row's link: swallow that one click.
    const swallow = (e: Event) => d.container.contains(e.target as Node) && (e.preventDefault(), e.stopPropagation());
    window.addEventListener("click", swallow, { capture: true, once: true });
    setTimeout(() => window.removeEventListener("click", swallow, { capture: true }), CLICK_GRACE_MS);
    const moved = d.ids.join() !== d.start.join();
    if (commit && moved) {
      haptic("light");
      opts.onDrop(d.group, d.ids, d.start);
    } else if (commit && d.held) opts.onHold?.(d.group, d.id);
  }

  /** pointerdown on a row: `ids` are the group's rows in their current order. */
  function press(e: PointerEvent, group: string, id: string, ids: readonly string[]) {
    if (!opts.enabled() || e.button !== 0 || teardown) return;
    const container = (e.currentTarget as Element).closest("[data-drag-group]");
    if (!container) return;
    const mouse = e.pointerType === "mouse";
    const x0 = e.clientX;
    const y0 = e.clientY;
    const begin = () => {
      drag.value = { container, group, id, start: [...ids], ids: [...ids], held: !mouse };
      if (!mouse) haptic("medium");
    };
    const timer = mouse ? undefined : setTimeout(begin, LONG_PRESS_MS);
    const move = (ev: PointerEvent) => {
      if (ev.pointerId !== e.pointerId) return;
      const far = Math.hypot(ev.clientX - x0, ev.clientY - y0) > (mouse ? MOUSE_SLOP : TOUCH_SLOP);
      if (!drag.value && far && !mouse) return finish(false); // a swipe: let it scroll
      if (!drag.value && far) begin();
      if (!drag.value) return;
      if (far) drag.value.held = false;
      follow(ev.clientY);
    };
    const up = (ev: PointerEvent) => ev.pointerId === e.pointerId && finish(true);
    const cancel = (ev: PointerEvent) => ev.pointerId === e.pointerId && finish(false);
    // No native link drag or long-press menu while pressed; no scrolling once dragging (touch).
    const stop = (ev: Event) => ev.preventDefault();
    const hold = (ev: Event) => drag.value && ev.preventDefault();
    const listeners: [string, EventListener, AddEventListenerOptions][] = [
      ["pointermove", move as EventListener, {}],
      ["pointerup", up as EventListener, {}],
      ["pointercancel", cancel as EventListener, {}],
      ["touchmove", hold, { passive: false }],
      ["dragstart", stop, {}],
      ["contextmenu", stop, {}],
    ];
    listeners.forEach(([type, fn, o]) => window.addEventListener(type, fn, o));
    teardown = () => {
      clearTimeout(timer);
      listeners.forEach(([type, fn]) => window.removeEventListener(type, fn));
    };
  }

  onScopeDispose(() => finish(false));
  return { order, press, dragging: computed(() => drag.value?.id ?? null) };
}
