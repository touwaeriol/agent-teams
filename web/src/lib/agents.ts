// A role's agent configurations (#70, pure): each has its own runtime, model, candidate nodes and
// on/off switch; the same runtime may appear several times. New sessions spread over the enabled
// ones by load (the server's pickNode), the order is only the display order. The draft edits
// `agents` only; the server derives runtime/runtimes/models/model/node_ids from them on save.
import { $t } from "@/i18n";
import type { RoleAgent, RoleView } from "@/api/views";
import { nodeAgentProblem } from "@/components/app/session/session";
import { modelOf, roleRuntimes, runtimeLabel, runtimesFor, type Runtime } from "./runtimes";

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

/** A new agent row for a role of tier: no id (the server gives one), the tier's first runtime, any node. */
export function newAgent(tier: string, runtime?: Runtime): RoleAgent {
  return {
    runtime: runtime ?? runtimesFor(tier)[0]!.id,
    model: "",
    node_ids: [],
    enabled: true,
  };
}

/** The list with row i patched. */
export const patchAgent = (list: RoleAgent[], i: number, patch: Partial<RoleAgent>): RoleAgent[] => list.map((a, j) => (j === i ? { ...a, ...patch } : a));

/** The list with row i switched to runtime: a model is per runtime, so a changed runtime clears it. */
export const setAgentRuntime = (list: RoleAgent[], i: number, runtime: Runtime): RoleAgent[] =>
  list[i]?.runtime === runtime ? list : patchAgent(list, i, { runtime, model: "" });

/** The list with row i moved by delta (-1 up, 1 down); unchanged at the ends. */
export function moveAgent(list: RoleAgent[], i: number, delta: number): RoleAgent[] {
  const j = i + delta;
  if (j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j]!, out[i]!];
  return out;
}

/** Whether row i is the only enabled agent (it may be neither switched off nor removed). */
export const lastEnabled = (list: RoleAgent[], i: number) => !!list[i]?.enabled && list.filter((a) => a.enabled).length === 1;

/** The list without row i, or null when that would leave no enabled agent. */
export const removeAgent = (list: RoleAgent[], i: number): RoleAgent[] | null => (lastEnabled(list, i) ? null : list.filter((_, j) => j !== i));

/** The list with row i switched on or off, or null when that would leave no enabled agent. */
export const toggleAgent = (list: RoleAgent[], i: number, enabled: boolean): RoleAgent[] | null => (!enabled && lastEnabled(list, i) ? null : patchAgent(list, i, { enabled }));

interface NodeState {
  id: string;
  online: boolean;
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
 * How many of the agent's candidate nodes (its node_ids, all nodes when empty or when every listed
 * node was deleted) can run its runtime now: online and its CLI report (runtime_status) has the
 * runtime installed and logged in; a node that never reported counts as ready, as the server does.
 */
export function agentReadiness(a: Pick<RoleAgent, "runtime" | "node_ids">, nodes: NodeState[]): { ready: number; total: number } {
  const listed = nodes.filter((n) => (a.node_ids ?? []).includes(n.id));
  const cands = listed.length ? listed : nodes;
  return {
    ready: cands.filter((n) => !nodeAgentProblem(n, a.runtime, runtimeLabel)).length,
    total: cands.length,
  };
}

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

type EmployeeOf = {
  tier: string;
  role: string;
  runtime: string;
  agent_id?: string | null;
};

/**
 * The agent an employee runs on, looked up in its role template (members by role key, the lead
 * and the coordinator by tier): the one with agent_id when it runs the employee's runtime, else the
 * first enabled one of that runtime (the server's store.Role.Agent). undefined without one.
 */
export function employeeAgent(roles: RoleView[], e: EmployeeOf): RoleAgent | undefined {
  const role = roles.find((r) => (e.tier === "member" ? r.tier === "member" && r.role === e.role : r.tier === e.tier));
  if (!role) return undefined;
  const on = enabledAgents(role).filter((a) => a.runtime === e.runtime);
  return on.find((a) => a.id === e.agent_id) ?? on[0];
}

/** where ("Claude Code · node") with the model of the employee's agent appended when it names one. */
export function agentWhere(where: string, roles: RoleView[], e: EmployeeOf): string {
  const model = employeeAgent(roles, e)?.model;
  return model ? `${where} · ${model}` : where;
}
