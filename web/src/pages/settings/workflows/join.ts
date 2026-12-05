// What a step with several inputs waits for (#93 design §7.4): a port of the server's
// workflows.JoinScenarios (server/internal/workflows/join.go). Both run the shared cases in
// server/internal/workflows/testdata/join_scenarios.json; change them together.
import type { FlowEdge, FlowStep } from "@/api/views";

export type JoinKind = "parallel" | "conditional" | "scenarios" | "generic";

/** One fork taking one of its branches (the label of its branch arrows). */
export interface Choice {
  step: string;
  branch: string;
}

/** One way through the forks before a join and the inputs active then. */
export interface Scenario {
  when: Choice[];
  wait: string[];
}

export interface Join {
  step: string;
  kind: JoinKind;
  inputs: string[];
  scenarios?: Scenario[];
  optional?: boolean;
}

export const MAX_JOIN_SCENARIOS = 8;
const MAX_COMBOS = 256;
const MAX_TERMS = 64;

type Flow = { steps?: FlowStep[] | null; edges?: FlowEdge[] | null };
/** A conjunction of choices (fork step → branch): a way to reach a step. */
type Term = Record<string, string>;
/** A disjunction of terms; [{}] is always reached. */
type Cond = Term[];

const kindOf = (e: FlowEdge) => e.kind ?? "next";
const forward = (e: FlowEdge) => kindOf(e) === "next" || kindOf(e) === "branch";

/** The steps in flow order: Kahn along the forward arrows, ties (and cycles) by saved order. */
export function ordered(w: Flow): FlowStep[] {
  const steps = w.steps ?? [];
  const edges = (w.edges ?? []).filter(forward);
  const ins = new Map<string, number>();
  for (const e of edges) ins.set(e.to, (ins.get(e.to) ?? 0) + 1);
  const done = new Set<string>();
  const out: FlowStep[] = [];
  while (out.length < steps.length) {
    const s = steps.find((x) => !done.has(x.id) && (ins.get(x.id) ?? 0) <= 0) ?? steps.find((x) => !done.has(x.id))!;
    done.add(s.id);
    out.push(s);
    for (const e of edges) if (e.from === s.id) ins.set(e.to, (ins.get(e.to) ?? 0) - 1);
  }
  return out;
}

/** The joins of the flow (steps with two or more inputs) in flow order. */
export function joinScenarios(w: Flow): Join[] {
  const order = ordered(w);
  const { reach, cut } = reachConds(w, order);
  return order.flatMap((s) => joinOf(w, order, s.id, reach, cut) ?? []);
}

function joinOf(w: Flow, order: FlowStep[], id: string, reach: Map<string, Cond>, cut: Set<string>): Join | undefined {
  const conds = new Map<string, Cond>();
  for (const e of w.edges ?? []) if (forward(e) && e.to === id) conds.set(e.from, [...(conds.get(e.from) ?? []), ...edgeCond(e, reach)]);
  const inputs = order.filter((s) => conds.has(s.id)).map((s) => s.id);
  if (inputs.length < 2) return undefined;
  const scenarios = scenariosOf(w, order, inputs, conds);
  const ok = scenarios !== undefined && !inputs.some((i) => cut.has(i));
  const kind = joinKind(scenarios ?? [], ok);
  const j: Join = { step: id, kind, inputs };
  if (kind === "scenarios") j.scenarios = scenarios;
  if ((w.steps ?? []).some((s) => s.optional && inputs.includes(s.id))) j.optional = true;
  return j;
}

function joinKind(scenarios: Scenario[], ok: boolean): JoinKind {
  if (!ok || scenarios.length > MAX_JOIN_SCENARIOS) return "generic";
  if (scenarios.length <= 1) return "parallel";
  return scenarios.every((s) => s.wait.length === 1) ? "conditional" : "scenarios";
}

