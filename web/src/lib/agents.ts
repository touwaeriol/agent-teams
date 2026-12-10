// A role's agent configurations (#70, pure): each has its own runtime, model, candidate nodes and
// on/off switch; the same runtime may appear several times. New sessions spread over the enabled
// ones by load (the server's pickNode; a thread lead on 自动 too, #151); for the coordinator the first enabled one
// is a new project's default pick, elsewhere the order is only the display order. The draft edits
// `agents` only; the server derives runtime/runtimes/models/model/node_ids from them on save.
import { $t } from "@/i18n";
import type { RoleAgent, RoleView } from "@/api/views";
import { nodeAgentProblem } from "@/components/app/session/session";
import { modelOf, roleRuntimes, runsOn, runtimeLabel, RUNTIME_SPECS, type Runtime } from "./runtimes";

export type { RoleAgent };

/** How many agents one role may list (server roles.MaxAgents). */
export const MAX_AGENTS = 12;

type AgentsOf = Pick<RoleView, "runtime"> & Partial<Pick<RoleView, "runtimes" | "model" | "models" | "node_ids" | "agents">>;

/**
 * The role's agents: agents, or for a role from before agents (or a new draft) one enabled agent
 * per runtime with that runtime's model and the role's nodes, id = the runtime (the server's rule,
 * store.Role.AgentList).
 */
export function roleAgents(r: AgentsOf): RoleAgent[] {
  if (r.agents?.length) return r.agents;
  const plain = { ...r, agents: null };
  return roleRuntimes(plain).map((rt) => ({
    id: rt,
    runtime: rt,
    model: modelOf(plain, rt),
    node_ids: [...(r.node_ids ?? [])],
    enabled: true,
  }));
}

export const enabledAgents = (r: AgentsOf) => roleAgents(r).filter((a) => a.enabled);

/**
 * A new agent row: no id (the server gives one), the first runtime some node can run now (every
 * tier may pick any), any node; null when no node can run any runtime (the server refuses such a row).
 */
export function newAgent(nodes: NodeState[]): RoleAgent | null {
  const spec = RUNTIME_SPECS.find((r) => runtimeUsable(r.id, nodes));
  return spec ? { runtime: spec.id, model: "", node_ids: [], enabled: true } : null;
}

/** The list with row i patched. */
export const patchAgent = (list: RoleAgent[], i: number, patch: Partial<RoleAgent>): RoleAgent[] => list.map((a, j) => (j === i ? { ...a, ...patch } : a));

/** The list with row i switched to runtime: model and effort are per runtime, so a changed runtime clears them. */
export const setAgentRuntime = (list: RoleAgent[], i: number, runtime: Runtime): RoleAgent[] =>
  list[i]?.runtime === runtime ? list : patchAgent(list, i, { runtime, model: "", effort: undefined });

/** The list with row i moved by delta (-1 up, 1 down); unchanged at the ends. */
export function moveAgent(list: RoleAgent[], i: number, delta: number): RoleAgent[] {
  const j = i + delta;
  if (j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j]!, out[i]!];
  return out;
}

/** A row's drag key: its id, or its place for a new row (no id until saved). */
export const agentKey = (a: RoleAgent, i: number) => a.id || `new-${i}`;

/** The list in the order of `keys` (agentKey of each row), as a drag drops it; rows missing from keys keep their place at the end. */
export function reorderAgents(list: RoleAgent[], keys: readonly string[]): RoleAgent[] {
  const pos = new Map(keys.map((k, i) => [k, i]));
  const at = (a: RoleAgent, i: number) => pos.get(agentKey(a, i)) ?? keys.length;
  return list.map((a, i) => ({ a, p: at(a, i) })).sort((x, y) => x.p - y.p).map((r) => r.a);
}

/** Tiers whose first enabled agent is the default one (#151: the coordinator's pick in a new project). */
const FIRST_IS_DEFAULT = new Set(["coordinator"]);
export const firstIsDefault = (tier: string | undefined) => FIRST_IS_DEFAULT.has(tier ?? "");

/** The default agent's row for the coordinator (the first enabled one), else -1. */
export const defaultAgentIndex = (tier: string | undefined, list: RoleAgent[]) => (firstIsDefault(tier) ? list.findIndex((a) => a.enabled) : -1);

export interface Schedule {
  /** The list row's tag. */
  mode: string;
  /** How a session of the tier picks among the role's agents. */
  rule: string;
  /** What the agents' order changes. */
  order: string;
}

/**
 * How each tier's sessions pick an agent (#151, #143): the coordinator runs its project's coordinator_pick, a new project
 * (or one whose picked agent is gone) the first enabled agent (httpapi projectPicks, orchestrator repickCoordinator);
 * leads and members spread by load, the order breaking ties (pickNode), unless a thread / spawn_agent names one.
 */
