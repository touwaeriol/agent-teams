// Pixel character looks: resolve role/employee looks and compose pixel frames.
import { $t } from "@/i18n";
import { grayscale as toGray, resolveColor, shadeColor, type ColorContext } from "./color";
import { instanceOf } from "./people";
import type { Cell, Character, Look, LookPiece, OfficeEmployee, OfficeLayout } from "./types";

export const DEFAULT_LOOKS_LAYOUT: OfficeLayout = {
  id: "default",
  palette: {
    skin: "#F1C9A5",
    shoe: "#2B2B2B",
  },
  characters: {
    person: {
      pixel: 4,
      width: 11,
      anchor: { x: 20, y: 56 },
      colors: { h: "@hair", s: "@skin", e: "#2B2B2B", S: "@skin", c: "@shirt", a: "@accent", p: "@pants", k: "$shoe" },
      parts: {
        head: ["...hhhh....", "..hhhhhh...", "..hssssh...", "..seSSes...", "..ssssss...", "...ssss...."],
        torso: ["..cccccc...", ".cccaaccc..", ".scccccc.s.", ".sccccccs..", "..cccccc..."],
        torsoTypeA: ["..cccccc...", ".cccaaccc..", ".cccccccc..", "ss.cccc.ss.", "..cccccc..."],
        torsoTypeB: ["..cccccc...", ".cccaaccc..", ".cccccccc..", ".ss.cc.ss..", "..cccccc..."],
        legsStand: ["..pp..pp...", "..pp..pp...", "..kk..kk..."],
        legsWalkA: ["..pp...pp..", ".pp....pp..", ".kk.....kk."],
        legsWalkB: ["...pp.pp...", "...pp.pp...", "...kk.kk..."],
        legsSit: [".pppppppp..", ".pp....pp..", ".kk....kk.."],
      },
      frames: {
        stand: ["head", "torso", "legsStand"],
        walkA: ["head", "torso", "legsWalkA"],
        walkB: ["head", "torso", "legsWalkB"],
        sit: ["head", "torso", "legsSit"],
        typeA: ["head", "torsoTypeA", "legsSit"],
        typeB: ["head", "torsoTypeB", "legsSit"],
      },
      animations: {
        stand: { frames: ["stand"], fps: 1 },
        walk: { frames: ["walkA", "walkB"], fps: 4 },
        sit: { frames: ["sit"], fps: 1 },
        typing: { frames: ["typeA", "typeB"], fps: 5 },
      },
      overlays: {
        raiseHand: { cells: [[10, 1, "s"], [10, 2, "s"], [10, 3, "s"], [10, 4, "s"]], blinkFps: 1.5 },
      },
    },
  },
  looks: {
    outfits: {
      tee: { label: $t("T 恤"), colors: { shirt: "@color", accent: "shade(@color,-0.3)", pants: "#2F3A55" } },
      hoodie: { label: $t("卫衣"), colors: { shirt: "@color", accent: "shade(@color,0.25)", pants: "#3B3F4A" }, patch: { torso: { "0": ".cccccccc.." } } },
      suit: { label: $t("西装"), colors: { shirt: "@color", accent: "#FFFFFF", pants: "#23262D" } },
      coat: { label: $t("白大褂"), colors: { shirt: "#F4F4F2", accent: "@color", pants: "@color" } },
    },
    accessories: {
      none: { label: $t("无") },
      glasses: { label: $t("眼镜"), colors: { S: "#2B2B2B" } },
      headset: { label: $t("耳机"), cells: [[1, 2, "#2B2B2B"], [1, 3, "#2B2B2B"], [8, 2, "#2B2B2B"], [8, 3, "#2B2B2B"], [8, 4, "#2B2B2B"], [7, 5, "#2B2B2B"]] },
      cap: { label: $t("帽子"), patch: { head: { "0": "..CCCC.....", "1": ".CCCCCCCC.." } }, colors: { C: "@color" } },
    },
    colors: ["#4C7BD0", "#3F8F6B", "#C8622A", "#7A4FD1", "#B7413E", "#2F8F9D", "#C79A1E", "#4A4843"],
    hair: ["#3B2A20", "#6B4A2E", "#1F1E1C", "#8A5A36", "#B07A3E", "#5A3A2A"],
    skin: ["#F1C9A5"],
    variation: { hair: "byInstance", shirtShade: [0, -0.12, 0.12] },
    defaults: {
      coordinator: { color: "#7A4FD1", outfit: "hoodie", accessory: "headset", hair: "#3B2A20" },
      lead: { color: "#C8622A", outfit: "suit", accessory: "none", hair: "#3B2A20" },
      dev: { color: "#4C7BD0", outfit: "tee", accessory: "none" },
      qa: { color: "#3F8F6B", outfit: "coat", accessory: "glasses" },
      research: { color: "#2E7D4F", outfit: "hoodie", accessory: "glasses" },
      review: { color: "#4A4843", outfit: "suit", accessory: "glasses", hair: "#1F1E1C" },
      "*": { color: "#4A4843", outfit: "tee", accessory: "none" },
    },
  },
};

export interface ResolvedLook {
  look: Look;
  hair: string;
  skin: string;
  slots: Record<string, string>;
  keyColors: Record<string, string>;
  patch: Record<string, Record<string, string>>;
  cells: Cell[];
  hash: string;
}

const DEFAULT_SKIN = "#F1C9A5";

export type LookSubject = Pick<OfficeEmployee, "id" | "name" | "tier" | "role" | "look" | "instance">;

