// Chat scrolling: reopening a conversation goes back to where it was read (kept per conversation
// in localStorage); new messages scroll into view only while the reader follows the bottom.
// Yields to explicit jumps (useJumpToMessage) so jumping to a turn or card is never overwritten.
import { nextTick, onBeforeUnmount, watch, type Ref } from "vue";
import { useSubtreeActive } from "@/lib/active";
import { isJumping, onConversationJump } from "@/lib/jump";
import { setFollowing } from "./outline/state";
import { readScroll, restoredTop, scrollMarkOf, scrollParent, writeScroll, type ScrollMark } from "@/lib/persist";

const SMOOTH_GUARD_MS = 500;

function centeredTop(box: HTMLElement, el: HTMLElement): number | null {
  if (box.scrollHeight <= box.clientHeight) return null;
  const b = box.getBoundingClientRect();
  const r = el.getBoundingClientRect();
  if (!r.height && r.top === b.top) return null;
  const raw = box.scrollTop + (r.top - b.top) + r.height / 2 - box.clientHeight / 2;
  return Math.max(0, Math.min(box.scrollHeight - box.clientHeight, raw));
}

export function useChatScroll(cid: () => string | undefined, end: Ref<HTMLElement | null>, count: () => number, ready: () => boolean) {
  const active = useSubtreeActive();
  let restored: string | null = null;
  let jumpedCid: string | null = null;
  let following = true;
  /** Also published per conversation (outline/state isFollowing) for the 回到底部 button. */
  const follows = (on: boolean) => {
    following = on;
    const id = cid();
    if (id) setFollowing(id, on);
  };
  let smoothTarget: { top: number; until: number } | null = null;
  let detach: (() => void) | null = null;
  let cancelPending: (() => void) | null = null;

  const restore = () => {
    const box = scrollParent(end.value);
    const id = cid();
    if (!active.value || !id || !ready() || !box || restored === id) return;
    if (isJumping(id) || jumpedCid === id) {
      if (jumpedCid === id) restored = id;
      return;
    }
    restored = id;
    const mark = readScroll(id);
    follows(!mark);
    box.scrollTop = restoredTop(mark, box);
  };

  const follow = () => {
    const id = cid();
    if (active.value && id && !isJumping(id) && restored === id && following) end.value?.scrollIntoView({ block: "end" });
  };

  const listen = () => {
    detach?.();
    detach = null;
    cancelPending = null;
    const id = cid();
    if (!active.value || !id) return;
    const stopJump = onConversationJump(
      id,
      (el) => {
        cancelPending?.();
        jumpedCid = id;
        restored = id;
        follows(false);
        const box = scrollParent(end.value) ?? scrollParent(el);
        if (!box || box.scrollHeight <= box.clientHeight) return;
        const top = centeredTop(box, el);
        const mark = scrollMarkOf({ scrollTop: top ?? box.scrollTop, scrollHeight: box.scrollHeight, clientHeight: box.clientHeight });
        follows(mark.fromBottom === 0);
        smoothTarget = top !== null ? { top, until: performance.now() + SMOOTH_GUARD_MS } : null;
        writeScroll(id, mark);
      },
      () => {
        if (ready()) {
          restore();
          follow();
        }
      },
    );
    const box = scrollParent(end.value);
    if (!box) {
      detach = stopJump;
      return;
    }
    let timer: ReturnType<typeof setTimeout> | null = null;
    let pending: ScrollMark | null = null;
    const cancel = () => {
      if (timer) clearTimeout(timer);
      timer = null;
      pending = null;
    };
    const flush = () => {
      if (!timer) return;
      clearTimeout(timer);
      timer = null;
      if (pending) writeScroll(id, pending);
      pending = null;
    };
    const clearSmooth = () => (smoothTarget = null);
    const onScroll = () => {
      if (!active.value || isJumping(id)) return;
      if (smoothTarget) {
        if (Math.abs(box.scrollTop - smoothTarget.top) > 8 && performance.now() < smoothTarget.until) return;
        smoothTarget = null;
      }
      const mark = scrollMarkOf(box);
      follows(mark.fromBottom === 0);
      pending = mark;
      if (timer) clearTimeout(timer);
      timer = setTimeout(() => {
        timer = null;
        pending = null;
        writeScroll(id, mark);
      }, 200);
    };
    box.addEventListener("scroll", onScroll, { passive: true });
    box.addEventListener("wheel", clearSmooth, { passive: true });
    box.addEventListener("touchstart", clearSmooth, { passive: true });
    // The box itself got shorter or taller (the on-screen keyboard, a growing message box, rotation): a reader at the
    // bottom stays there instead of the newest messages slipping under the composer.
    const pin = () => {
      if (following && restored === id && active.value && !isJumping(id)) box.scrollTop = box.scrollHeight;
    };
    const sizer = typeof ResizeObserver === "function" ? new ResizeObserver(pin) : null;
    sizer?.observe(box);
    cancelPending = cancel;
    detach = () => {
      flush();
      stopJump();
      sizer?.disconnect();
      box.removeEventListener("scroll", onScroll);
      box.removeEventListener("wheel", clearSmooth);
      box.removeEventListener("touchstart", clearSmooth);
      cancelPending = null;
    };
  };

  watch(
    [cid, end, count, ready] as const,
    ([id, , , ok], prev) => {
      if (id !== prev?.[0]) {
        restored = null;
        jumpedCid = null;
        smoothTarget = null;
      }
      listen();
      if (ok) {
        restore();
        follow();
      }
    },
    { immediate: true, flush: "post" },
  );
  watch(active, async (on) => {
    if (!on) {
      detach?.();
      detach = null;
      restored = null;
      jumpedCid = null;
      smoothTarget = null;
      return;
    }
    listen();
    await nextTick();
    if (!active.value) return;
    listen();
    if (ready()) {
      restore();
      follow();
    }
  });
  onBeforeUnmount(() => detach?.());
}
