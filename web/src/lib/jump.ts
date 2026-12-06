// Jumping to a message or a card in a chat column: load older pages until its anchor is in the
// DOM, scroll it to the middle and flash it. Shared by the rail, the outline, ?msg= / ?card= links and the
// chat's 待处理 button. While pages load, the column's top reads 正在加载更早的消息 k/n 页 (loadingOlder).
import { useQueryClient } from "@tanstack/vue-query";
import { nextTick, onScopeDispose, reactive, ref, toValue, watch, type MaybeRefOrGetter } from "vue";
import { useRoute, useRouter } from "vue-router";
import { flattenMessages, keys, MESSAGE_PAGE, useMessages, useQuestions, type MessagePages } from "@/api/queries";
import type { QuestionView, TurnView } from "@/api/views";
import { $t } from "@/i18n";
import { useSubtreeActive } from "./active";
import { messageAnchor } from "./forward";
import { toast } from "./toast";
import { turnAt } from "./turns";

/** A message (msg-<id>) or a card in the chat (q-<question id>, created_at to estimate the pages). */
export type JumpTarget = { message: number | string } | { question: string; at?: string };

/** The DOM id of a card drawn in the chat column. */
export const questionAnchor = (id: string) => `q-${id}`;

/** ?card=review (a 待验收 notification): the thread's acceptance card (ReviewCard), not a question. */
export const REVIEW_CARD = "review";

export const anchorOf = (t: JumpTarget) => ("message" in t ? messageAnchor(t.message) : questionAnchor(t.question));

/** Most pages one jump loads (50 messages each) before it gives up. */
export const MAX_JUMP_PAGES = 200;

/** Pages being loaded for a jump, per conversation: page k of about n (n 0 = unknown). */
const loading = reactive(new Map<string, { page: number; total: number }>());
export const loadingOlder = (cid: string | undefined) => (cid ? loading.get(cid) : undefined);
/** The latest jump per conversation: a newer one cancels the one still paging (it stops and leaves the progress alone). */
const latest = new Map<string, number>();
const activeRun = new Map<string, number>();
type JumpHandlers = { hit: (el: HTMLElement) => void; miss?: () => void };
const listeners = new Map<string, Set<JumpHandlers>>();

/** The anchor a jump is looking for: folded content holding it (a group of system events) unfolds to show it. */
const sought = ref<string | null>(null);
export const soughtAnchor = () => sought.value;
/** Who set the anchor: only that jump's seek clears it (a newer jump, even to the same target, keeps its own). */
let seeks = 0;
let owner = 0;
/** Sets the anchor; returns the token releaseAnchor takes. */
export const seekAnchor = (id: string): number => {
  sought.value = id;
  return (owner = ++seeks);
};
export const releaseAnchor = (token: number) => {
  if (owner === token) sought.value = null;
};

/** True while a jump in `cid` is still locating or scrolling to its target. */
export const isJumping = (cid: string | undefined): boolean => Boolean(cid && activeRun.has(cid));

/** Notifies `onHit` when `useJumpToMessage` reveals a target in `cid`, or `onMiss` when a jump ends without landing. */
export function onConversationJump(cid: string, onHit: (el: HTMLElement) => void, onMiss?: () => void): () => void {
  const entry: JumpHandlers = { hit: onHit, miss: onMiss };
  let set = listeners.get(cid);
  if (!set) listeners.set(cid, (set = new Set()));
  set.add(entry);
  return () => {
    set.delete(entry);
    if (!set.size) listeners.delete(cid);
  };
}

/**
 * About how many pages still hold the target: the turns between it and the oldest loaded
 * message, times the loaded messages per turn. 0 when it cannot tell.
 */
export function pagesToLoad(turns: TurnView[] | undefined, loaded: { id: number | string }[], target: JumpTarget): number {
  if (!turns?.length || !loaded.length) return 0;
  const oldest = Number(loaded[0].id);
  const at = "message" in target ? turns.findIndex((t) => t.id === Number(target.message)) : target.at ? turnAt(turns, target.at) : -1;
  if (at < 0) return 0;
  const missing = turns.filter((t, i) => i >= at && t.id < oldest).length;
  if (!missing) return 0;
  const shown = Math.max(1, turns.filter((t) => t.id >= oldest).length);
  return Math.ceil((missing * loaded.length) / shown / MESSAGE_PAGE);
}

/** Flashes the element where it is (styles/index.css .at-flash). */
export function flash(el: HTMLElement) {
  el.classList.remove("at-flash");
  void el.offsetWidth;
  el.classList.add("at-flash");
  setTimeout(() => el.classList.remove("at-flash"), 2000);
}

/** Scrolls the element to the middle and flashes it. */
export function reveal(el: HTMLElement) {
  el.scrollIntoView({ block: "center", behavior: "smooth" });
  flash(el);
}

/**
 * jump(target) resolves true once the target is on screen; false when it is not in the conversation
 * or an older page failed to load (a toast says which, unless `quiet`), or when a newer jump in the
 * same conversation took over or the component switched conversations / went away (silently).
 * cancel() stops the conversation's jump still loading pages, whoever started it (回到底部 too).
 */
