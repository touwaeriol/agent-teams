// Several members on one step (#93 design §7, §8): the agent choices, a meeting's attendees, the
// join badge, the cost hint and the 插入多人会审 template. Pure, unit-tested in panel.test.ts.
import { $t } from "@/i18n";
import type { FlowDraft, FlowEdge, FlowStep, RoleView } from "@/api/views";
import { RUNTIME_SPECS, runtimeLabel } from "@/lib/runtimes";
import { LEAD, layout, newStepId, type FlowDirection } from "./flow";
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

const into = (f: Flow, id: string) => (f.edges ?? []).filter((e) => e.to === id && (e.kind ?? "next") !== "reject").map((e) => e.from);
const stepOf = (f: Flow, id: string) => (f.steps ?? []).find((s) => s.id === id);

/** A meeting's attendees: the review steps arrowing into it, each with how many members do it. */
export function attendees(f: Flow, meeting: string): { step: FlowStep; count: number }[] {
  return into(f, meeting)
    .map((id) => stepOf(f, id))
    .filter((s): s is FlowStep => s?.kind === "review")
    .map((step) => ({ step, count: copies(step) }));
}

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

/**
 * A meeting's area: the copies of the work its reviews check, the reviews, one meeting task per
 * attendee and the landing task with its gate, against doing it alone (one task and its review). A
 * Multi step outside a meeting: its copies, against one. Other steps: none.
 */
export function estimate(f: Flow, id: string): Estimate | undefined {
  const s = stepOf(f, id);
  if (s?.kind === "meeting") {
    const reviews = attendees(f, id);
    const work = new Set(reviews.flatMap((r) => into(f, r.step.id)).filter((w) => stepOf(f, w)?.kind === "work"));
    const exec = [...work].reduce((n, w) => n + copies(stepOf(f, w)), 0);
    const rev = reviews.reduce((n, r) => n + r.count, 0);
    const tasks = exec + rev * 2 + 2;
    return { tasks, times: Math.round(tasks / 2) };
  }
  return s?.multi && !inMeetingArea(f, id) ? { tasks: s.multi.count, times: s.multi.count } : undefined;
}

const outOf = (f: Flow, id: string) => (f.edges ?? []).filter((e) => e.from === id && (e.kind ?? "next") !== "reject").map((e) => stepOf(f, e.to));

const toMeeting = (f: Flow, id: string) => outOf(f, id).some((t) => t?.kind === "meeting");

/** A step a meeting's hint already counts: a review into a meeting, or work such a review checks. */
const inMeetingArea = (f: Flow, id: string) =>
  toMeeting(f, id) || (stepOf(f, id)?.kind === "work" && outOf(f, id).some((t) => t?.kind === "review" && toMeeting(f, t.id)));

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
 * per copy; all: each reviewer checks every copy), a meeting that merges them, laid out again.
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
  const meeting = add({ name: $t("会议合并"), kind: "meeting", role: "", instructions: "", meet: o.role ? { lander: o.role } : {} });
  reviews.forEach((r) => link(r, meeting));
  return { ...d, steps: layout(steps, edges, dir), edges };
}

/** The writer and host choices of a meeting: its attendee steps; the host may also be the lead. */
export function meetChoices(f: Flow, meeting: string): { writers: AgentChoice[]; hosts: AgentChoice[] } {
  const writers = attendees(f, meeting).map((a) => ({ value: a.step.id, label: a.step.name }));
  return { writers, hosts: [...writers, { value: LEAD, label: $t("组长") }] };
}

/** The lander choices: the lead decides, a role, or whoever did a work step of the flow. */
export function landerChoices(f: Flow, roles: { value: string; label: string }[]): AgentChoice[] {
  const members = roles.filter((r) => r.value !== LEAD);
  const work = (f.steps ?? []).filter((s) => s.kind === "work" || !s.kind).map((s) => ({ value: s.id, label: $t("“{step}”的执行人", { step: s.name }) }));
  return [{ value: "", label: $t("组长决定") }, ...members, ...work];
}

/** The kind's own fields kept when a step changes kind: Multi on work and review, Meet on meetings. */
export function kindPatch(s: FlowStep, kind: NonNullable<FlowStep["kind"]>): Partial<FlowStep> {
  const noOne = kind === "approval" || kind === "meeting"; // the lead asks the user / the reviewers meet
  return {
    kind,
    ...(noOne ? { role: "", agent: undefined, model: undefined } : {}),
    multi: kind === "work" || kind === "review" ? s.multi : undefined,
    meet: kind === "meeting" ? (s.meet ?? {}) : undefined,
  };
}
