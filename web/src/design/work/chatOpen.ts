// “和组长直接说”展开还是收起：展开过一次就一直记住（所有任务共用一个选择），收起也记住。
// ?chat=1 / ?chat=0 只管这一次打开；?msg=…（跳到某条消息）时必须展开。
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import { readLocal, writeLocal } from "@/lib/persist";

const KEY = "at:task-chat-open";
const stored = ref(readLocal(KEY) === "1");

export function useChatOpen(tid: () => string, mine: () => boolean) {
  const route = useRoute();
  /** 只对当前任务、这一次打开有效的选择。 */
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
    writeLocal(KEY, v ? "1" : null);
  }
  return { open, set };
}
