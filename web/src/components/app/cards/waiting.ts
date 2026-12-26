// Shared metadata and pure helpers for WaitingItem (等你处理) across Home, Coordinator, Inbox and Task detail.
import {
  Bell,
  CircleAlert,
  CircleCheck,
  CirclePause,
  Flag,
  MessageCircleQuestion,
  MessageSquareText,
  ShieldCheck,
  WifiOff,
} from "lucide-vue-next";
import { computed, inject, provide, toValue, type Component, type InjectionKey, type MaybeRefOrGetter } from "vue";
import { useProject, useThreads, useWaiting } from "@/api/queries";
import type { QuestionView, ThreadView, WaitingItem } from "@/api/views";
import { $t } from "@/i18n";
import { waitingItemsOf } from "@/lib/inbox";
import { REVIEW_CARD } from "@/lib/jump";
import { pendingCards } from "@/lib/pending";
import { ownName, personAction, speakerLabel } from "@/lib/people";
import { ACCEPTANCE_LABEL, showReviewCard } from "@/lib/present";
import { toast } from "@/lib/toast";

export type WaitingKind = WaitingItem["kind"];

export interface WaitingKindSpec {
  icon: Component;
  tone: string;
  tile: string;
  label: string;
  /** Handled in place with an interactive card (question, approval, acceptance); others get a direct navigation button. */
  inline: boolean;
  actionLabel: string;
}

export const WAITING_KINDS: Record<WaitingKind, WaitingKindSpec> = {
  question: { icon: MessageCircleQuestion, tone: "text-warn", tile: "#C2570C", label: $t("提问"), inline: true, actionLabel: $t("去对话里看") },
  approval: { icon: ShieldCheck, tone: "text-info", tile: "#2F6FDB", label: $t("审批"), inline: true, actionLabel: $t("去对话里看") },
  acceptance: { icon: CircleCheck, tone: "text-[#7A4FD1] dark:text-[#B9A2F5]", tile: "#7A4FD1", label: ACCEPTANCE_LABEL, inline: true, actionLabel: $t("看这个任务") },
  ai_request: { icon: MessageSquareText, tone: "text-warn", tile: "#C2570C", label: $t("等你回复"), inline: false, actionLabel: $t("去回复") },
  milestones: { icon: Flag, tone: "text-warn", tile: "#C2570C", label: $t("里程碑待确认"), inline: false, actionLabel: $t("去确认") },
  reminder: { icon: Bell, tone: "text-warn", tile: "#C2570C", label: $t("提醒到点"), inline: false, actionLabel: $t("去看任务") },
  stalled: { icon: CirclePause, tone: "text-warn", tile: "#C2570C", label: $t("任务停住"), inline: false, actionLabel: $t("去推一下") },
  failed: { icon: CircleAlert, tone: "text-bad", tile: "#B42318", label: $t("任务失败"), inline: false, actionLabel: $t("去处理") },
  lead_down: { icon: WifiOff, tone: "text-bad", tile: "#B42318", label: $t("组长离线"), inline: false, actionLabel: $t("去查看") },
};

export const waitingKindOf = (kind: WaitingKind): WaitingKindSpec => WAITING_KINDS[kind] ?? WAITING_KINDS.question;

/**
 * Concise role/reason label for a WaitingItem row ("统筹提问", "组长提问", "a2 请求权限", "等你验收"),
 * normalizing raw server/mock `detail` strings ("coordinator 提问", "统筹 提问", "lead-13 提问", "a2 请求确认",
 * "PR 已就绪，等你验收合并") through `lib/people.ts`.
 */
