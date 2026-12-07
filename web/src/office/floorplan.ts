// Geometry of the one big office, laid out for the viewport it gets (no fixed size): four rooms
// (开发区, 项目统筹室, 茶水休息区, 服务器机房), their floors, walls with door gaps, furniture and every
// desk / lounge spot / rack slot. Wide screens put 开发区 + 休息区 on the left and 统筹室 + 机房 on the
// right; narrow ones (< NARROW_WIDTH) stack the rooms full width. Desk columns follow the room's
// width, rows fill its height (more when more people work), rack columns follow the machine room's
// width; the plan grows taller than the viewport only when it must (the floor then scrolls). Pure
// numbers, independent of who sits where (paint.ts and the overlay place people on it).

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
  legend: Spot;
}

/** Used until the floor has measured its container (tests, first paint). */
export const DEFAULT_VIEWPORT = { width: 1180, height: 860 } as const;
/** Below this width the rooms stack in one column. */
export const NARROW_WIDTH = 680;

/** Base headcount drawn even when nobody works: at least 4 lead desks and 18 open desks. */
export const MIN_LEAD_DESKS = 4;
export const MIN_RUN_DESKS = 18;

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

/** Grid cells: a lead desk with doorplate, an open desk with bubble and nametag, a rack with its plate. */
export const LEAD_CELL = { w: 168, h: 140 };
export const RUN_CELL = { w: 108, h: 118 };
const RACK_CELL_W = RACK_W + 50;
const RACK_MIN_K = 0.5;
const COORD_H = 220;
const COORD_NARROW_H = 176;
const LOUNGE_MIN_H = 208;
const LOUNGE_NARROW_H = 270;
const LOUNGE_SPOT_W = 76;
const LEGEND_W = 206;

const cols = (w: number, cell: number) => Math.max(1, Math.floor(w / cell));

/** Desks of one grid, centred in the room's width. */
function deskGrid(prefix: string, size: DeskSize, count: number, n: number, room: { x: number; w: number }, y0: number, cell: { w: number; h: number }): Desk[] {
  const x0 = room.x + (room.w - n * cell.w) / 2 + (cell.w - DESK[size].w) / 2;
  return Array.from({ length: count }, (_, i) => ({ key: `${prefix}${i}`, size, x: Math.round(x0 + (i % n) * cell.w), y: y0 + Math.floor(i / n) * cell.h }));
}

/**
 * 开发区 at (x, y), w wide: a lead row (more rows for more threads), then the open desks, as many
 * columns as fit and as many rows as fill minH (never fewer than the people need).
 */
function devRoom(x: number, y: number, w: number, minH: number, leads: number, runs: number, narrow = false) {
  const inner = { x: x + 16, w: w - 32 };
  const leadCell = narrow ? { ...LEAD_CELL, w: DESK.lead.cellW } : LEAD_CELL;
  const leadCols = cols(inner.w, leadCell.w);
  // Phones pack leads two a row and only fill the rows the people need: the machine room stays near the first screen
  const leadRows = Math.ceil(Math.max(leads, narrow ? 1 : MIN_LEAD_DESKS, leadCols) / leadCols);
  const runCols = cols(inner.w, RUN_CELL.w);
  const runsTop = y + 44 + leadRows * LEAD_CELL.h + 20;
  const needRows = Math.ceil(Math.max(runs, narrow ? 1 : MIN_RUN_DESKS) / runCols);
  const fitRows = Math.floor((y + minH - runsTop - 46) / RUN_CELL.h);
  const runRows = Math.max(needRows, fitRows, 1);
  return {
    rect: [x, y, w, runsTop + 46 + runRows * RUN_CELL.h - y] as Rect,
    leadDesks: deskGrid("lead", "lead", leadRows * leadCols, leadCols, inner, y + 100, leadCell),
    runDesks: deskGrid("run", "run", runRows * runCols, runCols, inner, runsTop + 50, RUN_CELL),
    runsTop,
  };
}

/** Rows of racks the machine room needs at the smallest rack scale (its minimum height). */
function machineMinH(n: number, w: number): number {
  const rows = Math.ceil(Math.max(1, n) / Math.min(Math.max(1, n), cols(w - 40, RACK_CELL_W)));
  return 72 + rows * (RACK_H * RACK_MIN_K + 34);
}

function placeRacks(n: number, room: Rect): RackSpot[] {
  if (n <= 0) return [];
  const [rx, ry, rw, rh] = room;
  const inner: Rect = [rx + 20, ry + 52, rw - 40, rh - 72];
  const perRow = Math.min(n, cols(inner[2], RACK_CELL_W));
  const lines = Math.ceil(n / perRow);
  const cellW = inner[2] / perRow;
  const cellH = Math.min(176, inner[3] / lines);
  const k = Math.max(RACK_MIN_K, Math.min(1, cellW / RACK_CELL_W, (cellH - 34) / RACK_H));
  return Array.from({ length: n }, (_, i) => ({
    x: Math.round(inner[0] + (i % perRow) * cellW + (cellW - RACK_W * k) / 2),
    y: Math.round(inner[1] + Math.floor(i / perRow) * cellH),
    k,
  }));
}

