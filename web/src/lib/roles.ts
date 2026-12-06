// Role template helpers for the Team page (pure, unit-tested).
import { $t } from "@/i18n";
import { MODEL_FORMAT_HINT, validModel } from "./models";
import { unfit } from "./commands";
import type { RoleView } from "@/api/views";
import { roleAgents } from "./agents";
import { roleRuntimes, runtimeLabel, runtimeSpec, type Runtime } from "./runtimes";

export const LEVEL: Record<RoleView["tier"], { label: string; bg: string; fg: string }> = {
  coordinator: { label: $t("项目级"), bg: "#F4E3D7", fg: "#8A3D14" },
  lead: { label: $t("讨论串级"), bg: "#E3ECFA", fg: "#1F4E9E" },
  member: { label: $t("成员"), bg: "#E6F2EA", fg: "#1F5E3A" },
};

const TIER_ORDER = { coordinator: 0, lead: 1, member: 2 } as const;

export function sortRoles(list: RoleView[]): RoleView[] {
  return list.slice().sort((a, b) => TIER_ORDER[a.tier] - TIER_ORDER[b.tier] || a.sort - b.sort);
}

export function roleName(r: Pick<RoleView, "tier" | "title" | "role">): string {
  if (r.tier === "coordinator") return r.title || $t("项目统筹");
  if (r.tier === "lead") return r.title || $t("组长");
  return r.title || r.role;
}

export function tierScope(r: Pick<RoleView, "tier">): string {
  if (r.tier === "coordinator") return $t("每个项目 1 个");
  if (r.tier === "lead") return $t("每个讨论串 1 个");
  return $t("按需启动");
}

/** The built-in roles (coordinator, lead): every project needs exactly one of each, so they cannot be deleted. */
export const isBuiltinRole = (r: Pick<RoleView, "tier">): boolean => r.tier !== "member";

/** Read-only role, omitted = false (api.md §2 RoleView); the lead's template has it on by default. */
export function isReadOnly(r: Pick<RoleView, "read_only">): boolean {
  return r.read_only ?? false;
}

/** platform_only: only the platform's tools, no built-in file / command tools, no repo credentials;
 * omitted = false; the coordinator's template has it on by default. */
export type PlatformOnlyOf = { platform_only?: boolean | null };

export function isPlatformOnly(r: PlatformOnlyOf): boolean {
  return r.platform_only ?? false;
}

type RuleOf = Pick<RoleView, "tier" | "runtime" | "sandbox" | "read_only"> & PlatformOnlyOf & Partial<Pick<RoleView, "runtimes" | "agents">>;

export function ruleText(r: RuleOf): string {
  if (isPlatformOnly(r)) return $t("只用平台工具：没有仓库，不能读写文件或执行命令。");
  if (r.tier === "lead") return isReadOnly(r) ? $t("可以只读查看代码来拆任务，不能修改文件；合并成员分支、开 PR 由平台代为执行。") : $t("可以读写文件、执行命令；合并成员分支、开 PR 由平台代为执行。");
  if (isReadOnly(r)) return $t("只读：git diff / log / show、gh pr view，不改代码。");
  if (roleRuntimes(r).includes("codex")) return $t("{n}沙箱：{n2}；权限设成“直接执行”时沙箱完全放开。", { n: roleRuntimes(r).length > 1 ? "Codex " : "", n2: r.sandbox || "workspace-write" });
  return $t("可以给其他成员发消息、问组长、问你；不能直接推送基准分支。");
}

type CaveatOf = Pick<RoleView, "tier" | "runtime" | "read_only"> & PlatformOnlyOf & Partial<Pick<RoleView, "runtimes" | "agents">>;

/** The limits of the role's tier its runtimes hold only as far as they can (RuntimeSpec caveats), "" when all hold them fully. */
export function runtimeCaveat(r: CaveatOf): string {
  const kind = caveatKind(r);
  return kind ? roleRuntimes(r).map((rt) => runtimeSpec(rt)[kind]).filter(Boolean).join("；") : "";
}

