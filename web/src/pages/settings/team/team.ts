// Team page helpers (pure): the draft (roles + team default, saved together), its edits, what changed,
// the list rows' summaries and the node picker's summary.
import { $t } from "@/i18n";
import type { NodeView, RoleDefaults, RolesBody, RoleView } from "@/api/views";
import { agentReadiness, roleAgents } from "@/lib/agents";
import { sortRoles } from "@/lib/roles";

/** What 保存 sends in one PUT /api/roles: the roles and the team default. */
export interface TeamDraft {
  roles: RoleView[];
  defaults: RoleDefaults;
}

/** The draft as the server has it: roles in display order, a missing default as null (never an edit of its own). */
export const teamOf = (body: Pick<RolesBody, "roles"> & { defaults?: RolesBody["defaults"] }): TeamDraft => ({
  roles: sortRoles(body.roles ?? []),
  defaults: { compact_at_tokens: body.defaults?.compact_at_tokens ?? null },
});

export const patchAt = (list: RoleView[], i: number, patch: Partial<RoleView>): RoleView[] => list.map((r, j) => (j === i ? { ...r, ...patch } : r));

export const removeAt = (list: RoleView[], i: number): RoleView[] => list.filter((_, j) => j !== i);

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** The draft differs from what was saved (both in display order). */
export const isDirty = (draft: TeamDraft, saved: TeamDraft): boolean => !same(draft, saved);

/** Draft indices of the roles that are new or differ from their saved version. */
export function changedRoles(draft: RoleView[], saved: RoleView[]): Set<number> {
  const byId = new Map(saved.filter((r) => r.id).map((r) => [r.id, r]));
  return new Set(draft.flatMap((r, i) => (r.id && same(byId.get(r.id), r) ? [] : [i])));
}

/** How many roles 保存 changes: new or edited ones plus removed ones. */
export function changeCount(draft: RoleView[], saved: RoleView[]): number {
  const kept = new Set(draft.map((r) => r.id));
  return changedRoles(draft, saved).size + saved.filter((r) => !kept.has(r.id)).length;
}

/** PUT /api/roles body: the draft in its display order. */
export const ordered = (draft: RoleView[]): RoleView[] => draft.map((r, i) => ({ ...r, sort: i }));

/** The selected role's index from the page's ?role= (null when none or out of range). */
export function selectedIndex(q: unknown, count: number): number | null {
  const i = typeof q === "string" && /^\d+$/.test(q) ? Number(q) : -1;
  return i >= 0 && i < count ? i : null;
}

/** "claude·opus-5-5" for a list row: runtime and model short (the default model as 默认). */
export function planLabel(a: { runtime: string; model?: string }): string {
  const rt = a.runtime === "antigravity" ? "agy" : a.runtime;
  return `${rt}·${(a.model ?? "").replace(/^claude-/, "") || $t("默认")}`;
}

type NodeState = Parameters<typeof agentReadiness>[1][number];

/** A list row's agent plans in order: label, switched off, no candidate node can run it now. */
export function planSummary(r: RoleView, nodes: NodeState[] | null): { label: string; off: boolean; unready: boolean }[] {
  return roleAgents(r).map((a) => ({ label: planLabel(a), off: !a.enabled, unready: !!nodes && a.enabled && agentReadiness(a, nodes).ready === 0 }));
}

/** Ready / candidate nodes over the role's enabled agents (null until the node list arrives). */
export function roleReadiness(r: RoleView, nodes: NodeState[] | null): { ready: number; total: number } | null {
  if (!nodes) return null;
  return roleAgents(r)
    .filter((a) => a.enabled)
    .map((a) => agentReadiness(a, nodes))
    .reduce((s, x) => ({ ready: s.ready + x.ready, total: s.total + x.total }), { ready: 0, total: 0 });
}

/** 任意节点 / the picked node names (+ how many picked nodes were deleted). */
export function nodePickerText(value: string[], nodes: Pick<NodeView, "id" | "name">[]): string {
  if (value.length === 0) return $t("任意节点");
  const names = nodes.filter((n) => value.includes(n.id)).map((n) => n.name);
  const missing = value.length - names.length;
  return [...names, ...(missing > 0 ? [$t("{missing} 个已删除", { missing })] : [])].join("、");
}

export const toggleId = (value: string[], id: string): string[] => (value.includes(id) ? value.filter((x) => x !== id) : [...value, id]);