/** 茶水休息区: standing spots in a row, the legend beside them (or below on narrow rooms), sofa at the bottom. */
function loungeRoom(r: Rect) {
  const [x, y, w, h] = r;
  const side = w >= 520;
  const spots = Math.max(1, Math.min(12, Math.floor((w - 40 - (side ? LEGEND_W : 0)) / LOUNGE_SPOT_W)));
  return {
    spots: Array.from({ length: spots }, (_, i) => ({ x: x + 40 + i * LOUNGE_SPOT_W, y: y + 58 })),
    legend: side ? { x: x + w - LEGEND_W, y: y + 36 } : { x: x + 16, y: y + 128 },
    furniture: [
      { kind: "sofa", x: x + 40, y: y + h - 62 },
      { kind: "coffeeTable", x: x + 220, y: y + h - 58 },
      ...(w >= 340 ? [{ kind: "plantBig", x: x + 300, y: y + h - 66 }] : []),
    ] as Furniture[],
  };
}

const ROOM_STYLE: Record<RoomId, Pick<Room, "floor" | "wall">> = {
  dev: { floor: "devPlanks", wall: "#8A6A45" },
  coordinator: { floor: "greenGrid", wall: "#6E9C7A" },
  lounge: { floor: "loungeTiles", wall: "#B49A7C" },
  machine: { floor: "serverChecker", wall: "#23262D" },
};

const room = (id: RoomId, rect: Rect, doors: Door[]): Room => ({ id, rect, doors, ...ROOM_STYLE[id] });

/** The four rects: wide screens in two columns, narrow ones stacked (coordinator, dev, machine, lounge). */
function arrange(width: number, height: number, counts: { leads: number; runs: number; racks: number }) {
  if (width < NARROW_WIDTH) {
    const pad = 8;
    const w = width - pad * 2;
    const coord: Rect = [pad, pad, w, COORD_NARROW_H];
    const dev = devRoom(pad, pad * 2 + COORD_NARROW_H, w, 0, counts.leads, counts.runs, true);
    const machineY = dev.rect[1] + dev.rect[3] + pad;
    const machine: Rect = [pad, machineY, w, Math.max(machineMinH(counts.racks, w), 220)];
    const loungeY = machineY + machine[3] + pad;
    const total = Math.max(height, loungeY + LOUNGE_NARROW_H + pad);
    return { pad, total, coord, dev, machine, lounge: [pad, loungeY, w, total - pad - loungeY] as Rect };
  }
  const pad = 16;
  const span = width - pad * 3;
  const rightW = Math.max(300, Math.round(span * 0.36));
  const leftW = span - rightW;
  const rightX = pad * 2 + leftW;
  const dev = devRoom(pad, pad, leftW, height - pad * 3 - LOUNGE_MIN_H, counts.leads, counts.runs);
  const loungeY = dev.rect[1] + dev.rect[3] + pad;
  const machineY = pad * 2 + COORD_H;
  const total = Math.max(height, loungeY + LOUNGE_MIN_H + pad, machineY + machineMinH(counts.racks, rightW) + pad);
  return {
    pad,
    total,
    coord: [rightX, pad, rightW, COORD_H] as Rect,
    dev,
    machine: [rightX, machineY, rightW, total - pad - machineY] as Rect,
    lounge: [pad, loungeY, leftW, total - pad - loungeY] as Rect,
  };
}

/** Lays the office out for a viewport (width × height) and this many leads, runs and servers. */
export function planFloor(input: { leads: number; runs: number; racks: number; width?: number; height?: number }): FloorPlan {
  const width = Math.max(320, Math.round(input.width || DEFAULT_VIEWPORT.width));
  const height = Math.max(400, Math.round(input.height || DEFAULT_VIEWPORT.height));
  const { total, coord, dev, machine, lounge } = arrange(width, height, input);
  const devRect = dev.rect;
  const narrow = width < NARROW_WIDTH;
  const rooms: Room[] = [
    room("dev", devRect, [{ side: narrow ? "s" : "e", offset: narrow ? devRect[2] / 2 : 120, width: 28 }, ...(narrow ? [] : [{ side: "s" as const, offset: devRect[2] / 2, width: 44 }])]),
    room("coordinator", coord, [narrow ? { side: "s", offset: coord[2] / 2, width: 28 } : { side: "w", offset: 104, width: 28 }]),
    room("lounge", lounge, [{ side: "n", offset: lounge[2] / 2, width: 44 }]),
    room("machine", machine, [narrow ? { side: "n", offset: machine[2] / 2, width: 28 } : { side: "w", offset: 60, width: 28 }]),
  ];
  const l = loungeRoom(lounge);
  return {
    width,
    height: total,
    rooms,
    leadDesks: dev.leadDesks,
    runDesks: dev.runDesks,
    coordDesk: { key: "coord", size: "boss", x: Math.round(coord[0] + (coord[2] - DESK.boss.w) / 2), y: coord[1] + (narrow ? 96 : 112) },
    loungeSpots: l.spots,
    rackSpots: placeRacks(input.racks, machine),
    furniture: [
      { kind: "plantTall", x: devRect[0] + devRect[2] - 40, y: devRect[1] + 10 },
      { kind: "plantTall", x: devRect[0] + 10, y: dev.runsTop + 4 },
      { kind: "plantTall", x: coord[0] + coord[2] - 40, y: coord[1] + 40 },
      { kind: "plantBig", x: coord[0] + 16, y: coord[1] + coord[3] - 66 },
      { kind: "waterCooler", x: coord[0] + 30, y: coord[1] + 40 },
      ...l.furniture,
    ],
    legend: l.legend,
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
