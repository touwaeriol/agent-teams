// The chat's 待处理 button: which waiting card it stands on and where a click goes. The first
// click goes to the newest card, each next one to the next older card, wrapping back to the
// newest; a card already on screen only flashes; while older pages load for it, a click cancels.
// A jump from elsewhere (a ?card= link, the outline) that lands on a card moves it there, and
// when its card is answered it stands on the one that moved into its place.
import { computed, onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter } from "vue";
import type { QuestionView } from "@/api/views";
import { useOnScreen } from "./onScreen";
import { flash, loadingOlder, onConversationJump, questionAnchor, useJumpToMessage } from "./jump";
import { followIndex, nextUp } from "./pending";

export function usePendingSteps(cid: MaybeRefOrGetter<string | undefined>, cards: MaybeRefOrGetter<QuestionView[]>) {
  /** The card last gone to (none before the first click). */
  const current = ref<string>();
  let lastIndex = 0;
  const list = () => toValue(cards);
  const at = computed(() => (current.value ? list().findIndex((q) => q.id === current.value) : -1));
  const target = computed<QuestionView | undefined>(() => list()[nextUp(list(), current.value)]);
  const onScreen = useOnScreen(() => target.value && questionAnchor(target.value.id));

  watch(
    () => toValue(cards),
    (now) => {
      if (!current.value) return;
      if (at.value >= 0) return void (lastIndex = at.value);
      current.value = now.length ? now[followIndex(now, current.value, lastIndex)].id : undefined;
    },
  );

  const { jump, cancel } = useJumpToMessage(cid);
  const paging = ref(false);
  /** Older pages are loading for this button's jump: a click cancels it. */
  const busy = computed(() => paging.value && Boolean(loadingOlder(toValue(cid))));

  watch(
    () => toValue(cid),
    (c, _prev, onCleanup) => {
      current.value = undefined;
      if (!c) return;
      onCleanup(
        onConversationJump(c, (el) => {
          const q = list().find((x) => questionAnchor(x.id) === el.id);
          if (q) current.value = q.id;
        }),
      );
    },
    { immediate: true },
  );

  /** Goes to the next card; resolves with it (undefined when it only cancelled or there is none). */
  async function step(): Promise<QuestionView | undefined> {
    if (busy.value) return void cancel();
    const q = target.value;
    if (!q) return undefined;
    const el = onScreen.value ? document.getElementById(questionAnchor(q.id)) : null;
    current.value = q.id;
    if (el) {
      flash(el);
      return q;
    }
    paging.value = true;
    await jump({ question: q.id, at: q.created_at }); // says itself when the card is not there
    paging.value = false;
    return q;
  }

  onScopeDispose(() => (paging.value = false));
  return { current, at, target, onScreen, busy, step, cancel };
}
