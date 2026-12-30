import { computed, type ComputedRef } from "vue";
import { useRoute } from "vue-router";
import { $t } from "@/i18n";
import type { HelpRequest } from "@/lib/browser/requests";
import { useWaitingHelp } from "./viewer";

/** Under a request: its task when another page is open, and how many more wait. */
export function useHelpNote(request: () => HelpRequest | undefined): ComputedRef<string> {
  const route = useRoute();
  const { waiting } = useWaitingHelp();
  const elsewhere = (r: HelpRequest) => route.params.pid !== r.pid || (r.threadNo !== null && route.params.no !== undefined && Number(route.params.no) !== r.threadNo) || (r.threadNo !== null && route.params.no === undefined && !route.path.startsWith("/sessions/"));
  return computed(() => {
    const r = request();
    if (!r) return "";
    const more = waiting.value.filter((x) => x.id !== r.id).length;
    return [elsewhere(r) && [r.threadNo !== null && `#${r.threadNo}`, r.title].filter(Boolean).join(" "), more > 0 && $t("还有 {n} 件", { n: more })].filter(Boolean).join(" · ");
  });
}
