import { onBeforeUnmount, ref, shallowRef, watch } from "vue";
import { coalesce } from "@/lib/browser/coalesce";
import { browserDeps, openLink, type Link, type LinkState } from "@/lib/browser/connection";
import { painter } from "@/lib/browser/painter";
import type { FrameSize, ViewInput, ViewState } from "@/lib/browser/wire";
import { serverText } from "@/i18n";
import { toast } from "@/lib/toast";

export interface LiveTarget {
  browser: string;
  tab: string;
}
const SIZE_MS = 250;
/** The server closed the view though the list still has the tab: asked again after this. */
const REOPEN_MS = 2000;

/** The live view of the target's tab, drawn in `canvas`: another target lets the old one go. onLost: what the list says of it may be old. */
export function useLiveView(target: () => LiveTarget | null, onLost: () => void) {
  const link = ref<LinkState>("connecting");
  const canvas = shallowRef<HTMLCanvasElement | null>(null);
  /** The picture on screen; null before the first one. */
  const frame = shallowRef<FrameSize | null>(null);
  const page = shallowRef<ViewState | null>(null);
  const reopened = ref(0);
  let live: Link | null = null;
  let shown = { width: 0, height: 0 };
  const send = (m: ViewInput) => live?.send(m);
  const sizes = coalesce<{ width: number; height: number }>(SIZE_MS, (s) => send({ type: "size", ...s }));

  watch(
    () => {
      const t = target();
      return t && ([t.browser, t.tab, reopened.value] as const).join("\n");
    },
    (key, _old, onCleanup) => {
      frame.value = page.value = null;
      link.value = "connecting";
      if (!key) return;
      const { browser, tab } = target()!;
      const paint = painter(() => canvas.value, (f) => (frame.value = f));
      let timer: ReturnType<typeof setTimeout> | undefined;
      const own = openLink(browserDeps(browser, tab), {
        onFrame: paint.show,
        onMessage: (m) => {
          if (m.type === "state") page.value = m.state;
          if (m.type === "error") toast.error(serverText({ key: m.message }, m.message));
        },
        onState: (s) => {
          link.value = s;
          if (s === "live" && shown.width) send({ type: "size", ...shown });
          if (s === "lost" || s === "ended") onLost();
          if (s === "ended") timer = setTimeout(() => reopened.value++, REOPEN_MS);
        },
      });
      live = own;
      onCleanup(() => {
        clearTimeout(timer);
        paint.stop();
        own.close();
        if (live === own) live = null;
      });
    },
    { immediate: true },
  );
  onBeforeUnmount(sizes.stop);

  return {
    link,
    canvas,
    frame,
    page,
    send,
    /** How large the picture is on screen, CSS pixels: the server sends it no larger. */
    fit(w: number, h: number) {
      const dpr = window.devicePixelRatio || 1;
      const next = { width: Math.round(w * dpr), height: Math.round(h * dpr) };
      if (!next.width || (next.width === shown.width && next.height === shown.height)) return;
      shown = next;
      sizes.push(next);
    },
  };
}
export type LiveView = ReturnType<typeof useLiveView>;
