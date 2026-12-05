// Team page helpers (pure): the draft list edits and the node picker's summary.
import { $t } from "@/i18n";
import type { NodeView, RoleView } from "@/api/views";

export const patchAt = (list: RoleView[], i: number, patch: Partial<RoleView>): RoleView[] => list.map((r, j) => (j === i ? { ...r, ...patch } : r));

export const removeAt = (list: RoleView[], i: number): RoleView[] => list.filter((_, j) => j !== i);

/** 任意节点 / the picked node names (+ how many picked nodes were deleted). */
export function nodePickerText(value: string[], nodes: Pick<NodeView, "id" | "name">[]): string {
  if (value.length === 0) return $t("任意节点");
  const names = nodes.filter((n) => value.includes(n.id)).map((n) => n.name);
  const missing = value.length - names.length;
  return [...names, ...(missing > 0 ? [$t("{missing} 个已删除", { missing })] : [])].join("、");
}

export const toggleId = (value: string[], id: string): string[] => (value.includes(id) ? value.filter((x) => x !== id) : [...value, id]);

/** The draft differs from what was saved (both in display order). */
export const isDirty = (draft: RoleView[], saved: RoleView[]): boolean => JSON.stringify(draft) !== JSON.stringify(saved);

/** PUT /api/roles body: the draft in its display order. */
export const ordered = (draft: RoleView[]): RoleView[] => draft.map((r, i) => ({ ...r, sort: i }));