/** Fills the look: employee -> defaults[role] -> defaults[tier] -> defaults["*"]. */
export function baseLook(layout: OfficeLayout, e: LookSubject): Look & { hairExplicit: boolean } {
  const d = layout.looks.defaults;
  const chain = [e.look ?? {}, d[e.role] ?? {}, d[e.tier] ?? {}, d["*"]] as Partial<Look>[];
  const pick = <K extends keyof Look>(k: K): Look[K] | undefined => chain.find((l) => l[k] !== undefined && l[k] !== null)?.[k];
  const hair = pick("hair");
  return {
    color: pick("color") ?? "#4A4843",
    outfit: validKey(pick("outfit"), layout.looks.outfits, "tee"),
    accessory: validKey(pick("accessory"), layout.looks.accessories, "none"),
    hair: hair ?? null,
    hairExplicit: Boolean(hair),
  };
}

function validKey(v: string | undefined, table: Record<string, unknown>, fallback: string): string {
  return v && v in table ? v : fallback;
}

export function resolveLook(layout: OfficeLayout, e: LookSubject): ResolvedLook {
  const looks = layout.looks;
  const base = baseLook(layout, e);
  const n = Math.max(0, instanceOf(e as OfficeEmployee) - 1);
  const hair = base.hair ?? variedHair(layout, e, n);
  const skin = looks.skin?.[0] ?? DEFAULT_SKIN;
  const outfit = looks.outfits[base.outfit];
  const accessory = looks.accessories[base.accessory];
  const slots: Record<string, string> = { color: base.color, tag: base.color, hair, skin };
  const keyColors: Record<string, string> = {};
  applyPieceColors(outfit, slots, keyColors, layout.palette);
  applyPieceColors(accessory, slots, keyColors, layout.palette);
  const shade = looks.variation?.shirtShade?.[n % Math.max(1, looks.variation?.shirtShade?.length ?? 1)] ?? 0;
  if (shade && slots.shirt) slots.shirt = shadeColor(slots.shirt, shade);
  const look = { color: base.color, outfit: base.outfit, accessory: base.accessory, hair };
  return {
    look,
    hair,
    skin,
    slots,
    keyColors,
    patch: mergePatches(outfit?.patch, accessory?.patch),
    cells: [...(outfit?.cells ?? []), ...(accessory?.cells ?? [])],
    hash: JSON.stringify([slots, keyColors, base.outfit, base.accessory]),
  };
}

function variedHair(layout: OfficeLayout, e: LookSubject, n: number): string {
  const list = layout.looks.hair;
  const mode = layout.looks.variation?.hair ?? "byInstance";
  if (mode === "fixed") return list[0];
  if (mode === "random") return list[hashString(e.id) % list.length];
  return list[n % list.length];
}

function applyPieceColors(piece: LookPiece | undefined, slots: Record<string, string>, keys: Record<string, string>, palette?: Record<string, string>): void {
  for (const [k, expr] of Object.entries(piece?.colors ?? {})) {
    const value = resolveColor(expr, { palette, slots });
    if (!value) continue;
    if (k.length === 1) keys[k] = value;
    else slots[k] = value;
  }
}

function mergePatches(...patches: (LookPiece["patch"] | undefined)[]): Record<string, Record<string, string>> {
  const out: Record<string, Record<string, string>> = {};
  for (const p of patches) for (const [part, rows] of Object.entries(p ?? {})) out[part] = { ...(out[part] ?? {}), ...rows };
  return out;
}

export function hashString(s: string): number {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 16777619);
  return h >>> 0;
}

export interface Pixel {
  x: number;
  y: number;
  color: string;
}

export interface ComposeOptions {
  overlay?: string;
  grayscale?: boolean;
}

export function frameRows(ch: Character, frame: string, patch: Record<string, Record<string, string>>): string[] {
  const parts = ch.frames[frame] ?? ch.frames.stand ?? [];
  return parts.flatMap((name) => (ch.parts[name] ?? []).map((row, i) => patch[name]?.[String(i)] ?? row));
}

export function composeFrame(layout: OfficeLayout, look: ResolvedLook, frame: string, opts: ComposeOptions = {}): Pixel[] {
  const ch = layout.characters.person;
  const ctx: ColorContext = { palette: layout.palette, slots: look.slots };
  const keyColor = (k: string) => look.keyColors[k] ?? resolveColor(ch.colors[k], ctx);
  const cellColor = (c: string) => (c.length === 1 ? keyColor(c) : resolveColor(c, ctx));
  const pixels: Pixel[] = [];
  frameRows(ch, frame, look.patch).forEach((row, y) =>
    [...row].forEach((k, x) => {
      const color = k === "." || k === " " ? undefined : keyColor(k);
      if (color) pixels.push({ x, y, color });
    }),
  );
  const overlay = opts.overlay ? ch.overlays?.[opts.overlay]?.cells ?? [] : [];
  for (const [x, y, c] of [...look.cells, ...overlay]) {
    const color = cellColor(c);
    if (color) pixels.push({ x, y, color });
  }
  return opts.grayscale ? pixels.map((p) => ({ ...p, color: toGray(p.color) })) : pixels;
}

export interface Bounds {
  minX: number;
  minY: number;
  w: number;
  h: number;
}

export function pixelBounds(pixels: Pixel[]): Bounds {
  if (!pixels.length) return { minX: 0, minY: 0, w: 1, h: 1 };
  const xs = pixels.map((p) => p.x);
  const ys = pixels.map((p) => p.y);
  const minX = Math.min(...xs);
  const minY = Math.min(...ys);
  return { minX, minY, w: Math.max(...xs) - minX + 1, h: Math.max(...ys) - minY + 1 };
}
