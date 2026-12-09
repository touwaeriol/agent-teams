// EventSource with resume: the browser resends Last-Event-ID on its own
// reconnects; when we open a new EventSource (first connect after a snapshot,
// or after the browser gave up) the last seen id goes in `?last_event_id=`
// because EventSource cannot set headers.
//
// `openEventStream` is the framework-free core (tested with a fake EventSource);
// `useEventStream` ties it to a component's lifetime and reactive URL.
import { useQueryClient } from "@tanstack/vue-query";
import { getCurrentScope, onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter, type Ref } from "vue";
import { createFetchEventSource } from "@/lib/fetchSse";
import { frameBatched } from "@/lib/frameBatch";
import { catchUp, holdStream, noteCursor, streamCursor, streamOpened } from "@/lib/liveCache";
import { apiUrl, bearerToken, isNativeClient } from "@/lib/runtimeOrigin";
import { inAppToasts, showNotice } from "@/lib/inAppToasts";
import { emitNotification } from "@/lib/notifications";
import { applyProjectEvent, applyUserEvent, PROJECT_EVENTS, USER_EVENTS } from "./events";
import type { NotificationEventFrame } from "./views";

export type StreamState = "connecting" | "live" | "down";

export function streamUrl(base: string, lastId: string | null, extra: Record<string, string> = {}): string {
  const params = new URLSearchParams(extra);
  if (lastId) params.set("last_event_id", lastId);
  const qs = params.toString();
  return qs ? `${base}${base.includes("?") ? "&" : "?"}${qs}` : base;
}

/** The server sends a `ping` frame every 15 s; this long without any frame means the stream is dead. */
export const STALE_MS = 45_000;

/** Reconnect delay after the browser closed the stream: 1 s, 2 s, 4 s … capped at 30 s. */
export function backoff(attempt: number): number {
  return Math.min(30_000, 1000 * 2 ** Math.max(0, attempt));
}

export interface StreamOptions {
  url: string;
  events: readonly string[];
  onEvent: (type: string, data: unknown, id: string) => void;
  onState: (state: StreamState) => void;
  /** Each connection: resumed = it asked the server to replay from a last seen id. */
  onOpen?: (resumed: boolean) => void;
  /** The last seen id moved (an event or a ping). */
  onCursor?: (id: string) => void;
  /** Resume position for the first connection (e.g. a snapshot's last_event_id). */
  startId?: string | null;
  params?: Record<string, string>;
  /** Injected in tests; default to the browser's EventSource, clock and online/visibility events. */
  create?: (url: string) => EventSource;
  now?: () => number;
  onWake?: (fn: () => void) => () => void;
  onPage?: (hide: () => void, show: () => void) => () => void;
}

/**
 * Opens the stream and keeps it open (with backoff) until the returned close() is called.
 * A proxy or a sleeping laptop can leave an EventSource "open" while nothing arrives any more;
 * a watchdog reopens it from the last id when no frame (not even a ping) came for STALE_MS,
 * and coming back online or to the tab checks at once instead of waiting for a throttled timer.
 */
export function openEventStream(o: StreamOptions): () => void {
  const create = o.create ?? ((u: string) => (isNativeClient() ? createFetchEventSource(apiUrl(u), { token: bearerToken }) : new EventSource(u)));
  const now = o.now ?? Date.now;
  let lastId = o.startId ?? null;
  let source: EventSource | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let attempt = 0;
  let closed = false;
  let seen = now();
  const advance = (e: MessageEvent) => {
    seen = now();
    if (!e.lastEventId || e.lastEventId === lastId) return;
    lastId = e.lastEventId;
    o.onCursor?.(lastId);
  };
  const receive = (type: string) => (e: MessageEvent) => {
    advance(e);
    o.onEvent(type, parse(e.data), e.lastEventId);
  };
  const open = () => {
    seen = now();
    source = create(streamUrl(o.url, lastId, o.params));
    source.onopen = () => {
      seen = now();
      attempt = 0;
      o.onOpen?.(lastId !== null);
      o.onState("live");
    };
    source.onerror = () => {
      if (source?.readyState !== 2) return o.onState("connecting");
      o.onState("down");
      if (!closed) timer = setTimeout(open, backoff(attempt++));
    };
    source.addEventListener("ping", advance as EventListener);
    o.events.forEach((name) => source!.addEventListener(name, receive(name) as EventListener));
  };
  const check = () => {
    if (closed || !source || source.readyState === 2 || now() - seen < STALE_MS) return;
    source.close();
    o.onState("connecting");
    open();
  };
  // Leaving the page closes the stream (an open one keeps the page out of the back/forward cache); coming back
  // from that cache reopens it at once from the last id instead of waiting for the watchdog.
  const suspend = () => {
    clearTimeout(timer);
    source?.close();
    source = null;
  };
  const resume = () => {
    if (closed || source) return;
    o.onState("connecting");
    open();
  };
  open();
  const watchdog = setInterval(check, 10_000);
  const stopWake = (o.onWake ?? onWake)(check);
  const stopPage = (o.onPage ?? onPage)(suspend, resume);
  return () => {
    closed = true;
    clearTimeout(timer);
    clearInterval(watchdog);
    stopWake();
    stopPage();
    source?.close();
  };
}

