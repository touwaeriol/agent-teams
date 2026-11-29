// The agent runtimes employees run on (pure), mirroring the control plane's registry
// (server/internal/runtimes). Pages read a runtime's capability here instead of comparing ids, so
// a new runtime is one more entry (plus its own texts where a page has some).
import { $t } from "@/i18n";
export type Runtime = "claude" | "codex" | "antigravity";

export interface RuntimeSpec {
  id: Runtime;
  label: string;
  /** Runs "/name" as a command (passthrough commands, slash skills); otherwise prompt templates only. */
  slashCommands: boolean;
  /** The model when no level names one ("" = the runtime's own default). */
  builtinModel: string;
  /** hello.runtimes auth value of a subscription login that has a quota to show. */
  subscriptionAuth: string;
  /** What to do on the nodes page when the runtime is not installed. */
  installHint: string;
  /** May be the coordinator (server runtimes.CanCoordinate). */
  canCoordinate: boolean;
  /** May be a thread lead (server runtimes.CanLead; read-only as far as the runtime's rules go). */
  canLead: boolean;
  /** Runs only on nodes that isolate it: agent_user or isolated (server runtimes.NeedsIsolation). */
  needsIsolation: boolean;
  /** The nodes page's text when the runtime is installed but not logged in. */
  loginHint: string;
  /** Shown on a read-only role of this runtime when its read-only is not a sandbox. */
  readOnlyCaveat: string;
}

export const RUNTIME_SPECS: RuntimeSpec[] = [
  { id: "claude", label: "Claude Code", slashCommands: true, builtinModel: "claude-opus-5-5", subscriptionAuth: "subscription", installHint: $t("安装后登录"), canCoordinate: true, canLead: true, needsIsolation: false, loginHint: $t("未登录"), readOnlyCaveat: "" },
  { id: "codex", label: "Codex", slashCommands: false, builtinModel: "", subscriptionAuth: "chatgpt", installHint: $t("安装后登录或设置 CODEX_API_KEY"), canCoordinate: false, canLead: false, needsIsolation: true, loginHint: $t("未登录"), readOnlyCaveat: "" },
  // Google Antigravity CLI (agy, headless stream-json): a Google account login has a quota (agy -p /usage, node.usage).
  { id: "antigravity", label: "Antigravity", slashCommands: false, builtinModel: "", subscriptionAuth: "subscription", installHint: $t("安装 agy 后运行 agy acp --login 登录"),
    // The daemon re-checks agy's login when its token files change (a session that finds it logged out says so
    // at once; node.runtimes); 重新检测 checks at once. No restart needed.
    canCoordinate: false, canLead: true, needsIsolation: true, loginHint: $t("未登录 · 用节点的 agy HOME 运行 agy acp --login，登录后点重新检测"), readOnlyCaveat: $t("Antigravity 用在只读岗位时只靠 agy 原生规则禁掉写文件工具和网页访问；命令不受限制，可以通过命令写文件") },
];

/** The spec of a runtime id; "" or an unknown id is the default runtime (the first). */
export function runtimeSpec(id: string | null | undefined): RuntimeSpec {
  return RUNTIME_SPECS.find((r) => r.id === id) ?? RUNTIME_SPECS[0]!;
}

export const runtimeLabel = (id: string | null | undefined) => runtimeSpec(id).label;

/** Whether runtime id may run on a node with these isolation settings (server runtimes.RunsOn). */
export const runsOn = (id: string, n: { isolated?: boolean; isolation?: string }) => !runtimeSpec(id).needsIsolation || !!n.isolated || n.isolation === "agent_user";

type RuntimesOf = { runtime: Runtime; runtimes?: Runtime[] | null; agents?: { runtime: Runtime; enabled: boolean }[] | null };

/**
 * A role's runtimes: those of its enabled agents (each once, in order; the draft edits agents, the
 * server derives runtime/runtimes from them on save), else runtimes, or just runtime for a role
 * saved before roles had several or one whose runtime was changed next to a single-entry list (the
 * server's rule, roles.normalizeRuntimes).
 */
export function roleRuntimes(r: RuntimesOf): Runtime[] {
  if (r.agents?.length) {
    const on = r.agents.filter((a) => a.enabled);
    return [...new Set((on.length ? on : r.agents).map((a) => a.runtime))];
  }
  const list = r.runtimes ?? [];
  if (list.length === 0 || (list.length === 1 && list[0] !== r.runtime)) return [r.runtime];
  return list;
}

/** What a tier limited to some runtimes needs of them (members run on any). */
const TIER_NEEDS: Record<string, (r: RuntimeSpec) => boolean> = { coordinator: (r) => r.canCoordinate, lead: (r) => r.canLead };

/** The runtimes a role of this tier may pick (server roles.tierAllows): members any, the coordinator CanCoordinate, the lead CanLead. */
export function runtimesFor(tier: string): RuntimeSpec[] {
  const needs = TIER_NEEDS[tier];
  return needs ? RUNTIME_SPECS.filter(needs) : RUNTIME_SPECS;
}

/** The first runtime of the role without slash commands (undefined: all have them). */
export const promptRuntime = (r: RuntimesOf) => roleRuntimes(r).find((id) => !runtimeSpec(id).slashCommands);

/** Whether every runtime of the role runs slash commands. */
export const allSlash = (r: RuntimesOf) => roleRuntimes(r).every((id) => runtimeSpec(id).slashCommands);

type ModelsOf = RuntimesOf & { model?: string | null; models?: Record<string, string> | null };

/** The role's model for one of its runtimes: model for the first, models[rt] for the others. */
export function modelOf(r: ModelsOf, rt: Runtime): string {
  return (rt === roleRuntimes(r)[0] ? r.model : r.models?.[rt]) ?? "";
}
