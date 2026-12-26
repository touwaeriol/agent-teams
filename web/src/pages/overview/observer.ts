// The observer's page: how each point of the goal reads. Pure.
import { $t } from "@/i18n";
import type { GoalItem } from "@/api/views";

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
