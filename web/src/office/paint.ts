// Canvas 2D painter for the big office (floorplan.ts): floors, walls with door gaps, furniture, every
// desk (screen glow by activity), seated people (typing frames, thinking nod, raised hand blink),
// people standing in the lounge and the server racks with blinking LEDs. Text, bubbles and click
// targets are DOM on top (OfficeFloor.vue), so this only draws pixels.
import { composeFrame, DEFAULT_LOOKS_LAYOUT, type Pixel, type ResolvedLook } from "./looks";
import {
  DESK,
  LED,
  PERSON_PX,
  PERSON_TOP,
  RACK_H,
  RACK_SLOTS,
  RACK_W,
  SCREEN,
  wallSpans,
  type Desk,
  type FloorKind,
  type FloorPlan,
  type Furniture,
  type LedColor,
  type Rect,
  type Room,
  type ScreenState,
} from "./floorplan";

type Ctx = CanvasRenderingContext2D;

export type PersonAnim = "typing" | "thinking" | "sit" | "stand";

export interface PaintPerson {
  look: ResolvedLook;
  anim: PersonAnim;
  raised: boolean;
  dim?: boolean;
}

export interface PaintDesk {
  screen: ScreenState;
  person?: PaintPerson;
  dim?: boolean;
}

export interface PaintRack {
  /** One [led, led2] pair per slot (RACK_SLOTS), blinking pairs marked. */
  slots: { led: LedColor; led2: LedColor; blink: boolean }[];
  dim?: boolean;
}

export interface PaintScene {
  desks: Record<string, PaintDesk>;
  lounge: (PaintPerson | null)[];
  racks: PaintRack[];
}

const C = {
  page: "#EDE6D8",
  wood: "#B07D4F",
  woodEdge: "#7A5534",
  darkWood: "#8A6A45",
  monitor: "#3B3F4A",
  monitorEdge: "#23262D",
  chair: "#5F7F6B",
  chairEdge: "#3E5546",
  plant: "#4F8F57",
  plantDark: "#3A6E42",
  pot: "#A0643C",
  rack: "#23262D",
  rackEdge: "#14161B",
  rackSlot: "#2E323C",
};

const FLOORS: Record<FloorKind, (ctx: Ctx, r: Rect) => void> = {
  devPlanks: (ctx, r) => {
    fill(ctx, r, "#E9C997");
    lines(ctx, r, "y", 28, "rgba(150,100,50,0.18)");
    for (let y = r[1], j = 0; y < r[1] + r[3]; y += 28, j++)
      for (let x = r[0] + (j % 2 ? 44 : 0); x < r[0] + r[2]; x += 88) rect(ctx, x, y, 2, 28, "rgba(150,100,50,0.10)");
  },
  greenGrid: (ctx, r) => {
    fill(ctx, r, "#CFE7D5");
    lines(ctx, r, "y", 24, "rgba(60,120,80,0.15)");
    lines(ctx, r, "x", 24, "rgba(60,120,80,0.15)");
  },
  loungeTiles: (ctx, r) => {
    fill(ctx, r, "#F3E9DC");
    lines(ctx, r, "y", 20, "rgba(160,120,90,0.14)");
    lines(ctx, r, "x", 40, "rgba(160,120,90,0.14)");
  },
  serverChecker: (ctx, r) => {
    fill(ctx, r, "#343742");
    for (let y = r[1], j = 0; y < r[1] + r[3]; y += 16, j++)
      for (let x = r[0], i = 0; x < r[0] + r[2]; x += 16, i++) if ((i + j) % 2 === 0) rect(ctx, x, y, 16, 16, "#3E4250");
  },
};

function rect(ctx: Ctx, x: number, y: number, w: number, h: number, color: string) {
  ctx.fillStyle = color;
  ctx.fillRect(x, y, w, h);
}

function fill(ctx: Ctx, r: Rect, color: string) {
  rect(ctx, r[0], r[1], r[2], r[3], color);
}

/** A filled box with an inside border (border-box), the look of every piece of furniture. */
function box(ctx: Ctx, x: number, y: number, w: number, h: number, color: string, edge: string, bw = 3) {
  rect(ctx, x, y, w, h, edge);
  rect(ctx, x + bw, y + bw, w - bw * 2, h - bw * 2, color);
}

