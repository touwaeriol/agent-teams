// How a task is delivered and what its lead does about CI (docs/v2/redesign.md §2), set by its flow's last step: the one
// place for the names and explanations of the choices. The lead carries the CI choice out; the platform does not wait.
import type { FlowCi, FlowDelivery, FlowEnd } from "@/api/views";
import { $t } from "@/i18n";

interface Choice<T extends string> {
  value: T;
  label: string;
  hint: string;
}

/** What a new flow says, and a task without a flow gets. */
export const DEFAULT_DELIVERY: FlowDelivery = "pr";
const DEFAULT_CI: FlowCi = "checks";

/** The delivery step taken away, and as it is when added (back). */
export const NO_END = { no_delivery: true } satisfies FlowEnd;
export const NEW_END = { no_delivery: false, delivery: DEFAULT_DELIVERY, ci: DEFAULT_CI } satisfies FlowEnd;

const choices = <T extends string>(look: Record<T, Omit<Choice<T>, "value">>, order: readonly T[]): Choice<T>[] => order.map((value) => ({ value, ...look[value] }));

const LOOK: Record<FlowDelivery, Omit<Choice<FlowDelivery>, "value">> = {
  pr: { label: $t("开出 PR 就算完成"), hint: $t("PR 开好就结束，留给你在 GitHub 上合并") },
  auto: { label: $t("组长合并"), hint: $t("由任务的组长合并 PR") },
  manual: { label: $t("等我验收"), hint: $t("推送给你，点“通过并合并”才合并") },
  report: { label: $t("交报告，不开 PR"), hint: $t("只读的工作，报告发给你就算完成") },
};

/** Everything a flow's last step can say. */
export const FLOW_DELIVERIES = choices(LOOK, ["pr", "auto", "manual", "report"]);

const CI_LOOK: Record<FlowCi, Omit<Choice<FlowCi>, "value">> = {
  checks: { label: $t("等 CI 通过"), hint: $t("组长等 PR 的检查全部通过，再合并或收尾") },
  background: { label: $t("后台兜底"), hint: $t("组长不等 CI，收尾前看一眼结果，失败就安排修复") },
  off: { label: $t("不看 CI"), hint: $t("组长不看检查结果") },
};

export const FLOW_CIS = choices(CI_LOOK, ["checks", "background", "off"]);

/** The name of a choice. A 2.2 server may send follow, an older one none: there the project's own setting decides. */
export const deliveryLabel = (d: FlowDelivery | "follow" | undefined): string => (d && d !== "follow" ? LOOK[d].label : $t("跟随项目默认"));

/** The name of a CI choice; '' from an older server, which sets it on the project. */
export const ciLabel = (ci: FlowCi | undefined): string => (ci ? CI_LOOK[ci].label : "");

/** Both in one line. */
export const endLabel = (f: FlowEnd): string => [deliveryLabel(f.delivery), ciLabel(f.ci)].filter(Boolean).join(" · ");
