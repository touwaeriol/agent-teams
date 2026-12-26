// The observer's page: how each point of the goal reads. Pure.
import { $t } from "@/i18n";
import type { GoalItem, ObserverView } from "@/api/views";
import { timeAgo } from "@/lib/utils";

/** When it last looked (nothing changed counts, a failed try does not), or that it is looking now. */
export function checkLine({ running, check, latest }: Pick<ObserverView, "running" | "check" | "latest">): string {
  if (running) return $t("正在检查");
  const at = (latest?.status === "skipped" ? latest : check)?.finished_at;
  return at ? $t("上次检查：{at}", { at: timeAgo(at) }) : $t("还没有检查过");
}

/** A point nobody works on, whatever status the check gave it. */
export const isMissing = (item: GoalItem): boolean => item.status === "missing" || !item.threads.length;

const GOAL_LOOK: Record<GoalItem["status"], { label: string; text: string }> = {
  done: { label: $t("已完成"), text: "text-ok" },
  active: { label: $t("进行中"), text: "text-info" },
  waiting: { label: $t("等你决定"), text: "text-warn" },
  review: { label: $t("等你验收"), text: "text-[#7A4FD1] dark:text-[#B9A2F5]" },
  todo: { label: $t("未开始"), text: "text-muted-foreground" },
  missing: { label: $t("没排进计划"), text: "text-bad" },
};
export const goalLook = (item: GoalItem) => GOAL_LOOK[isMissing(item) ? "missing" : item.status];