function lines(ctx: Ctx, r: Rect, axis: "x" | "y", step: number, color: string) {
  const [x, y, w, h] = r;
  if (axis === "y") for (let p = y + step; p < y + h; p += step) rect(ctx, x, p, w, 2, color);
  else for (let p = x + step; p < x + w; p += step) rect(ctx, p, y, 2, h, color);
}

function drawRoom(ctx: Ctx, room: Room) {
  ctx.save();
  ctx.beginPath();
  ctx.rect(...room.rect);
  ctx.clip();
  FLOORS[room.floor](ctx, room.rect);
  ctx.restore();
  const [x, y, w, h] = room.rect;
  const t = 4;
  for (const [a, b] of wallSpans(room, "n")) rect(ctx, x + a, y, b - a, t, room.wall);
  for (const [a, b] of wallSpans(room, "s")) rect(ctx, x + a, y + h - t, b - a, t, room.wall);
  for (const [a, b] of wallSpans(room, "w")) rect(ctx, x, y + a, t, b - a, room.wall);
  for (const [a, b] of wallSpans(room, "e")) rect(ctx, x + w - t, y + a, t, b - a, room.wall);
}

const FURNITURE: Record<Furniture["kind"], (ctx: Ctx, x: number, y: number) => void> = {
  plantTall: (ctx, x, y) => {
    rect(ctx, x + 6, y + 28, 14, 12, C.pot);
    rect(ctx, x + 2, y, 22, 30, C.plant);
    rect(ctx, x + 8, y + 4, 6, 20, C.plantDark);
  },
  plantBig: (ctx, x, y) => {
    rect(ctx, x + 7, y + 32, 16, 14, C.pot);
    rect(ctx, x, y + 6, 30, 28, C.plant);
    rect(ctx, x + 6, y, 18, 10, C.plant);
    rect(ctx, x + 12, y + 8, 6, 22, C.plantDark);
  },
  sofa: (ctx, x, y) => {
    box(ctx, x, y, 150, 46, "#B5485A", "#7E2F3D", 4);
    rect(ctx, x + 10, y + 8, 60, 18, "#C95D6E");
    rect(ctx, x + 80, y + 8, 60, 18, "#C95D6E");
  },
  coffeeTable: (ctx, x, y) => {
    box(ctx, x, y, 54, 34, C.darkWood, "#5E4630");
    rect(ctx, x + 12, y + 10, 8, 8, "#FFF6E6");
    rect(ctx, x + 32, y + 14, 8, 8, "#FFF6E6");
    rect(ctx, x + 14, y + 12, 4, 4, "#6B4A2E");
  },
  waterCooler: (ctx, x, y) => {
    box(ctx, x, y + 16, 24, 30, "#E6E3DC", "#9A968C", 2);
    rect(ctx, x + 4, y, 16, 18, "#BFE3FF");
  },
};

/** Cached person frames: composing per frame per person would allocate every tick. */
const frames = new Map<string, Pixel[]>();

export function personPixels(look: ResolvedLook, frame: string, raised: boolean): Pixel[] {
  const key = `${look.hash}|${frame}|${raised ? 1 : 0}`;
  let px = frames.get(key);
  if (!px) {
    px = composeFrame(DEFAULT_LOOKS_LAYOUT, look, frame, { overlay: raised ? "raiseHand" : undefined });
    if (frames.size > 600) frames.clear();
    frames.set(key, px);
  }
  return px;
}

const blink = (fps: number, time: number) => Math.floor((time / 1000) * fps * 2) % 2 === 0;

/** The frame and vertical nod for an animation at a time (ms). */
export function animFrame(anim: PersonAnim, time: number): { frame: string; bob: number } {
  if (anim === "typing") return { frame: Math.floor(time / 200) % 2 ? "typeB" : "typeA", bob: 0 };
  if (anim === "thinking") return { frame: "sit", bob: Math.floor(time / 600) % 2 ? 2 : 0 };
  return { frame: anim, bob: 0 };
}

function drawPerson(ctx: Ctx, p: PaintPerson, x: number, y: number, time: number) {
  const { frame, bob } = animFrame(p.anim, time);
  const raised = p.raised && blink(1.5, time);
  ctx.globalAlpha = p.dim ? 0.3 : 1;
  for (const px of personPixels(p.look, frame, raised)) rect(ctx, x + px.x * PERSON_PX, y + bob + px.y * PERSON_PX, PERSON_PX, PERSON_PX, px.color);
  ctx.globalAlpha = 1;
}

