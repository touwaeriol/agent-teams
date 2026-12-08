// Switching the agent of a thread lead or the project coordinator (#143, #151), pure: the chip's
// state, the menu's agent tabs and row hints, the PUT bodies, the result toast, the state shown
// right after a PUT and the model_switched card line. Only the agents of the employee's role that
// a node can run (disabled ones too) are offered. A pick lasts until the next one: the
// coordinator's is the project setting (source project), a lead's is kept on the thread (source
// thread) until reset to the project default (source auto when that is automatic).
import type { components } from "@/api/schema";
import { $t } from "@/i18n";
import { modelName } from "@/lib/models";
import { effortChoices, effortLabel } from "@/lib/projectSettings";
import { runtimeLabel } from "@/lib/runtimes";

type S = components["schemas"];

/** One agent of the role: GET /model choices[] (ready = an online node with the runtime logged in). */
export type AgentChoice = S["AgentChoiceView"];
export type AgentRef = S["AgentRef"];
export type SwitchPending = S["SwitchPendingView"];
/** GET /api/conversations/{cid}/model (switch_pending is null when no switch waits). */
export type ModelState = S["ConversationModel"];
export type When = S["SetModelInputBody"]["when"];
export type SwitchHow = S["ModelSwitch"]["how"];
/** PUT /api/conversations/{cid}/model (the coordinator's conversation uses scope lead too). */
export type SwitchBody = S["SetModelInputBody"];
export type SwitchResult = S["ModelResult"];
export type Effort = NonNullable<SwitchBody["effort"]>;

/** The role whose models the menu lists: the conversation's coordinator or lead role ('' when the user has none: type a model id). */
export const scopeRole = (roles: { role: string; tier: string }[] | null | undefined, scope: ModelState["scope"] | undefined) =>
  (scope && roles?.find((r) => r.tier === (scope === "coordinator" ? "coordinator" : "lead"))?.role) || "";

/** "Opus 5.5 · Claude Code"; an empty model (the CLI picks) shows the runtime alone. */
export const agentText = (runtime: string, model: string) => (model ? `${modelName(model)} · ${runtimeLabel(runtime)}` : runtimeLabel(runtime));

/** The agent the employee runs now (the old one while a switch waits). */
export const currentAgent = (s: ModelState): AgentRef => s.agent;

/** A cross-runtime switch past the turn: the old session's record is being read for the new one. */
export const handingOff = (s: ModelState) => s.switch_pending?.stage === "transcript";

export type ChipKind = "default" | "pinned" | "sending" | "handing_off" | "after_turn" | "no_node";
export interface Chip {
  kind: ChipKind;
  text: string;
  tip: string;
}

/** Where the choice lives, for the chip's tip. */
const SOURCE_TIPS: Record<ModelState["source"], string> = {
  project: $t("保存在项目设置里，一直有效，点击切换"),
  thread: $t("本讨论串的组长一直用它，直到再切换"),
  auto: $t("项目默认：按负载自动分配，点击切换"),
};

/** The chip under the box: what was just sent, a cross-runtime switch waiting for the turn, no node for the agent, a thread's pick, or the project's choice. */
export function chipOf(s: ModelState, sending: SwitchBody | null): Chip {
  const cur = currentAgent(s);
  const text = [agentText(cur.runtime, s.model), s.effort ? effortLabel(s.effort) : ""].filter(Boolean).join(" · ");
  if (sending) {
    const to = sending.reset ? $t("项目默认") : sending.effort !== undefined ? effortLabel(sending.effort) : modelName(sending.model) || runtimeLabel(choiceOf(s, sending.agent)?.runtime);
    return { kind: "sending", text: $t("切换到 {to}…", { to }), tip: $t("已提交，等节点确认后才算切换成功") };
  }
  const p = s.switch_pending;
  if (p && handingOff(s)) return { kind: "handing_off", text: $t("正在交接到 {to}…", { to: runtimeLabel(p.runtime) }), tip: $t("正在读取旧会话的记录，读完就在 {to} 上新开会话", { to: agentText(p.runtime, p.model) }) };
  if (p) return { kind: "after_turn", text: $t("本轮结束后切到 {to}", { to: runtimeLabel(p.runtime) }), tip: $t("这一轮结束后切换到 {to}，可以在菜单里改成立即切换", { to: agentText(p.runtime, p.model) }) };
  const choice = choiceOf(s, cur.id);
  if (choice && !choice.ready && !s.live)
    return { kind: "no_node", text: $t("{runtime} · 等待节点", { runtime: runtimeLabel(cur.runtime) }), tip: choice.reason || $t("没有已登录 {runtime} 的在线节点", { runtime: runtimeLabel(cur.runtime) }) };
  const tip = $t("当前模型：{id}。{where}", { id: s.model || runtimeLabel(cur.runtime), where: SOURCE_TIPS[s.source] });
  return { kind: s.source === "thread" ? "pinned" : "default", text, tip };
}

/** The agents the menu offers: those a node can run, plus the current one and a waiting switch's. */
export const menuChoices = (s: ModelState): AgentChoice[] =>
  (s.choices ?? []).filter((c) => c.ready || c.id === currentAgent(s).id || c.id === s.switch_pending?.agent);

export const choiceOf = (s: ModelState, id: string | undefined) => (id ? (s.choices ?? []).find((c) => c.id === id) : undefined);

export interface AgentTab {
  id: string;
  label: string;
  sub: string;
  ready: boolean;
  reason: string;
}

