// One tab's live view: opens the socket, opens it again when it drops (with backoff), and lets it go while the page is
// hidden. Nothing sent or received is logged.
import { csrfToken } from "@/api/client";
import { socketAuth, socketUrl } from "@/lib/runtimeOrigin";
import { decodeFrame, readMessage, VIEW_PROTOCOL, viewPath, type Frame, type ViewInput, type ViewMessage } from "./wire";

/** lost: it dropped and is being opened again; ended: the server closed the tab or its browser. */
export type LinkState = "connecting" | "live" | "lost" | "ended";

export interface LinkHandlers {
  onFrame: (f: Frame) => void;
  onMessage: (m: ViewMessage) => void;
  onState: (s: LinkState) => void;
}
export interface LinkDeps {
  open: () => WebSocket;
  hidden: () => boolean;
  /** The page is shown or hidden, or the network is back. Returns the unsubscribe. */
  onWake: (fn: () => void) => () => void;
}

const FIRST_MS = 500;
const MAX_MS = 15_000;
export const retryDelay = (attempt: number): number => Math.min(MAX_MS, FIRST_MS * 2 ** attempt);

export function browserDeps(browser: string, tab: string): LinkDeps {
  return {
    open: () => new WebSocket(socketUrl(viewPath(browser, tab)), [VIEW_PROTOCOL, socketAuth(csrfToken())]),
    hidden: () => document.visibilityState === "hidden",
    onWake(fn) {
      document.addEventListener("visibilitychange", fn);
      window.addEventListener("online", fn);
      return () => {
        document.removeEventListener("visibilitychange", fn);
        window.removeEventListener("online", fn);
      };
    },
  };
}

export function openLink(deps: LinkDeps, h: LinkHandlers) {
  let ws: WebSocket | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let attempt = 0;
  let over = false;

  function drop() {
    clearTimeout(timer);
    const old = ws;
    ws = null;
    if (!old) return;
    old.onmessage = old.onclose = old.onerror = null;
    old.close(1000);
  }
  function end() {
    over = true;
    drop();
    stopWake();
  }
  function lost() {
    ws = null;
    h.onState("lost");
    clearTimeout(timer);
    if (!deps.hidden()) timer = setTimeout(connect, retryDelay(attempt++));
  }
  /** The first message, not the handshake, shows that the tab is there. */
  function arrived() {
    attempt = 0;
    h.onState("live");
  }
  function receive(data: unknown) {
    if (data instanceof ArrayBuffer) {
      const frame = decodeFrame(data);
      if (frame) h.onFrame(frame);
      return;
    }
    const m = typeof data === "string" ? readMessage(data) : null;
    if (!m) return;
    h.onMessage(m);
    if (m.type !== "closed") return;
    end();
    h.onState("ended");
  }
  function connect() {
    try {
      ws = deps.open();
    } catch {
      return lost();
    }
    ws.binaryType = "arraybuffer";
    let first = true;
    ws.onmessage = (e) => {
      if (first) arrived();
      first = false;
      receive(e.data);
    };
    ws.onclose = lost;
  }
  const stopWake = deps.onWake(() => {
    if (over) return;
    if (deps.hidden()) return drop();
    if (ws) return;
    clearTimeout(timer);
    attempt = 0;
    connect();
  });

  h.onState("connecting");
  if (!deps.hidden()) connect();
  return {
    /** Dropped while the socket is not open: a click made then would land on another page later. */
    send(m: ViewInput) {
      if (ws?.readyState === 1) ws.send(JSON.stringify(m));
    },
    close: end,
  };
}
export type Link = ReturnType<typeof openLink>;
