// Whether "和组长直接说" is expanded or folded: folded by default, and once expanded (or folded back) remembered across tasks.
// ?msg=… (deep link to a message) and ?chat=1|0 override for the current task visit without overwriting the saved preference.
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { readLocal, writeLocal } from "@/lib/persist";

export const CHAT_OPEN_KEY = "at:task-chat-open";
const stored = ref(readLocal(CHAT_OPEN_KEY) === "1");

export function useChatOpen(tid: () => string, mine: () => boolean) {
  stored.value = readLocal(CHAT_OPEN_KEY) === "1";
  const route = useRoute();
  /** One-off override for this task visit (?msg=, ?chat=, or an answered ?card= that lives in chat). */
  const once = ref<boolean | null>(null);
  watch(tid, () => (once.value = null));
  watch(
    () => [mine(), route.query.chat, route.query.msg] as const,
    ([on, chat, msg]) => {
      if (!on) return;
      if (msg) once.value = true;
      else if (chat === "1" || chat === "0") once.value = chat === "1";
    },
    { immediate: true },
  );
  const open = computed(() => once.value ?? stored.value);
  function set(v: boolean, remember = true) {
    once.value = remember ? null : v;
    if (!remember) return;
    stored.value = v;
    writeLocal(CHAT_OPEN_KEY, v ? "1" : null);
  }
  return { open, set };
}
