// How a task is delivered (docs/v2/redesign.md §2): the one place for the names and explanations of the choices, for a
// flow's last step, a project's default and a task's own setting.
import type { FlowDelivery, ProjectView } from "@/api/views";
import { $t } from "@/i18n";

export type MergePolicy = ProjectView["merge_policy"];

export interface DeliveryChoice<T extends FlowDelivery = FlowDelivery> {
  value: T;
  label: string;
  hint: string;
}

const LOOK: Record<FlowDelivery, Omit<DeliveryChoice, "value">> = {
  follow: { label: $t("跟随项目默认"), hint: $t("按各个项目设置里的“项目默认”交付") },
  pr: { label: $t("开出 PR 就算完成"), hint: $t("检查通过就结束，PR 留给你在 GitHub 上合并") },
  auto: { label: $t("检查通过后自动合并"), hint: $t("检查通过后直接合并进起点分支，全程不用你管") },
  manual: { label: $t("等我验收"), hint: $t("推送给你，点“通过并合并”才合并") },
  report: { label: $t("交报告，不开 PR"), hint: $t("只读的工作，报告发给你就算完成") },
};

const choice = <T extends FlowDelivery>(value: T): DeliveryChoice<T> => ({ value, ...LOOK[value] });

/** A project's default (merge_policy). */
export const MERGE_POLICIES: DeliveryChoice<MergePolicy>[] = (["pr", "auto", "manual"] as const).map(choice);

/** Everything a flow's last step can say; "follow" tells the project's default when there is one project to follow. */
export function flowDeliveries(project?: MergePolicy): DeliveryChoice[] {
  const follow = choice("follow");
  if (project) follow.hint = $t("现在项目默认是：{label}", { label: deliveryLabel(project) });
  return [follow, ...MERGE_POLICIES, choice("report")];
}

/** The name of a choice; servers from before the redesign send none: follow. */
export const deliveryLabel = (d: FlowDelivery | undefined): string => LOOK[d ?? "follow"].label;