const SCHEDULE: Record<string, Schedule> = {
  coordinator: {
    mode: $t("项目选定"),
    rule: $t("统筹用项目选定的方案（在项目设置或统筹对话里切换），不按负载分摊。"),
    order: $t("排第一的启用方案是新项目的默认方案；项目选定的方案从岗位里删掉后，也回落到它。"),
  },
  lead: {
    mode: $t("均衡·可切换"),
    rule: $t("默认在已启用的方案间按负载均衡分摊；讨论串里可手动切换方案 / 模型，项目也可固定一个组长方案。"),
    order: $t("顺序只在负载相同时起作用：靠前的优先。"),
  },
  member: {
    mode: $t("均衡"),
    rule: $t("默认在已启用的方案间按负载均衡分摊；组长 spawn_agent 时指定了 agent / 模型，就用指定的配置创建子代理。"),
    order: $t("顺序只在负载相同时起作用：靠前的优先。"),
  },
};
export const scheduleOf = (tier: string | undefined): Schedule => SCHEDULE[tier ?? ""] ?? SCHEDULE.member!;

export const DRAG_NOTE = $t("拖动 ⋮⋮ 调整顺序，也可在把手上按 ↑ ↓");

/** Whether row i is the only enabled agent (it may be neither switched off nor removed). */
export const lastEnabled = (list: RoleAgent[], i: number) => !!list[i]?.enabled && list.filter((a) => a.enabled).length === 1;

/** The list without row i, or null when that would leave no enabled agent. */
export const removeAgent = (list: RoleAgent[], i: number): RoleAgent[] | null => (lastEnabled(list, i) ? null : list.filter((_, j) => j !== i));

/** The list with row i switched on or off, or null when that would leave no enabled agent. */
export const toggleAgent = (list: RoleAgent[], i: number, enabled: boolean): RoleAgent[] | null => (!enabled && lastEnabled(list, i) ? null : patchAgent(list, i, { enabled }));

interface NodeState {
  id: string;
  online: boolean;
  isolated?: boolean;
  isolation?: string;
  clis?:
    | {
        runtime: string;
        installed: boolean;
        auth: string;
        expired?: boolean;
        ready?: boolean;
      }[]
    | null;
}

/**
 * Why the node cannot run the runtime now ("" when it can): not isolated enough for it (runsOn),
 * offline, or its CLI report lacks the runtime or its login (nodeAgentProblem); the server's
 * runtimeProblem judges the same when a new agent is saved.
 */
export const nodeRuntimeProblem = (n: NodeState, runtime: string): string =>
  runsOn(runtime, n) ? nodeAgentProblem(n, runtime, runtimeLabel) : $t("未隔离");

export const nodeUsable = (n: NodeState, runtime: string) => !nodeRuntimeProblem(n, runtime);

/**
 * How many of the agent's candidate nodes (its node_ids, all nodes when empty or when every listed
 * node was deleted) can run its runtime now: isolated enough for it (runsOn), online and its CLI
 * report (runtime_status) has the runtime installed and logged in; a node that never reported
 * counts as ready, as the server does.
 */
export function agentReadiness(a: Pick<RoleAgent, "runtime" | "node_ids">, nodes: NodeState[]): { ready: number; total: number } {
  const listed = nodes.filter((n) => (a.node_ids ?? []).includes(n.id));
  const cands = listed.length ? listed : nodes;
  return {
    ready: cands.filter((n) => nodeUsable(n, a.runtime)).length,
    total: cands.length,
  };
}

/** Some of the user's nodes can run the runtime now (a new agent of it may be added). */
export const runtimeUsable = (runtime: Runtime, nodes: NodeState[]) => agentReadiness({ runtime, node_ids: [] }, nodes).ready > 0;

/** "2/3 个节点就绪" for an agent row. */
export const readinessText = (r: { ready: number; total: number }) => $t("{ready}/{total} 个节点就绪", r);

/** Problems the server reported for row j of role i's agents (path roles[i].agents[j].…), and for the list itself (j = -1). */
export function agentFieldErrors(fields: { path?: string; message: string }[], i: number): Map<number, string[]> {
  const out = new Map<number, string[]>();
  const head = `roles[${i}].agents`;
  for (const f of fields) {
    if (!f.path?.startsWith(head)) continue;
    const m = /^\[(\d+)\]/.exec(f.path.slice(head.length));
    const j = m ? Number(m[1]) : -1;
    out.set(j, [...(out.get(j) ?? []), f.message]);
  }
  return out;
}

/** where ("Claude Code · node") with the model the employee runs (EmployeeBrief.model) appended when there is one. */
export const withModel = (where: string, model?: string | null): string => (model ? `${where} · ${model}` : where);