/** A platform-only role, then a read-only one; others have no such limit. */
function caveatKind(r: CaveatOf): "coordinatorCaveat" | "readOnlyCaveat" | null {
  if (isPlatformOnly(r)) return "coordinatorCaveat";
  return isReadOnly(r) ? "readOnlyCaveat" : null;
}

export type PermissionMode = "bypass" | "ask";

export const PERMISSION_MODES: { id: PermissionMode; label: string }[] = [
  { id: "bypass", label: $t("直接执行（默认）") },
  { id: "ask", label: $t("逐条问") },
];

/** The role's mode; anything but ask (including the old auto) is bypass. */
export function permissionMode(r: Pick<RoleView, "permission_mode">): PermissionMode {
  return r.permission_mode === "ask" ? "ask" : "bypass";
}

const MODE_HINT: Record<Runtime, Record<PermissionMode, string>> = {
  claude: {
    bypass: $t("员工直接执行，不弹权限确认。"),
    ask: $t("除了读文件，每个操作都先问组长，组长拿不准再问你。"),
  },
  codex: {
    bypass: $t("员工直接执行，不弹权限确认（沙箱完全放开）。"),
    ask: $t("除了它信任的只读命令，每个命令都先申请（untrusted）。"),
  },
  antigravity: {
    bypass: $t("员工直接执行，Antigravity 的权限请求由节点自动放行。"),
    ask: $t("Antigravity 每次申请权限都先问组长，组长拿不准再问你。"),
  },
};

/** One line on what the role's permission mode does. */
export function permissionHint(r: Pick<RoleView, "permission_mode" | "runtime"> & Partial<Pick<RoleView, "runtimes" | "agents">>): string {
  const list = roleRuntimes(r);
  if (list.length === 1) return MODE_HINT[list[0]!][permissionMode(r)];
  return list.map((rt) => `${runtimeLabel(rt)}：${MODE_HINT[rt][permissionMode(r)]}`).join(" ");
}

/** The role has built-in file / command tools that can write (neither platform-only nor read-only): only then its permission mode matters. */
export const canWrite = (r: Pick<RoleView, "read_only"> & PlatformOnlyOf): boolean => !isPlatformOnly(r) && !isReadOnly(r);

/** Whether any writing role asks for permission (only then approval routing matters). */
export function usesAsk(list: (Pick<RoleView, "permission_mode" | "read_only"> & PlatformOnlyOf)[]): boolean {
  return list.some((r) => canWrite(r) && permissionMode(r) === "ask");
}

/** The name tags the preview shows: lead-1 / dev-1, dev-2 … */
export function previewTags(r: Pick<RoleView, "tier" | "role">): [string, string] {
  if (r.tier === "coordinator") return ["leader", "leader"];
  const key = r.tier === "lead" ? "lead" : r.role;
  return [`${key}-1`, `${key}-2`];
}

/** A unique role key like role-2 for a new role. */
export function nextRoleKey(list: Pick<RoleView, "role">[]): string {
  const taken = new Set(list.map((r) => r.role));
  let n = 1;
  while (taken.has(`role-${n}`)) n++;
  return `role-${n}`;
}

export const ROLE_KEY = /^[a-z][a-z0-9-]{0,23}$/;

/** What a writing member's compaction keeps by default (server roles.DevFocus). */
export const DEV_FOCUS = $t("保留当前任务 id、分支、改过的文件、做过的决定、还没做完的事和已知的坑");

export type ContextFields = Pick<RoleView, "context_limit" | "compact_between_pct" | "compact_in_task_pct" | "clear_after_tasks" | "compact_focus">;

/** Session-management defaults by kind of role (shared-members.md §5.1; server roles.ContextDefaults). */
export function contextDefaults(r: Pick<RoleView, "tier" | "read_only">): ContextFields {
  const none = { context_limit: null, compact_between_pct: null, clear_after_tasks: null, compact_focus: "" };
  if (r.tier !== "member") return { ...none, compact_in_task_pct: 70 };
  if (isReadOnly(r)) return { ...none, compact_in_task_pct: 80, clear_after_tasks: 1 };
  return { context_limit: null, compact_between_pct: 60, compact_in_task_pct: 80, clear_after_tasks: 8, compact_focus: DEV_FOCUS };
}

