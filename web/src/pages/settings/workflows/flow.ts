// Workflows (流程图) page logic: drafts, templates, layout and the Vue Flow shapes. Kept free of
// Vue so it is unit-tested (flow.test.ts).
import { $t, serverText } from "@/i18n";
import type { FlowDraft, FlowEdge, FlowStep, FlowTemplate, FlowView, RoleView } from "@/api/views";
import { DEFAULT_DELIVERY, NEW_END, NO_END } from "@/lib/delivery";

export type StepKind = NonNullable<FlowStep["kind"]>;
/** A box on the canvas: a step's kind, or the flow's delivery drawn as its fixed last step. */
export type BoxKind = StepKind | "delivery";
export type EdgeKind = NonNullable<FlowEdge["kind"]>;

export const STEP_KINDS: { value: StepKind; label: string; hint: string }[] = [
  { value: "work", label: $t("做事"), hint: $t("这个岗位完成这一步") },
  { value: "review", label: $t("审查"), hint: $t("检查上一步的结果，不通过可以退回") },
  { value: "decision", label: $t("决策"), hint: $t("拍板选方案，不通过可以退回") },
  { value: "approval", label: $t("等我确认"), hint: $t("组长问你，你确认后才继续") },
];

export const DELIVERY_BOX = $t("交付");
export const BOX_KINDS: { value: BoxKind; label: string }[] = [...STEP_KINDS, { value: "delivery", label: DELIVERY_BOX }];

export const BOX_TONE: Record<BoxKind, string> = {
  work: "bg-sky-500/10 text-sky-700 dark:text-sky-300",
  review: "bg-amber-500/15 text-amber-700 dark:text-amber-300",
  decision: "bg-violet-500/15 text-violet-700 dark:text-violet-300",
  approval: "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300",
  delivery: "bg-teal-500/15 text-teal-700 dark:text-teal-300",
};

export const EDGE_KINDS: { value: EdgeKind; label: string }[] = [
  { value: "next", label: $t("然后") },
  { value: "branch", label: $t("条件分支") },
  { value: "reject", label: $t("不通过退回") },
];

export const LEAD = "lead";
const COL = 240;
const ROW = 130;
/** Vertical layout: steps go down one row per depth, parallel steps side by side. */
const V_ROW = 120;
const V_COL = 220;

/** Which way the chart reads: left to right (LR) or top to bottom (TB). */
export type FlowDirection = "LR" | "TB";

/** A role a step may name: the team's member roles, then the lead. */
export interface RoleChoice {
  value: string;
  label: string;
}

export function roleChoices(roles: RoleView[]): RoleChoice[] {
  const members = roles.filter((r) => r.tier === "member").map((r) => ({ value: r.role, label: r.title || r.role }));
  return [...members, { value: LEAD, label: $t("组长") }];
}

/** The label of a step's role; "" when the step names none (the lead decides who does it). */
export function roleLabel(role: string | undefined, choices: RoleChoice[]): string {
  if (!role) return "";
  const label = choices.find((c) => c.value === role)?.label;
  if (label) return label;
  return role === LEAD ? $t("组长") : $t("{role}（已不在团队）", { role });
}

export function kindLabel(kind: FlowStep["kind"]): string {
  return STEP_KINDS.find((k) => k.value === (kind ?? "work"))?.label ?? $t("做事");
}

/** The delivery's id on the canvas. It is the flow's `delivery` field, not one of its steps: nothing is stored for it. */
export const DELIVERY_ID = "__delivery__";

/** Where the delivery is drawn: one column (LR) or row (TB) after the last steps, level with their middle. */
export function deliveryPosition(steps: FlowStep[], dir: FlowDirection): { x: number; y: number } {
  if (!steps.length) return { x: 0, y: 0 };
  const [along, across] = dir === "TB" ? (["y", "x"] as const) : (["x", "y"] as const);
  const end = Math.max(...steps.map((s) => s[along] ?? 0));
  const last = steps.filter((s) => (s[along] ?? 0) === end);
  const mid = last.reduce((sum, s) => sum + (s[across] ?? 0), 0) / last.length;
  return dir === "TB" ? { x: mid, y: end + V_ROW } : { x: end + COL, y: mid };
}

/** The steps the delivery comes after: those no forward arrow leaves (in a loop of forward arrows, the last step). */
export function lastSteps(steps: FlowStep[], edges: FlowEdge[]): string[] {
  const left = new Set(edges.filter((e) => e.kind !== "reject").map((e) => e.from));
  const out = steps.filter((s) => !left.has(s.id));
  return (out.length ? out : steps.slice(-1)).map((s) => s.id);
}

