// Shared character look catalog for Avatar and LookEditor.
import { computed, type ComputedRef } from "vue";
import { DEFAULT_LOOKS_LAYOUT, composeFrame, resolveLook, type OfficeLayout } from "@/office";
import type { Look } from "@/api/views";

export function useOfficeLayout(_id?: string): ComputedRef<OfficeLayout> {
  return computed(() => DEFAULT_LOOKS_LAYOUT);
}

export interface AvatarInput {
  layout: OfficeLayout;
  look: Partial<Look>;
  role: string;
  tier: string;
  label: string;
  raised?: boolean;
  /** Only the top rows of the figure (9: head and shoulders), for a small avatar. */
  rows?: number;
}

/** The standing frame's pixels and the art size (at least 11 × 14). */
export function avatarPixels(a: AvatarInput) {
  const resolved = resolveLook(a.layout, { id: a.label, name: a.label, tier: a.tier, role: a.role, look: { ...a.look, hair: a.look.hair ?? undefined } });
  const all = composeFrame(a.layout, resolved, "stand", { overlay: a.raised ? "raiseHand" : undefined });
  const pixels = a.rows ? all.filter((p) => p.y < a.rows!) : all;
  const w = Math.max(11, ...pixels.map((p) => p.x + 1));
  const h = a.rows ?? Math.max(14, ...pixels.map((p) => p.y + 1));
  return { pixels, w, h };
}
