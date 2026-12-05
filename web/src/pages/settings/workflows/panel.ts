// Several members on one step (#93 design §7, §8): the agent choices, the join badge, the cost
// hint and the 插入多人会审 template. Pure, unit-tested in panel.test.ts.
import { $t } from "@/i18n";
import type { FlowDraft, FlowEdge, FlowStep, RoleView } from "@/api/views";
import { RUNTIME_SPECS, runtimeLabel } from "@/lib/runtimes";
import { layout, newStepId, type FlowDirection } from "./flow";
import type { Join } from "./join";

export const MIN_COPIES = 2;
export const MAX_COPIES = 6;

type Flow = Pick<FlowDraft, "steps" | "edges">;

export interface AgentChoice {
  value: string;
  label: string;
}

/** What a step may run on: any, each runtime, then the agents of the step's role (or of every member role). */
export function agentChoices(roles: RoleView[], role = ""): AgentChoice[] {
  const runtimes = RUNTIME_SPECS.map((r) => ({ value: r.id, label: r.label }));
  const of = roles.filter((r) => r.tier === "member" && (!role || r.role === role));
  const agents = of.flatMap((r) =>
    (r.agents ?? []).filter((a) => a.id).map((a) => ({ value: a.id!, label: [r.title || r.role, runtimeLabel(a.runtime), a.model].filter(Boolean).join(" · ") })),
  );
  return [{ value: "", label: $t("不限") }, ...runtimes, ...agents];
}

/** The short label of a step's agent and model on its box ("Codex · gpt-5.5"). */
export function agentTag(s: Pick<FlowStep, "agent" | "model">, choices: AgentChoice[]): string {
  const agent = s.agent ? (choices.find((c) => c.value === s.agent)?.label ?? s.agent) : "";
  return [agent, s.model].filter(Boolean).join(" · ");
}

/** How many members do a step: its Multi count, else one. */
export const copies = (s: FlowStep | undefined) => s?.multi?.count ?? 1;

const stepOf = (f: Flow, id: string) => (f.steps ?? []).find((s) => s.id === id);

/** The badge on a join and what each case waits for (hover). */
export function joinBadge(j: Join, name: (id: string) => string): { label: string; tip: string[] } {
  const list = (ids: string[]) => ids.map(name).join($t("、"));
  const skip = j.optional ? [$t("没建的可选步骤可以跳过")] : [];
  switch (j.kind) {
    case "parallel":
      return { label: $t("等全部"), tip: [$t("等 {steps} 都完成", { steps: list(j.inputs) }), ...skip] };
    case "conditional":
      return { label: $t("只等走到的那条"), tip: [$t("只等实际走到的一条：{steps}", { steps: list(j.inputs) })] };
    case "scenarios":
      return {
        label: $t("按分支等"),
        tip: (j.scenarios ?? []).map((s) => {
          const when = s.when.map((c) => $t("{step} 走“{branch}”", { step: name(c.step), branch: c.branch })).join($t("、"));
          return when ? $t("{when} 时：等 {steps}", { when, steps: list(s.wait) }) : $t("其他情况：等 {steps}", { steps: list(s.wait) });
        }),
      };
    default:
      return { label: $t("按分支等"), tip: [$t("条件太多，等实际走到的分支上的步骤：{steps}", { steps: list(j.inputs) })] };
  }
}

/** The cost of a step's area (§8): tasks it makes and how many times a single member's work that is. */
export interface Estimate {
  tasks: number;
  times: number;
}

/** A Multi step's cost: its copies, against one; other steps: none. */
export function estimate(f: Flow, id: string): Estimate | undefined {
  const s = stepOf(f, id);
  return s?.multi ? { tasks: s.multi.count, times: s.multi.count } : undefined;
}

/** 插入多人会审: how many copies on which agents, cross reviews or everyone reviews all. */
export interface PanelOptions {
  count: number;
  agents: string[];
  mode: "cross" | "all";
  /** "all": how many reviewers (cross: one per copy). */
  reviewers: number;
  reviewAgents: string[];
  role: string;
  reviewRole: string;
}

export function panelDefaults(count = 2): PanelOptions {
  const agents = RUNTIME_SPECS.slice(0, count).map((r) => r.id as string);
  return { count, agents, mode: "cross", reviewers: count, reviewAgents: crossAgents(agents), role: "", reviewRole: "" };
}

/** Cross reviews: copy i is reviewed on the agent of copy i+1, so nobody reviews their own agent's work. */
export const crossAgents = (agents: string[]) => agents.map((_, i) => agents[(i + 1) % agents.length] ?? "");

const letter = (i: number) => String.fromCharCode(65 + i);

/**
 * The template spread into plain steps (§7.3): one work step per copy, its reviews (cross: one
 * per copy; all: each reviewer checks every copy), a merge step that lands the best candidate with
 * the others' strengths, laid out again.
 * from: the step the copies start after (its arrows lead to each copy).
 */
export function insertPanel(d: FlowDraft, o: PanelOptions, dir: FlowDirection, from?: string): FlowDraft {
  const steps: FlowStep[] = [...(d.steps ?? [])];
  let edges: FlowEdge[] = [...(d.edges ?? [])];
  const add = (s: Omit<FlowStep, "id">) => {
    const step = { ...s, id: newStepId(steps) } as FlowStep;
    steps.push(step);
    return step.id;
  };
  const link = (a: string, b: string) => (edges = [...edges, { from: a, to: b, kind: "next" }]);
  const pick = (agent?: string) => (agent ? { agent } : {});
  const work = Array.from({ length: o.count }, (_, i) => add({ name: $t("执行 {x}", { x: letter(i) }), kind: "work", role: o.role, instructions: "", ...pick(o.agents[i]) }));
  if (from) work.forEach((w) => link(from, w));
  const reviewers = o.mode === "cross" ? o.count : o.reviewers;
  const reviews = Array.from({ length: reviewers }, (_, i) => add({ name: $t("审核 {x}", { x: letter(i) }), kind: "review", role: o.reviewRole, instructions: "", ...pick(o.reviewAgents[i]) }));
  reviews.forEach((r, i) => (o.mode === "cross" ? [work[i]!] : work).forEach((w) => link(w, r)));
  const merge = add({ name: $t("合并"), kind: "work", role: o.role, instructions: $t("以评分最高的候选为底，吸收其他候选的长处，合进讨论串分支") });
  reviews.forEach((r) => link(r, merge));
  return { ...d, steps: layout(steps, edges, dir), edges };
}

/** The kind's own fields kept when a step changes kind: Multi on work and review. */
export function kindPatch(s: FlowStep, kind: NonNullable<FlowStep["kind"]>): Partial<FlowStep> {
  return {
    kind,
    ...(kind === "approval" ? { role: "", agent: undefined, model: undefined } : {}), // the lead asks the user
    multi: kind === "work" || kind === "review" ? s.multi : undefined,
  };
}
