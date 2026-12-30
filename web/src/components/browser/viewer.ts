// The one picture of the app: what it shows and how the user opens it. The rules are lib/browser/requests.ts; BrowserHost
// holds it over whatever page is open.
import { computed, reactive, shallowRef } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useMe, useMyWaiting } from "@/api/queries";
import { service } from "@/lib/browser/service";
import { addressOf, CLOSED, closed, helpRequests, opened, putAway, type HelpRequest, type Shape, type Shown, type Viewer } from "@/lib/browser/requests";
import { useIsWide } from "@/lib/media";
import { useProjectUiStore } from "@/stores/projectUi";

export const viewer = shallowRef<Viewer>(CLOSED);
/** Answered here: gone at once, before the waiting list is fetched again. */
const answered = reactive(new Set<string>());
export const markAnswered = (id: string): void => void answered.add(id);
/** The user went to look: the card's button then says 完成了. */
export const looked = reactive(new Set<string>());

/** Every open request for help, oldest first, whether or not the user put it away. */
export function useHelpRequests() {
  const list = useMyWaiting();
  return computed(() => (service.up.value ? helpRequests(list.data.value?.items).filter((r) => !answered.has(r.id)) : []));
}

/** The requests still to come up by themselves, and putting them away: they stay so after a reload. */
export function useWaitingHelp() {
  const store = useProjectUiStore();
  const me = useMe();
  const user = computed(() => me.data.value?.id);
  const requests = useHelpRequests();
  const dismissed = (id: string, pid: string) => store.of(user.value, pid).browserDismissed.includes(id);
  const waiting = computed(() => requests.value.filter((r) => !dismissed(r.id, r.pid)));
  /** What waits now does not come up again; its cards in the tasks stay. */
  function dismiss() {
    for (const r of waiting.value) store.update(user.value, r.pid, { browserDismissed: [r.id] });
  }
  return {
    requests,
    waiting,
    dismissed,
    dismiss,
    close: () => {
      dismiss();
      viewer.value = closed(viewer.value);
    },
    putAway: () => {
      dismiss();
      viewer.value = putAway(viewer.value);
    },
  };
}

/** Opens the picture: the window on wide screens, else the whole screen, by the page's address, so that the system's back closes it. */
export function useOpenBrowser() {
  const route = useRoute();
  const router = useRouter();
  const wide = useIsWide();
  const open = (at: Shown, shape?: Shape) => {
    if (wide.value) viewer.value = opened(viewer.value, at, shape);
    else void router.push({ path: route.path, query: { ...route.query, browser: addressOf(at) } });
  };
  /** The user goes to do what was asked: the window opens large. */
  const help = (r: Pick<HelpRequest, "id" | "cid" | "pid" | "tab">) => {
    looked.add(r.id);
    open({ cid: r.cid, pid: r.pid, key: r.tab }, "large");
  };
  return { open, help };
}
