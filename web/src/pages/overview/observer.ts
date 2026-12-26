// The observer's page: how its latest check went and how each point of the goal reads. Pure.
import { $t } from "@/i18n";
import type { GoalItem, ObserverCheck, ObserverView } from "@/api/views";
import { clock, timeAgo } from "@/lib/utils";

/** When it last looked (nothing changed counts, a failed try does not), or that it is looking now. */
export function checkLine({ running, check, latest }: Pick<ObserverView, "running" | "check" | "latest">): string {
  if (running) return $t("正在检查，最多 15 分钟");
  if (latest?.status === "skipped" && latest.finished_at) return $t("上次检查：{at}，和之前相比没有变化，已跳过", { at: timeAgo(latest.finished_at) });
  const at = check?.finished_at;
  return at ? $t("上次检查：{at}", { at: timeAgo(at) }) : $t("还没有检查结果");
}

/** How long after a failed check it is tried again (server: observer.DefaultLimits ChecksRetry). */
export const RETRY_MS = 60 * 60_000;

/** When a failed check is made again. Only the first retry has a sure time: later ones depend on why it failed, but the one of the next morning always comes. */
export function retryLine({ created_at, finished_at }: Pick<ObserverCheck, "created_at" | "finished_at">, now: number): string {
  const failed = Date.parse(finished_at ?? created_at);
  // A retry keeps the check's created_at.
  if (failed - Date.parse(created_at) >= RETRY_MS) return $t("最晚到下一个早上 8 点再检查。");
  const retry = failed + RETRY_MS;
  return retry > now ? $t("大约 {at} 自动再试一次。", { at: clock(new Date(retry).toISOString()) }) : $t("很快会自动再试一次。");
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
