// Geometry of the one big office (1180 × 860 at the base headcount): four rooms (开发区, 项目统筹室,
// 茶水休息区, 服务器机房), their floors, walls with door gaps, furniture and every desk / lounge spot /
// rack slot. Pure numbers: it grows rows when there are more leads, runs or servers than the base
// layout seats, and never depends on who sits where (paint.ts and the overlay place people on it).

export type Rect = [x: number, y: number, w: number, h: number];
export type FloorKind = "devPlanks" | "greenGrid" | "loungeTiles" | "serverChecker";
export type RoomId = "dev" | "coordinator" | "lounge" | "machine";

export interface Door {
  side: "n" | "s" | "e" | "w";
  offset: number;
  width: number;
}

export interface Room {
  id: RoomId;
  rect: Rect;
  floor: FloorKind;
  wall: string;
  doors: Door[];
}

export type DeskSize = "lead" | "run" | "boss";

/** A desk's top-left anchor; the person sits behind it (see DESK). */
export interface Desk {
  key: string;
  size: DeskSize;
  x: number;
  y: number;
}

export interface Spot {
  x: number;
  y: number;
}

/** A rack's top-left anchor and its scale (1 = 56 × 120). */
export interface RackSpot {
  x: number;
  y: number;
  k: number;
}

export type FurnitureKind = "plantTall" | "plantBig" | "sofa" | "coffeeTable" | "waterCooler";

export interface Furniture {
  kind: FurnitureKind;
  x: number;
  y: number;
}

export interface FloorPlan {
  width: number;
  height: number;
  rooms: Room[];
  leadDesks: Desk[];
  runDesks: Desk[];
  coordDesk: Desk;
  loungeSpots: Spot[];
  rackSpots: RackSpot[];
  furniture: Furniture[];
  /** Where the 子代理开放工位 caption sits (between the lead row and the run grid). */
  runsCaption: Spot;
  legend: Spot;
}

export const OFFICE_WIDTH = 1180;
export const OFFICE_BASE_HEIGHT = 860;

/** Base headcount drawn even when nobody works: 4 lead desks, 3 × 6 run desks, 6 lounge spots. */
export const LEAD_COLS = 4;
export const MIN_LEAD_DESKS = 4;
export const RUN_COLS = 6;
export const MIN_RUN_DESKS = 18;
export const LOUNGE_SPOTS = 6;

/** Desk sprite sizes and where the seated person and the bubble go, relative to the desk anchor. */
export const DESK: Record<DeskSize, { w: number; h: number; personX: number; cellW: number }> = {
  lead: { w: 112, h: 58, personX: 56, cellW: 160 },
  boss: { w: 132, h: 58, personX: 66, cellW: 200 },
  run: { w: 84, h: 50, personX: 46, cellW: 104 },
};
/** The person sprite is drawn at this pixel size (11 × 14 cells → 33 × 42). */
export const PERSON_PX = 3;
export const PERSON_W = 11 * PERSON_PX;
export const PERSON_H = 14 * PERSON_PX;
/** Person top relative to the desk anchor: the desk top hides the legs. */
export const PERSON_TOP = -30;
/** Bubble baseline (above the head) and nametag top (under the desk), relative to the desk anchor. */
export const BUBBLE_Y = -36;
export const NAMETAG_Y: Record<DeskSize, number> = { lead: 44, boss: 44, run: 36 };

export const RACK_W = 56;
export const RACK_H = 120;
export const RACK_SLOTS = 4;

const PAD = 16;
const DEV_X = PAD;
const DEV_W = 704;
const RIGHT_X = DEV_X + DEV_W + PAD; // 736
const RIGHT_W = OFFICE_WIDTH - RIGHT_X - PAD; // 428
const COORD_H = 220;
const LEAD_STEP_X = 168;
const LEAD_ROW_H = 140;
const LEAD_TOP = 60;
const RUN_STEP_X = 112;
const RUN_ROW_H = 118;
const LOUNGE_MIN_H = 208;

const rows = (n: number, min: number, cols: number) => Math.ceil(Math.max(n, min) / cols);

/** Machine room columns for n servers: 2 up to 4, 3 up to 9, then 4. */
export function rackColumns(n: number): number {
  if (n <= 4) return 2;
  if (n <= 9) return 3;
  return 4;
}

function deskGrid(prefix: string, size: DeskSize, count: number, cols: number, x0: number, y0: number, stepX: number, stepY: number): Desk[] {
  return Array.from({ length: count }, (_, i) => ({
    key: `${prefix}${i}`,
    size,
    x: x0 + (i % cols) * stepX,
    y: y0 + Math.floor(i / cols) * stepY,
  }));
}

function placeRacks(n: number, room: Rect): RackSpot[] {
  if (n <= 0) return [];
  const [rx, ry, rw, rh] = room;
  const cols = rackColumns(n);
  const lines = Math.ceil(n / cols);
  const inner: Rect = [rx + 20, ry + 52, rw - 40, rh - 72];
  const cellW = inner[2] / cols;
  const cellH = Math.min(176, inner[3] / lines);
  const k = Math.min(1, cellW / (RACK_W + 50), (cellH - 32) / RACK_H);
  return Array.from({ length: n }, (_, i) => ({
    x: Math.round(inner[0] + (i % cols) * cellW + (cellW - RACK_W * k) / 2),
    y: Math.round(inner[1] + Math.floor(i / cols) * cellH),
    k,
  }));
}