function drawDesk(ctx: Ctx, d: Desk, state: PaintDesk | undefined, time: number) {
  const size = DESK[d.size];
  const { x, y } = d;
  const dim = state?.dim || state?.person?.dim;
  ctx.globalAlpha = dim ? 0.35 : 1;
  // chair back behind the person
  box(ctx, x + size.personX - 15, y - 12, 30, 22, C.chair, C.chairEdge, 2);
  ctx.globalAlpha = 1;
  if (state?.person) drawPerson(ctx, { ...state.person, dim }, x + size.personX - 16, y + PERSON_TOP, time);
  ctx.globalAlpha = dim ? 0.35 : 1;
  const top = y + 8;
  const deskH = size.h - 24;
  box(ctx, x, top, size.w, deskH, d.size === "boss" ? C.darkWood : C.wood, C.woodEdge);
  // monitor on the left end, screen towards the room
  const mw = d.size === "run" ? 26 : 32;
  const mh = d.size === "run" ? 20 : 24;
  box(ctx, x + 6, top - mh + 10, mw, mh, C.monitor, C.monitorEdge);
  const screen = state?.screen ?? "off";
  const glowOn = screen !== "waiting" || blink(1, time);
  rect(ctx, x + 10, top - mh + 14, mw - 8, mh - 8, glowOn ? SCREEN[screen] : SCREEN.off);
  rect(ctx, x + 6 + mw / 2 - 3, top + 10, 6, 4, C.monitorEdge);
  // keyboard in front of the seat
  if (state?.person) rect(ctx, x + size.personX - 12, top + 6, 24, 5, "#E6E3DC");
  ctx.globalAlpha = 1;
}

function drawRack(ctx: Ctx, at: { x: number; y: number; k: number }, rack: PaintRack, time: number) {
  const { x, y, k } = at;
  ctx.globalAlpha = rack.dim ? 0.35 : 1;
  box(ctx, x, y, RACK_W * k, RACK_H * k, C.rack, C.rackEdge, Math.max(2, 3 * k));
  rack.slots.slice(0, RACK_SLOTS).forEach((s, j) => {
    const sy = y + (10 + j * 26) * k;
    rect(ctx, x + 10 * k, sy, 36 * k, 10 * k, C.rackSlot);
    const on = !s.blink || blink(2, time + j * 170);
    rect(ctx, x + 14 * k, sy + 2 * k, 5 * k, 5 * k, on ? LED[s.led] : LED.off);
    rect(ctx, x + 22 * k, sy + 2 * k, 5 * k, 5 * k, LED[s.led2]);
  });
  rect(ctx, x + 10 * k, y + 112 * k - 6 * k, 36 * k, 2 * k, C.rackSlot);
  ctx.globalAlpha = 1;
}

/** Paints the whole office for one tick (time in ms drives typing, nods, hand raise and LED blink). */
export function paintOffice(ctx: Ctx, plan: FloorPlan, scene: PaintScene, time: number): void {
  ctx.imageSmoothingEnabled = false;
  rect(ctx, 0, 0, plan.width, plan.height, C.page);
  for (const room of plan.rooms) drawRoom(ctx, room);
  for (const f of plan.furniture) FURNITURE[f.kind](ctx, f.x, f.y);
  for (const d of [plan.coordDesk, ...plan.leadDesks, ...plan.runDesks]) drawDesk(ctx, d, scene.desks[d.key], time);
  plan.loungeSpots.forEach((spot, i) => {
    const p = scene.lounge[i];
    if (p) drawPerson(ctx, p, spot.x, spot.y, time);
  });
  plan.rackSpots.forEach((at, i) => {
    const r = scene.racks[i];
    if (r) drawRack(ctx, at, r, time);
  });
}

/** Whether anything in the scene moves (no movement: one paint is enough). */
export function sceneAnimates(scene: PaintScene): boolean {
  const moves = (p?: PaintPerson | null) => Boolean(p && (p.anim === "typing" || p.anim === "thinking" || p.raised));
  return (
    Object.values(scene.desks).some((d) => moves(d.person) || d.screen === "waiting") ||
    scene.lounge.some(moves) ||
    scene.racks.some((r) => r.slots.some((s) => s.blink))
  );
}