/** A fresh step id: s1, s2… not yet in the flow. */
export function newStepId(steps: FlowStep[]): string {
  const used = new Set(steps.map((s) => s.id));
  for (let i = 1; ; i++) if (!used.has(`s${i}`)) return `s${i}`;
}

/** Edge identity (one edge per from, to and kind). */
export function edgeKey(e: FlowEdge): string {
  return `${e.from}->${e.to}:${e.kind ?? "next"}`;
}

/** Adds an edge unless it would touch the delivery (its arrows are drawn, not stored), point at its own step or repeat one already there. */
export function addEdge(edges: FlowEdge[], e: FlowEdge): FlowEdge[] {
  if (e.from === DELIVERY_ID || e.to === DELIVERY_ID) return edges;
  if (e.from === e.to || edges.some((x) => edgeKey(x) === edgeKey(e))) return edges;
  return [...edges, e];
}

/** Removes a step and every edge touching it. */
export function removeStep(d: FlowDraft, id: string): FlowDraft {
  return { ...d, steps: (d.steps ?? []).filter((s) => s.id !== id), edges: (d.edges ?? []).filter((e) => e.from !== id && e.to !== id) };
}

/** Removes the edge of key. */
export function removeEdge(d: FlowDraft, key: string): FlowDraft {
  return { ...d, edges: (d.edges ?? []).filter((e) => edgeKey(e) !== key) };
}

/**
 * Lays the steps out by depth along the next and branch edges (a step sits one column, or in TB one row, after
 * its deepest predecessor; parallel steps share a column, one per row, or in TB a row, side by side). Parallel steps are
 * centred on the main line, and steps an arrow skips over move off it. Steps on a cycle keep the depth they reached first.
 */
export function layout(steps: FlowStep[], edges: FlowEdge[], dir: FlowDirection = "LR"): FlowStep[] {
  const next = edges.filter((e) => (e.kind ?? "next") !== "reject");
  const depth = new Map<string, number>();
  const visit = (id: string, d: number, path: Set<string>) => {
    if (path.has(id) || (depth.get(id) ?? -1) >= d) return;
    depth.set(id, d);
    path.add(id);
    for (const e of next) if (e.from === id) visit(e.to, d + 1, path);
    path.delete(id);
  };
  const roots = steps.filter((s) => !next.some((e) => e.to === s.id));
  for (const s of roots.length ? roots : steps.slice(0, 1)) visit(s.id, 0, new Set());
  const at = (id: string) => depth.get(id) ?? 0;
  const width = new Map<number, number>();
  for (const s of steps) width.set(at(s.id), (width.get(at(s.id)) ?? 0) + 1);
  // An arrow that skips over a column keeps the main line; that column's steps move off it.
  const bypassed = (d: number) => next.some((e) => at(e.from) < d && d < at(e.to));
  const rows = new Map<number, number>();
  return steps.map((s) => {
    const d = at(s.id);
    const r = rows.get(d) ?? 0;
    rows.set(d, r + 1);
    const lane = bypassed(d) ? -(r + 1) : r - ((width.get(d) ?? 1) - 1) / 2; // else parallel steps centred on the main line
    return dir === "TB" ? { ...s, x: lane * V_COL, y: d * V_ROW } : { ...s, x: d * COL, y: lane * ROW };
  });
}

/** The way a drawn chart reads (it is not stored): TB when its forward arrows mostly point down, else LR. */
export function flowDirection(steps: FlowStep[], edges: FlowEdge[]): FlowDirection {
  const at = new Map(steps.map((s) => [s.id, s]));
  let across = 0;
  let down = 0;
  for (const e of edges) {
    const a = at.get(e.from);
    const b = at.get(e.to);
    if (!a || !b || e.kind === "reject") continue;
    across += Math.abs((b.x ?? 0) - (a.x ?? 0));
    down += Math.abs((b.y ?? 0) - (a.y ?? 0));
  }
  return down > across ? "TB" : "LR";
}

/** An empty flow to start from: one step, no role (the lead decides who does it), no delivery (`bare`: the server knows flows without one). */
export function blankDraft(bare = false): FlowDraft {
  return { name: $t("新流程"), steps: [{ id: "s1", name: $t("第一步"), role: "", kind: "work", instructions: "", x: 0, y: 0 }], edges: [], ...(bare ? { ...NEW_END, ...NO_END } : { delivery: DEFAULT_DELIVERY }) };
}

