// How a task is delivered and whether it waits for CI (docs/v2/redesign.md §2), set by its flow's last step: the one
// place for the names and explanations of the choices.
import type { FlowCi, FlowDelivery, FlowEnd } from "@/api/views";
import { $t } from "@/i18n";

interface Choice<T extends string> {
  value: T;
  label: string;
  hint: string;
}

/** What a new flow says, and a task without a flow gets. */
export const DEFAULT_DELIVERY: FlowDelivery = "pr";
export const DEFAULT_CI: FlowCi = "checks";

const choices = <T extends string>(look: Record<T, Omit<Choice<T>, "value">>, order: readonly T[]): Choice<T>[] => order.map((value) => ({ value, ...look[value] }));

const LOOK: Record<FlowDelivery, Omit<Choice<FlowDelivery>, "value">> = {
  pr: { label: $t("开出 PR 就算完成"), hint: $t("检查通过就结束，PR 留给你在 GitHub 上合并") },
  auto: { label: $t("组长合并"), hint: $t("检查通过后由任务的组长合并") },
  manual: { label: $t("等我验收"), hint: $t("推送给你，点“通过并合并”才合并") },
  report: { label: $t("交报告，不开 PR"), hint: $t("只读的工作，报告发给你就算完成") },
};

/** Everything a flow's last step can say. */
export const FLOW_DELIVERIES = choices(LOOK, ["pr", "auto", "manual", "report"]);

const CI_LOOK: Record<FlowCi, Omit<Choice<FlowCi>, "value">> = {
  checks: { label: $t("等 CI 通过"), hint: $t("合并和 PR 都等检查全绿") },
  background: { label: $t("后台兜底"), hint: $t("不等 CI，失败时通知组长；任务结束后通知统筹") },
  off: { label: $t("不看 CI"), hint: $t("完全不读检查") },
};

export const FLOW_CIS = choices(CI_LOOK, ["checks", "background", "off"]);

/** The name of a choice. A 2.2 server may send follow, an older one none: there the project's own setting decides. */
export const deliveryLabel = (d: FlowDelivery | "follow" | undefined): string => (d && d !== "follow" ? LOOK[d].label : $t("跟随项目默认"));

/** The name of a CI choice; '' from an older server, which sets it on the project. */
export const ciLabel = (ci: FlowCi | undefined): string => (ci ? CI_LOOK[ci].label : "");

/** Both in one line. */
export const endLabel = (f: FlowEnd): string => [deliveryLabel(f.delivery), ciLabel(f.ci)].filter(Boolean).join(" · ");
