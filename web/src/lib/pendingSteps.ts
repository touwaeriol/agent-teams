// The chat's 待处理 button: which waiting card it stands on and where a click goes. The first
// click goes to the newest card, each next one to the next older card, wrapping back to the
// newest; a card already on screen only flashes; while older pages load for it, a click cancels.
// A jump from elsewhere (a ?card= link, the outline) that lands on a card moves it there, and
// when its card is answered it stands on the one that moved into its place; a newer card coming in
// sends the next click to the newest.
import { computed, onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter } from "vue";
import type { QuestionView } from "@/api/views";
import { useOnScreen } from "./onScreen";
import { flash, loadingOlder, onConversationJump, questionAnchor, useJumpToMessage } from "./jump";
import { nextUp } from "./pending";

/** The newest card is one `old` did not have. */
const isNewer = (now: QuestionView[], old: QuestionView[]) => Boolean(now.length) && !old.some((q) => q.id === now.at(-1)?.id);

export function usePendingSteps(cid: MaybeRefOrGetter<string | undefined>, cards: MaybeRefOrGetter<QuestionView[]>) {
  /** The card last gone to (none before the first click, or once a newer card came in: the next click goes to the newest). */
  const current = ref<string>();
  const list = () => toValue(cards);
  const at = computed(() => (current.value ? list().findIndex((q) => q.id === current.value) : -1));
  const target = computed<QuestionView | undefined>(() => list()[nextUp(list(), current.value)]);
  const onScreen = useOnScreen(() => target.value && questionAnchor(target.value.id));

  // A newer card came in: start again from the newest. The current card answered: stand on the one
  // that moved into its place (the next click goes on up from there), none when it was the newest.
  watch(
    () => toValue(cards),
    (now, old = []) => {
      if (!current.value) return;
      if (isNewer(now, old)) current.value = undefined;
      else if (at.value < 0) current.value = now[old.findIndex((q) => q.id === current.value)]?.id;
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