export function waitingWhatOf(item: WaitingItem): string {
  const raw = (item.detail ?? "").trim();
  if (item.kind === "question") {
    const m = raw.match(/^(.*?)\s*提问$/);
    if (m) {
      const asker = m[1].trim();
      const who = item.thread_no === null && !ownName(asker) ? $t("统筹") : speakerLabel(asker || (item.thread_no === null ? "" : "lead"));
      return personAction(who, $t("提问"));
    }
    return raw || personAction(item.thread_no === null ? $t("统筹") : $t("组长"), $t("提问"));
  }
  if (item.kind === "approval") {
    const m = raw.match(/^(.*?)\s*请求(?:确认|权限)$/);
    if (m) {
      const asker = m[1].trim();
      const who = item.thread_no === null && !ownName(asker) ? $t("统筹") : speakerLabel(asker || (item.thread_no === null ? "" : "lead"));
      return personAction(who, $t("请求权限"));
    }
    return raw || $t("请求权限");
  }
  if (item.kind === "acceptance") {
    if (!raw || raw === "PR 已就绪，等你验收合并" || raw === $t("PR 已就绪，等你验收合并") || raw === ACCEPTANCE_LABEL) {
      return ACCEPTANCE_LABEL;
    }
    return raw;
  }
  if (item.kind === "ai_request") {
    const m = raw.match(/^(.*?)\s*请你回复$/);
    if (m) {
      const asker = m[1].trim();
      const who = item.thread_no === null && !ownName(asker) ? $t("统筹") : speakerLabel(asker || (item.thread_no === null ? "" : "lead"));
      return personAction(who, $t("请你回复"));
    }
  }
  return raw || waitingKindOf(item.kind).label;
}

export function waitingItemUrl(item: WaitingItem): string {
  if (item.url) return item.url;
  if (item.kind === "milestones") return `/projects/${item.project_id}/overview`;
  return item.thread_no !== null ? `/projects/${item.project_id}/threads/${item.thread_no}` : `/projects/${item.project_id}`;
}

export function waitingSourceTitle(item: WaitingItem, threads: ThreadView[] = []): string {
  if (item.thread_no !== null) {
    const title = item.thread_title || threads.find((t) => t.no === item.thread_no)?.title || "";
    return title ? `#${item.thread_no} ${title}` : `#${item.thread_no}`;
  }
  return item.kind === "milestones" ? $t("项目首页") : $t("统筹");
}

export function waitingSourceUrl(item: WaitingItem): string {
  if (item.thread_no !== null) return `/projects/${item.project_id}/threads/${item.thread_no}`;
  return item.kind === "milestones" ? `/projects/${item.project_id}/overview` : `/projects/${item.project_id}`;
}

/** Cross-project source line (Inbox): 项目名 · #12 (标题). */
export function waitingProjectSource(item: WaitingItem): string {
  if (item.thread_no === null) return item.project_name;
  const suffix = item.kind === "acceptance" && item.thread_title ? ` ${item.thread_title}` : "";
  return [item.project_name, `#${item.thread_no}${suffix}`].filter(Boolean).join(" · ");
}

/** Anchor id (without the `q-` prefix that questionAnchor adds) for a waiting item. */
export function waitingAnchorId(item: WaitingItem, anchor = "", inThread = false): string {
  if (inThread) {
    if (item.kind === "acceptance") return REVIEW_CARD;
    if (item.question_id) return item.question_id;
    return item.id;
  }
  return anchor + item.id;
}

/** Coordinator's own question / approval cards are already drawn inline where they were asked in CoordinatorChat. */
export const isCoordinatorInlineCard = (item: WaitingItem): boolean =>
  item.thread_no === null && (item.kind === "question" || item.kind === "approval");

/**
 * Waiting items drawn at the end of CoordinatorChat (oldest first so the newest sits above the composer):
 * excludes coordinator's own inline question/approval cards, and excludes any task currently open in the right panel
 * so the same card never appears twice on screen.
 */
export function coordinatorTrailingItems(items: WaitingItem[], openInPanelNo: number | null = null): WaitingItem[] {
  return items
    .filter((i) => !isCoordinatorInlineCard(i) && (openInPanelNo === null || i.thread_no !== openInPanelNo))
    .slice()
    .reverse();
}

/**
 * Waiting items rendered as cards inside a single task's overview (TaskOverview):
 * question, approval, acceptance (keeping an accepting review card visible until merge settles), and ai_request (jumps to ?msg=).
 * Status-level waiting items (stalled, failed, lead_down, reminder) are already shown with actions in TaskFacts right above.
 */
const TASK_OVERVIEW_CARD_KINDS = new Set<WaitingKind>(["question", "approval", "acceptance", "ai_request"]);