export function useJumpToMessage(cid: MaybeRefOrGetter<string | undefined>) {
  const qc = useQueryClient();
  const messages = useMessages(cid);
  /** This component's latest jump: dropped when the component switches conversations or goes away, so it ends quietly elsewhere. */
  let mine: { c: string; run: number } | undefined;
  function stop(c: string, run: number) {
    latest.set(c, run + 1);
    loading.delete(c);
    activeRun.delete(c);
    listeners.get(c)?.forEach((h) => h.miss?.());
  }
  function abortMine() {
    if (!mine || activeRun.get(mine.c) !== mine.run) return;
    const { c, run } = mine;
    mine = undefined;
    stop(c, run);
  }
  /** Stops the jump still loading pages in this conversation, whoever started it (the rail, a ?card= link, this component). */
  function cancel() {
    const c = toValue(cid);
    const run = c ? activeRun.get(c) : undefined;
    if (c && run !== undefined) stop(c, run);
  }
  watch(
    () => toValue(cid),
    (next, prev) => {
      if (next !== prev) abortMine();
    },
    { flush: "sync" },
  );
  onScopeDispose(abortMine);

  async function jump(target: JumpTarget, { quiet = false } = {}): Promise<boolean> {
    const c = toValue(cid);
    if (!c) return false;
    const id = anchorOf(target);
    const loaded = () => flattenMessages(qc.getQueryData<MessagePages>(keys.messages(c)));
    const total = pagesToLoad(qc.getQueryData<TurnView[]>(keys.turns(c)), loaded(), target);
    const run = (latest.get(c) ?? 0) + 1;
    latest.set(c, run);
    activeRun.set(c, run);
    mine = { c, run };
    const seek = seekAnchor(id);
    let landed = false;
    const current = () => latest.get(c) === run && toValue(cid) === c;
    try {
      for (let page = 0; ; page += 1) {
        await nextTick();
        if (!current()) return false;
        const el = document.getElementById(id);
        if (el) {
          landed = true;
          reveal(el);
          listeners.get(c)?.forEach((h) => h.hit(el));
          return true;
        }
        if (!messages.hasNextPage.value || page >= MAX_JUMP_PAGES) {
          if (!quiet) toast.info("message" in target ? $t("没找到要跳转的消息，它可能已被删除") : $t("对话里找不到这张卡片了"));
          return false;
        }
        loading.set(c, { page: page + 1, total: total && Math.max(total, page + 1) });
        const older = await messages.fetchNextPage();
        if (older.isError && current()) {
          toast.error($t("加载更早的消息失败，请稍后再试"));
          return false;
        }
      }
    } finally {
      if (mine?.c === c && mine.run === run) mine = undefined;
      // Even a cancelled jump drops its anchor; one a newer jump has set again stays.
      releaseAnchor(seek);
      if (current()) {
        loading.delete(c);
        activeRun.delete(c);
        if (!landed) listeners.get(c)?.forEach((h) => h.miss?.());
      }
    }
  }

  return { jump, cancel };
}

/** What a ?card= link finds in a chat's cards: open (jump), answered elsewhere (still drawn when a question), or gone. */
export type CardArrival = "open" | "answered" | "gone";

export function cardArrival(q: QuestionView): CardArrival {
  if (q.status === "open") return "open";
  return q.status === "answered" ? "answered" : "gone";
}

/**
 * ?msg=<message id> (with `messages`: only the chat the message belongs to, as for cards) and ?card=<card id> links: once the chat's first page and its
 * cards are loaded, scroll to the target and drop the query. A card link is handled only by the chat
 * holding the card (a thread page shows the coordinator and the thread side by side under one
 * address); answered says so (and still finds a question, which stays drawn), cancelled is not found.
 * ?card=review is for the chat drawing the acceptance card (`review`: the thread's own chat).
 */
export function useJumpQuery(
  cid: MaybeRefOrGetter<string | undefined>,
  { messages: withMessages = false, review = false }: { messages?: MaybeRefOrGetter<boolean>; review?: MaybeRefOrGetter<boolean> } = {},
) {
  const route = useRoute();
  const router = useRouter();
  const active = useSubtreeActive();
  const messages = useMessages(cid);
  const questions = useQuestions(cid);
  const { jump } = useJumpToMessage(cid);
  const drop = (name: string) => {
    const query = { ...route.query };
    delete query[name];
    void router.replace({ query });
  };

  async function toCard(q: QuestionView) {
    drop("card");
    const arrival = cardArrival(q);
    if (arrival === "gone") return void toast.info($t("对话里找不到这张卡片了"));
    if (arrival === "answered") toast.info($t("这张卡片已在别处作答"));
    if (arrival === "open" || q.kind === "question") await jump({ question: q.id, at: q.created_at }, { quiet: arrival === "answered" });
  }

  async function toReview() {
    drop("card");
    await nextTick();
    const el = document.getElementById(questionAnchor(REVIEW_CARD));
    if (el) reveal(el);
    else toast.info($t("当前没有待验收项"));
  }

  watch(
    () => [route.query.msg, route.query.card, toValue(cid), messages.isLoading.value, questions.data.value, active.value] as const,
    ([msg, card, c, loading, list, on]) => {
      if (!on || !c || loading) return;
      if (toValue(withMessages) && typeof msg === "string") {
        drop("msg");
        void jump({ message: msg });
        return;
      }
      if (toValue(review) && card === REVIEW_CARD) return void toReview();
      const q = typeof card === "string" ? list?.find((x) => x.id === card) : undefined;
      if (q) void toCard(q);
    },
    { immediate: true },
  );
}
