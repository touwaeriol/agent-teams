// Compact deliverable tags (a thread's end, a message citing many): which kinds get a tag, in what
// order, and how many rows a tag's list shows before 查看全部. Pure helpers for DeliverableTags.
import { DELIVERABLE_KINDS } from "./present";

export interface KindGroup<T> {
  kind: string;
  items: T[];
}

/** Rows a tag's list shows before 查看全部. */
export const GROUP_PREVIEW = 5;
/** A message citing more deliverables than this shows tags instead of cards. */
export const MESSAGE_CARDS_MAX = 2;

const ORDER = Object.keys(DELIVERABLE_KINDS);
const rank = (kind: string) => {
  const i = ORDER.indexOf(kind);
  return i < 0 ? ORDER.length : i;
};

/** One group per kind, known kinds in DELIVERABLE_KINDS order, others after them as first seen; items keep their order. */
export function groupByKind<T extends { kind: string }>(items: readonly T[]): KindGroup<T>[] {
  const groups = new Map<string, T[]>();
  for (const d of items) groups.set(d.kind, [...(groups.get(d.kind) ?? []), d]);
  return [...groups].map(([kind, list]) => ({ kind, items: list })).sort((a, b) => rank(a.kind) - rank(b.kind));
}

/** The rows a list shows: the first `max` unless expanded, and how many stay behind 查看全部. */
export function previewOf<T>(items: readonly T[], expanded: boolean, max = GROUP_PREVIEW): { shown: T[]; hidden: number } {
  if (expanded || items.length <= max) return { shown: [...items], hidden: 0 };
  return { shown: items.slice(0, max), hidden: items.length - max };
}
