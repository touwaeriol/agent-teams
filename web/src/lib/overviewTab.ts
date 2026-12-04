// The phone overview's tabs (?sheet=…): 讨论串 / 资料库 / 定时任务.
import { computed, ref, type Ref } from "vue";
import { useRoute, useRouter, type Router } from "vue-router";
import type { NavMode } from "./navigation";
export const OVERVIEW_TAB_IDS = ["threads", "library", "schedules"] as const;
export type OverviewTab = (typeof OVERVIEW_TAB_IDS)[number];

/** The open overview tab, or null when the overview is closed. */
export function overviewTabOf(value: unknown): OverviewTab | null {
  return OVERVIEW_TAB_IDS.includes(value as OverviewTab) ? (value as OverviewTab) : null;
}

/** Where a project's overview goes for the window (design #107 §2): the list column of a phone or tablet layout (beside
 * the rail, or a hinge's list segment), the desktop's thread panel (from lg up), else a sheet over the chat (phones,
 * short landscape windows). */
export type OverviewPlace = "column" | "panel" | "sheet";
export function overviewPlace(mode: Pick<NavMode, "bar" | "list">, panelFits: boolean): OverviewPlace {
  if (mode.list && mode.bar !== "none") return "column";
  return panelFits ? "panel" : "sheet";
}

// One per router (the app has one, each test its own), and only for the project it was picked in: another project opens
// on its default tab.
const picked = new WeakMap<Router, Ref<{ pid: unknown; tab: OverviewTab }>>();
/** The list column's open tab, one for the column (ProjectShell) and the header's 资料库 button (MainHeader), so the
 * button follows a tab picked by hand. Setting it also moves ?sheet= once that is in the address (`address`: always). */
export function useColumnTab() {
  const route = useRoute();
  const router = useRouter();
  if (!picked.has(router)) picked.set(router, ref({ pid: undefined, tab: "threads" }));
  const state = picked.get(router)!;
  const tab = computed<OverviewTab>({
    get: () => (state.value.pid === route.params.pid ? state.value.tab : "threads"),
    set: (t) => (state.value = { pid: route.params.pid, tab: t }),
  });
  function set(t: OverviewTab, address = false) {
    tab.value = t;
    if ((address || overviewTabOf(route.query.sheet)) && route.query.sheet !== t) void router.replace({ query: { ...route.query, sheet: t } });
  }
  return { tab, set };
}
