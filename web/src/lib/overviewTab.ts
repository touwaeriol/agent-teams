// The phone overview's tabs (?sheet=…): 讨论串 / 资料库 / 定时任务.
export const OVERVIEW_TAB_IDS = ["threads", "library", "schedules"] as const;
export type OverviewTab = (typeof OVERVIEW_TAB_IDS)[number];

/** The open overview tab, or null when the overview is closed. */
export function overviewTabOf(value: unknown): OverviewTab | null {
  return OVERVIEW_TAB_IDS.includes(value as OverviewTab) ? (value as OverviewTab) : null;
}