/**
 * A built-in template as a flow draft: its texts (server message keys) in the interface language,
 * the chosen 默认启用, and a name not used by the user's flows.
 */
export function templateDraft(t: FlowTemplate, on: boolean, flows: Pick<FlowView, "name">[]): FlowDraft {
  const tr = (key?: string) => serverText({ key: key ?? "" });
  return {
    name: freeName(tr(t.name), flows),
    description: tr(t.description),
    enabled_by_default: on,
    delivery: t.delivery,
    ci: t.ci,
    no_delivery: t.no_delivery,
    steps: (t.steps ?? []).map((s) => ({ ...s, name: tr(s.name), instructions: tr(s.instructions) })),
    edges: (t.edges ?? []).map((e) => (e.label ? { ...e, label: tr(e.label) } : { ...e })),
  };
}

/** The editable copy of a saved flow. */
export function draftOf(f: FlowView): FlowDraft {
  return { name: f.name, description: f.description, enabled_by_default: f.enabled_by_default, delivery: f.delivery, ci: f.ci, no_delivery: f.no_delivery, steps: clone(f.steps ?? []), edges: clone(f.edges ?? []) };
}

/** A name not used by the user's other flows ("新流程", "新流程 2"…). */
export function freeName(base: string, flows: Pick<FlowView, "name">[]): string {
  const used = new Set(flows.map((f) => f.name));
  if (!used.has(base)) return base;
  for (let i = 2; ; i++) if (!used.has(`${base} ${i}`)) return `${base} ${i}`;
}

/** Steps no next edge leads to and that lead nowhere, in a flow of more than one step. */
export function looseSteps(d: FlowDraft): string[] {
  const steps = d.steps ?? [];
  if (steps.length < 2) return [];
  const edges = d.edges ?? [];
  return steps.filter((s) => !edges.some((e) => e.from === s.id || e.to === s.id)).map((s) => s.name);
}

/** Branch edges still missing their condition (the server refuses them). */
export function unlabeledBranches(d: FlowDraft): number {
  return (d.edges ?? []).filter((e) => e.kind === "branch" && !(e.label ?? "").trim()).length;
}

/** A deep copy that also works on Vue's reactive proxies (structuredClone refuses them). */
function clone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T;
}

/** A project's adjustments to the flows' defaults (ProjectView.workflows_enabled / _disabled). */
export interface FlowAdjust {
  workflows_enabled: string[];
  workflows_disabled: string[];
}

type FlowDefault = Pick<FlowView, "id" | "enabled_by_default">;

/** The flows a project follows (ids in list order): on by default and not turned off, or turned on. */
export function checkedFlows(flows: FlowDefault[], adj: FlowAdjust): string[] {
  return flows.filter((f) => (f.enabled_by_default ? !adj.workflows_disabled.includes(f.id) : adj.workflows_enabled.includes(f.id))).map((f) => f.id);
}

/**
 * What to store after ticking (on) or unticking a flow: an adjustment only where it differs from the
 * flow's default (default on → workflows_disabled, default off → workflows_enabled). Ids of flows no
 * longer in the list are dropped.
 */
export function toggleFlow(flows: FlowDefault[], adj: FlowAdjust, flow: FlowDefault, on: boolean): FlowAdjust {
  const keep = (ids: string[]) => ids.filter((id) => id !== flow.id && flows.some((f) => f.id === id));
  const next = { workflows_enabled: keep(adj.workflows_enabled), workflows_disabled: keep(adj.workflows_disabled) };
  if (on !== flow.enabled_by_default) (on ? next.workflows_enabled : next.workflows_disabled).push(flow.id);
  return next;
}

/** A flow drawn small (FlowCard): steps in columns by depth, plus its reject and branch notes. */
export interface FlowPreview {
  columns: FlowStep[][];
  rejects: { from: string; to: string; label: string }[];
  branches: { from: string; to: string; label: string }[];
}

export function flowPreview(f: Pick<FlowDraft, "steps" | "edges">): FlowPreview {
  const steps = f.steps ?? [];
  const edges = f.edges ?? [];
  const placed = layout(steps, edges);
  const columns: FlowStep[][] = [];
  for (const s of placed) (columns[Math.round((s.x ?? 0) / COL)] ??= []).push(s);
  const name = (id: string) => steps.find((s) => s.id === id)?.name ?? id;
  const notes = (kind: EdgeKind) => edges.filter((e) => (e.kind ?? "next") === kind).map((e) => ({ from: name(e.from), to: name(e.to), label: e.label ?? "" }));
  return { columns: columns.filter(Boolean), rejects: notes("reject"), branches: notes("branch") };
}
