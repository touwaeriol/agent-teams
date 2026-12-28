// How a task is delivered (docs/v2/redesign.md §2), set by its flow's last step: the one place for the names and
// explanations of the choices.
import type { FlowDelivery } from "@/api/views";
import { $t } from "@/i18n";

export interface DeliveryChoice {
  value: FlowDelivery;
  label: string;
  hint: string;
}

/** What a new flow says, and a task without a flow gets. */
export const DEFAULT_DELIVERY: FlowDelivery = "pr";

const LOOK: Record<FlowDelivery, Omit<DeliveryChoice, "value">> = {
  pr: { label: $t("开出 PR 就算完成"), hint: $t("检查通过就结束，PR 留给你在 GitHub 上合并") },
  auto: { label: $t("组长合并"), hint: $t("检查通过后由任务的组长合并") },
  manual: { label: $t("等我验收"), hint: $t("推送给你，点“通过并合并”才合并") },
  report: { label: $t("交报告，不开 PR"), hint: $t("只读的工作，报告发给你就算完成") },
};

/** Everything a flow's last step can say. */
export const FLOW_DELIVERIES: DeliveryChoice[] = (["pr", "auto", "manual", "report"] as const).map((value) => ({ value, ...LOOK[value] }));

/** The name of a choice. A 2.2 server may send follow, an older one none: there the project's own setting decides. */
export const deliveryLabel = (d: FlowDelivery | "follow" | undefined): string => (d && d !== "follow" ? LOOK[d].label : $t("跟随项目默认"));
