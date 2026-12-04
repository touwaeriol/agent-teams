// The phone overview's tabs (?sheet=…): 讨论串 / 资料库 / 定时任务.
import type { NavMode } from "./navigation";
export const OVERVIEW_TAB_IDS = ["threads", "library", "schedules"] as const;
export type OverviewTab = (typeof OVERVIEW_TAB_IDS)[number];

/** The open overview tab, or null when the overview is closed. */
export function overviewTabOf(value: unknown): OverviewTab | null {
  return OVERVIEW_TAB_IDS.includes(value as OverviewTab) ? (value as OverviewTab) : null;
}

/** Where a project's overview goes for the window (design #107 §2): the list column of a phone or tablet layout (beside
 * the rail, or a hinge's list segment), the desktop's thread panel (from lg up), else a sheet over the chat (phones,
 * short landscape windows). */
export type OverviewPlace = "column" | "panel" | "sheet";
export function overviewPlace(mode: Pick<NavMode, "bar" | "list">, panelFits: boolean): OverviewPlace {
  if (mode.list && mode.bar !== "none") return "column";
  return panelFits ? "panel" : "sheet";
}