/** The menu's agent tabs, in the role's order: the runtime (with the model when two share one), disabled / no node noted. */
export function agentTabs(choices: AgentChoice[]): AgentTab[] {
  const count = (rt: string) => choices.filter((c) => c.runtime === rt).length;
  return choices.map((c) => ({
    id: c.id,
    label: count(c.runtime) > 1 && c.model ? `${runtimeLabel(c.runtime)} · ${modelName(c.model)}` : runtimeLabel(c.runtime),
    sub: [c.enabled ? $t("岗位方案") : $t("已停用"), c.ready ? "" : $t("没有可用节点")].filter(Boolean).join(" · "),
    ready: c.ready,
    reason: c.ready ? "" : c.reason || $t("没有已登录 {runtime} 的在线节点", { runtime: runtimeLabel(c.runtime) }),
  }));
}

/** Whether picking `to` ends the session: another runtime cannot take over the old one. */
export const crossRuntime = (s: ModelState, to: Pick<AgentChoice, "runtime">) => to.runtime !== currentAgent(s).runtime;

/** The model rows of an agent: what its runtime's sessions reported, plus the agent's own and the current model when missing. */
export function modelRows(listed: { id: string; name?: string }[], choice: AgentChoice, current: string): { id: string; name: string }[] {
  const rows = listed.map((m) => ({ id: m.id, name: m.name || modelName(m.id) }));
  for (const id of [choice.model, current]) if (id && !rows.some((r) => r.id === id)) rows.push({ id, name: modelName(id) });
  return rows;
}

/** The line under a model row: current, same runtime (now / next turn / next session) or a new session. */
export function rowHint(s: ModelState, choice: AgentChoice, model: string): string {
  const cur = currentAgent(s);
  if (choice.id === cur.id && model === s.model) return $t("当前");
  if (!s.live) return $t("下一条消息就用它");
  if (crossRuntime(s, choice)) return $t("新开会话，迁移完整会话记录");
  return choice.runtime === "claude" ? $t("在当前会话上切换，立即生效") : $t("在当前会话上切换，下一轮生效");
}

/** when: the server's default (after_turn) unless the user picked one. */
export const switchBody = (choice: AgentChoice, model: string, when: When = "after_turn"): SwitchBody => ({ scope: "lead", agent: choice.id, model, when });
/** Back to the project's 讨论串组长 setting (leads only: the coordinator always has a pick). */
export const RESET_BODY: SwitchBody = { scope: "lead", model: "", reset: true, when: "after_turn" };

/** The effort options of the agent the employee runs (or is switching to): none for a runtime without role effort (Codex). */
export const stateEfforts = (s: ModelState) => effortChoices(s.switch_pending?.runtime ?? currentAgent(s).runtime);

/** The effort shown for an agent of runtime: none when it takes no role effort (the server drops it). */
const shownEffort = (runtime: string, effort: string) => (effortChoices(runtime).some((e) => e.value === effort) ? effort : "");

/** Another effort for the agent and model the employee runs (or is switching to). */
export function effortBody(s: ModelState, effort: Effort): SwitchBody {
  const p = s.switch_pending;
  return { scope: "lead", agent: p?.agent ?? currentAgent(s).id, model: p ? p.model : s.override, effort, when: "after_turn" };
}

/**
 * The state to show right after a PUT went through, before the refetch: the new agent, model and
 * effort, kept by the project (coordinator) or the thread (lead). A switch waiting for the turn
 * and a reset (the project default is the server's to resolve) keep the state as it was.
 */
export function afterSwitch(s: ModelState, body: SwitchBody, how: SwitchHow | undefined): ModelState {
  const c = choiceOf(s, body.agent);
  if (body.reset || !c || how === "after_turn") return s;
  return {
    ...s,
    agent: { id: c.id, runtime: c.runtime, model: c.model },
    runtime: c.runtime,
    model: body.model || c.model,
    override: body.model,
    effort: shownEffort(c.runtime, body.effort ?? s.effort),
    source: s.scope === "coordinator" ? "project" : "thread",
    switch_pending: null,
  };
}

/** The toast after PUT: how the server carries the switch out. */
export function resultText(r: SwitchResult | undefined, reset: boolean): string {
  if (reset) return $t("已回到项目默认");
  const to = runtimeLabel(r?.switch?.to_runtime);
  const how = r?.switch?.how ?? "live";
  const texts: Record<SwitchHow, string> = {
    live: $t("已在当前会话上切换"),
    handoff: $t("已在 {to} 新开会话，迁移了会话记录", { to }),
    after_turn: $t("这一轮结束后切换到 {to}", { to }),
    next_open: $t("已保存，下一条消息就用它"),
  };
  return texts[how];
}

/** meta of a model_switched card. */
export interface SwitchedMeta {
  from?: { runtime: string; model: string };
  to?: { runtime: string; model: string };
  how?: SwitchHow;
}

/** "组长已切换到 Sonnet 5.5（Claude Code）· 当前会话，立即生效". */
export function switchedText(who: string, m: SwitchedMeta): string {
  const to = m.to ?? { runtime: "", model: "" };
  const where = m.how === "handoff" ? $t("新会话，已迁移会话记录") : m.how === "next_open" ? $t("下次开会话时生效") : $t("当前会话，立即生效");
  return $t("{who} 已切换到 {model}（{runtime}）· {where}", { who, model: modelName(to.model) || $t("默认模型"), runtime: runtimeLabel(to.runtime), where });
}