/** Calls hide when the page is left (pagehide) and show when it comes back from the back/forward cache. */
function onPage(hide: () => void, show: () => void): () => void {
  if (typeof window === "undefined") return () => {};
  const shown = (e: PageTransitionEvent) => e.persisted && show();
  window.addEventListener("pagehide", hide);
  window.addEventListener("pageshow", shown);
  return () => {
    window.removeEventListener("pagehide", hide);
    window.removeEventListener("pageshow", shown);
  };
}

/** Calls fn when the network comes back or the tab becomes visible; returns the unsubscribe. */
function onWake(fn: () => void): () => void {
  if (typeof window === "undefined") return () => {};
  const visible = () => document.visibilityState === "visible" && fn();
  window.addEventListener("online", fn);
  document.addEventListener("visibilitychange", visible);
  return () => {
    window.removeEventListener("online", fn);
    document.removeEventListener("visibilitychange", visible);
  };
}

function parse(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return text;
  }
}

export interface UseStreamOptions {
  url: MaybeRefOrGetter<string | null>;
  events: readonly string[];
  onEvent: (type: string, data: unknown, id: string) => void;
  onOpen?: (resumed: boolean) => void;
  onCursor?: (id: string) => void;
  /** Read when the stream (re)opens for a new URL; not watched. */
  startId?: MaybeRefOrGetter<string | null>;
  params?: MaybeRefOrGetter<Record<string, string> | undefined>;
}

/** The stream for the current URL; reopens when the URL (or params) change, closes on unmount. */
export function useEventStream(o: UseStreamOptions): Ref<StreamState> {
  const state = ref<StreamState>("connecting");
  watch(
    () => [toValue(o.url), JSON.stringify(toValue(o.params) ?? {})] as const,
    ([url, paramKey], _old, onCleanup) => {
      if (!url || (!isNativeClient() && typeof EventSource === "undefined")) return;
      const close = openEventStream({
        url,
        events: o.events,
        startId: toValue(o.startId) ?? null,
        params: JSON.parse(paramKey),
        onEvent: o.onEvent,
        onOpen: o.onOpen,
        onCursor: o.onCursor,
        onState: (s) => (state.value = s),
      });
      onCleanup(close);
    },
    { immediate: true },
  );
  return state;
}

/** Frames applied once per animation frame: members' status ticks come in bursts and each one re-renders the lists. */
const PER_FRAME = new Set(["status"]);

/**
 * The project stream: every frame updates the query cache (events.ts). Switching back to a project
 * resumes from its last event id, so the cache it kept stays covered (lib/liveCache.ts); a fresh
 * start after coverage was lost refetches the project like a reset.
 */
export function useProjectEvents(pid: MaybeRefOrGetter<string | undefined>): Ref<StreamState> {
  const qc = useQueryClient();
  const frames = frameBatched((type: string, p: string, data: unknown) => applyProjectEvent(qc, p, type, data), PER_FRAME);
  if (getCurrentScope()) onScopeDispose(frames.flush);
  watch(
    () => toValue(pid),
    (p, _old, onCleanup) => p && onCleanup(holdStream(p)),
    { immediate: true },
  );
  return useEventStream({
    url: () => (toValue(pid) ? `/api/projects/${toValue(pid)}/events` : null),
    startId: () => streamCursor(toValue(pid) ?? ""),
    events: PROJECT_EVENTS,
    onEvent: (type, data) => frames.push(type, toValue(pid)!, data),
    onCursor: (id) => noteCursor(toValue(pid)!, id),
    onOpen: (resumed) => {
      const p = toValue(pid)!;
      if (streamOpened(p, resumed)) frames.push("reset", p, {});
      else if (!resumed) catchUp(qc, p);
    },
  });
}

/** The user stream (sidebar counts, nodes, notices, system notifications: lib/notifications.ts). */
export function useUserEvents(enabled: MaybeRefOrGetter<boolean>): Ref<StreamState> {
  const qc = useQueryClient();
  return useEventStream({
    url: () => (toValue(enabled) ? "/api/events" : null),
    events: USER_EVENTS,
    onEvent: (type, data) => {
      if (type === "notification") return emitNotification(data as NotificationEventFrame);
      showNotice(inAppToasts, applyUserEvent(qc, type, data));
    },
  });
}