/** Lays the office out for this many leads, runs and servers (empty desks fill the base headcount). */
export function planFloor(counts: { leads: number; runs: number; racks: number }): FloorPlan {
  const leadRows = rows(counts.leads, MIN_LEAD_DESKS, LEAD_COLS);
  const runRows = rows(counts.runs, MIN_RUN_DESKS, RUN_COLS);
  const runsTop = LEAD_TOP + leadRows * LEAD_ROW_H + 20;
  const devBottom = runsTop + 50 + runRows * RUN_ROW_H - 4;
  const loungeY = devBottom + PAD;
  const height = Math.max(OFFICE_BASE_HEIGHT, loungeY + LOUNGE_MIN_H + PAD);
  const loungeH = height - PAD - loungeY;
  const machineY = PAD + COORD_H + PAD;
  const machine: Rect = [RIGHT_X, machineY, RIGHT_W, height - PAD - machineY];
  const lounge: Rect = [DEV_X, loungeY, DEV_W, loungeH];
  const coord: Rect = [RIGHT_X, PAD, RIGHT_W, COORD_H];
  const dev: Rect = [DEV_X, PAD, DEV_W, devBottom - PAD];

  const rooms: Room[] = [
    { id: "dev", rect: dev, floor: "devPlanks", wall: "#8A6A45", doors: [{ side: "e", offset: 120, width: 28 }, { side: "s", offset: 352, width: 44 }] },
    { id: "coordinator", rect: coord, floor: "greenGrid", wall: "#6E9C7A", doors: [{ side: "w", offset: 104, width: 28 }] },
    { id: "lounge", rect: lounge, floor: "loungeTiles", wall: "#B49A7C", doors: [{ side: "n", offset: 352, width: 44 }] },
    { id: "machine", rect: machine, floor: "serverChecker", wall: "#23262D", doors: [{ side: "w", offset: 60, width: 28 }] },
  ];

  const leadCount = leadRows * LEAD_COLS;
  const runCount = runRows * RUN_COLS;
  const leadDesks = deskGrid("lead", "lead", leadCount, LEAD_COLS, DEV_X + 40, LEAD_TOP + 56, LEAD_STEP_X, LEAD_ROW_H);
  const runDesks = deskGrid("run", "run", runCount, RUN_COLS, DEV_X + 38, runsTop + 50, RUN_STEP_X, RUN_ROW_H);

  const loungeSpots = Array.from({ length: LOUNGE_SPOTS }, (_, i) => ({ x: lounge[0] + 40 + i * 76, y: lounge[1] + 58 }));

  return {
    width: OFFICE_WIDTH,
    height,
    rooms,
    leadDesks,
    runDesks,
    coordDesk: { key: "coord", size: "boss", x: coord[0] + 148, y: coord[1] + 112 },
    loungeSpots,
    rackSpots: placeRacks(counts.racks, machine),
    furniture: [
      { kind: "plantTall", x: dev[0] + dev[2] - 40, y: dev[1] + 10 },
      { kind: "plantTall", x: dev[0] + 10, y: runsTop + 4 },
      { kind: "plantTall", x: coord[0] + coord[2] - 40, y: coord[1] + 40 },
      { kind: "plantBig", x: coord[0] + 16, y: coord[1] + 150 },
      { kind: "waterCooler", x: coord[0] + 30, y: coord[1] + 40 },
      { kind: "sofa", x: lounge[0] + 40, y: lounge[1] + lounge[3] - 62 },
      { kind: "coffeeTable", x: lounge[0] + 220, y: lounge[1] + lounge[3] - 58 },
      { kind: "plantBig", x: lounge[0] + 300, y: lounge[1] + lounge[3] - 66 },
    ],
    runsCaption: { x: DEV_X + 14, y: runsTop },
    legend: { x: lounge[0] + 498, y: lounge[1] + 36 },
  };
}

/** Wall segments of one side with the door gaps cut out: [start, end] along the side. */
export function wallSpans(room: Room, side: Door["side"]): [number, number][] {
  const len = side === "n" || side === "s" ? room.rect[2] : room.rect[3];
  const gaps = room.doors
    .filter((d) => d.side === side)
    .map((d): [number, number] => [d.offset - d.width / 2, d.offset + d.width / 2])
    .sort((a, b) => a[0] - b[0]);
  const spans: [number, number][] = [];
  let cur = 0;
  for (const [a, b] of gaps) {
    if (a > cur) spans.push([cur, a]);
    cur = Math.max(cur, b);
  }
  if (cur < len) spans.push([cur, len]);
  return spans;
}

/** Screen glow per activity (legend in the lounge). */
export const SCREEN = {
  off: "#3B3F4A",
  typing: "#9BE3B0",
  reading: "#C2B6F0",
  running: "#F5C08A",
  thinking: "#BFE3FF",
  waiting: "#F2C14E",
  broken: "#E5484D",
} as const;
export type ScreenState = keyof typeof SCREEN;

export const LED = { on: "#5FD08A", parked: "#2E7D4F", queued: "#F2C14E", off: "#2E323C", error: "#E5484D" } as const;
export type LedColor = keyof typeof LED;
