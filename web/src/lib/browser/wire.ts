// The live view's wire format (docs/v2/browser.md §7): pictures as binary messages with a fixed header, the rest as JSON text.
import type { ServerText } from "@/i18n";

export const VIEW_PROTOCOL = "agent-teams-browser";
export const viewPath = (browser: string, tab: string): string => `/api/browsers/${encodeURIComponent(browser)}/tabs/${encodeURIComponent(tab)}/view`;

/** What a picture's header says: its size in pixels and the page's in CSS pixels. */
export interface FrameSize {
  width: number;
  height: number;
  deviceWidth: number;
  deviceHeight: number;
  /** Where the page starts in the picture, CSS pixels. */
  offsetTop: number;
}
export interface Frame extends FrameSize {
  jpeg: Uint8Array<ArrayBuffer>;
}

const HEADER = 24;
const VERSION = 1;
const JPEG = 1;

/** A binary message as a picture; null when it is none this page can show (a newer version, a cut header). */
export function decodeFrame(data: ArrayBuffer): Frame | null {
  if (data.byteLength <= HEADER) return null;
  const v = new DataView(data);
  if (v.getUint8(0) !== VERSION || v.getUint8(1) !== JPEG) return null;
  const size = { width: v.getUint16(4), height: v.getUint16(6), deviceWidth: v.getFloat32(8), deviceHeight: v.getFloat32(12), offsetTop: v.getFloat32(16) };
  if (!size.width || !size.height || !(size.deviceWidth > 0)) return null;
  return { ...size, jpeg: new Uint8Array(data, HEADER) };
}

export interface Point {
  x: number;
  y: number;
}
export interface Box {
  left: number;
  top: number;
  width: number;
  height: number;
}

const within = (n: number, max: number) => Math.round(Math.min(Math.max(n, 0), max) * 100) / 100;

/** Where a point of the window is in the page, by the picture on screen and the box it is drawn in: a drag that leaves the picture stays at its edge. */
export function toPage(at: Point, box: Box, f: FrameSize): Point | null {
  if (!box.width || !box.height) return null;
  const scale = f.deviceWidth / f.width;
  const x = ((at.x - box.left) / box.width) * f.width * scale;
  const y = ((at.y - box.top) / box.height) * f.height * scale - f.offsetTop;
  return { x: within(x, f.deviceWidth), y: within(y, f.height * scale - f.offsetTop) };
}

export interface ViewState {
  url: string;
  title: string;
  loading: boolean;
  canBack: boolean;
  canForward: boolean;
}
export type ViewMessage = { type: "state"; state: ViewState } | { type: "error"; code: string; message: string; text?: ServerText } | { type: "closed"; code: string };

const text = (v: unknown): string => (typeof v === "string" ? v : "");
const words = (v: unknown): ServerText | undefined => (v && typeof v === "object" && "key" in v ? (v as ServerText) : undefined);
const READ: Record<string, (m: Record<string, unknown>) => ViewMessage> = {
  state: (m) => ({ type: "state", state: { url: text(m.url), title: text(m.title), loading: m.loading === true, canBack: m.can_back === true, canForward: m.can_forward === true } }),
  error: (m) => ({ type: "error", code: text(m.code), message: text(m.message), text: words(m.text) }),
  closed: (m) => ({ type: "closed", code: text(m.code) }),
};

/** A text message of the server; null for one this page does not know. */
export function readMessage(data: string): ViewMessage | null {
  try {
    const m = JSON.parse(data) as Record<string, unknown> | null;
    const type = text(m?.type);
    return m && Object.hasOwn(READ, type) ? READ[type]!(m) : null;
  } catch {
    return null;
  }
}

export type MouseButton = "left" | "middle" | "right";
/** What the page sends. */
export type ViewInput =
  | { type: "mouse"; action: "move" | "down" | "up"; x: number; y: number; button?: MouseButton; clicks?: number; modifiers?: number }
  | { type: "wheel"; x: number; y: number; dx: number; dy: number; modifiers?: number }
  | KeyInput
  | { type: "text"; text: string }
  | { type: "navigate"; url: string }
  | { type: "back" | "forward" | "reload" }
  | { type: "size"; width: number; height: number };
export interface KeyInput {
  type: "key";
  action: "down" | "up";
  key: string;
  code: string;
  key_code: number;
  modifiers: number;
}