/** Smallest context limit (server roles.MinContextLimit): a session starts with 15–25K, Claude compacts by window − 33K. */
export const MIN_CONTEXT_LIMIT = 100_000;

/** Claude's measured autocompact margins (shared-members.md §5.2): window clamped to 100K–1M, never later than window − 20K − 13K. */
const CLAUDE_WINDOW = { min: 100_000, max: 1_000_000, margin: 33_000 };

/** "360K" */
export function kTokens(n: number): string {
  return `${Math.round(n / 1000)}K`;
}

/** The token counts the role's percentages come to ("360K"), or null without a limit. */
export function contextTokens(limit: number | null | undefined, pct: number | null | undefined): string | null {
  if (!limit || !pct) return null;
  return kTokens((limit * pct) / 100);
}

export interface Threshold {
  tokens: number;
  /** Claude compacts no later than window − 33K: the role's target was above it. */
  cappedAt?: number;
}

/**
 * When the runtime compacts by itself during a task: limit × in-task pct; Claude never later than
 * its window − 33K (window = the limit clamped to 100K–1M). Null without a limit or pct.
 */
export function inTaskThreshold(r: Pick<RoleView, "runtime" | "context_limit" | "compact_in_task_pct">): Threshold | null {
  if (!r.context_limit || !r.compact_in_task_pct) return null;
  const tokens = (r.context_limit * r.compact_in_task_pct) / 100;
  if (r.runtime !== "claude") return { tokens };
  const latest = Math.min(CLAUDE_WINDOW.max, Math.max(CLAUDE_WINDOW.min, r.context_limit)) - CLAUDE_WINDOW.margin;
  return tokens > latest ? { tokens: latest, cappedAt: latest } : { tokens };
}

/** One line on a threshold: "，即 480K" or the capped value with why. */
export function thresholdText(t: Threshold | null): string {
  if (!t) return "";
  if (t.cappedAt) return $t("，即 {tokens}（Claude 最晚在窗口 − 33K 时压缩，按 {cappedAt} 封顶）", { tokens: kTokens(t.tokens), cappedAt: kTokens(t.cappedAt) });
  return $t("，即 {tokens}", { tokens: kTokens(t.tokens) });
}

const CONTEXT_KEYS = ["context_limit", "compact_between_pct", "compact_in_task_pct", "clear_after_tasks", "compact_focus"] as const;

/** Whether the role's context settings are its kind's defaults (not edited). */
export function hasContextDefaults(r: ContextFields, kind: Pick<RoleView, "tier" | "read_only">): boolean {
  const d = contextDefaults(kind);
  return CONTEXT_KEYS.every((k) => (r[k] ?? null) === (d[k] ?? null));
}

/** Problems of the context settings (mirrors server roles.contextChecks). */
export function contextProblems(r: RoleView): string[] {
  const out: string[] = [];
  const whole = (v: number | null | undefined) => v == null || Number.isInteger(v);
  const pct = (v: number | null | undefined) => v != null && (v < 1 || v > 100 || !Number.isInteger(v));
  if (!whole(r.context_limit) || !whole(r.clear_after_tasks)) out.push($t("{r} 的上下文上限和连续任务数要填整数", { r: roleName(r) }));
  if (r.context_limit != null && r.context_limit < MIN_CONTEXT_LIMIT) out.push($t("{r} 的上下文上限至少 100000 token", { r: roleName(r) }));
  if (pct(r.compact_between_pct) || pct(r.compact_in_task_pct)) out.push($t("{r} 的压缩比例要是 1–100 之间的整数", { r: roleName(r) }));
  if (r.clear_after_tasks != null && r.clear_after_tasks < 0) out.push($t("{r} 的连续任务数不能是负数", { r: roleName(r) }));
  return out;
}

/** Problems of max_turns (server roles.validateOne: an integer, at least 1; empty = the runtime's default). */
export function maxTurnsProblems(r: RoleView): string[] {
  const v = r.max_turns;
  return v == null || (Number.isInteger(v) && v >= 1) ? [] : [$t("{r} 的最多回合数要是至少 1 的整数", { r: roleName(r) })];
}

