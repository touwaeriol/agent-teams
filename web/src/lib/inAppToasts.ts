// In-app notification cards (#152), like Slack / Linear / macOS banners: a small card per conversation in the top
// right corner (a slide-down card on phones), gone after DURATION. Hovering the stack pauses every timer; at most MAX
// show, the rest wait (还有 N 条) with their time kept. A new card of the same tag (one conversation) replaces the
// old one in place of a second card: content updated, timer reset, count shown. NotificationToasts.vue draws it.
import { computed, ref } from "vue";
import { $t } from "@/i18n";
import type { Shown } from "./notifications";

export const DURATION = 6000;
export const MAX = 3;
/** How far up (px) a phone card is dragged before it goes. */
export const SWIPE_CLOSE = 40;

export interface Toast extends Shown {
  /** How many notifications this card stands for (merged ones of its tag). */
  count: number;
  tone: "info" | "bad";
}

interface Timer {
  left: number;
  at: number;
  handle?: ReturnType<typeof setTimeout>;
}

export function createToastStack(duration = DURATION, max = MAX) {
  // Newest first; the first `max` show.
  const items = ref<Toast[]>([]);
  const timers = new Map<string, Timer>();
  let paused = false;

  const start = (tag: string, t: Timer) => {
    if (t.handle) return;
    t.at = Date.now();
    t.handle = setTimeout(() => close(tag), t.left);
  };
  const stop = (t: Timer) => {
    if (!t.handle) return;
    clearTimeout(t.handle);
    t.handle = undefined;
    t.left -= Date.now() - t.at;
  };
  // Only shown cards count down, and none while the pointer is on the stack.
  const sync = () =>
    items.value.forEach((n, i) => {
      const t = timers.get(n.tag)!;
      if (i < max && !paused) start(n.tag, t);
      else stop(t);
    });

  function close(tag: string) {
    const t = timers.get(tag);
    if (t) stop(t);
    timers.delete(tag);
    items.value = items.value.filter((n) => n.tag !== tag);
    sync();
  }

  const show = (n: Shown, tone: Toast["tone"] = "info") => {
    const old = items.value.find((x) => x.tag === n.tag);
    if (old) close(n.tag);
    timers.set(n.tag, { left: duration, at: 0 });
    items.value = [{ ...n, tone, count: (old?.count ?? 0) + 1 }, ...items.value];
    sync();
  };

  /** A click on the card: it goes, and its url is where to go. */
  const open = (tag: string) => {
    const url = items.value.find((n) => n.tag === tag)?.url;
    close(tag);
    return url;
  };

  const setPaused = (on: boolean) => {
    paused = on;
    sync();
  };

  return {
    shown: computed(() => items.value.slice(0, max)),
    hidden: computed(() => Math.max(0, items.value.length - max)),
    show,
    close,
    open,
    pause: () => setPaused(true),
    resume: () => setPaused(false),
  };
}

export type ToastStack = ReturnType<typeof createToastStack>;

/** The app's one stack: notification frames (NotificationRuntime) and platform notices (api/sse.ts). */
export const inAppToasts = createToastStack();

/** A user-stream `notice` frame (server: toolsvc notice, approvals showCard, nodegw takeover). */
export interface Notice {
  kind?: string;
  text?: string;
}

/** How a notice kind shows; null: not here (questions and approvals reach the inbox as notification frames). */
const NOTICES: Record<string, { title: () => string; url: string; tone: Toast["tone"] } | null> = {
  question: null,
  approval: null,
  node_takeover: { title: () => $t("节点安全提醒"), url: "/settings/nodes", tone: "bad" },
};
const PLAIN_NOTICE = { title: () => $t("平台"), url: "", tone: "info" as const };

/** Shows a notice as a card (nothing for the kinds the notification frames already cover). */
export function showNotice(stack: ToastStack, n: Notice | undefined) {
  if (!n?.text) return;
  const as = n.kind && Object.hasOwn(NOTICES, n.kind) ? NOTICES[n.kind] : PLAIN_NOTICE;
  if (!as) return;
  stack.show({ tag: `notice:${n.kind ?? ""}`, title: as.title(), body: n.text, url: as.url }, as.tone);
}
