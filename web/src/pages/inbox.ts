import type { WaitingItem } from "@/api/views";
import { waitingKindOf } from "@/components/app/cards/waiting";
import { $t } from "@/i18n";
import { timeAgo } from "@/lib/utils";

export type InboxTab = "todo" | "activity";

export const inboxTabOf = (raw: unknown): InboxTab => (raw === "activity" ? "activity" : "todo");

export function inboxTabs(waitingCount: number, unseenFeedCount = 0): { id: InboxTab; label: string }[] {
  return [
    { id: "todo", label: waitingCount > 0 ? $t("等你处理 {n}", { n: waitingCount }) : $t("等你处理") },
    { id: "activity", label: unseenFeedCount > 0 ? $t("动态 {n}", { n: unseenFeedCount }) : $t("动态") },
  ];
}

export const inboxRowLabel = (item: WaitingItem): string =>
  item.kind === "acceptance" ? $t("等你验收") : waitingKindOf(item.kind).label;

export function inboxRowSubtitle(item: WaitingItem): string {
  return [inboxRowLabel(item), item.project_name, item.thread_no !== null ? `#${item.thread_no}` : null, timeAgo(item.at)]
    .filter(Boolean)
    .join(" · ");
}
