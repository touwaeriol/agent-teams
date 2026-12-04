// The phone overview's tabs (?sheet=…): 讨论串 / 资料库 / 定时任务.
import { ref } from "vue";
import { useRoute, useRouter } from "vue-router";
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

const columnTab = ref<OverviewTab>("threads");
/** The list column's open tab, one for the column (ProjectShell) and the header's 资料库 button (MainHeader), so the
 * button follows a tab picked by hand. Setting it also moves ?sheet= once that is in the address (`address`: always). */
export function useColumnTab() {
  const route = useRoute();
  const router = useRouter();
  function set(t: OverviewTab, address = false) {
    columnTab.value = t;
    if ((address || overviewTabOf(route.query.sheet)) && route.query.sheet !== t) void router.replace({ query: { ...route.query, sheet: t } });
  }
  return { tab: columnTab, set };
}