/** For every step, when the flow gets there; cut marks conditions cut short (or built on one). */
function reachConds(w: Flow, order: FlowStep[]) {
  const reach = new Map<string, Cond>();
  const cut = new Set<string>();
  for (const s of order) {
    const into = (w.edges ?? []).filter((e) => forward(e) && e.to === s.id);
    const c: Cond = into.length ? into.flatMap((e) => edgeCond(e, reach)) : [{}];
    if (into.some((e) => cut.has(e.from))) cut.add(s.id);
    const d = dedupe(c);
    if (d.over) cut.add(s.id);
    reach.set(s.id, d.cond);
  }
  return { reach, cut };
}

/** When arrow e is taken: its source is reached and, for a branch, takes its label. */
function edgeCond(e: FlowEdge, reach: Map<string, Cond>): Cond {
  const from = reach.get(e.from) ?? [{}];
  if (kindOf(e) !== "branch") return from;
  const label = e.label ?? "";
  return from.filter((t) => !(e.from in t) || t[e.from] === label).map((t) => ({ ...t, [e.from]: label }));
}

const termKey = (t: Term) =>
  Object.entries(t)
    .map(([k, v]) => `${k}\x00${v}`)
    .sort()
    .join("\x01");

function dedupe(c: Cond): { cond: Cond; over: boolean } {
  const seen = new Set<string>();
  const out = c.filter((t) => !seen.has(termKey(t)) && !!seen.add(termKey(t)));
  return out.length > MAX_TERMS ? { cond: out.slice(0, MAX_TERMS), over: true } : { cond: out, over: false };
}

interface Fork {
  step: string;
  branches: string[];
}

/** The scenarios of a join (undefined: too many branch combinations to enumerate). */
function scenariosOf(w: Flow, order: FlowStep[], inputs: string[], conds: Map<string, Cond>): Scenario[] | undefined {
  const forks = forksOf(w, order, inputs, conds);
  const combos = combinations(forks);
  if (!combos) return undefined;
  const out: Scenario[] = [];
  const groups: Term[][] = [];
  for (const combo of combos) {
    const wait = inputs.filter((id) => (conds.get(id) ?? []).some((t) => holds(t, combo)));
    if (!wait.length) continue;
    let i = out.findIndex((s) => s.wait.join("\x00") === wait.join("\x00"));
    if (i < 0) i = out.push({ when: [], wait }) - 1;
    (groups[i] ??= []).push(combo);
  }
  out.forEach((s, i) => (s.when = commonChoices(forks, groups[i]!)));
  return out;
}

function forksOf(w: Flow, order: FlowStep[], inputs: string[], conds: Map<string, Cond>): Fork[] {
  const named = new Set(inputs.flatMap((id) => (conds.get(id) ?? []).flatMap((t) => Object.keys(t))));
  return order
    .filter((s) => named.has(s.id))
    .map((s) => ({ step: s.id, branches: [...new Set((w.edges ?? []).filter((e) => kindOf(e) === "branch" && e.from === s.id).map((e) => e.label ?? ""))] }));
}

function combinations(forks: Fork[]): Term[] | undefined {
  let out: Term[] = [{}];
  for (const f of forks) {
    if (out.length * f.branches.length > MAX_COMBOS) return undefined;
    out = out.flatMap((t) => f.branches.map((b) => ({ ...t, [f.step]: b })));
  }
  return out;
}

const holds = (t: Term, combo: Term) => Object.entries(t).every(([k, v]) => combo[k] === v);

function commonChoices(forks: Fork[], combos: Term[]): Choice[] {
  return forks.flatMap((f) => {
    const b = combos[0]![f.step]!;
    return combos.every((t) => t[f.step] === b) ? [{ step: f.step, branch: b }] : [];
  });
}

/** The group of a Multi step's tasks: its id, or g-<id> for an id of the reserved form m<digits>. */
export const groupName = (stepId: string) => (/^[mM][0-9]+$/.test(stepId) ? `g-${stepId}` : stepId);