/** What the edit dialog checks before 确定 hands the role back (the page checks the list as a whole). */
export const dialogProblems = (r: RoleView): string[] => [...maxTurnsProblems(r), ...contextProblems(r)];

/** A number field's text as a value: empty = null, anything else Number (NaN when not a number, which the problems flag). */
export const numberOf = (v: string): number | null => (v.trim() === "" ? null : Number(v));

export interface RoleErrors {
  /** By role index: the server's problems with the role's own fields (its agents' show on their rows, agentFieldErrors). */
  roles: Map<number, string[]>;
  /** Problems no role owns (the list itself, e.g. two coordinators). */
  other: string[];
}

/** The server's field problems of PUT /api/roles (paths like roles[2].context_limit) grouped by role. */
export function roleErrors(fields: { path?: string; message: string }[]): RoleErrors {
  const out: RoleErrors = { roles: new Map(), other: [] };
  for (const f of fields) {
    const m = /^roles\[(\d+)\](.*)$/.exec(f.path ?? "");
    if (!m) out.other.push(f.message);
    else if (!m[2]!.startsWith(".agents")) out.roles.set(Number(m[1]), [...(out.roles.get(Number(m[1])) ?? []), f.message]);
  }
  return out;
}

export function newRole(list: RoleView[], color: string): RoleView {
  return {
    ...contextDefaults({ tier: "member", read_only: null }),
    id: "",
    tier: "member",
    role: nextRoleKey(list),
    title: $t("新岗位"),
    runtime: "claude",
    runtimes: ["claude"],
    models: {},
    node_ids: [],
    description: "",
    instructions: "",
    model: "",
    effort: "",
    permission_mode: "bypass",
    can_delegate: false,
    read_only: null,
    allowed_tools: [],
    disallowed_tools: [],
    sandbox: "",
    max_turns: null,
    task_kinds: [],
    skills: [],
    mcp_servers: [],
    servers: [],
    hidden_commands: [],
    commands: [],
    look: { color, outfit: "tee", accessory: "none", hair: null },
    sort: list.length,
  };
}

export function toggleSkill(skills: string[] | null | undefined, name: string): string[] {
  const list = skills ?? [];
  return list.includes(name) ? list.filter((s) => s !== name) : [...list, name];
}

/** A preset (GET /api/roles/presets) as a new role of this draft: no id, a free role key, last in order. */
export function fromPreset(list: RoleView[], preset: RoleView): RoleView {
  const taken = new Set(list.map((r) => r.role));
  let role = preset.role;
  for (let n = 2; taken.has(role); n++) role = `${preset.role}-${n}`;
  return { ...preset, id: "", role, sort: list.length, skills: [...(preset.skills ?? [])],
    hidden_commands: [...(preset.hidden_commands ?? [])], commands: [...(preset.commands ?? [])] };
}

/** Local validation mirroring PUT /api/roles (the server is the authority). */
export function roleProblems(list: RoleView[]): string[] {
  const problems: string[] = [];
  if (list.filter((r) => r.tier === "coordinator").length !== 1) problems.push($t("需要恰好一个项目统筹"));
  if (list.filter((r) => r.tier === "lead").length !== 1) problems.push($t("需要恰好一个组长"));
  const keys = list.map((r) => r.role);
  keys.forEach((k, i) => {
    if (!ROLE_KEY.test(k)) problems.push($t("岗位键“{k}”只能用小写字母、数字和 -，以字母开头", { k }));
    if (keys.indexOf(k) !== i) problems.push($t("岗位键“{k}”重复了", { k }));
  });
  list.filter((r) => unfit(r).length > 0).forEach((r) => problems.push($t("{r} 只能用提示词模板命令", { r: roleName(r) })));
  list.forEach((r) => problems.push(...dialogProblems(r)));
  list.filter((r) => roleAgents(r).some((a) => !validModel(a.model ?? ""))).forEach((r) => problems.push($t("{r} 的{MODEL_FORMAT_HINT}", { r: roleName(r), MODEL_FORMAT_HINT })));
  return problems;
}
