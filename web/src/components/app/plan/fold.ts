// Folding the plan card above a thread's message box (ThreadDetail.vue): the remembered choice per
// thread wins; without one phones (compact pane) start folded and wider windows open. Stored as
// "1" (open) / "0" (folded); older builds only wrote "0", so they read the same.
import { $t } from "@/i18n";
import { currentStep, stepsProgress } from "@/lib/threadList";

export const planOpenKey = (tid: string) => `at:plan-open:${tid}`;

/** Open or folded: the stored choice ("1" / "0"), else the default for the window (folded when compact). */
export function planOpenOf(stored: string | null, compact: boolean): boolean {
  if (stored === "1" || stored === "0") return stored === "1";
  return !compact;
}

/** The value to store for a choice the viewer made. */
export const planOpenValue = (open: boolean): string => (open ? "1" : "0");

/** The folded card's one line: "3/7 · 当前：<step>", or "7/7 · 已完成" / "5/7 · 已结束" with nothing left. */
export function planSummary(steps: readonly { title: string; status: string }[]): string {
  const progress = stepsProgress(steps).label;
  const cur = currentStep(steps);
  if (cur) return `${progress} · ${$t("当前：{title}", { title: cur.title })}`;
  return `${progress} · ${steps.every((s) => s.status === "done") ? $t("已完成") : $t("已结束")}`;
}
