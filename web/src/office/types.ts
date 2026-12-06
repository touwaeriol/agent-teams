// Character sprite & look types used by Avatar, LookEditor and the lightweight pixel workspace.

export type Color = string;
export type Cell = [number, number, string];

export interface Animation {
  frames: string[];
  fps?: number;
  bob?: number;
}

export interface Overlay {
  cells: Cell[];
  blinkFps?: number;
}

export interface Character {
  pixel: number;
  width: number;
  anchor?: { x?: number; y?: number };
  colors: Record<string, Color>;
  parts: Record<string, string[]>;
  frames: Record<string, string[]>;
  animations: Record<string, Animation>;
  overlays?: Record<string, Overlay>;
}

export interface LookPiece {
  label: string;
  colors?: Record<string, Color>;
  patch?: Record<string, Record<string, string>>;
  cells?: Cell[];
}

export interface Look {
  color: string;
  outfit: string;
  accessory: string;
  hair?: string | null;
}

export interface Looks {
  outfits: Record<string, LookPiece>;
  accessories: Record<string, LookPiece>;
  colors: string[];
  hair: string[];
  skin?: string[];
  variation?: { hair?: "byInstance" | "fixed" | "random"; shirtShade?: number[] };
  defaults: Record<string, Look>;
}

/** Character & look catalog (kept under the OfficeLayout name for RoleCard / LookEditor / Avatar compatibility). */
export interface OfficeLayout {
  id: string;
  palette?: Record<string, string>;
  characters: { person: Character } & Record<string, Character>;
  looks: Looks;
}

export interface OfficeEmployee {
  id: string;
  name: string;
  tier: string;
  role: string;
  look?: Partial<Look> | null;
  instance?: number;
  sort?: number;
}