export function threadWaitingItems(items: WaitingItem[], thread: ThreadView): WaitingItem[] {
  const mine = items.filter((i) => i.thread_no === thread.no && TASK_OVERVIEW_CARD_KINDS.has(i.kind));
  if (showReviewCard(thread) && !mine.some((i) => i.kind === "acceptance")) {
    return [
      {
        id: `review:${thread.id}`,
        kind: "acceptance",
        project_id: thread.project_id,
        project_name: "",
        thread_no: thread.no,
        thread_title: thread.title,
        conversation_id: thread.id,
        question_id: null,
        title: thread.title,
        detail: thread.merge_error ? $t("合并未完成，等你处理：{err}", { err: thread.merge_error }) : $t("PR 已就绪，等你验收合并"),
        url: `/projects/${thread.project_id}/threads/${thread.no}?card=review`,
        at: thread.status_since ?? thread.last_activity_at ?? thread.updated_at,
      },
      ...mine,
    ];
  }
  return mine;
}

/** First non-card waiting item of a thread (stalled / failed / lead_down / reminder), so TaskFacts carries its anchor id for ChatFab. */
export function threadFactsAnchorId(items: WaitingItem[], threadNo: number): string | undefined {
  const hit = items.find((i) => i.thread_no === threadNo && !TASK_OVERVIEW_CARD_KINDS.has(i.kind));
  return hit ? waitingAnchorId(hit, "", true) : undefined;
}

export const TASK_CARD = "task-";

export interface FabCard {
  card: QuestionView;
  label: string;
  to?: string;
}

/**
 * Extra targets for CoordinatorChat's floating hand button (ChatFab), oldest first so ChatViewport's
 * `[...pendingCards(ownQuestions), ...more]` has the exact same total count as `items` (等你处理) even when
 * one task is open in the right panel (whose cards use the right panel's own anchors).
 */
export function fabCards(items: WaitingItem[], ownQuestions: QuestionView[] | undefined, openInPanelNo: number | null = null): FabCard[] {
  const knownOwnIds = new Set([
    ...pendingCards(ownQuestions).map((q) => q.id),
    ...(ownQuestions ?? []).filter((q) => q.status !== "open").map((q) => q.id),
  ]);
  return items
    .filter((i) => !(isCoordinatorInlineCard(i) && i.question_id && knownOwnIds.has(i.question_id)))
    .slice()
    .reverse()
    .map((i) => {
      const inRightPanel = openInPanelNo !== null && i.thread_no === openInPanelNo;
      const id = inRightPanel
        ? waitingAnchorId(i, "", true)
        : isCoordinatorInlineCard(i) && i.question_id
          ? i.question_id
          : waitingAnchorId(i, TASK_CARD, false);
      const what = waitingWhatOf(i);
      const label = i.thread_no !== null ? `#${i.thread_no} ${what}` : what;
      return {
        label,
        to: waitingItemUrl(i),
        card: {
          id,
          conversation_id: i.conversation_id,
          thread_no: i.thread_no,
          asker: "",
          task_id: null,
          audience: "user",
          kind: i.kind === "approval" ? "approval" : "question",
          text: i.title,
          options: [],
          detail: {},
          blocking: true,
          answer: null,
          status: "open",
          decided_by: null,
          created_at: i.at,
          answered_at: null,
        },
      };
    });
}

/** All WaitingItem[] of one project (server `waiting.items`, with fallback for legacy fixtures), newest first. */
export function useProjectWaitingItems(pid: MaybeRefOrGetter<string>) {
  const id = () => toValue(pid);
  const project = useProject(id);
  const waiting = useWaiting(id);
  const threads = useThreads(id);
  const list = computed<ThreadView[]>(() => (Array.isArray(threads.data.value) ? threads.data.value : []));
  const items = computed<WaitingItem[]>(() => waitingItemsOf(waiting.data.value, project.data.value, list.value));
  return { items, threads: list, loading: computed(() => waiting.isLoading.value) };
}

/** Tells the user where an answer went when a task's card was answered outside the task itself (Home, Coordinator, Inbox). */
const ANSWERED: InjectionKey<(q: QuestionView) => void> = Symbol("answered");
export const provideAnswered = () =>
  provide(ANSWERED, (q) => {
    if (q.thread_no != null) {
      toast.success(
        q.kind === "approval"
          ? $t("已处理，#{no} 接着做", { no: q.thread_no })
          : $t("已发给 #{no} 的组长", { no: q.thread_no }),
      );
    }
  });
export const useAnswered = () => inject(ANSWERED, undefined);
