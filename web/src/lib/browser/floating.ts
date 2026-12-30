// Where the floating picture may be: inside the app's window, and not on a message box.

export interface Rect {
  x: number;
  y: number;
  w: number;
}
export interface Spot {
  x: number;
  y: number;
}
export interface Room {
  width: number;
  height: number;
}
type Box = Pick<DOMRect, "left" | "right" | "top" | "bottom">;

/** The small window's header and tab strip above the picture. */
const HEAD = 86;
export const ICON = 48;
const MIN = 360;
const MAX = 960;
const GAP = 12;
const EDGE = 8;
export const heightOf = (w: number): number => w / 1.6 + HEAD;
const between = (v: number, min: number, max: number) => Math.min(Math.max(v, min), Math.max(min, max));

export function clampRect(r: Rect, room: Room): Rect {
  const w = between(r.w, MIN, Math.min(MAX, room.width - 2 * EDGE, (room.height - 2 * EDGE - HEAD) * 1.6));
  return { w, x: between(r.x, EDGE, room.width - w - EDGE), y: between(r.y, EDGE, room.height - heightOf(w) - EDGE) };
}
export const clampIcon = (at: Spot, room: Room): Spot => ({ x: between(at.x, EDGE, room.width - ICON - EDGE), y: between(at.y, EDGE, room.height - ICON - EDGE) });

/** Moved up until it covers none of the message boxes. */
export function avoid(r: Rect, boxes: readonly Box[], room: Room): Rect {
  const bottom = r.y + heightOf(r.w);
  const hit = boxes.filter((b) => b.left < r.x + r.w && b.right > r.x && b.top < bottom && b.bottom > r.y);
  return hit.length ? clampRect({ ...r, y: Math.min(...hit.map((b) => b.top)) - GAP - heightOf(r.w) }, room) : r;
}

/** Resized by a lower corner: the other side stays where it is. */
export function resized(from: Rect, dx: number, side: "l" | "r", room: Room): Rect {
  const { w } = clampRect({ ...from, w: from.w + (side === "r" ? dx : -dx) }, room);
  return clampRect({ ...from, w, x: side === "r" ? from.x : from.x + from.w - w }, room);
}

/** Where it rests until the user moves it: at the bottom right of the page's column. */
export function homeRect(column: { left: number; right: number }, room: Room): Rect {
  const w = Math.min(560, column.right - column.left - 32);
  return clampRect({ w, x: column.right - w - 16, y: room.height - heightOf(w) - 16 }, room);
}
/** Above the round button that counts what waits for the user. */
export const homeIcon = (right: number, floor: number, room: Room): Spot => clampIcon({ x: right - ICON - 50, y: floor - ICON - 122 }, room);
