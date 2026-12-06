// Copy text to the clipboard with the usual feedback: a 已复制 toast and a `copied` flag for the button's check icon.
import { $t } from "@/i18n";
import { ref } from "vue";
import { toast } from "@/lib/toast";

export function useCopy(resetMs = 1500) {
  const copied = ref(false);
  async function copy(text: string) {
    await navigator.clipboard.writeText(text);
    copied.value = true;
    toast.success($t("已复制"));
    setTimeout(() => (copied.value = false), resetMs);
  }
  return { copied, copy };
}
