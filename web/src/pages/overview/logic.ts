// Pure helpers of the project home (pages/Overview.vue).
import { $t } from "@/i18n";
import type { FeedEntry, MilestoneList, ProjectChanges, RoleView, ThreadView } from "@/api/views";
import { isDone, liveThreads } from "@/components/app/milestones/milestones";
import { timeAgo } from "@/lib/utils";
import { plainDetailOf } from "@/lib/words";

/** “组长 + 开发 + 测试” from the role templates. */
export function teamSummary(roles: RoleView[]): string {
  const members = roles.filter((r) => r.tier === "member").map((r) => r.title || r.role);
  return [$t("组长"), ...members].join(" + ");
}

/** The home lists this many ended threads, the latest first (orchapi homeEnded). */
export const HOME_ENDED = 20;
export const isEnded = (t: ThreadView): boolean => isDone(t) || t.status === "failed";
/** Older ended threads were left out. */
export const endedCut = (threads: ThreadView[]): boolean => threads.filter(isEnded).length >= HOME_ENDED;

const openCount = (threads: ThreadView[]): number => liveThreads(threads).filter((t) => !isEnded(t)).length;

/** The project in one sentence, without what waits on the user. */
export function homeLine(list: MilestoneList, threads: ThreadView[], splitting: boolean): string {
  if (splitting) return $t("统筹正在按你的目标拆里程碑，拆好后请你确认");
  const total = list.items.length;
  if (list.state === "draft") return $t("统筹拆好了 {total} 个里程碑，等你确认后开工", { total });
  if (list.state === "none") return threadsLine(threads);
  const done = list.items.filter((m) => m.status === "done").length;
  if (done === total) {
    const active = openCount(threads);
    return active ? $t("{total} 个里程碑全部完成，还有 {active} 个任务没结束", { total, active }) : $t("{total} 个里程碑全部完成", { total });
  }
  const current = list.items.find((m) => m.status === "doing");
  const next = current ?? list.items.find((m) => m.status === "todo");
  const params = { total, done, title: next?.title ?? "" };
  return current ? $t("{total} 个里程碑完成了 {done} 个，正在做「{title}」", params) : $t("{total} 个里程碑完成了 {done} 个，下一个是「{title}」", params);
}

function threadsLine(threads: ThreadView[]): string {
  if (!threads.length) return $t("还没有任务");
  const active = openCount(threads);
  const done = threads.filter(isDone).length;
  return endedCut(threads) ? $t("{active} 个任务还没结束", { active }) : $t("{active} 个任务还没结束，已完成 {done} 个", { active, done });
}

/** What happened since the user last looked, kept while they look: reading it moves the server's position, so the next answer leaves it out. */
export interface Visit {
  seenAt: string | null;
  items: FeedEntry[];
  /** When the home last showed (ms). */
  at: number;
}
/** Coming back within this long is the same visit (a task opened from the list and closed again). */
export const VISIT_MS = 30 * 60_000;

export function continueVisit(visit: Visit | undefined, changes: ProjectChanges, now: number): Visit {
  if (!visit || now - visit.at > VISIT_MS) return { seenAt: changes.seen_at, items: changes.items, at: now };
  const known = new Set(visit.items.map((e) => e.id));
  return { ...visit, items: [...changes.items.filter((e) => !known.has(e.id)), ...visit.items], at: now };
}

/** "PR #41 · 20 分钟前" */
export const changeNote = (e: Pick<FeedEntry, "detail" | "detail_text" | "created_at">): string => [plainDetailOf(e), timeAgo(e.created_at)].filter(Boolean).join(" · ");
