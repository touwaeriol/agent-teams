// A project's agent picks (#151, pure): the coordinator's (an agent is required) and new threads'
// lead (agent '' = automatic, by load), each an agent of the role with an optional model of its
// runtime and an effort. Pickers list only the agents some node can run now (#147's agentReadiness),
// plus the picked one when it cannot run, so the select still names it.
import type { components } from "@/api/schema";
import type { RoleAgent, RoleView } from "@/api/views";
import { $t } from "@/i18n";
import { agentReadiness, roleAgents } from "@/lib/agents";
import { modelName, validModel } from "@/lib/models";
import { effortChoices } from "@/lib/projectSettings";
import { runtimeLabel } from "@/lib/runtimes";

export type AgentPick = components["schemas"]["AgentPick"];
export type Effort = AgentPick["effort"];
export type PickTier = "coordinator" | "lead";

export const AUTO_PICK: AgentPick = { agent: "", model: "", effort: "" };

type NodeList = Parameters<typeof agentReadiness>[1];

export interface PickOption {
  id: string;
  runtime: string;
  label: string;
  /** What an empty model means for it. */
  placeholder: string;
  ready: boolean;
}

/** The role of the tier among the user's roles (its agents are what may be picked). */
export const tierAgents = (roles: Pick<RoleView, "tier" | "runtime" | "agents">[] | undefined, tier: PickTier): RoleAgent[] => {
  const r = roles?.find((x) => x.tier === tier);
  return r ? roleAgents(r) : [];
};

/** Whether some candidate node runs the agent now; nodes not loaded yet (null) count as ready. */
const readyOn = (a: RoleAgent, nodes: NodeList | null) => !nodes || agentReadiness(a, nodes).ready > 0;

/** The options: agents with an id that some node can run (disabled ones too, noted), plus `keep` (the current pick) when it cannot. */
export function pickOptions(agents: RoleAgent[], nodes: NodeList | null, keep = ""): PickOption[] {
  return agents
    .filter((a) => a.id && (readyOn(a, nodes) || a.id === keep))
    .map((a) => {
      const ready = readyOn(a, nodes);
      return {
        id: a.id!,
        runtime: a.runtime,
        label: [runtimeLabel(a.runtime), a.model ? modelName(a.model) : "", a.enabled ? "" : $t("已停用"), ready ? "" : $t("没有可用节点")].filter(Boolean).join(" · "),
        placeholder: a.model ? $t("方案默认：{model}", { model: a.model }) : $t("方案默认"),
        ready,
      };
    });
}

/** The coordinator's default for a new project: the role's first enabled agent some node can run, else its first enabled one. */
export function defaultPick(agents: RoleAgent[], nodes: NodeList | null): AgentPick {
  const on = agents.filter((a) => a.enabled && a.id);
  const a = on.find((x) => readyOn(x, nodes)) ?? on[0];
  return { ...AUTO_PICK, agent: a?.id ?? "" };
}

/** The pick with another agent (of runtime, when known): a model belongs to a runtime, so it goes, and so does an effort the runtime does not take; automatic has no model. */
export function withAgent(p: AgentPick, agent: string, runtime?: string): AgentPick {
  if (agent === p.agent) return p;
  const keep = !runtime || effortChoices(runtime).some((e) => e.value === p.effort);
  return { ...p, agent, model: "", effort: keep ? p.effort : "" };
}

/** Whether the pick can be saved: the coordinator names an agent, a model is well formed and only set with an agent. */
export const pickValid = (p: AgentPick, tier: PickTier): boolean => (tier === "lead" || p.agent !== "") && validModel(p.model) && (p.agent !== "" || p.model === "");

/** The select value for "follow the role" (an empty string cannot be an option value everywhere). */
const ROLE = "__role";
export const fromEffortChoice = (v: string): Effort => (v === ROLE ? "" : (v as Effort));
export const toEffortChoice = (v: string): string => v || ROLE;
