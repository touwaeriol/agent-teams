// Pure helpers for the Inbox "动态" feed (`GET /api/me/feed`, `POST /api/me/feed/seen`):
// kind icons & labels, URL resolution, sub-millisecond ISO timestamp comparison, and 今天 / 昨天 / 更早 grouping.
import { CircleAlert, CircleCheck, Eye, FileText, Flag, GitPullRequest, Newspaper, Play } from "lucide-vue-next";
import type { Component } from "vue";
import type { FeedEntry } from "@/api/views";
import { $t } from "@/i18n";
import { timeAgo } from "@/lib/utils";

export type FeedKind = FeedEntry["kind"];

export interface FeedKindSpec {
  icon: Component;
  label: string;
  tone: string;
  tile: string;
}

export const FEED_KINDS: Record<FeedKind, FeedKindSpec> = {
  milestone_done: { icon: Flag, label: $t("里程碑完成"), tone: "bg-ok/10 text-ok", tile: "#2E7D4F" },
  thread_done: { icon: CircleCheck, label: $t("任务完成"), tone: "bg-ok/10 text-ok", tile: "#2E7D4F" },
  pr_merged: { icon: GitPullRequest, label: $t("PR 已合并"), tone: "bg-ok/10 text-ok", tile: "#2E7D4F" },
  observer_finding: { icon: Eye, label: $t("观察员提醒"), tone: "bg-warn/10 text-warn", tile: "#C2570C" },
  thread_failed: { icon: CircleAlert, label: $t("失败，统筹在处理"), tone: "bg-raised text-muted-foreground", tile: "#8A877F" },
  digest: { icon: Newspaper, label: $t("每日摘要"), tone: "bg-info/10 text-info", tile: "#2F6FDB" },
  deliverable: { icon: FileText, label: $t("新交付物"), tone: "bg-info/10 text-info", tile: "#2F6FDB" },
  pr_opened: { icon: GitPullRequest, label: $t("已开 PR"), tone: "bg-info/10 text-info", tile: "#2F6FDB" },
  thread_review: {
    icon: CircleCheck,
    label: $t("进入验收"),
    tone: "bg-[#7A4FD1]/10 text-[#7A4FD1] dark:bg-[#B9A2F5]/15 dark:text-[#B9A2F5]",
    tile: "#7A4FD1",
  },
  thread_opened: { icon: Play, label: $t("新开任务"), tone: "bg-info/10 text-info", tile: "#2F6FDB" },
  step_done: { icon: CircleCheck, label: $t("步骤完成"), tone: "bg-ok/10 text-ok", tile: "#2E7D4F" },
};

export const feedKindOf = (kind: FeedKind): FeedKindSpec => FEED_KINDS[kind] ?? FEED_KINDS.thread_done;

export function feedEntryUrl(e: FeedEntry): string {
  if (e.url) return e.url;
  if (!e.project_id) return "";
  if (e.kind === "observer_finding") return `/projects/${e.project_id}/observer`;
  if (e.kind === "milestone_done") return `/projects/${e.project_id}/overview`;
  if (e.thread_no !== null) return `/projects/${e.project_id}/threads/${e.thread_no}`;
  return `/projects/${e.project_id}/overview`;
}

export function feedEntryMeta(e: FeedEntry): string {
  return [feedKindOf(e.kind).label, e.project_name, timeAgo(e.created_at)].filter(Boolean).join(" · ");
}

const subsecondNanos = (iso: string): number => {
  const m = /\.(\d+)/.exec(iso);
  return m ? Number(m[1].slice(0, 9).padEnd(9, "0")) : 0;
};

/**
 * Compares two RFC3339 / ISO-8601 timestamps with full microsecond/nanosecond precision.
 * Go's `RFC3339Nano` trims trailing fractional zeros (`10:00:00Z` vs `10:00:00.123456Z`),
 * where plain string comparison fails because `'Z' > '.'` and `Date.parse` truncates below 1 ms.
 */
export function compareIsoNano(a: string, b: string): number {
  const secA = Math.floor(Date.parse(a) / 1000);
  const secB = Math.floor(Date.parse(b) / 1000);
  if (secA !== secB) return secA - secB;
  return subsecondNanos(a) - subsecondNanos(b);
}

export function isFeedUnread(entry: Pick<FeedEntry, "created_at">, seenAt: string | null | undefined): boolean {
  if (!seenAt) return true;
  return compareIsoNano(entry.created_at, seenAt) > 0;
}

export interface FeedDayGroup {
  day: string;
  items: FeedEntry[];
}

/** Groups newest-first feed entries into 今天 / 昨天 / 更早 in local calendar days. */
export function groupFeedDays(items: FeedEntry[], now = new Date()): FeedDayGroup[] {
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const yesterdayStart = todayStart - 86_400_000;
  const buckets: Record<"today" | "yesterday" | "older", FeedEntry[]> = { today: [], yesterday: [], older: [] };
  for (const item of items) {
    const t = Date.parse(item.created_at);
    if (t >= todayStart) buckets.today.push(item);
    else if (t >= yesterdayStart) buckets.yesterday.push(item);
    else buckets.older.push(item);
  }
  return [
    { day: $t("今天"), items: buckets.today },
    { day: $t("昨天"), items: buckets.yesterday },
    { day: $t("更早"), items: buckets.older },
  ].filter((g) => g.items.length > 0);
}
