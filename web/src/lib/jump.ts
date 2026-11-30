// Jumping to a message or a card in a chat column: load older pages until its anchor is in the
// DOM, scroll it to the middle and flash it. Shared by the rail, the outline, ?msg= links and the
// pending-cards tray. While pages load, the column's top reads 正在加载更早的消息 k/n 页 (loadingOlder).
import { useQueryClient } from "@tanstack/vue-query";
import { nextTick, reactive, toValue, type MaybeRefOrGetter } from "vue";
import { flattenMessages, keys, MESSAGE_PAGE, useMessages, type MessagePages } from "@/api/queries";
import type { TurnView } from "@/api/views";
import { messageAnchor } from "./forward";
import { turnAt } from "./turns";

/** A message (msg-<id>) or a card in the chat (q-<question id>, created_at to estimate the pages). */
export type JumpTarget = { message: number | string } | { question: string; at?: string };

/** The DOM id of a card drawn in the chat column. */
export const questionAnchor = (id: string) => `q-${id}`;

export const anchorOf = (t: JumpTarget) => ("message" in t ? messageAnchor(t.message) : questionAnchor(t.question));

/** Most pages one jump loads (50 messages each) before it gives up. */
export const MAX_JUMP_PAGES = 200;

/** Pages being loaded for a jump, per conversation: page k of about n (n 0 = unknown). */
const loading = reactive(new Map<string, { page: number; total: number }>());
export const loadingOlder = (cid: string | undefined) => (cid ? loading.get(cid) : undefined);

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

/** Scrolls the element to the middle and flashes it (styles/index.css .at-flash). */
export function reveal(el: HTMLElement) {
  el.scrollIntoView({ block: "center", behavior: "smooth" });
  el.classList.remove("at-flash");
  void el.offsetWidth;
  el.classList.add("at-flash");
  setTimeout(() => el.classList.remove("at-flash"), 2000);
}

/** jump(target) resolves true once the target is on screen, false when it is not in the conversation. */
export function useJumpToMessage(cid: MaybeRefOrGetter<string | undefined>) {
  const qc = useQueryClient();
  const messages = useMessages(cid);

  async function jump(target: JumpTarget): Promise<boolean> {
    const c = toValue(cid);
    if (!c) return false;
    const id = anchorOf(target);
    const loaded = () => flattenMessages(qc.getQueryData<MessagePages>(keys.messages(c)));
    const total = pagesToLoad(qc.getQueryData<TurnView[]>(keys.turns(c)), loaded(), target);
    try {
      for (let page = 0; ; page += 1) {
        await nextTick();
        const el = document.getElementById(id);
        if (el) {
          reveal(el);
          return true;
        }
        if (!messages.hasNextPage.value || page >= MAX_JUMP_PAGES) return false;
        loading.set(c, { page: page + 1, total: total && Math.max(total, page + 1) });
        await messages.fetchNextPage();
      }
    } finally {
      loading.delete(c);
    }
  }

  return { jump };
}
