// Automatic compaction threshold (#157, pure): a role's compact_at_tokens, else the team default
// (RolesBody.defaults), else each runtime's own default. Typed as text ("256k", "1.2M", "600000").
import { $t } from "@/i18n";
import type { RoleAgent, RoleDefaults, RoleView } from "@/api/views";
import { roleAgents } from "./agents";
import { runtimeSpec } from "./runtimes";

/** The server's bounds (roles.compact_at_tokens). */
export const COMPACT_MIN = 100_000;
export const COMPACT_MAX = 10_000_000;

const UNITS: Record<string, number> = { "": 1, k: 1_000, m: 1_000_000 };

/** "256k" → 256000, "1.2M" → 1200000, "600,000" → 600000; "" → null; anything else NaN (compactProblem says why). */
export function parseTokens(text: string): number | null {
  const s = text.trim().toLowerCase().replace(/[,_\s]/g, "");
  if (!s) return null;
  const m = /^(\d+(?:\.\d+)?)([km]?)$/.exec(s);
  return m ? Math.round(Number(m[1]) * UNITS[m[2]!]!) : NaN;
}

/** 256000 → "256k", 1200000 → "1.2M", 123456 → "123456" (parseTokens reads each back exactly); null → "". */
export function tokenText(n: number | null | undefined): string {
  if (n == null || Number.isNaN(n)) return "";
  if (n >= 1_000_000 && n % 10_000 === 0) return `${n / 1_000_000}M`;
  return n % 1_000 === 0 ? `${n / 1_000}k` : String(n);
}

/** Why a threshold cannot be saved ("" when it can; empty = inherit). */
export function compactProblem(v: number | null | undefined): string {
  if (v == null) return "";
  if (Number.isNaN(v)) return $t("写成 256k、1.2M 或 600000 这样的 token 数");
  return v < COMPACT_MIN || v > COMPACT_MAX ? $t("压缩阈值要在 100k 到 10M 之间") : "";
}

export type ThresholdSource = "role" | "team" | "runtime";

/** The threshold a role's sessions use and where it comes from (null tokens: the runtime's default). */
export function effectiveThreshold(r: Pick<RoleView, "compact_at_tokens">, defaults: RoleDefaults): { tokens: number | null; source: ThresholdSource } {
  if (r.compact_at_tokens != null) return { tokens: r.compact_at_tokens, source: "role" };
  if (defaults.compact_at_tokens != null) return { tokens: defaults.compact_at_tokens, source: "team" };
  return { tokens: null, source: "runtime" };
}

/** The model an agent runs: its own, else its runtime's built-in default ("" when that is unnamed). */
export const agentModel = (a: Pick<RoleAgent, "runtime" | "model">): string => a.model || runtimeSpec(a.runtime).builtinModel;

export type AgentCompactState = "ok" | "over" | "builtin";

/** Why a builtin agent ignores the threshold (#158: agy compacts itself, ACP exposes no setting). */
export const builtinCompactNote = () => $t("Antigravity 自己约在 512K 时压缩，阈值不能配置，这里的设置对它不生效");

export interface AgentCompact {
  agent: RoleAgent;
  /** The model's observed context window, null when unknown. */
  window: number | null;
  state: AgentCompactState;
}

/** Per agent: its model's window and whether the threshold applies (Antigravity compacts on its own, unconfigurable) or exceeds that window. */
export function agentCompact(r: Parameters<typeof roleAgents>[0], tokens: number | null, windows: Record<string, number> | null | undefined): AgentCompact[] {
  return roleAgents(r).map((agent) => {
    const window = windows?.[agentModel(agent)] ?? null;
    if (!runtimeSpec(agent.runtime).compacts) return { agent, window, state: "builtin" };
    return { agent, window, state: tokens != null && window != null && tokens > window ? "over" : "ok" };
  });
}

/** The first enabled agent the threshold exceeds (index in the role's agents), for the inline warning; null when none. */
export function overWindow(rows: AgentCompact[]): { index: number; model: string; window: number } | null {
  const i = rows.findIndex((x) => x.agent.enabled && x.state === "over");
  return i < 0 ? null : { index: i, model: agentModel(rows[i]!.agent), window: rows[i]!.window! };
}
