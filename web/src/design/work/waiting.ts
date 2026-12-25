// 一个项目里等用户处理的事：各任务的提问、审批、验收（和 /waiting 同一份）。统筹、首页、收件箱、任务页都从这里取。
import { computed, inject, provide, type InjectionKey, type MaybeRefOrGetter, toValue } from "vue";
import { useThreads, useWaiting } from "@/api/queries";
import type { QuestionView, ThreadView } from "@/api/views";
import { approvalCommand, showReviewCard } from "@/lib/present";
import { toast } from "@/lib/toast";

export type WaitingItem = { key: string; at: string; no: number | null; title: string; kind: "question" | "approval" | "review"; what: string } & (
  | { question: QuestionView; cid: string; thread?: undefined }
  | { question?: undefined; cid?: undefined; thread: ThreadView }
);

const KIND_WHAT = { question: "提问", approval: "请求权限" } as const;
/** 谁在等：组长提问 / dev-2 请求权限 / 等你验收。 */
export function askerLine(q: QuestionView): string {
  if (q.detail?.server_git) return `${q.asker} 要用仓库凭据`;
  if (q.kind === "approval" && q.detail?.tool_name === "ExitPlanMode") return `${q.asker} 的计划等你批准`;
  if (q.thread_no == null) return `统筹${KIND_WHAT[q.kind === "approval" ? "approval" : "question"]}`;
  if (q.asker.startsWith("lead")) return `组长${KIND_WHAT[q.kind === "approval" ? "approval" : "question"]}`;
  return `${q.asker} ${KIND_WHAT[q.kind === "approval" ? "approval" : "question"]}`;
}
const questionTitle = (q: QuestionView) => (q.kind === "approval" ? q.text || approvalCommand(q) : (q.detail?.questions?.[0]?.question ?? q.text));

/** 旧接口的等待列表里可能没有会话 id：任务的会话 id 就是任务 id。 */
export const conversationOf = (q: QuestionView, threads: ThreadView[]) => q.conversation_id || threads.find((t) => t.no === q.thread_no)?.id || (q.thread_no != null ? `t${q.thread_no}` : "");

export function waitingItem(q: QuestionView, threads: ThreadView[]): WaitingItem {
  const approval = q.kind === "approval";
  return { key: q.id, at: q.created_at, no: q.thread_no ?? null, title: questionTitle(q), kind: approval ? "approval" : "question", what: askerLine(q), question: q, cid: conversationOf(q, threads) };
}
export function reviewItem(t: ThreadView): WaitingItem {
  return { key: `review-${t.id}`, at: t.last_activity_at ?? t.updated_at, no: t.no, title: `${t.title}做完了`, kind: "review", what: t.merge_error ? "合并失败" : "等你验收", thread: t };
}

/** 新的在前。threads 里已经在验收的也算上，点了“通过”之后到合并完成之前卡片不会消失。 */
export function useWaitingItems(pid: MaybeRefOrGetter<string>) {
  const waiting = useWaiting(() => toValue(pid));
  const threads = useThreads(() => toValue(pid));
  const list = computed<ThreadView[]>(() => (Array.isArray(threads.data.value) ? threads.data.value : []));
  const items = computed<WaitingItem[]>(() => {
    const questions = (waiting.data.value?.questions ?? []).filter((q) => q.audience === "user" && q.status === "open");
    const live = new Map(list.value.map((t) => [t.id, t]));
    const reviews = new Map<string, ThreadView>();
    for (const t of waiting.data.value?.reviews ?? []) if (showReviewCard(live.get(t.id) ?? t)) reviews.set(t.id, live.get(t.id) ?? t);
    for (const t of list.value) if (showReviewCard(t)) reviews.set(t.id, t);
    return [...questions.map((q) => waitingItem(q, list.value)), ...[...reviews.values()].map(reviewItem)].sort((a, b) => b.at.localeCompare(a.at));
  });
  return { items, threads: list, loading: computed(() => waiting.isLoading.value || threads.isLoading.value) };
}

/** 卡片答完后告诉用户答案去了哪：卡片在任务以外的地方（统筹、首页、收件箱）时才需要说。 */
const ANSWERED: InjectionKey<(q: QuestionView) => void> = Symbol("answered");
export const provideAnswered = () =>
  provide(ANSWERED, (q) => {
    if (q.thread_no != null) toast.success(q.kind === "approval" ? `已处理，#${q.thread_no} 接着做` : `已发给 #${q.thread_no} 的组长`);
  });
export const useAnswered = () => inject(ANSWERED, undefined);

/** 统筹聊天里任务卡片的锚点前缀：右边同时开着那个任务时，两处的卡片不能同名。 */
export const TASK_CARD = "task-";
/** 给手形按钮用：任务里的卡片（旧的在前，新的在最下面），名字直接说来自哪个任务。 */
export interface FabCard {
  card: QuestionView;
  label: string;
}
export const fabCards = (items: WaitingItem[]): FabCard[] =>
  items
    .filter((i) => i.no !== null)
    .reverse()
    .map((i) => ({ label: `#${i.no} ${i.what}`, card: { ...(i.question ?? ({ kind: "question", asker: "", thread_no: i.no, text: i.title } as QuestionView)), id: TASK_CARD + i.key, created_at: i.at } }));
