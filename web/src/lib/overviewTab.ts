// The phone overview's tabs (?sheet=…): 讨论串 / 资料库 / 定时任务.
export type OverviewTab = "threads" | "library" | "schedules";

/** The open overview tab, or null when the overview is closed. */
export function overviewTabOf(value: unknown): OverviewTab | null {
  return value === "threads" || value === "library" || value === "schedules" ? value : null;
}
