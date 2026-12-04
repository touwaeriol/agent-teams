// What the phone and tablet navigation (TabBar, NavRail, NavButton's back, edge swipes) share: the bar the window
// gets, the three tabs, the inbox count and going back one page.
import { FolderKanban, Inbox, UserRound, type LucideIcon } from "lucide-vue-next";
import { computed, onBeforeUnmount, onMounted, type ComputedRef, type Ref } from "vue";
import { useRoute, useRouter, type Router } from "vue-router";
import { useProjects } from "@/api/queries";
import { $t } from "@/i18n";
import { installBackButton, installEdgeSwipe, ownsEdgeSwipe } from "@/lib/edgeBack";
import { inboxCount } from "@/lib/inbox";
import { usePane } from "@/lib/layout";
import { parentOf, navModeOf, TAB_ROOT, tabOf, type NavMode, type Tab } from "@/lib/navigation";
import { prefersReducedMotion } from "@/lib/motion";
import { usePlatform } from "@/lib/platform";
import { toast } from "@/lib/toast";

export const useNavMode = (): ComputedRef<NavMode> => {
  const pane = usePane();
  const { platform } = usePlatform();
  return computed(() => navModeOf(pane.value, platform));
};

export interface TabItem {
  tab: Tab;
  to: string;
  label: string;
  icon: LucideIcon;
}

export const tabs = (): TabItem[] => [
  { tab: "projects", to: TAB_ROOT.projects, label: $t("项目"), icon: FolderKanban },
  { tab: "inbox", to: TAB_ROOT.inbox, label: $t("收件箱"), icon: Inbox },
  { tab: "me", to: TAB_ROOT.me, label: $t("我的"), icon: UserRound },
];

/** The inbox badge: the same count as the sidebar's inbox button and the project rows' WaitingBadge. */
export function useInboxCount() {
  const projects = useProjects();
  return computed(() => inboxCount(projects.data.value ?? []));
}

/** The in-app page the browser's back goes to (vue-router keeps it in history.state), if any. */
const historyBack = (): string | null => {
  const back = (window.history.state as { back?: unknown } | null)?.back;
  return typeof back === "string" ? back : null;
};

/** Back one page: through the history when it holds an in-app page, else up to the parent (a link opened cold). */
export function goBack(router: Router, path = router.currentRoute.value.path): boolean {
  if (parentOf(path) === null) return false;
  if (historyBack()) router.back();
  else void router.replace(parentOf(path)!);
  return true;
}

const BACK_LABEL_MAX = 6;

/** The back button of the current page (shown in the one-column layout, see NavButton): none on a tab's first page; the iOS label names the page it returns to. */
export function useBack() {
  const route = useRoute();
  const router = useRouter();
  const target = computed(() => (parentOf(route.path) === null ? null : (historyBack() ?? parentOf(route.path))));
  const label = computed(() => {
    const to = target.value;
    const tab = tabs().find((t) => t.to === to);
    return tab && tab.label.length <= BACK_LABEL_MAX ? tab.label : $t("返回");
  });
  return { show: computed(() => target.value !== null), label, go: () => goBack(router, route.path) };
}

/** A tab tapped: another tab opens on its first page (replacing, so back does not walk the tabs); the current one goes
 * back to its first page, or scrolls to the top when already there. */
export function useTabs() {
  const route = useRoute();
  const router = useRouter();
  const active = computed(() => tabOf(route.path));
  function open(item: TabItem) {
    if (item.tab !== active.value || route.path !== item.to) return void router.replace(item.to);
    document.querySelector("[data-scroller]")?.scrollTo({ top: 0, behavior: prefersReducedMotion() ? "auto" : "smooth" });
  }
  return { active, open };
}

const safeLeft = () => parseFloat(getComputedStyle(document.documentElement).getPropertyValue("--safe-left")) || 0;

/** Back without a button, for the shell: the iOS edge swipe drags `page`; Android's back button walks back (edgeBack.ts). */
export function useBackGestures(page: Ref<HTMLElement | null>) {
  const router = useRouter();
  const info = usePlatform();
  const path = () => router.currentRoute.value.path;
  const canGoBack = () => parentOf(path()) !== null;
  const back = () => void goBack(router);
  const stops: (() => void)[] = [];
  onMounted(() => {
    if (ownsEdgeSwipe(info)) stops.push(installEdgeSwipe(window, { page: () => page.value, canGoBack, goBack: back, reducedMotion: prefersReducedMotion, inset: safeLeft }));
    stops.push(
      installBackButton(window, {
        canGoBack,
        goBack: back,
        home: () => path() === TAB_ROOT.projects,
        goHome: () => void router.replace(TAB_ROOT.projects),
        armExit: () => toast.info($t("再按一次退出")),
      }),
    );
  });
  onBeforeUnmount(() => stops.splice(0).forEach((stop) => stop()));
}
