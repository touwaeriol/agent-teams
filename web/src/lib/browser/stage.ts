// Pointer and wheel on the picture as the page's own: positions by the picture on screen, moves and wheel steps thinned out.
import { coalesce } from "./coalesce";
import { buttonOf, modifiersOf } from "./keys";
import { toPage, type FrameSize, type MouseButton, type Point, type ViewInput } from "./wire";

export const MOVE_MS = 33;
const WHEEL_MS = 16;
const LINE = 40;

export interface StageDeps {
  /** The picture on screen and the box it is drawn in; null while there is none. */
  picture: () => { frame: FrameSize; box: DOMRect } | null;
  send: (m: ViewInput) => void;
  mac: boolean;
}
type Wheel = Extract<ViewInput, { type: "wheel" }>;

export function stagePointer({ picture, send, mac }: StageDeps) {
  let held: MouseButton | undefined;
  let finger: Point | null = null;
  const moves = coalesce<ViewInput>(MOVE_MS, send);
  const wheels = coalesce<Wheel>(WHEEL_MS, send, (a, b) => ({ ...b, dx: a.dx + b.dx, dy: a.dy + b.dy }));

  const at = (e: { clientX: number; clientY: number }): Point | null => {
    const p = picture();
    return p && toPage({ x: e.clientX, y: e.clientY }, p.box, p.frame);
  };
  /** A press comes after the moves and steps made before it. */
  const press = (e: MouseEvent, action: "down" | "up", button: MouseButton) => {
    const p = at(e);
    if (!p) return;
    moves.flush();
    wheels.flush();
    send({ type: "mouse", action, ...p, button, clicks: Math.max(1, e.detail), modifiers: modifiersOf(e, mac) });
  };
  const step = (e: MouseEvent, p: Point, dx: number, dy: number) => wheels.push({ type: "wheel", ...p, dx, dy, modifiers: modifiersOf(e, mac) });

  return {
    down(e: MouseEvent): boolean {
      const button = buttonOf(e.button);
      if (!button || held || !picture()) return false;
      held = button;
      press(e, "down", button);
      return true;
    },
    move(e: MouseEvent) {
      if (held && e.buttons === 0) {
        press(e, "up", held); // its release went to nobody (a menu of the system, another window)
        held = undefined;
      }
      const p = at(e);
      if (p) moves.push({ type: "mouse", action: "move", ...p, ...(held && { button: held }), modifiers: modifiersOf(e, mac) });
    },
    /** True once the button that went down is up again. */
    up(e: MouseEvent): boolean {
      if (!held || buttonOf(e.button) !== held) return false;
      press(e, "up", held);
      held = undefined;
      return true;
    },
    wheel(e: WheelEvent) {
      const p = at(e);
      const unit = [1, LINE, picture()?.frame.deviceHeight ?? 0][e.deltaMode] ?? 1;
      if (p) step(e, p, e.deltaX * unit, e.deltaY * unit);
    },
    touch(t: Touch | undefined) {
      finger = t ? { x: t.clientX, y: t.clientY } : null;
    },
    /** A finger drawn over the picture scrolls the page under it. */
    drag(e: TouchEvent) {
      const t = e.touches[0];
      const p = t && at(t);
      const pic = picture();
      if (!t || !p || !pic || !finger) return;
      const scale = pic.frame.deviceWidth / pic.box.width;
      wheels.push({ type: "wheel", ...p, dx: (finger.x - t.clientX) * scale, dy: (finger.y - t.clientY) * scale });
      finger = { x: t.clientX, y: t.clientY };
    },
    stop() {
      moves.stop();
      wheels.stop();
    },
  };
}
