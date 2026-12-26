// One-line summary for a folded plan checklist card (PlanChecklist.vue, TaskBrief.vue).
import { $t } from "@/i18n";
import { currentStep, stepsProgress } from "@/lib/threadList";

/** The folded card's one line: "3/7 · 当前：<step>", or "7/7 · 已完成" / "5/7 · 已结束" with nothing left. */
export function planSummary(steps: readonly { title: string; status: string }[]): string {
  const progress = stepsProgress(steps).label;
  const cur = currentStep(steps);
  if (cur) return `${progress} · ${$t("当前：{title}", { title: cur.title })}`;
  return `${progress} · ${steps.every((s) => s.status === "done") ? $t("已完成") : $t("已结束")}`;
}
